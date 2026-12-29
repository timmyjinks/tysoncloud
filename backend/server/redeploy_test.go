package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestIntegrationEditKeepsOldVersionRunning(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := store.New(pool)

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	user := "user_" + hex.EncodeToString(suffix)
	p, err := s.CreateProject(user, "redeploy-"+hex.EncodeToString(suffix))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteProject(user, p.Id) })

	cs, gw := fake.NewClientset(), gatewayfake.NewClientset()
	f := newFakeClerk(t)
	router := Mount(&Application{
		Store:  s,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", cs, gw, nil)),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}},
	})
	send := func(method, path, body string) {
		t.Helper()
		req := httptest.NewRequest(method, "/projects/"+p.Id+"/services"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": user}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code >= 300 {
			t.Fatalf("%s: status = %d: %s", method, rec.Code, rec.Body)
		}
	}
	service := func() store.ServicesTable {
		t.Helper()
		prod, err := s.GetProductionEnvironment(p.Id)
		if err != nil {
			t.Fatal(err)
		}
		services, err := s.GetServices(prod.Id)
		if err != nil || len(services) != 1 {
			t.Fatalf("services = %v, err = %v, want one", services, err)
		}
		return services[0]
	}
	namespace := "proj-" + p.Id
	deployments, pods := cs.AppsV1().Deployments(namespace), cs.CoreV1().Pods(namespace)
	restartedAt := func() string {
		t.Helper()
		d, err := deployments.Get(ctx, service().ResourceName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"]
	}
	// markRunning stands in for the rollout and tysoncloud-status. The old
	// restart time shows whether an edit restarts the service.
	markRunning := func() {
		t.Helper()
		d, err := deployments.Get(ctx, service().ResourceName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		d.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = "before"
		if _, err := deployments.Update(ctx, d, metav1.UpdateOptions{FieldManager: "tysoncloud"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateServiceStatusById(service().Id, "running"); err != nil {
			t.Fatal(err)
		}
	}

	send(http.MethodPost, "", `{"name":"web","image":"app:1","port":8080,"env":"A=1"}`)
	svc := service()
	markRunning()

	domain := "redeploy-" + hex.EncodeToString(suffix)
	edit := func(image, domain, env string) {
		t.Helper()
		send(http.MethodPut, "/"+svc.Id, fmt.Sprintf(`{"name":"web","image":%q,"port":8080,"domain":%q,"env":%q}`, image, domain, env))
	}
	edit("app:1", domain, "A=1")
	if restartedAt() != "before" || service().Status != "running" {
		t.Errorf("a domain change restarted the service, status %q", service().Status)
	}
	route, err := gw.GatewayV1().HTTPRoutes(namespace).Get(ctx, svc.ResourceName, metav1.GetOptions{})
	if err != nil || !strings.HasPrefix(string(route.Spec.Hostnames[0]), "tc-"+domain) {
		t.Errorf("route = %+v, %v, want the new domain", route, err)
	}

	edit("app:1", domain, "A=1")
	if restartedAt() == "before" {
		t.Error("saving without changes should redeploy")
	}
	markRunning()
	edit("app:1", domain+"-2", "A=2")
	if restartedAt() == "before" {
		t.Error("a changed env needs a restart")
	}

	send(http.MethodPost, "/"+svc.Id+"/volumes", `{"mount_path":"/data","storage_gb":1}`)
	if _, err := pods.Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "old", Labels: map[string]string{"app": svc.ResourceName}},
		Spec:       corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{Name: svc.ResourceName, Image: "app:1"}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: svc.ResourceName, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	markRunning()
	edit("app:2", domain+"-2", "A=3")
	list, err := pods.List(ctx, metav1.ListOptions{LabelSelector: "tysoncloud.dev/pull-for=" + svc.ResourceName})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("pull pods = %v, %v, want one", list, err)
	}
	secret, err := cs.CoreV1().Secrets(namespace).Get(ctx, svc.ResourceName, metav1.GetOptions{})
	if restartedAt() != "before" || err != nil || string(secret.Data["A"]) != "2" {
		t.Error("the old version was touched before its replacement was pulled")
	}

	pull := list.Items[0]
	pull.Status = corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "StartError"}},
	}}}
	if _, err := pods.UpdateStatus(ctx, &pull, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for restartedAt() == "before" {
		if time.Now().After(deadline) {
			t.Fatal("the new version wasn't deployed after the pull")
		}
		time.Sleep(50 * time.Millisecond)
	}
	d, _ := deployments.Get(ctx, svc.ResourceName, metav1.GetOptions{})
	if got := d.Spec.Template.Spec.Containers[0].Image; got != "app:2" {
		t.Errorf("image = %q, want app:2", got)
	}
	if got := service().Status; got != "pending" {
		t.Errorf("status = %q, want pending", got)
	}
}
