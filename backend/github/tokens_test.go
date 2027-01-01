package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/config"
)

type tokenAPI struct {
	mu     sync.Mutex
	life   time.Duration
	status int
	reply  int
	minted map[string]int
	onMint func()
}

func (a *tokenAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	respond := func(status int, body any) (*http.Response, error) {
		raw, _ := json.Marshal(body)
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	}
	parts := strings.Split(r.URL.Path, "/")
	if !strings.HasSuffix(r.URL.Path, "/access_tokens") {
		return respond(a.reply, nil)
	}
	id := parts[len(parts)-2]
	a.minted[id]++
	if a.onMint != nil {
		a.onMint()
	}
	if a.status != http.StatusCreated {
		return respond(a.status, nil)
	}
	return respond(a.status, map[string]any{
		"token":      fmt.Sprintf("token-%s-%d", id, a.minted[id]),
		"expires_at": time.Now().Add(a.life).UTC().Format(time.RFC3339),
	})
}

func newTokenService(t *testing.T) (*Service, *tokenAPI) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	api := &tokenAPI{life: time.Hour, status: http.StatusCreated, reply: http.StatusOK, minted: map[string]int{}}
	previous := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = previous })
	http.DefaultClient.Transport = api
	return NewService(config.Github{AppID: "1", AppPrivateKey: string(pemKey)}, config.Registry{}), api
}

func wantToken(t *testing.T, s *Service, installationId, want string) {
	t.Helper()
	got, err := s.GetInstallationToken(context.Background(), installationId)
	if err != nil || got != want {
		t.Fatalf("token = %q, %v; want %q", got, err, want)
	}
}

func TestInstallationTokenIsReusedPerInstallation(t *testing.T) {
	s, api := newTokenService(t)
	wantToken(t, s, "1", "token-1-1")
	wantToken(t, s, "1", "token-1-1")
	wantToken(t, s, "2", "token-2-1")
	wantToken(t, s, "1", "token-1-1")
	if api.minted["1"] != 1 || api.minted["2"] != 1 {
		t.Errorf("minted = %v, want one each", api.minted)
	}
}

func TestInstallationTokenCloseToExpiryIsReplaced(t *testing.T) {
	s, api := newTokenService(t)
	api.life = 29 * time.Minute
	wantToken(t, s, "1", "token-1-1")
	api.life = time.Hour
	wantToken(t, s, "1", "token-1-2")
	wantToken(t, s, "1", "token-1-2")
}

func TestInstallationTokenFailureIsNotCached(t *testing.T) {
	s, api := newTokenService(t)
	api.status = http.StatusBadGateway
	if _, err := s.GetInstallationToken(context.Background(), "1"); err == nil || !strings.Contains(err.Error(), "github token exchange failed 502") {
		t.Fatalf("err = %v, want the failed exchange", err)
	}
	api.status = http.StatusCreated
	wantToken(t, s, "1", "token-1-2")
}

func TestFreshInstallationTokenReplacesTheCachedOne(t *testing.T) {
	s, _ := newTokenService(t)
	wantToken(t, s, "1", "token-1-1")
	if got, err := s.FreshInstallationToken(context.Background(), "1"); err != nil || got != "token-1-2" {
		t.Fatalf("fresh token = %q, %v", got, err)
	}
	wantToken(t, s, "1", "token-1-2")
}

func TestForgottenInstallationTokenIsNotReused(t *testing.T) {
	s, api := newTokenService(t)
	wantToken(t, s, "1", "token-1-1")
	s.ForgetInstallationToken("1")
	api.onMint = func() { s.ForgetInstallationToken("1") }
	wantToken(t, s, "1", "token-1-2")
	api.onMint = nil
	wantToken(t, s, "1", "token-1-3")
	wantToken(t, s, "1", "token-1-3")
}

func TestRejectedTokenIsForgotten(t *testing.T) {
	s, api := newTokenService(t)
	ctx := context.Background()
	calls := map[string]func(token string) error{
		"find": func(token string) error {
			_, err := s.FindPRCommentByMarker(ctx, token, "me/app", 7, "marker")
			return err
		},
		"post": func(token string) error {
			_, err := s.PostPRComment(ctx, token, "me/app", 7, "body")
			return err
		},
		"update": func(token string) error { return s.UpdatePRComment(ctx, token, "me/app", 1, "body") },
	}
	for name, call := range calls {
		for status, forgotten := range map[int]bool{http.StatusUnauthorized: true, http.StatusForbidden: true, http.StatusNotFound: false} {
			token, err := s.FreshInstallationToken(ctx, "1")
			if err != nil {
				t.Fatal(err)
			}
			api.reply = status
			if err := call(token); err == nil || strings.Contains(err.Error(), token) {
				t.Errorf("%s: %d: err = %v, want one without the token", name, status, err)
			}
			if got := s.tokens.get("1") == ""; got != forgotten {
				t.Errorf("%s: %d: forgotten = %v, want %v", name, status, got, forgotten)
			}
		}
	}
}

func TestInstallationTokensConcurrently(t *testing.T) {
	s, _ := newTokenService(t)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			id := fmt.Sprint(i % 4)
			if i%10 == 0 {
				s.ForgetInstallationToken(id)
			}
			if token, err := s.GetInstallationToken(context.Background(), id); err != nil || !strings.HasPrefix(token, "token-"+id+"-") {
				t.Errorf("installation %s got %q, %v", id, token, err)
			}
		})
	}
	wg.Wait()
}
