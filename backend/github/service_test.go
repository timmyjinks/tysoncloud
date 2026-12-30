package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/config"
)

func TestRailpackEnvArgs(t *testing.T) {
	if got := railpackEnvArgs(nil); got != nil {
		t.Fatalf("nil env = %v, want nil", got)
	}
	if got := railpackEnvArgs(map[string][]byte{}); got != nil {
		t.Fatalf("empty env = %v, want nil", got)
	}

	got := railpackEnvArgs(map[string][]byte{
		"API_URL":  []byte("https://x"),
		"bad-key!": []byte("skip"),
		"":         []byte("skip"),
		"PORT":     []byte("8080"),
		"_PRIVATE": []byte("ok"),
		"9INVALID": []byte("skip"),
	})
	want := []string{"--env", "API_URL", "--env", "PORT", "--env", "_PRIVATE"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	if keys := railpackEnvKeys(map[string][]byte{"B": []byte("1"), "A": []byte("2")}); !reflect.DeepEqual(keys, []string{"A", "B"}) {
		t.Fatalf("keys = %v, want [A B]", keys)
	}
}

func TestBuildctlSecretArgs(t *testing.T) {
	if got := buildctlSecretArgs(nil); got != nil {
		t.Fatalf("nil env = %v, want nil", got)
	}

	got := buildctlSecretArgs(map[string][]byte{
		"CLERK_KEY": []byte("sk_x"),
		"bad-key!":  []byte("skip"),
		"API_URL":   []byte("https://x"),
	})
	want := []string{"--secret", "id=API_URL,env=API_URL", "--secret", "id=CLERK_KEY,env=CLERK_KEY"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSecretsHash(t *testing.T) {
	if got := secretsHash(nil); got != "" {
		t.Fatalf("nil env hash = %q, want empty", got)
	}
	a := secretsHash(map[string][]byte{"A": []byte("1"), "B": []byte("2")})
	b := secretsHash(map[string][]byte{"B": []byte("2"), "A": []byte("1")})
	if a == "" || a != b {
		t.Fatalf("hash not deterministic: %q vs %q", a, b)
	}
	if c := secretsHash(map[string][]byte{"A": []byte("1"), "B": []byte("CHANGED")}); c == a {
		t.Fatalf("hash insensitive to value change: %q", c)
	}
	if len(a) != 64 {
		t.Fatalf("hash len = %d, want 64 hex chars", len(a))
	}
}

func TestCacheKey(t *testing.T) {
	a := cacheKey("10.43.208.127:5000/svc-a:latest")
	if a != cacheKey("10.43.208.127:5000/svc-a:pr-3-abc1234") {
		t.Errorf("tags of one repository got different cache keys")
	}
	if a == cacheKey("10.43.208.127:5000/svc-b:latest") {
		t.Errorf("two repositories share cache key %q", a)
	}
	if a != cacheKey("10.43.208.127:5000/svc-a") {
		t.Errorf("an untagged image got a different cache key than its tags")
	}
	if len(a) != 16 {
		t.Errorf("cache key %q is not 16 chars, so one tenant's key could prefix another's", a)
	}
}

func TestExportEnv(t *testing.T) {
	base := []string{"PATH=/bin", "API_URL=old", "OTHER=1"}
	got := exportEnv(base, map[string][]byte{"API_URL": []byte("new"), "bad-key!": []byte("skip")})
	want := []string{"PATH=/bin", "OTHER=1", "API_URL=new"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := exportEnv(base, nil); !reflect.DeepEqual(got, base) {
		t.Fatalf("nil env changed base: %v", got)
	}
}

func TestVerifyWebhookSignature(t *testing.T) {
	body := []byte(`{"zen":"Keep it logically awesome."}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	valid := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	tests := []struct {
		name      string
		secret    string
		signature string
		want      bool
	}{
		{name: "empty secret fails closed", secret: "", signature: valid, want: false},
		{name: "empty secret and signature fails closed", secret: "", signature: "", want: false},
		{name: "missing signature", secret: "s3cret", signature: "", want: false},
		{name: "wrong signature", secret: "s3cret", signature: "sha256=deadbeef", want: false},
		{name: "signed with another secret", secret: "other", signature: valid, want: false},
		{name: "valid signature", secret: "s3cret", signature: valid, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewService(config.Github{WebhookSecret: tt.secret}, config.Registry{})
			if got := s.VerifyWebhookSignature(tt.signature, body); got != tt.want {
				t.Fatalf("VerifyWebhookSignature() = %v, want %v", got, tt.want)
			}
		})
	}

	s := NewService(config.Github{WebhookSecret: "s3cret"}, config.Registry{})
	if s.VerifyWebhookSignature(valid, []byte(`{"zen":"tampered"}`)) {
		t.Fatal("signature for a different body accepted")
	}
}

func TestVerifyUserInstallationFailsClosed(t *testing.T) {
	unconfigured := NewService(config.Github{}, config.Registry{})
	if err := unconfigured.VerifyUserInstallation(context.Background(), "code", 1); err == nil {
		t.Fatal("expected error when oauth client is not configured")
	}

	configured := NewService(config.Github{ClientID: "id", ClientSecret: "secret"}, config.Registry{})
	if err := configured.VerifyUserInstallation(context.Background(), "", 1); !errors.Is(err, ErrInstallationNotOwned) {
		t.Fatalf("empty code err = %v, want ErrInstallationNotOwned", err)
	}
}

func TestAcquireBuildSlotLimitsConcurrency(t *testing.T) {
	s := NewService(config.Github{MaxConcurrentBuilds: 1}, config.Registry{})
	noop := func(string) {}

	release, err := s.acquireBuildSlot(context.Background(), noop)
	if err != nil {
		t.Fatalf("first slot: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.acquireBuildSlot(ctx, noop); !errors.Is(err, context.Canceled) {
		t.Fatalf("second slot while full err = %v, want context.Canceled", err)
	}

	release()
	release2, err := s.acquireBuildSlot(context.Background(), noop)
	if err != nil {
		t.Fatalf("slot after release: %v", err)
	}
	release2()
}

func TestCancelledBuildLeavesTheQueue(t *testing.T) {
	s := NewService(config.Github{MaxConcurrentBuilds: 1}, config.Registry{})
	release, err := s.acquireBuildSlot(context.Background(), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	queued := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		var once sync.Once
		_, err := s.Build(ctx, BuildRequest{Log: func(line string) {
			if strings.Contains(line, "queued") {
				once.Do(func() { close(queued) })
			}
		}})
		result <- err
	}()
	<-queued
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled build err = %v, want context.Canceled", err)
	}
	release()
	if len(s.builds) != 0 {
		t.Fatalf("%d build slots are still taken", len(s.builds))
	}
}

func TestCancelledCommandDoesNotWaitForItsChildren(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		var once sync.Once
		_, err := runCmdWithLogs(exec.CommandContext(ctx, "sh", "-c", "sleep 120 & echo started; wait"), func(string) {
			once.Do(func() { close(started) })
		})
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("a cancelled command succeeded")
		}
	case <-time.After(60 * time.Second):
		t.Fatal("a cancelled command still waits for its child process")
	}
}

func TestNewSecretScrubber(t *testing.T) {
	scrub := newSecretScrubber(map[string][]byte{
		"DATABASE_URL": []byte("postgres://user:hunter22@db/app"),
		"API_TOKEN":    []byte("tok_abcdef123"),
		"PORT":         []byte("8080"),
	})
	in := "connecting to postgres://user:hunter22@db/app with tok_abcdef123 on 8080"
	want := "connecting to [redacted:DATABASE_URL] with [redacted:API_TOKEN] on 8080"
	if got := scrub(in); got != want {
		t.Fatalf("scrub() = %q, want %q", got, want)
	}

	noop := newSecretScrubber(nil)
	if got := noop("unchanged"); got != "unchanged" {
		t.Fatalf("empty env scrub changed input: %q", got)
	}
}

func TestNewSecretScrubberPrefersLongestAndSplitsLines(t *testing.T) {
	scrub := newSecretScrubber(map[string][]byte{
		"API_KEY":     []byte("abcdef"),
		"TOKEN":       []byte("abcdef9f8e7d"),
		"PRIVATE_KEY": []byte("-----BEGIN KEY-----\nMIIEvQIBADANBg\n-----END KEY-----\n"),
	})
	if got, want := scrub("token=abcdef9f8e7d"), "token=[redacted:TOKEN]"; got != want {
		t.Fatalf("scrub() = %q, want %q", got, want)
	}
	if got, want := scrub("MIIEvQIBADANBg"), "[redacted:PRIVATE_KEY]"; got != want {
		t.Fatalf("multi-line secret line: scrub() = %q, want %q", got, want)
	}
}

func TestRailpackEnvKeysSkipsReservedProcessVars(t *testing.T) {
	got := railpackEnvKeys(map[string][]byte{
		"API_URL":         []byte("x"),
		"PATH":            []byte("/evil"),
		"https_proxy":     []byte("http://attacker"),
		"BUILDKIT_HOST":   []byte("tcp://attacker:1234"),
		"GIT_SSH_COMMAND": []byte("sh"),
	})
	if want := []string{"API_URL"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPlanReferencesHost(t *testing.T) {
	const host = "10.43.208.127:5000"
	for plan, want := range map[string]bool{
		`{"steps":[{"inputs":[{"image":"ghcr.io/railwayapp/railpack-runtime:latest"}]}]}`: false,
		`{"steps":[{"inputs":[{"image":"10.43.208.127:5000/svc-victim:latest"}]}]}`:       true,
		`{"deploy":{"base":{"image":"10.43.208.127:5000/svc-victim:latest"}}}`:            true,
		`{"x":{"10.43.208.127:5000/svc-victim":1}}`:                                       true,
		`{"deploy":{"startCommand":"node index.js"}}`:                                     false,
	} {
		got, err := planReferencesHost([]byte(plan), host)
		if err != nil || got != want {
			t.Errorf("planReferencesHost(%s) = %v, %v; want %v", plan, got, err, want)
		}
	}
	if got, _ := planReferencesHost([]byte(`{"a":"10.43.208.127:5000/x"}`), ""); got {
		t.Error("empty host must not match")
	}
	if _, err := planReferencesHost([]byte(`not json`), host); err == nil {
		t.Error("invalid plan must error")
	}
}

func TestBuildOptions(t *testing.T) {
	s := NewService(config.Github{}, config.Registry{URL: "10.43.208.127:5000", DockerConfigDir: "/docker"}).WithBuildkit(config.Buildkit{
		Host:       "tcp://buildkitd.tc-build.svc.cluster.local:1234",
		TLSCACert:  "/tls/ca.crt",
		TLSCert:    "/tls/tls.crt",
		TLSKey:     "/tls/tls.key",
		ServerName: "buildkitd.tc-build.svc.cluster.local",
	})
	o := s.buildOptions()
	wantArgs := []string{
		"--addr", "tcp://buildkitd.tc-build.svc.cluster.local:1234",
		"--tlscacert", "/tls/ca.crt", "--tlscert", "/tls/tls.crt", "--tlskey", "/tls/tls.key",
		"--tlsservername", "buildkitd.tc-build.svc.cluster.local",
	}
	if !reflect.DeepEqual(o.globalArgs, wantArgs) {
		t.Errorf("globalArgs = %v, want %v", o.globalArgs, wantArgs)
	}
	if !reflect.DeepEqual(o.env, []string{"DOCKER_CONFIG=/docker"}) || o.registryHost != "10.43.208.127:5000" {
		t.Errorf("env/registryHost = %v %q", o.env, o.registryHost)
	}

	if o := NewService(config.Github{}, config.Registry{}).buildOptions(); len(o.globalArgs) != 0 || len(o.env) != 0 {
		t.Errorf("unconfigured buildOptions should be empty: %+v", o)
	}
}
