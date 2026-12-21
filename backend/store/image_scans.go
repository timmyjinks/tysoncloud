package store

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/supabase-community/postgrest-go"
)

const (
	ScanServiceTypeService       = "service"
	ScanServiceTypeGithubService = "github_service"

	ScanStatusPending   = "pending"
	ScanStatusScanning  = "scanning"
	ScanStatusCompleted = "completed"
	ScanStatusFailed    = "failed"
)

// imageScanSummaryColumns is everything but the SBOM, which can run to
// megabytes and is only fetched for downloads.
const imageScanSummaryColumns = "id,project_id,service_id,service_type,image,status,error,package_count,critical_count,high_count,medium_count,low_count,unknown_count,vulnerabilities,created_at,started_at,completed_at"

type ImageScan struct {
	Id              string          `json:"id"`
	ProjectId       string          `json:"project_id"`
	ServiceId       string          `json:"service_id"`
	ServiceType     string          `json:"service_type"`
	Image           string          `json:"image"`
	Status          string          `json:"status"`
	Error           *string         `json:"error"`
	PackageCount    int             `json:"package_count"`
	CriticalCount   int             `json:"critical_count"`
	HighCount       int             `json:"high_count"`
	MediumCount     int             `json:"medium_count"`
	LowCount        int             `json:"low_count"`
	UnknownCount    int             `json:"unknown_count"`
	Vulnerabilities json.RawMessage `json:"vulnerabilities"`
	CreatedAt       time.Time       `json:"created_at"`
	StartedAt       *time.Time      `json:"started_at"`
	CompletedAt     *time.Time      `json:"completed_at"`
}

func (s ImageScan) InProgress() bool {
	return s.Status == ScanStatusPending || s.Status == ScanStatusScanning
}

func (s *SupabaseStore) CreateImageScan(projectId, serviceId, serviceType, image string) (ImageScan, error) {
	res, _, err := s.cli.From("image_scans").Insert(map[string]interface{}{
		"project_id":   projectId,
		"service_id":   serviceId,
		"service_type": serviceType,
		"image":        image,
		"status":       ScanStatusPending,
	}, false, "", "representation", "").
		Single().
		Execute()
	if err != nil {
		return ImageScan{}, err
	}
	var out ImageScan
	if err := json.Unmarshal(res, &out); err != nil {
		return ImageScan{}, err
	}
	return out, nil
}

func (s *SupabaseStore) updateImageScan(id string, fields map[string]interface{}) error {
	_, _, err := s.cli.From("image_scans").
		Update(fields, "", "").
		Eq("id", id).
		Execute()
	return err
}

func (s *SupabaseStore) MarkImageScanStarted(id string) error {
	return s.updateImageScan(id, map[string]interface{}{
		"status":     ScanStatusScanning,
		"started_at": time.Now().UTC(),
	})
}

func (s *SupabaseStore) MarkImageScanFailed(id, reason string) error {
	return s.updateImageScan(id, map[string]interface{}{
		"status":       ScanStatusFailed,
		"error":        reason,
		"completed_at": time.Now().UTC(),
	})
}

type ImageScanResult struct {
	PackageCount    int
	Critical        int
	High            int
	Medium          int
	Low             int
	Unknown         int
	Vulnerabilities interface{}
	SBOM            json.RawMessage
}

func (s *SupabaseStore) CompleteImageScan(id string, r ImageScanResult) error {
	return s.updateImageScan(id, map[string]interface{}{
		"status":          ScanStatusCompleted,
		"error":           nil,
		"package_count":   r.PackageCount,
		"critical_count":  r.Critical,
		"high_count":      r.High,
		"medium_count":    r.Medium,
		"low_count":       r.Low,
		"unknown_count":   r.Unknown,
		"vulnerabilities": r.Vulnerabilities,
		"sbom":            r.SBOM,
		"completed_at":    time.Now().UTC(),
	})
}

// GetLatestImageScan returns the newest scan for a service in a project, or
// ErrNotFound when it has never been scanned.
func (s *SupabaseStore) GetLatestImageScan(projectId, serviceId string) (ImageScan, error) {
	res, _, err := s.cli.From("image_scans").
		Select(imageScanSummaryColumns, "", false).
		Eq("project_id", projectId).
		Eq("service_id", serviceId).
		Order("created_at", &postgrest.OrderOpts{Ascending: false}).
		Limit(1, "").
		Execute()
	if err != nil {
		return ImageScan{}, err
	}
	var rows []ImageScan
	if err := json.Unmarshal(res, &rows); err != nil {
		return ImageScan{}, err
	}
	if len(rows) == 0 {
		return ImageScan{}, ErrNotFound
	}
	return rows[0], nil
}

// GetLatestImageScanSBOM returns the CycloneDX document from the newest
// completed scan of a service, plus that scan's image.
func (s *SupabaseStore) GetLatestImageScanSBOM(projectId, serviceId string) (json.RawMessage, ImageScan, error) {
	res, _, err := s.cli.From("image_scans").
		Select("id,image,completed_at,sbom", "", false).
		Eq("project_id", projectId).
		Eq("service_id", serviceId).
		Eq("status", ScanStatusCompleted).
		Order("created_at", &postgrest.OrderOpts{Ascending: false}).
		Limit(1, "").
		Execute()
	if err != nil {
		return nil, ImageScan{}, err
	}
	var rows []struct {
		ImageScan
		SBOM json.RawMessage `json:"sbom"`
	}
	if err := json.Unmarshal(res, &rows); err != nil {
		return nil, ImageScan{}, err
	}
	if len(rows) == 0 || len(rows[0].SBOM) == 0 || string(rows[0].SBOM) == "null" {
		return nil, ImageScan{}, ErrNotFound
	}
	return rows[0].SBOM, rows[0].ImageScan, nil
}

// PruneImageScans deletes all but the newest keep scans of a service.
func (s *SupabaseStore) PruneImageScans(serviceId string, keep int) error {
	res, _, err := s.cli.From("image_scans").
		Select("id", "", false).
		Eq("service_id", serviceId).
		Order("created_at", &postgrest.OrderOpts{Ascending: false}).
		Execute()
	if err != nil {
		return err
	}
	var rows []struct {
		Id string `json:"id"`
	}
	if err := json.Unmarshal(res, &rows); err != nil {
		return err
	}
	if len(rows) <= keep {
		return nil
	}
	stale := make([]string, 0, len(rows)-keep)
	for _, r := range rows[keep:] {
		stale = append(stale, r.Id)
	}
	_, _, err = s.cli.From("image_scans").Delete("", "").In("id", stale).Execute()
	return err
}

// FailInterruptedImageScans marks scans left pending or scanning by a
// previous process as failed, so they don't show as running forever.
func (s *SupabaseStore) FailInterruptedImageScans() error {
	_, _, err := s.cli.From("image_scans").
		Update(map[string]interface{}{
			"status":       ScanStatusFailed,
			"error":        "Scan was interrupted by a server restart.",
			"completed_at": time.Now().UTC(),
		}, "", "").
		In("status", []string{ScanStatusPending, ScanStatusScanning}).
		Execute()
	if err != nil {
		return fmt.Errorf("fail interrupted image scans: %w", err)
	}
	return nil
}
