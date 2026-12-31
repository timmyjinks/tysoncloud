package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/timmyjinks/tysoncloud/config"
)

const testOAuthClient = "cli-client"

type fakeClerk struct {
	key     *rsa.PrivateKey
	fetches atomic.Int32
}

func newFakeClerk(t *testing.T) *fakeClerk {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClerk{key: key}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.fetches.Add(1)
		enc := base64.RawURLEncoding.EncodeToString
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "key-1",
			"n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)

	previous := clerk.GetBackend()
	clerk.SetBackend(clerk.NewBackend(&clerk.BackendConfig{URL: clerk.String(srv.URL), Key: clerk.String(t.Name())}))
	t.Cleanup(func() { clerk.SetBackend(previous) })
	return f
}

func (f *fakeClerk) token(t *testing.T, typ string, override jwt.MapClaims) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": "https://clerk.example.test",
		"sub": "user_1",
		"iat": time.Now().Add(-time.Minute).Unix(),
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range override {
		claims[k] = v
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["typ"], tok.Header["kid"] = typ, "key-1"
	signed, err := tok.SignedString(f.key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestTokenAuth(t *testing.T) {
	f := newFakeClerk(t)
	other := &fakeClerk{}
	other.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	cli := jwt.MapClaims{"client_id": testOAuthClient}

	tests := []struct {
		name    string
		token   string
		allowed string
		ok      bool
	}{
		{"session token", f.token(t, "JWT", nil), testOAuthClient, true},
		{"session token without a cli client", f.token(t, "JWT", nil), "", true},
		{"cli token", f.token(t, "at+jwt", cli), testOAuthClient, true},
		{"cli token with a long type", f.token(t, "application/at+jwt", cli), testOAuthClient, true},
		{"cli token without a cli client", f.token(t, "at+jwt", cli), "", false},
		{"token for another oauth app", f.token(t, "at+jwt", jwt.MapClaims{"client_id": "other"}), testOAuthClient, false},
		{"token without a client", f.token(t, "at+jwt", nil), testOAuthClient, false},
		{"no client anywhere", f.token(t, "at+jwt", nil), "", false},
		{"expired cli token", f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "exp": time.Now().Add(-time.Hour).Unix()}), testOAuthClient, false},
		{"forged cli token", other.token(t, "at+jwt", cli), testOAuthClient, false},
		{"cli token without a user", f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": ""}), testOAuthClient, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := &Application{Config: config.Config{Server: config.Server{ClerkOAuthClientID: tt.allowed}}}

			want := http.StatusUnauthorized
			if tt.ok {
				want = http.StatusOK
			}
			var subject string
			handler := app.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				claims, _ := clerk.SessionClaimsFromContext(r.Context())
				subject = claims.Subject
			}))
			req := httptest.NewRequest(http.MethodGet, "/projects", nil)
			req.Header.Set("Authorization", "Bearer "+tt.token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != want || tt.ok != (subject == "user_1") {
				t.Errorf("header auth: status = %d, subject = %q, want %d", rec.Code, subject, want)
			}

			claims, err := app.verifyToken(context.Background(), tt.token)
			if (err == nil) != tt.ok || tt.ok && claims.Subject != "user_1" {
				t.Errorf("log stream auth: err = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestLogRoutesRejectOtherOAuthApps(t *testing.T) {
	f := newFakeClerk(t)
	token := f.token(t, "at+jwt", jwt.MapClaims{"client_id": "other"})
	router := Mount(&Application{Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}}})
	for _, path := range []string{
		"/projects/p1/services/s1/logs",
		"/projects/p1/docker_services/s1/logs",
		"/projects/p1/github_services/s1/logs",
		"/projects/p1/preview_environments/e1/services/s1/logs",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Sec-WebSocket-Protocol", "bearer, "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", path, rec.Code)
		}
	}
}

func TestCLITokenReachesRoutes(t *testing.T) {
	f := newFakeClerk(t)
	router := Mount(&Application{Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}}})
	for range 3 {
		req := httptest.NewRequest(http.MethodGet, "/github/app", nil)
		req.Header.Set("Authorization", "Bearer "+f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
		}
	}
	if n := f.fetches.Load(); n != 1 {
		t.Errorf("fetched clerk keys %d times, want 1", n)
	}
}
