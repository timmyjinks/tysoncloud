package scan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/config"
)

const sampleReport = `{
  "SchemaVersion": 2,
  "ArtifactName": "sbom.cdx.json",
  "Results": [
    {
      "Target": "app (debian 12.5)",
      "Class": "os-pkgs",
      "Vulnerabilities": [
        {"VulnerabilityID": "CVE-2024-0002", "PkgName": "libssl3", "InstalledVersion": "3.0.11", "FixedVersion": "3.0.13", "Severity": "HIGH", "Title": "openssl: bad", "PrimaryURL": "https://avd.aquasec.com/nvd/cve-2024-0002"},
        {"VulnerabilityID": "CVE-2024-0001", "PkgName": "zlib1g", "InstalledVersion": "1.2.13", "Severity": "CRITICAL"},
        {"VulnerabilityID": "CVE-2024-0002", "PkgName": "libssl3", "InstalledVersion": "3.0.11", "FixedVersion": "3.0.13", "Severity": "HIGH"}
      ]
    },
    {
      "Target": "Node.js",
      "Class": "lang-pkgs",
      "Vulnerabilities": [
        {"VulnerabilityID": "GHSA-xxxx", "PkgName": "lodash", "InstalledVersion": "4.17.20", "FixedVersion": "4.17.21", "Severity": "medium"},
        {"VulnerabilityID": "CVE-2023-9999", "PkgName": "tar", "InstalledVersion": "6.0.0", "Severity": "weird"}
      ]
    },
    {"Target": "empty", "Class": "lang-pkgs"}
  ]
}`

func TestParseReport(t *testing.T) {
	got, err := ParseReport([]byte(sampleReport))
	if err != nil {
		t.Fatalf("ParseReport: %v", err)
	}
	ids := make([]string, len(got))
	for i, v := range got {
		ids[i] = v.ID
	}
	want := []string{"CVE-2024-0001", "CVE-2024-0002", "GHSA-xxxx", "CVE-2023-9999"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v (sorted by severity, deduped)", ids, want)
	}
	if got[1].FixedVersion != "3.0.13" || got[1].Target != "app (debian 12.5)" || got[1].URL == "" {
		t.Errorf("fields not mapped: %+v", got[1])
	}
	if got[2].Severity != "MEDIUM" {
		t.Errorf("severity not normalised: %q", got[2].Severity)
	}
	if got[3].Severity != "UNKNOWN" {
		t.Errorf("unrecognised severity = %q, want UNKNOWN", got[3].Severity)
	}
}

func TestParseReportNoResults(t *testing.T) {
	got, err := ParseReport([]byte(`{"SchemaVersion":2}`))
	if err != nil {
		t.Fatalf("ParseReport: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %v, want empty non-nil slice", got)
	}
}

func TestParseReportInvalid(t *testing.T) {
	if _, err := ParseReport([]byte("not json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestSummarize(t *testing.T) {
	vulns, _ := ParseReport([]byte(sampleReport))
	got := Summarize(vulns)
	want := Summary{Critical: 1, High: 1, Medium: 1, Unknown: 1}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
}

func TestCountPackages(t *testing.T) {
	sbom := `{"bomFormat":"CycloneDX","components":[
		{"type":"operating-system","name":"debian"},
		{"type":"library","name":"libssl3"},
		{"type":"library","name":"lodash"},
		{"type":"application","name":"package-lock.json"}
	]}`
	got, err := CountPackages([]byte(sbom))
	if err != nil {
		t.Fatalf("CountPackages: %v", err)
	}
	if got != 3 {
		t.Fatalf("CountPackages = %d, want 3", got)
	}
	if _, err := CountPackages([]byte("{")); err == nil {
		t.Fatal("expected error for invalid SBOM")
	}
}

func TestImageRegistry(t *testing.T) {
	cases := map[string]string{
		"nginx":                           "",
		"nginx:1.27":                      "",
		"library/nginx:1.27":              "",
		"ghcr.io/org/app:sha":             "ghcr.io",
		"registry:5000/svc-abc:latest":    "registry:5000",
		"localhost/app":                   "localhost",
		"10.43.208.127:5000/svc-x:latest": "10.43.208.127:5000",
	}
	for in, want := range cases {
		if got := imageRegistry(in); got != want {
			t.Errorf("imageRegistry(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSbomArgsInsecureOnlyForOwnRegistry(t *testing.T) {
	s := &Scanner{timeout: 5 * time.Minute, insecureRegistry: "registry:5000", cacheDir: "/cache"}

	own := s.sbomArgs("registry:5000/svc-abc:latest", "/tmp/out.json")
	if !slices.Contains(own, "--insecure") {
		t.Errorf("own registry args missing --insecure: %v", own)
	}
	if own[len(own)-1] != "registry:5000/svc-abc:latest" {
		t.Errorf("image should be the last arg: %v", own)
	}
	if !slices.Contains(own, "/cache") || !slices.Contains(own, "remote") || !slices.Contains(own, "cyclonedx") {
		t.Errorf("expected cache dir, remote image source and cyclonedx format: %v", own)
	}

	hub := s.sbomArgs("nginx:1.27", "/tmp/out.json")
	if slices.Contains(hub, "--insecure") {
		t.Errorf("docker hub image must not use --insecure: %v", hub)
	}
}

func TestVulnArgs(t *testing.T) {
	s := &Scanner{timeout: time.Minute}
	got := s.vulnArgs("/tmp/sbom.json", "/tmp/report.json")
	if got[0] != "sbom" || got[len(got)-1] != "/tmp/sbom.json" || slices.Contains(got, "--cache-dir") {
		t.Errorf("vulnArgs = %v", got)
	}
}

const fakeTrivy = `#!/bin/sh
out=""; prev=""
for a in "$@"; do [ "$prev" = "--output" ] && out="$a"; prev="$a"; done
echo "${DOCKER_CONFIG:-none}" >> "$TRIVY_ENV_LOG"
case "$1" in
  image) echo '{"components":[{"type":"library"}]}' > "$out" ;;
  sbom) echo '{}' > "$out" ;;
esac
`

func TestScanRegistryCredentialsOnlyWhenAsked(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "trivy"), []byte(fakeTrivy), 0o755); err != nil {
		t.Fatal(err)
	}
	envLog := filepath.Join(t.TempDir(), "env.log")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TRIVY_ENV_LOG", envLog)
	t.Setenv("DOCKER_CONFIG", "")

	s := NewScanner(config.Scan{Enabled: true}, config.Registry{URL: "registry:5000", DockerConfigDir: "/docker"})
	if _, err := s.Scan(context.Background(), "registry:5000/svc-a:latest", true, nil); err != nil {
		t.Fatalf("Scan with auth: %v", err)
	}
	if _, err := s.Scan(context.Background(), "registry:5000/svc-b:latest", false, nil); err != nil {
		t.Fatalf("Scan without auth: %v", err)
	}

	got, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	want := "/docker\n/docker\nnone\nnone\n"
	if string(got) != want {
		t.Fatalf("DOCKER_CONFIG per trivy call = %q, want %q", got, want)
	}
}

func TestScanDisabled(t *testing.T) {
	s := NewScanner(config.Scan{Enabled: false}, config.Registry{})
	if s.Enabled() {
		t.Fatal("scanner should be disabled")
	}
	if _, err := s.Scan(context.Background(), "nginx", false, nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Scan err = %v, want ErrDisabled", err)
	}
	var nilScanner *Scanner
	if nilScanner.Enabled() {
		t.Fatal("nil scanner should report disabled")
	}
}

func TestScanWaitsForSlot(t *testing.T) {
	s := &Scanner{enabled: true, timeout: time.Minute, slots: make(chan struct{}, 1)}
	s.slots <- struct{}{}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := false
	_, err := s.Scan(ctx, "nginx", false, func() { started = true })
	if !errors.Is(err, context.DeadlineExceeded) || started {
		t.Fatalf("err = %v, started = %v; want deadline exceeded before start", err, started)
	}
}
