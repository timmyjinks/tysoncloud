package store

import (
	"fmt"
	"time"
)

type PreviewEnvironmentService struct {
	Id                   string    `json:"id,omitempty" db:"id"`
	PreviewEnvironmentId string    `json:"preview_environment_id" db:"preview_environment_id"`
	SourceType           string    `json:"type" db:"type"`
	SourceServiceId      string    `json:"source_service_id" db:"source_service_id"`
	CreatedAt            time.Time `json:"created_at,omitempty" db:"created_at"`
}

const previewEnvironmentServiceColumns = "id, preview_environment_id, type, source_service_id, created_at"

type PreviewEnvironmentSource struct {
	Type         string
	Id           string
	ProjectId    string
	Name         string
	ResourceName string
	Port         int32
	RepoId       int64
	RepoName     string
	Branch       string
	Engine       string
	Status       string
	Public       bool
}

type PreviewEnvironmentView struct {
	Environment PreviewEnvironment
	Service     PreviewEnvironmentService
}

func PreviewCopyName(base string, prNumber int) string {
	return fmt.Sprintf("%s-pr-%d", base, prNumber)
}

func (s *Store) GetPreviewEnvironmentServices(envID string) ([]PreviewEnvironmentService, error) {
	return queryAll[PreviewEnvironmentService](s, `
		select `+previewEnvironmentServiceColumns+` from preview_environment_services
		where preview_environment_id = $1
		order by created_at desc`,
		envID)
}

func (s *Store) GetPreviewEnvironmentService(envID, sourceType, sourceServiceID string) (PreviewEnvironmentService, error) {
	return queryOne[PreviewEnvironmentService](s, `
		select `+previewEnvironmentServiceColumns+` from preview_environment_services
		where preview_environment_id = $1 and type = $2 and source_service_id = $3`,
		envID, sourceType, sourceServiceID)
}

func (s *Store) EnsurePreviewEnvironmentService(envID, sourceType, sourceServiceID string) (PreviewEnvironmentService, error) {
	if existing, err := s.GetPreviewEnvironmentService(envID, sourceType, sourceServiceID); err == nil && existing.Id != "" {
		return existing, nil
	}
	out, err := queryOne[PreviewEnvironmentService](s, `
		insert into preview_environment_services (preview_environment_id, type, source_service_id, created_at)
		values ($1, $2, $3, now())
		returning `+previewEnvironmentServiceColumns,
		envID, sourceType, sourceServiceID)
	if err != nil {
		if existing, aerr := s.GetPreviewEnvironmentService(envID, sourceType, sourceServiceID); aerr == nil && existing.Id != "" {
			return existing, nil
		}
		return PreviewEnvironmentService{}, err
	}
	return out, nil
}

func (s *Store) GetPreviewEnvironmentSource(sourceType, sourceServiceID string) (PreviewEnvironmentSource, error) {
	switch sourceType {
	case "github_service":
		g, err := s.GetGithubServiceById(sourceServiceID)
		if err != nil {
			return PreviewEnvironmentSource{}, err
		}
		return PreviewEnvironmentSource{
			Type:         "github_service",
			Id:           g.Id,
			ProjectId:    g.ProjectId,
			Name:         g.Name,
			ResourceName: g.ResourceName,
			Port:         g.Port,
			RepoId:       g.RepoId,
			RepoName:     g.RepoName,
			Branch:       g.Branch,
			Status:       g.Status,
			Public:       g.Public,
		}, nil
	case "service":
		v, err := s.GetServiceById(sourceServiceID)
		if err != nil {
			return PreviewEnvironmentSource{}, err
		}
		return PreviewEnvironmentSource{
			Type:         "service",
			Id:           v.Id,
			ProjectId:    v.ProjectId,
			Name:         v.Name,
			ResourceName: v.ResourceName,
			Port:         v.Port,
			Status:       v.Status,
			Public:       v.Public,
		}, nil
	case "database":
		d, err := s.GetDatabaseById(sourceServiceID)
		if err != nil {
			return PreviewEnvironmentSource{}, err
		}
		return PreviewEnvironmentSource{
			Type:         "database",
			Id:           d.Id,
			ProjectId:    d.ProjectId,
			Name:         d.Name,
			ResourceName: d.ResourceName,
			Port:         d.Port,
			Engine:       d.Engine,
		}, nil
	default:
		return PreviewEnvironmentSource{}, errUnknownPreviewSourceType(sourceType)
	}
}

func (s *Store) GetPreviewEnvironmentViewsBySource(sourceServiceID string) ([]PreviewEnvironmentView, error) {
	children, err := queryAll[PreviewEnvironmentService](s, `
		select `+previewEnvironmentServiceColumns+` from preview_environment_services
		where source_service_id = $1
		order by created_at desc`,
		sourceServiceID)
	if err != nil {
		return nil, err
	}
	out := make([]PreviewEnvironmentView, 0, len(children))
	for _, c := range children {
		env, err := s.GetPreviewEnvironmentByID(c.PreviewEnvironmentId)
		if err != nil {
			continue
		}
		out = append(out, PreviewEnvironmentView{Environment: env, Service: c})
	}
	return out, nil
}

func (s *Store) GetPreviewEnvironmentViewsByRepoPR(repoId int64, prNumber int) ([]PreviewEnvironmentView, error) {
	services, err := s.GetGithubServicesByRepoId(repoId)
	if err != nil {
		return nil, err
	}
	out := []PreviewEnvironmentView{}
	for _, svc := range services {
		views, err := s.GetPreviewEnvironmentViewsBySource(svc.Id)
		if err != nil {
			continue
		}
		for _, v := range views {
			if v.Environment.Pr != prNumber {
				continue
			}
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Store) GetPreviewCopyIDs(projectId string) (map[string]bool, error) {
	_, membership, err := s.GetPreviewEnvironmentsForProject(projectId)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(membership))
	for _, m := range membership {
		ids[m.SourceServiceId] = true
	}
	return ids, nil
}

func (s *Store) IsPreviewCopy(projectId, sourceID string) bool {
	ids, err := s.GetPreviewCopyIDs(projectId)
	if err != nil {
		return false
	}
	return ids[sourceID]
}

func (s *Store) DeletePreviewCopy(ownerId, sourceType, id string) error {
	switch sourceType {
	case "github_service":
		return s.DeleteGithubService(id, ownerId)
	case "service":
		return s.DeleteService(id, ownerId)
	case "database":
		return s.DeleteDatabase(id, ownerId)
	default:
		return errUnknownPreviewSourceType(sourceType)
	}
}

// EnsureServiceCopy also gives the copy the source's current visibility.
func (s *Store) EnsureServiceCopy(ownerId string, src ServicesTable, prNumber int) (ServicesTable, error) {
	copy, err := s.ensureServiceCopy(ownerId, src, prNumber)
	if err != nil {
		return ServicesTable{}, err
	}
	return s.InheritServiceVisibility(copy.Id, src.Id)
}

func (s *Store) ensureServiceCopy(ownerId string, src ServicesTable, prNumber int) (ServicesTable, error) {
	name := PreviewCopyName(src.Name, prNumber)
	if all, err := s.GetServicesByProjectId(src.ProjectId); err == nil {
		for _, v := range all {
			if v.Name == name {
				if v.Image != src.Image {
					if updated, uerr := s.UpdateServiceImageById(v.Id, src.Image); uerr == nil {
						return updated, nil
					}
				}
				return v, nil
			}
		}
	}
	created, err := s.CreateService(ownerId, src.ProjectId, name, src.Image, nil, src.Port, src.Public)
	if err != nil {
		if all, aerr := s.GetServicesByProjectId(src.ProjectId); aerr == nil {
			for _, v := range all {
				if v.Name == name {
					return v, nil
				}
			}
		}
		return ServicesTable{}, err
	}
	return created, nil
}

// EnsureGithubServiceCopy also gives the copy the source's current visibility.
func (s *Store) EnsureGithubServiceCopy(ownerId string, src GithubServicesTable, prNumber int) (GithubServicesTable, error) {
	copy, err := s.ensureGithubServiceCopy(ownerId, src, prNumber)
	if err != nil {
		return GithubServicesTable{}, err
	}
	return s.InheritGithubServiceVisibility(copy.Id, src.Id)
}

func (s *Store) ensureGithubServiceCopy(ownerId string, src GithubServicesTable, prNumber int) (GithubServicesTable, error) {
	if src.GithubConnectionId == "" {
		return GithubServicesTable{}, fmt.Errorf("github service %s is detached from its GitHub connection", src.Id)
	}
	name := PreviewCopyName(src.Name, prNumber)
	if all, err := s.GetGithubServicesByProjectId(src.ProjectId); err == nil {
		for _, g := range all {
			if g.Name == name {
				return g, nil
			}
		}
	}
	created, err := s.CreateGithubService(ownerId, src.ProjectId, name, src.GithubConnectionId, src.RepoName, src.RepoId, src.RootDir, src.Branch, nil, src.Port, src.Public)
	if err != nil {
		if all, aerr := s.GetGithubServicesByProjectId(src.ProjectId); aerr == nil {
			for _, g := range all {
				if g.Name == name {
					return g, nil
				}
			}
		}
		return GithubServicesTable{}, err
	}
	return created, nil
}

func (s *Store) EnsureDatabaseCopy(ownerId string, src DatabasesTable, prNumber int) (DatabasesTable, error) {
	name := PreviewCopyName(src.Name, prNumber)
	if all, err := s.GetDatabasesByProjectId(src.ProjectId); err == nil {
		for _, d := range all {
			if d.Name == name {
				return d, nil
			}
		}
	}
	created, err := s.CreateDatabase(ownerId, src.ProjectId, name, src.Engine, src.Port, src.StorageGB)
	if err != nil {
		if all, aerr := s.GetDatabasesByProjectId(src.ProjectId); aerr == nil {
			for _, d := range all {
				if d.Name == name {
					return d, nil
				}
			}
		}
		return DatabasesTable{}, err
	}
	return created, nil
}

func (s *Store) UpdateServiceStatusById(id, status string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set status = $2 where s.id = $1 returning `+serviceColumns, id, status)
}

func (s *Store) UpdateServiceImageById(id, image string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set image = $2 where s.id = $1 returning `+serviceColumns, id, image)
}

func (s *Store) UpdateServicePortById(id string, port int32) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set port = $2 where s.id = $1 returning `+serviceColumns, id, port)
}

func (s *Store) UpdateGithubServicePortById(id string, port int32) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `update github_services g set port = $2 where g.id = $1 returning `+githubServiceColumns, id, port)
}

func (s *Store) DeletePreviewEnvironmentServicesBySource(sourceServiceID string) error {
	return exec(s, `delete from preview_environment_services where source_service_id = $1`, sourceServiceID)
}
