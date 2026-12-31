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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/timmyjinks/tysoncloud/config"
)

const testOAuthClient = "cli-client"

type fakeClerk struct {
	mu      sync.Mutex
	kid     string
	key     *rsa.PrivateKey
	fetches atomic.Int32
}

func newFakeClerk(t *testing.T) *fakeClerk {
	t.Helper()
	f := &fakeClerk{}
	f.rotate(t, "key-1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.fetches.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		enc := base64.RawURLEncoding.EncodeToString
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": f.kid,
			"n": enc(f.key.N.Bytes()), "e": enc(big.NewInt(int64(f.key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)

	previous := clerk.GetBackend()
	clerk.SetBackend(clerk.NewBackend(&clerk.BackendConfig{URL: clerk.String(srv.URL), Key: clerk.String(t.Name())}))
	t.Cleanup(func() { clerk.SetBackend(previous) })
	return f
}

func (f *fakeClerk) rotate(t *testing.T, kid string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kid, f.key = kid, key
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
	tok.Header["typ"], tok.Header["kid"] = typ, f.kid
	signed, err := tok.SignedString(f.key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestTokenAuth(t *testing.T) {
	f := newFakeClerk(t)
	other := &fakeClerk{}
	other.rotate(t, "key-1")
	unknown := &fakeClerk{}
	unknown.rotate(t, "key-2")
	cli := jwt.MapClaims{"client_id": testOAuthClient}

	tests := []struct {
		name    string
		token   string
		allowed string
		ok      bool
	}{
		{"session token", f.token(t, "JWT", nil), testOAuthClient, true},
		{"session token without a cli client", f.token(t, "JWT", nil), "", true},
		{"expired session token", f.token(t, "JWT", jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}), testOAuthClient, false},
		{"session token that is not valid yet", f.token(t, "JWT", jwt.MapClaims{"nbf": time.Now().Add(time.Hour).Unix()}), testOAuthClient, false},
		{"session token from another issuer", f.token(t, "JWT", jwt.MapClaims{"iss": "https://example.test"}), testOAuthClient, false},
		{"forged session token", other.token(t, "JWT", nil), testOAuthClient, false},
		{"session token with an unknown key", unknown.token(t, "JWT", nil), testOAuthClient, false},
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

func socketStatus(app *Application, token string) int {
	handler := app.RequireSocketAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := clerk.SessionClaimsFromContext(r.Context())
		if claims.Subject != "user_1" {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	req := httptest.NewRequest(http.MethodGet, "/logs", nil)
	req.Header.Set("Sec-WebSocket-Protocol", "bearer, "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func TestSocketAuthCachesClerkKeys(t *testing.T) {
	f := newFakeClerk(t)
	app := &Application{Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}}}
	forger := &fakeClerk{}
	forger.rotate(t, "key-1")
	unknown := &fakeClerk{}
	unknown.rotate(t, "key-9")
	noKeyID := &fakeClerk{}
	noKeyID.rotate(t, "")
	before := f.token(t, "JWT", nil)

	steps := []struct {
		name    string
		token   string
		status  int
		fetches int32
	}{
		{"first connect", before, http.StatusOK, 1},
		{"second connect", f.token(t, "JWT", nil), http.StatusOK, 1},
		{"cli token", f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient}), http.StatusOK, 1},
		{"expired", f.token(t, "JWT", jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}), http.StatusUnauthorized, 1},
		{"forged", forger.token(t, "JWT", nil), http.StatusUnauthorized, 1},
		{"no key id", noKeyID.token(t, "JWT", nil), http.StatusUnauthorized, 1},
		{"unknown key id", unknown.token(t, "JWT", nil), http.StatusUnauthorized, 2},
		{"known key after an unknown one", before, http.StatusOK, 2},
	}
	for _, s := range steps {
		if got := socketStatus(app, s.token); got != s.status {
			t.Errorf("%s: status = %d, want %d", s.name, got, s.status)
		}
		if n := f.fetches.Load(); n != s.fetches {
			t.Errorf("%s: fetched clerk keys %d times, want %d", s.name, n, s.fetches)
		}
	}

	f.rotate(t, "key-2")
	for range 2 {
		if got := socketStatus(app, f.token(t, "JWT", nil)); got != http.StatusOK {
			t.Errorf("token signed with the new key: status = %d, want 200", got)
		}
	}
	if n := f.fetches.Load(); n != 3 {
		t.Errorf("fetched clerk keys %d times after rotation, want 3", n)
	}
	if got := socketStatus(app, before); got != http.StatusUnauthorized {
		t.Errorf("token signed with the removed key: status = %d, want 401", got)
	}
}
