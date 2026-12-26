package store

import (
	"time"

	"github.com/timmyjinks/tysoncloud/util"
)

type GithubServicesTable struct {
	Id                 string    `json:"id" db:"id"`
	ProjectId          string    `json:"project_id" db:"project_id"`
	GithubConnectionId string    `json:"github_connection_id" db:"github_connection_id"`
	RepoId             int64     `json:"repo_id" db:"repo_id"`
	RepoName           string    `json:"repo_name" db:"repo_name"`
	Name               string    `json:"name" db:"name"`
	ResourceName       string    `json:"resource_name" db:"resource_name"`
	Status             string    `json:"status" db:"status"`
	PublicDomain       string    `json:"public_domain" db:"public_domain"`
	PrivateDomain      string    `json:"private_domain" db:"private_domain"`
	Public             bool      `json:"public" db:"is_public"`
	Port               int32     `json:"port" db:"port"`
	RootDir            string    `json:"root_dir" db:"root_dir"`
	Branch             string    `json:"branch" db:"branch"`
	Production         *bool     `json:"production,omitempty" db:"-"`
	CreatedAt          time.Time `json:"created_at" db:"created_at"`
}

const githubServiceColumns = "g.id, g.project_id, coalesce(g.github_connection_id::text, '') as github_connection_id, g.repo_id, g.repo_name, g.name, g.resource_name, g.status, g.public_domain, g.private_domain, g.is_public, g.port, g.root_dir, g.branch, g.created_at"

func (s *Store) GetGithubService(id, userId string) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `
		select `+githubServiceColumns+` from github_services g
		join projects p on p.id = g.project_id
		where g.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetGithubServices(projectId, userId string) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from github_services g
		join projects p on p.id = g.project_id
		where g.project_id = $1 and p.user_id = $2
		order by g.created_at desc`,
		projectId, userId)
}

func (s *Store) CreateGithubService(userId, projectId, name, githubConnectionId, repo string, repoId int64, rootDir string, branch string, domain *string, port int32, public bool) (GithubServicesTable, error) {
	serviceId, err := s.writeService("github_services", &public, `
		select id from create_github_service(
			p_project_id => $1, p_github_connection_id => $2, p_repo_id => $3, p_user_id => $4, p_repo_name => $5,
			p_name => $6, p_root_dir => $7, p_branch => $8, p_domain => $9, p_port => $10
		)`,
		projectId, githubConnectionId, repoId, userId, repo, name, rootDir, branch, domain, port)
	if err != nil {
		return GithubServicesTable{}, rpcError("create_github_service", err)
	}
	return s.GetGithubServiceById(serviceId)
}

// UpdateGithubService keeps the current visibility when public is nil.
func (s *Store) UpdateGithubService(id, userId, name string, domain *string, port int32, branch *string, public *bool) (GithubServicesTable, error) {
	serviceId, err := s.writeService("github_services", public, `
		select id from update_github_service(
			p_id => $1, p_user_id => $2, p_name => $3, p_port => $4, p_public_domain => $5, p_branch => $6
		)`,
		id, userId, name, port, domain, branch)
	if err != nil {
		return GithubServicesTable{}, rpcError("update_github_service", err)
	}
	return s.GetGithubServiceById(serviceId)
}

func (s *Store) GetGithubServicesByRepoId(repoId int64) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `select `+githubServiceColumns+` from github_services g where g.repo_id = $1`, repoId)
}

func (s *Store) GetGithubServicesByProjectId(projectId string) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `select `+githubServiceColumns+` from github_services g where g.project_id = $1`, projectId)
}

func (s *Store) UpdateGithubServiceStatus(id, userId, status string) (GithubServicesTable, error) {
	res, err := queryOne[GithubServicesTable](s, `
		update github_services g set status = $3
		from projects p
		where g.id = $1 and p.id = g.project_id and p.user_id = $2
		returning `+githubServiceColumns,
		id, userId, status)
	if err != nil {
		return GithubServicesTable{}, rpcError("update_github_service_status", err)
	}
	return res, nil
}

func (s *Store) UpdateGithubServiceStatusById(id, status string) (GithubServicesTable, error) {
	res, err := queryOne[GithubServicesTable](s, `
		select `+githubServiceColumns+` from update_github_service_status(p_id => $1, p_status => $2) g`,
		id, status)
	if err != nil {
		return GithubServicesTable{}, rpcError("update_github_service_status", err)
	}
	return res, nil
}

func (s *Store) RelinkGithubServices(userId, connectionId string) error {
	return exec(s, `
		update github_services set github_connection_id = $2
		where github_connection_id is null
		  and project_id in (select id from projects where user_id = $1)`,
		userId, connectionId)
}

func (s *Store) DeleteGithubService(id, userId string) error {
	if err := exec(s, `select delete_github_service(p_id => $1, p_user_id => $2)`, id, userId); err != nil {
		return rpcError("delete_github_service", err)
	}
	return nil
}

func (s *Store) GetGithubServiceById(id string) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `select `+githubServiceColumns+` from github_services g where g.id = $1`, id)
}

func (s *Store) GetProductionGithubServices(projectId, userId string) ([]GithubServicesTable, error) {
	services, err := s.GetGithubServices(projectId, userId)
	if err != nil {
		return nil, err
	}
	copies, err := s.GetPreviewCopyIDs(projectId)
	if err != nil {
		return services, nil
	}
	return util.FilterPreviewCopies(services, func(v GithubServicesTable) string { return v.Id }, copies), nil
}
