package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
	"k8s.io/client-go/kubernetes/fake"
)

func TestIntegrationDatabaseUsage(t *testing.T) {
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
	p, err := s.CreateProject(user, "usage-"+hex.EncodeToString(suffix))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteProject(user, p.Id) })
	d, err := s.CreateDatabase(user, p.Id, "", "main", "postgres", 5432, 1)
	if err != nil {
		t.Fatal(err)
	}

	f := newFakeClerk(t)
	clientset := fake.NewClientset() // no database pod
	router := Mount(&Application{
		Store:  s,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("", clientset, nil, nil)),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}},
	})
	get := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/databases/"+d.Id+"/usage", nil)
		req.Header.Set("Authorization", "Bearer "+f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": user}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := get("someone-else"); rec.Code != http.StatusNotFound {
		t.Errorf("another user's database: status = %d, want 404", rec.Code)
	}
	if len(clientset.Actions()) != 0 {
		t.Errorf("asked the cluster about another user's database: %v", clientset.Actions())
	}
	rec := get(user)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false}` {
		t.Errorf("no pod: %d %s", rec.Code, rec.Body)
	}
}
