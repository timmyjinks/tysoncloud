package store

import "time"

type GithubServicesTable struct {
	Id                 string    `json:"id" db:"id"`
	ProjectId          string    `json:"project_id" db:"project_id"`
	EnvironmentId      string    `json:"environment_id" db:"environment_id"`
	Namespace          string    `json:"namespace" db:"namespace"`
	GithubConnectionId string    `json:"github_connection_id" db:"github_connection_id"`
	RepoId             int64     `json:"repo_id" db:"repo_id"`
	RepoName           string    `json:"repo_name" db:"repo_name"`
	Name               string    `json:"name" db:"name"`
	ResourceName       string    `json:"resource_name" db:"kubernetes_name"`
	Status             string    `json:"status" db:"status"`
	PublicDomain       string    `json:"public_domain" db:"public_domain"`
	PrivateDomain      string    `json:"private_domain" db:"private_domain"`
	Public             bool      `json:"public" db:"is_public"`
	Port               int32     `json:"port" db:"port"`
	RootDir            string    `json:"root_dir" db:"root_dir"`
	Branch             string    `json:"branch" db:"branch"`
	CommitSHA          string    `json:"commit_sha" db:"commit_sha"`
	CreatedAt          time.Time `json:"created_at" db:"created_at"`
}

const githubServiceColumns = "s.id, (select project_id from environments where id = s.environment_id) as project_id, s.environment_id, s.namespace, coalesce(g.github_connection_id::text, '') as github_connection_id, g.repo_id, g.repo_name, s.name, s.kubernetes_name, s.status, s.public_domain, s.private_domain, s.is_public, s.port, g.root_dir, g.branch, coalesce(g.commit_sha, '') as commit_sha, s.created_at"

func (s *Store) GetGithubService(id, userId string) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where s.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetGithubServices(environmentId string) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		where s.environment_id = $1
		order by s.created_at desc`,
		environmentId)
}

func (s *Store) GetProjectGithubServices(projectId, environment string) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		where e.project_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		projectId, environment)
}

func (s *Store) GetUserGithubServices(userId, environment string) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where p.user_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		userId, environment)
}

// GetPushServicesByRepoId returns the services that a push to the repository can
// deploy, which are all but the ones in previews.
func (s *Store) GetPushServicesByRepoId(repoId int64) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		where g.repo_id = $1 and e.pr is null`,
		repoId)
}

// GetPreviewSourcesByRepoId returns the services that a pull request in the
// repository gets previews of: only those in the environment that each project's
// previews copy.
func (s *Store) GetPreviewSourcesByRepoId(repoId int64) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where g.repo_id = $1 and `+isPreviewBase("e"),
		repoId)
}

// GetPreviewServicesByRepoPR returns the repository's services in the previews
// of a pull request.
func (s *Store) GetPreviewServicesByRepoPR(repoId int64, pr int) ([]GithubServicesTable, error) {
	return queryAll[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		join environments e on e.id = s.environment_id
		where g.repo_id = $1 and e.pr = $2
		order by s.created_at`,
		repoId, pr)
}

// CreateGithubService creates it in production when environmentId is empty.
func (s *Store) CreateGithubService(userId, projectId, environmentId, name, githubConnectionId, repo string, repoId int64, rootDir string, branch string, domain *string, port int32, public bool) (GithubServicesTable, error) {
	serviceId, err := s.writeService(&public, `
		select create_github_service(
			p_project_id => $1, p_github_connection_id => $2, p_repo_id => $3, p_user_id => $4, p_repo_name => $5,
			p_name => $6, p_root_dir => $7, p_branch => $8, p_domain => $9, p_port => $10,
			p_environment_id => $11
		)`,
		projectId, githubConnectionId, repoId, userId, repo, name, rootDir, branch, domain, port, nullable(environmentId))
	if err != nil {
		return GithubServicesTable{}, rpcError("create_github_service", err)
	}
	return s.GetGithubServiceById(serviceId)
}

// UpdateGithubService keeps the current visibility when public is nil.
func (s *Store) UpdateGithubService(id, userId, name string, domain *string, port int32, branch *string, public *bool) (GithubServicesTable, error) {
	serviceId, err := s.writeService(public, `
		select update_github_service(
			p_id => $1, p_user_id => $2, p_name => $3, p_port => $4, p_public_domain => $5, p_branch => $6
		)`,
		id, userId, name, port, domain, branch)
	if err != nil {
		return GithubServicesTable{}, rpcError("update_github_service", err)
	}
	return s.GetGithubServiceById(serviceId)
}

func (s *Store) UpdateGithubServiceStatus(id, userId, status string) (GithubServicesTable, error) {
	res, err := queryOne[GithubServicesTable](s, `
		update services s set status = $3
		from github_services g, environments e, projects p
		where s.id = $1 and g.service_id = s.id and e.id = s.environment_id and p.id = e.project_id and p.user_id = $2
		returning `+githubServiceColumns,
		id, userId, status)
	if err != nil {
		return GithubServicesTable{}, rpcError("update_github_service_status", err)
	}
	return res, nil
}

func (s *Store) UpdateGithubServiceStatusById(id, status string) (GithubServicesTable, error) {
	res, err := queryOne[GithubServicesTable](s, `
		update services s set status = $2
		from github_services g
		where s.id = $1 and g.service_id = s.id
		returning `+githubServiceColumns,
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
		  and service_id in (
			select s.id from services s
			join environments e on e.id = s.environment_id
			join projects p on p.id = e.project_id
			where p.user_id = $1
		  )`,
		userId, connectionId)
}

func (s *Store) DeleteGithubService(id, userId string) error {
	if err := exec(s, `select delete_service(p_id => $1, p_user_id => $2, p_kind => 'github')`, id, userId); err != nil {
		return rpcError("delete_service", err)
	}
	return nil
}

func (s *Store) GetGithubServiceById(id string) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `
		select `+githubServiceColumns+` from services s
		join github_services g on g.service_id = s.id
		where s.id = $1`,
		id)
}

func (s *Store) UpdateGithubServicePortById(id string, port int32) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `
		update services s set port = $2
		from github_services g
		where s.id = $1 and g.service_id = s.id
		returning `+githubServiceColumns,
		id, port)
}

// SetGithubServiceCommit records what a deploy put in place.
func (s *Store) SetGithubServiceCommit(id, commit string) error {
	return exec(s, `update github_services set commit_sha = $2 where service_id = $1`, id, nullable(commit))
}
