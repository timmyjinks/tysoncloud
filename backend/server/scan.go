package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/scan"
	"github.com/timmyjinks/tysoncloud/store"
)

// keepImageScans is how many scans per service are kept; each holds a full SBOM.
const keepImageScans = 5

type ImageScanResponse struct {
	Id              string               `json:"id"`
	ServiceId       string               `json:"service_id"`
	Image           string               `json:"image"`
	Status          string               `json:"status"`
	Error           string               `json:"error,omitempty"`
	PackageCount    int                  `json:"package_count"`
	Summary         scan.Summary         `json:"summary"`
	Vulnerabilities []scan.Vulnerability `json:"vulnerabilities"`
	CreatedAt       time.Time            `json:"created_at"`
	StartedAt       *time.Time           `json:"started_at,omitempty"`
	CompletedAt     *time.Time           `json:"completed_at,omitempty"`
}

func toImageScanResponse(s store.ImageScan) ImageScanResponse {
	vulns := []scan.Vulnerability{}
	if len(s.Vulnerabilities) > 0 {
		if err := json.Unmarshal(s.Vulnerabilities, &vulns); err != nil {
			slog.Warn("image scan has unreadable vulnerabilities", "scan_id", s.Id, "err", err)
			vulns = []scan.Vulnerability{}
		}
	}
	resp := ImageScanResponse{
		Id:           s.Id,
		ServiceId:    s.ServiceId,
		Image:        s.Image,
		Status:       s.Status,
		PackageCount: s.PackageCount,
		Summary: scan.Summary{
			Critical: s.CriticalCount,
			High:     s.HighCount,
			Medium:   s.MediumCount,
			Low:      s.LowCount,
			Unknown:  s.UnknownCount,
		},
		Vulnerabilities: vulns,
		CreatedAt:       s.CreatedAt,
		StartedAt:       s.StartedAt,
		CompletedAt:     s.CompletedAt,
	}
	if s.Error != nil {
		resp.Error = *s.Error
	}
	return resp
}

// queueImageScan records a pending scan and runs it in the background. It is
// a no-op when scanning is disabled, so deploy paths can call it unconditionally.
func (app *Application) queueImageScan(projectId, serviceId, serviceType, image string) (store.ImageScan, error) {
	if !app.Scanner.Enabled() {
		return store.ImageScan{}, scan.ErrDisabled
	}
	row, err := app.Supabase.CreateImageScan(projectId, serviceId, serviceType, image)
	if err != nil {
		slog.Error("failed to record image scan", "service_id", serviceId, "image", image, "err", err)
		return store.ImageScan{}, err
	}
	go app.runImageScan(row)
	return row, nil
}

func (app *Application) runImageScan(row store.ImageScan) {
	// Covers time queued behind other scans as well as the scan itself.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	log := slog.With("scan_id", row.Id, "service_id", row.ServiceId, "image", row.Image)

	builtByUs := row.ServiceType == store.ScanServiceTypeGithubService
	res, err := app.Scanner.Scan(ctx, row.Image, builtByUs, func() {
		if err := app.Supabase.MarkImageScanStarted(row.Id); err != nil {
			log.Warn("failed to mark image scan started", "err", err)
		}
	})
	if err != nil {
		log.Error("image scan failed", "err", err)
		if markErr := app.Supabase.MarkImageScanFailed(row.Id, scanFailureMessage(err)); markErr != nil {
			log.Error("failed to mark image scan failed", "err", markErr)
		}
		return
	}

	if err := app.Supabase.CompleteImageScan(row.Id, store.ImageScanResult{
		PackageCount:    res.PackageCount,
		Critical:        res.Summary.Critical,
		High:            res.Summary.High,
		Medium:          res.Summary.Medium,
		Low:             res.Summary.Low,
		Unknown:         res.Summary.Unknown,
		Vulnerabilities: res.Vulnerabilities,
		SBOM:            res.SBOM,
	}); err != nil {
		log.Error("failed to save image scan", "err", err)
		if markErr := app.Supabase.MarkImageScanFailed(row.Id, "The scan finished but its results couldn't be saved."); markErr != nil {
			log.Error("failed to mark image scan failed", "err", markErr)
		}
		return
	}
	log.Info("image scan completed", "packages", res.PackageCount, "critical", res.Summary.Critical, "high", res.Summary.High)

	if err := app.Supabase.PruneImageScans(row.ServiceId, keepImageScans); err != nil {
		log.Warn("failed to prune old image scans", "err", err)
	}
}

// scanFailureMessage is shown to the user, so it stays generic; the full
// Trivy error is in the server log.
func scanFailureMessage(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "The scan timed out."
	}
	return "We couldn't scan this image. Private images and images that no longer exist can't be scanned."
}

type scanTarget struct {
	projectId   string
	serviceId   string
	serviceType string
	name        string
	image       string
}

// resolveScanTarget loads the service named in the route and checks it belongs
// to the route's project, which RequireProjectOwner has already verified.
func (app *Application) resolveScanTarget(r *http.Request, serviceType string) (scanTarget, int, string, error) {
	vars := mux.Vars(r)
	projectId := vars["project_id"]

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		return scanTarget{}, http.StatusUnauthorized, msgUnauthorized, nil
	}

	switch serviceType {
	case store.ScanServiceTypeService:
		svc, err := app.Supabase.GetService(vars["service_id"], claims.Subject)
		if err != nil || svc.ProjectId != projectId {
			return scanTarget{}, http.StatusNotFound, "We couldn't find that service.", err
		}
		return scanTarget{projectId, svc.Id, serviceType, svc.Name, svc.Image}, 0, "", nil
	case store.ScanServiceTypeGithubService:
		svc, err := app.Supabase.GetGithubService(vars["github_service_id"], claims.Subject)
		if err != nil || svc.ProjectId != projectId {
			return scanTarget{}, http.StatusNotFound, "We couldn't find that service.", err
		}
		image := app.Github.RegistryTag(app.Github.RegistryURL(), svc.ResourceName, "latest")
		return scanTarget{projectId, svc.Id, serviceType, svc.Name, image}, 0, "", nil
	}
	return scanTarget{}, http.StatusBadRequest, "Unknown service type.", fmt.Errorf("unknown scan service type %q", serviceType)
}

func (app *Application) getImageScan(serviceType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target, status, msg, err := app.resolveScanTarget(r, serviceType)
		if status != 0 {
			writeError(w, status, msg, err)
			return
		}

		row, err := app.Supabase.GetLatestImageScan(target.projectId, target.serviceId)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "This service hasn't been scanned yet.", nil)
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Couldn't load the security scan.", err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(toImageScanResponse(row)); err != nil {
			writeError(w, http.StatusInternalServerError, msgServerError, err)
		}
	}
}

func (app *Application) createImageScan(serviceType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !app.Scanner.Enabled() {
			writeError(w, http.StatusServiceUnavailable, "Security scanning isn't available right now.", nil)
			return
		}

		target, status, msg, err := app.resolveScanTarget(r, serviceType)
		if status != 0 {
			writeError(w, status, msg, err)
			return
		}

		// Don't stack scans: hand back the one already queued or running.
		if latest, err := app.Supabase.GetLatestImageScan(target.projectId, target.serviceId); err == nil && latest.InProgress() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(toImageScanResponse(latest))
			return
		}

		row, err := app.queueImageScan(target.projectId, target.serviceId, target.serviceType, target.image)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Couldn't start the security scan.", err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(toImageScanResponse(row))
	}
}

func (app *Application) downloadSBOM(serviceType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target, status, msg, err := app.resolveScanTarget(r, serviceType)
		if status != 0 {
			writeError(w, status, msg, err)
			return
		}

		sbom, row, err := app.Supabase.GetLatestImageScanSBOM(target.projectId, target.serviceId)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "There's no SBOM for this service yet. Run a scan first.", nil)
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Couldn't load the SBOM.", err)
			return
		}

		w.Header().Set("Content-Type", "application/vnd.cyclonedx+json")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sbomFilename(target.name, row.Id)))
		_, _ = w.Write(sbom)
	}
}

func sbomFilename(serviceName, scanId string) string {
	safe := make([]rune, 0, len(serviceName))
	for _, r := range serviceName {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			safe = append(safe, r)
		default:
			safe = append(safe, '-')
		}
	}
	name := string(safe)
	if name == "" {
		name = "service"
	}
	if len(scanId) > 8 {
		scanId = scanId[:8]
	}
	return fmt.Sprintf("%s-sbom-%s.cdx.json", name, scanId)
}
