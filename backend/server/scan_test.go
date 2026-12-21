package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/scan"
	"github.com/timmyjinks/tysoncloud/store"
)

func TestToImageScanResponse(t *testing.T) {
	errText := "boom"
	done := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	row := store.ImageScan{
		Id:              "scan-1",
		ServiceId:       "svc-1",
		Image:           "nginx:1.27",
		Status:          store.ScanStatusCompleted,
		Error:           &errText,
		PackageCount:    42,
		CriticalCount:   1,
		HighCount:       2,
		MediumCount:     3,
		LowCount:        4,
		UnknownCount:    5,
		Vulnerabilities: json.RawMessage(`[{"id":"CVE-1","package":"zlib","installed_version":"1.0","severity":"CRITICAL"}]`),
		CompletedAt:     &done,
	}
	got := toImageScanResponse(row)
	if got.Summary != (scan.Summary{Critical: 1, High: 2, Medium: 3, Low: 4, Unknown: 5}) {
		t.Errorf("summary = %+v", got.Summary)
	}
	if len(got.Vulnerabilities) != 1 || got.Vulnerabilities[0].ID != "CVE-1" {
		t.Errorf("vulnerabilities = %+v", got.Vulnerabilities)
	}
	if got.Error != "boom" || got.PackageCount != 42 || got.CompletedAt == nil {
		t.Errorf("fields not mapped: %+v", got)
	}
}

func TestToImageScanResponseEmptyVulnerabilities(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`[]`), json.RawMessage(`not json`)} {
		got := toImageScanResponse(store.ImageScan{Vulnerabilities: raw})
		if got.Vulnerabilities == nil || len(got.Vulnerabilities) != 0 {
			t.Errorf("raw %q: vulnerabilities = %v, want empty non-nil slice", raw, got.Vulnerabilities)
		}
	}
}

func TestSbomFilename(t *testing.T) {
	cases := []struct{ name, id, want string }{
		{"web", "0123456789abcdef", "web-sbom-01234567.cdx.json"},
		{`my app/"x"`, "abc", "my-app--x--sbom-abc.cdx.json"},
		{"", "abc", "service-sbom-abc.cdx.json"},
	}
	for _, c := range cases {
		if got := sbomFilename(c.name, c.id); got != c.want {
			t.Errorf("sbomFilename(%q, %q) = %q, want %q", c.name, c.id, got, c.want)
		}
	}
}

func TestScanFailureMessageHidesInternals(t *testing.T) {
	internal := errors.New("trivy image: exit status 1: UNAUTHORIZED: token=secret")
	if msg := scanFailureMessage(internal); strings.Contains(msg, "secret") || strings.Contains(msg, "trivy") {
		t.Errorf("message leaks internals: %q", msg)
	}
	if msg := scanFailureMessage(fmt.Errorf("trivy timed out: %w", context.DeadlineExceeded)); msg != "The scan timed out." {
		t.Errorf("timeout message = %q", msg)
	}
}

func TestQueueImageScanDisabledIsNoop(t *testing.T) {
	app := &Application{}
	if _, err := app.queueImageScan("p1", "s1", store.ScanServiceTypeService, "nginx"); !errors.Is(err, scan.ErrDisabled) {
		t.Fatalf("err = %v, want ErrDisabled", err)
	}
}

func TestCreateImageScanUnavailableWhenDisabled(t *testing.T) {
	app := &Application{}
	rec := httptest.NewRecorder()
	app.createImageScan(store.ScanServiceTypeService)(rec, httptest.NewRequest(http.MethodPost, "/projects/p1/services/s1/scan", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}
