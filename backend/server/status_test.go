package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	gatewayfake "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned/fake"

	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

func TestFollowStatus(t *testing.T) {
	interval, limit := statusPollInterval, statusFollowLimit
	statusPollInterval = time.Millisecond
	t.Cleanup(func() { statusPollInterval, statusFollowLimit = interval, limit })

	run := func(statuses ...string) []string {
		var seen []string
		i := -1
		followStatus(context.Background(), func() (string, error) {
			if i++; i >= len(statuses) {
				return "", errors.New("deleted")
			}
			return statuses[i], nil
		}, func() { seen = append(seen, statuses[i]) })
		return seen
	}

	if got := run("pending", "failed", "failed", "running", "failed"); !slices.Equal(got, []string{"failed", "running"}) {
		t.Errorf("changes = %v, want failed then running", got)
	}
	if got := run("pending"); len(got) != 0 {
		t.Errorf("changes for a deleted service = %v, want none", got)
	}

	statusFollowLimit = 20 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		followStatus(context.Background(), func() (string, error) { return "pending", nil }, func() { t.Error("status never changed") })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("followStatus never gave up on a pending service")
	}
}

func TestShowsBuildLogs(t *testing.T) {
	started := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-started-1", Namespace: "proj-1", Labels: map[string]string{"app": "svc-started"}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "svc-started", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}},
	}
	crashing := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-crashing-1", Namespace: "proj-1", Labels: map[string]string{"app": "svc-crashing"}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "svc-crashing", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		}}},
	}
	app := &Application{Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("", fake.NewClientset(started, crashing), nil, nil))}

	for _, tt := range []struct {
		status, name string
		want         bool
	}{
		{"building", "svc-started", true},
		{"deploying", "svc-started", true},
		{"", "svc-started", true},
		{"pending", "svc-new", true},
		{"pending", "svc-started", false},
		{"pending", "svc-crashing", false},
		{"building", "svc-crashing", true},
		{"running", "svc-started", false},
		{"failed", "svc-new", false},
	} {
		if got := app.showsBuildLogs(context.Background(), tt.status, deploy.Service{Namespace: "proj-1", Name: tt.name}); got != tt.want {
			t.Errorf("showsBuildLogs(%q, %s) = %v, want %v", tt.status, tt.name, got, tt.want)
		}
	}
}

func TestIntegrationServiceIsPendingAfterDeploy(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := store.New(pool)

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	user := "user_" + hex.EncodeToString(suffix)
	p, err := s.CreateProject(user, "status-"+hex.EncodeToString(suffix))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteProject(user, p.Id) })

	f := newFakeClerk(t)
	router := Mount(&Application{
		Store:  s,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", fake.NewClientset(), gatewayfake.NewClientset(), nil)),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}},
	})
	send := func(method, path string) {
		t.Helper()
		req := httptest.NewRequest(method, "/projects/"+p.Id+"/services"+path, strings.NewReader(`{"name":"web","image":"nginx:1.27","port":8080}`))
		req.Header.Set("Authorization", "Bearer "+f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": user}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code >= 300 {
			t.Fatalf("%s: status = %d: %s", method, rec.Code, rec.Body)
		}
	}
	service := func() store.ServicesTable {
		t.Helper()
		services, err := s.GetServicesByProjectId(p.Id)
		if err != nil || len(services) != 1 {
			t.Fatalf("services = %v, err = %v, want one", services, err)
		}
		return services[0]
	}

	send(http.MethodPost, "")
	svc := service()
	if svc.Status != "pending" {
		t.Errorf("status after create = %q, want pending", svc.Status)
	}

	if _, err := s.UpdateServiceStatusById(svc.Id, "running"); err != nil {
		t.Fatal(err)
	}
	send(http.MethodPut, "/"+svc.Id)
	if got := service().Status; got != "pending" {
		t.Errorf("status after update = %q, want pending", got)
	}
}
