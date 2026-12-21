package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/util"
)

var ErrDisabled = errors.New("image scanning is disabled")

// Severity order used for sorting and for the summary counts.
var severities = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}

type Vulnerability struct {
	ID               string `json:"id"`
	Package          string `json:"package"`
	InstalledVersion string `json:"installed_version"`
	FixedVersion     string `json:"fixed_version,omitempty"`
	Severity         string `json:"severity"`
	Title            string `json:"title,omitempty"`
	URL              string `json:"url,omitempty"`
	Target           string `json:"target,omitempty"`
}

type Summary struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"`
}

type Result struct {
	SBOM            json.RawMessage
	PackageCount    int
	Vulnerabilities []Vulnerability
	Summary         Summary
}

// Scanner generates a CycloneDX SBOM for an image with Trivy, then scans that
// SBOM for known vulnerabilities. The image is pulled once, straight from the
// registry, so it works for both user-supplied images and our own builds.
type Scanner struct {
	enabled          bool
	cacheDir         string
	timeout          time.Duration
	insecureRegistry string
	env              []string
	slots            chan struct{}
}

func NewScanner(cfg config.Scan, reg config.Registry) *Scanner {
	enabled := cfg.Enabled
	if enabled {
		if _, err := exec.LookPath("trivy"); err != nil {
			slog.Warn("trivy not found on PATH, image scanning disabled")
			enabled = false
		}
	}
	slots := cfg.MaxConcurrent
	if slots <= 0 {
		slots = 1
	}
	timeout := time.Duration(cfg.TimeoutMinutes) * time.Minute
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	var env []string
	if reg.DockerConfigDir != "" {
		env = append(env, "DOCKER_CONFIG="+reg.DockerConfigDir)
	}
	return &Scanner{
		enabled:          enabled,
		cacheDir:         cfg.CacheDir,
		timeout:          timeout,
		insecureRegistry: util.RegistryHost(reg.URL),
		env:              env,
		slots:            make(chan struct{}, slots),
	}
}

func (s *Scanner) Enabled() bool {
	return s != nil && s.enabled
}

// Scan blocks until a scan slot is free, calls onStart, then runs the scan.
// Trivy's vulnerability DB is a single bolt file, so concurrent runs against
// one cache dir contend for its lock; the slot limit keeps that in check.
func (s *Scanner) Scan(ctx context.Context, image string, registryAuth bool, onStart func()) (Result, error) {
	if !s.Enabled() {
		return Result{}, ErrDisabled
	}

	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer func() { <-s.slots }()

	if onStart != nil {
		onStart()
	}

	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	dir, err := os.MkdirTemp("", "image-scan-*")
	if err != nil {
		return Result{}, fmt.Errorf("create scan dir: %w", err)
	}
	defer os.RemoveAll(dir)

	env := os.Environ()
	if registryAuth {
		env = append(env, s.env...)
	}

	sbomPath := filepath.Join(dir, "sbom.cdx.json")
	reportPath := filepath.Join(dir, "report.json")

	if err := s.run(ctx, env, s.sbomArgs(image, sbomPath)); err != nil {
		return Result{}, fmt.Errorf("generate sbom: %w", err)
	}
	if err := s.run(ctx, env, s.vulnArgs(sbomPath, reportPath)); err != nil {
		return Result{}, fmt.Errorf("scan sbom: %w", err)
	}

	sbom, err := os.ReadFile(sbomPath)
	if err != nil {
		return Result{}, fmt.Errorf("read sbom: %w", err)
	}
	report, err := os.ReadFile(reportPath)
	if err != nil {
		return Result{}, fmt.Errorf("read report: %w", err)
	}

	pkgs, err := CountPackages(sbom)
	if err != nil {
		return Result{}, err
	}
	vulns, err := ParseReport(report)
	if err != nil {
		return Result{}, err
	}

	return Result{
		SBOM:            sbom,
		PackageCount:    pkgs,
		Vulnerabilities: vulns,
		Summary:         Summarize(vulns),
	}, nil
}

func (s *Scanner) commonArgs() []string {
	args := []string{"--quiet", "--timeout", s.timeout.String()}
	if s.cacheDir != "" {
		args = append(args, "--cache-dir", s.cacheDir)
	}
	return args
}

func (s *Scanner) sbomArgs(image, out string) []string {
	args := []string{"image", "--image-src", "remote", "--format", "cyclonedx", "--output", out}
	if s.insecureRegistry != "" && imageRegistry(image) == s.insecureRegistry {
		args = append(args, "--insecure")
	}
	args = append(args, s.commonArgs()...)
	return append(args, image)
}

func (s *Scanner) vulnArgs(sbomPath, out string) []string {
	args := []string{"sbom", "--scanners", "vuln", "--format", "json", "--output", out}
	args = append(args, s.commonArgs()...)
	return append(args, sbomPath)
}

func (s *Scanner) run(ctx context.Context, env, args []string) error {
	cmd := exec.CommandContext(ctx, "trivy", args...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("trivy timed out: %w", ctx.Err())
		}
		return fmt.Errorf("trivy %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}
	return nil
}

// imageRegistry returns the registry host of an image ref, or "" when the ref
// has no explicit registry (Docker Hub).
func imageRegistry(image string) string {
	host, _, found := strings.Cut(strings.TrimSpace(image), "/")
	if !found {
		return ""
	}
	if strings.ContainsAny(host, ".:") || host == "localhost" {
		return host
	}
	return ""
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

type trivyReport struct {
	Results []struct {
		Target          string `json:"Target"`
		Vulnerabilities []struct {
			VulnerabilityID  string `json:"VulnerabilityID"`
			PkgName          string `json:"PkgName"`
			InstalledVersion string `json:"InstalledVersion"`
			FixedVersion     string `json:"FixedVersion"`
			Severity         string `json:"Severity"`
			Title            string `json:"Title"`
			PrimaryURL       string `json:"PrimaryURL"`
		} `json:"Vulnerabilities"`
	} `json:"Results"`
}

// ParseReport flattens a Trivy JSON report into a deduplicated list sorted by
// severity, then ID.
func ParseReport(data []byte) ([]Vulnerability, error) {
	var report trivyReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("parse trivy report: %w", err)
	}

	seen := map[string]bool{}
	out := []Vulnerability{}
	for _, res := range report.Results {
		for _, v := range res.Vulnerabilities {
			key := v.VulnerabilityID + "|" + v.PkgName + "|" + v.InstalledVersion
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Vulnerability{
				ID:               v.VulnerabilityID,
				Package:          v.PkgName,
				InstalledVersion: v.InstalledVersion,
				FixedVersion:     v.FixedVersion,
				Severity:         normalizeSeverity(v.Severity),
				Title:            v.Title,
				URL:              v.PrimaryURL,
				Target:           res.Target,
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := severityRank(out[i].Severity), severityRank(out[j].Severity)
		if ri != rj {
			return ri < rj
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Package < out[j].Package
	})
	return out, nil
}

// CountPackages counts the components in a CycloneDX SBOM, excluding the
// operating-system entry Trivy adds for the base image.
func CountPackages(sbom []byte) (int, error) {
	var doc struct {
		Components []struct {
			Type string `json:"type"`
		} `json:"components"`
	}
	if err := json.Unmarshal(sbom, &doc); err != nil {
		return 0, fmt.Errorf("parse sbom: %w", err)
	}
	n := 0
	for _, c := range doc.Components {
		if c.Type != "operating-system" {
			n++
		}
	}
	return n, nil
}

func Summarize(vulns []Vulnerability) Summary {
	var s Summary
	for _, v := range vulns {
		switch v.Severity {
		case "CRITICAL":
			s.Critical++
		case "HIGH":
			s.High++
		case "MEDIUM":
			s.Medium++
		case "LOW":
			s.Low++
		default:
			s.Unknown++
		}
	}
	return s
}

func normalizeSeverity(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if severityRank(s) == len(severities)-1 {
		return "UNKNOWN"
	}
	return s
}

func severityRank(s string) int {
	for i, sev := range severities {
		if sev == s {
			return i
		}
	}
	return len(severities) - 1
}
