package store

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/timmyjinks/tysoncloud/util"
)

const ProductionEnvironment = "production"

// EnvironmentsTable is production when it has that name, and a preview when Pr
// is set. Every other environment was made by the user.
type EnvironmentsTable struct {
	Id        string    `json:"id" db:"id"`
	ProjectId string    `json:"project_id" db:"project_id"`
	Name      string    `json:"name" db:"name"`
	Namespace string    `json:"namespace" db:"namespace"`
	Pr        *int      `json:"pr,omitempty" db:"pr"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

const environmentColumns = "e.id, e.project_id, e.name, e.namespace, e.pr, e.created_at"

func (e EnvironmentsTable) IsProduction() bool { return e.Name == ProductionEnvironment }

func (e EnvironmentsTable) IsPreview() bool { return e.Pr != nil }

// GetEnvironments lists production first, then the user's environments, then
// previews.
func (s *Store) GetEnvironments(projectId string) ([]EnvironmentsTable, error) {
	return queryAll[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		where e.project_id = $1
		order by e.name = 'production' desc, e.pr is not null, e.pr desc, e.created_at`,
		projectId)
}

type UserEnvironmentsTable struct {
	EnvironmentsTable
	ProjectName string `db:"project_name"`
}

func (s *Store) GetUserEnvironments(userId string) ([]UserEnvironmentsTable, error) {
	return queryAll[UserEnvironmentsTable](s, `
		select `+environmentColumns+`, p.name as project_name from environments e
		join projects p on p.id = e.project_id
		where p.user_id = $1
		order by p.created_at desc, p.id, e.name = 'production' desc, e.pr is not null, e.pr desc, e.created_at`,
		userId)
}

func (s *Store) GetEnvironment(projectId, id string) (EnvironmentsTable, error) {
	return queryOne[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		where e.project_id = $1 and e.id = $2`,
		projectId, id)
}

func (s *Store) GetProductionEnvironment(projectId string) (EnvironmentsTable, error) {
	return queryOne[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		where e.project_id = $1 and e.name = 'production'`,
		projectId)
}

// GetPreviewBase returns the environment that the project's previews copy.
func (s *Store) GetPreviewBase(projectId string) (EnvironmentsTable, error) {
	return queryOne[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		join projects p on p.id = e.project_id
		where p.id = $1 and `+isPreviewBase("e"),
		projectId)
}

// isPreviewBase is the SQL condition for the environment that previews of the
// project p copy.
func isPreviewBase(e string) string {
	return `(` + e + `.id = p.preview_base_environment_id or (p.preview_base_environment_id is null and ` + e + `.name = 'production'))`
}

// SetPreviewBase stores nothing for production, so that the project goes back to
// it on its own when another environment is deleted.
func (s *Store) SetPreviewBase(projectId string, env EnvironmentsTable) error {
	id := env.Id
	if env.IsProduction() {
		id = ""
	}
	return exec(s, `update projects set preview_base_environment_id = $2 where id = $1`, projectId, nullable(id))
}

func (s *Store) CreateEnvironment(projectId, name string) (EnvironmentsTable, error) {
	return queryOne[EnvironmentsTable](s, `
		with new_id as (select gen_random_uuid() as id)
		insert into environments as e (id, project_id, name, namespace)
		select id, $1, $2, 'proj-' || id from new_id
		returning `+environmentColumns,
		projectId, name)
}

// RenameEnvironment only renames environments that the user made.
func (s *Store) RenameEnvironment(projectId, id, name string) (EnvironmentsTable, error) {
	return queryOne[EnvironmentsTable](s, `
		update environments e set name = $3
		where e.project_id = $1 and e.id = $2 and e.name <> 'production' and e.pr is null
		returning `+environmentColumns,
		projectId, id, name)
}

// CountEnvironmentResources returns the number of services and databases in each
// environment of a project that has any.
func (s *Store) CountEnvironmentResources(projectId string) (map[string]int, error) {
	type count struct {
		EnvironmentId string `db:"environment_id"`
		Resources     int    `db:"resources"`
	}
	rows, err := queryAll[count](s, `
		select environment_id, count(*) as resources from services
		where environment_id in (select id from environments where project_id = $1)
		group by environment_id`,
		projectId)
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.EnvironmentId] = row.Resources
	}
	return counts, err
}

func (s *Store) CountUserEnvironmentResources(userId string) (map[string]int, error) {
	type count struct {
		EnvironmentId string `db:"environment_id"`
		Resources     int    `db:"resources"`
	}
	rows, err := queryAll[count](s, `
		select s.environment_id, count(*) as resources from services s
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where p.user_id = $1
		group by s.environment_id`,
		userId)
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.EnvironmentId] = row.Resources
	}
	return counts, err
}

// EnsurePreviewEnvironment returns the preview for a pull request, and creates it
// if there isn't one. Several webhook goroutines call it at once.
func (s *Store) EnsurePreviewEnvironment(projectId string, pr int) (EnvironmentsTable, error) {
	if err := exec(s, `
		insert into environments (project_id, name, namespace, pr)
		values ($1, 'pr-' || $2::integer, $3, $2)
		on conflict do nothing`,
		projectId, pr, util.PreviewNamespaceForProject(projectId, pr)); err != nil {
		return EnvironmentsTable{}, err
	}
	return queryOne[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		where e.project_id = $1 and e.pr = $2`,
		projectId, pr)
}

// GetPreviewsByRepoPR returns the previews of a pull request in the repository.
func (s *Store) GetPreviewsByRepoPR(repoId int64, pr int) ([]EnvironmentsTable, error) {
	return queryAll[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		join projects p on p.id = e.project_id
		where e.pr = $2
		  and exists (
			select 1 from services s
			join github_services g on g.service_id = s.id
			join environments base on base.id = s.environment_id
			where g.repo_id = $1
			  and base.project_id = p.id
			  and (base.id = e.id or `+isPreviewBase("base")+`)
		  )`,
		repoId, pr)
}

// DeleteEnvironment deletes an environment with everything in it. Production can
// only be deleted with its project.
func (s *Store) DeleteEnvironment(projectId, id string) error {
	return exec(s, `
		delete from environments
		where project_id = $1 and id = $2 and name <> 'production'`,
		projectId, id)
}

// EnvironmentResource is what services, GitHub services and databases have in
// common.
type EnvironmentResource struct {
	Type          string
	Id            string
	ProjectId     string
	EnvironmentId string
	Namespace     string
	Name          string
	ResourceName  string
	PublicDomain  string
	PrivateDomain string
	Port          int32
	RepoName      string
	Branch        string
	Engine        string
	Status        string
	Public        bool
	CreatedAt     time.Time
}

func (s ServicesTable) Resource() EnvironmentResource {
	return EnvironmentResource{
		Type:          "service",
		Id:            s.Id,
		ProjectId:     s.ProjectId,
		EnvironmentId: s.EnvironmentId,
		Namespace:     s.Namespace,
		Name:          s.Name,
		ResourceName:  s.ResourceName,
		PublicDomain:  s.PublicDomain,
		PrivateDomain: s.PrivateDomain,
		Port:          s.Port,
		Status:        s.Status,
		Public:        s.Public,
		CreatedAt:     s.CreatedAt,
	}
}

func (g GithubServicesTable) Resource() EnvironmentResource {
	return EnvironmentResource{
		Type:          "github_service",
		Id:            g.Id,
		ProjectId:     g.ProjectId,
		EnvironmentId: g.EnvironmentId,
		Namespace:     g.Namespace,
		Name:          g.Name,
		ResourceName:  g.ResourceName,
		PublicDomain:  g.PublicDomain,
		PrivateDomain: g.PrivateDomain,
		Port:          g.Port,
		RepoName:      g.RepoName,
		Branch:        g.Branch,
		Status:        g.Status,
		Public:        g.Public,
		CreatedAt:     g.CreatedAt,
	}
}

func (d DatabasesTable) Resource() EnvironmentResource {
	return EnvironmentResource{
		Type:          "database",
		Id:            d.Id,
		ProjectId:     d.ProjectId,
		EnvironmentId: d.EnvironmentId,
		Namespace:     d.Namespace,
		Name:          d.Name,
		ResourceName:  d.ResourceName,
		PrivateDomain: d.InternalDomain,
		Port:          d.Port,
		Engine:        d.Engine,
		CreatedAt:     d.CreatedAt,
	}
}

func (s *Store) GetEnvironmentResources(environmentId string) ([]EnvironmentResource, error) {
	services, err := s.GetServices(environmentId)
	if err != nil {
		return nil, err
	}
	githubServices, err := s.GetGithubServices(environmentId)
	if err != nil {
		return nil, err
	}
	databases, err := s.GetDatabases(environmentId)
	if err != nil {
		return nil, err
	}
	resources := make([]EnvironmentResource, 0, len(services)+len(githubServices)+len(databases))
	for _, v := range services {
		resources = append(resources, v.Resource())
	}
	for _, v := range githubServices {
		resources = append(resources, v.Resource())
	}
	for _, v := range databases {
		resources = append(resources, v.Resource())
	}
	return resources, nil
}

// EnsureServiceCopy returns the copy of a service in another environment, and
// creates it if there isn't one. The copy gets the source's current image and
// visibility, but keeps its own port.
func (s *Store) EnsureServiceCopy(ownerId string, src ServicesTable, environmentId string) (ServicesTable, error) {
	find := func() (ServicesTable, error) {
		var id string
		err := pgx.BeginFunc(ctx(), s.db, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx(), `
				update services set is_public = $3
				where environment_id = $1 and name = $2 and kind = 'docker'
				returning id`,
				environmentId, src.Name, src.Public).Scan(&id); err != nil {
				return err
			}
			_, err := tx.Exec(ctx(), `update docker_services set image = $2 where service_id = $1`, id, src.Image)
			return err
		})
		if err != nil {
			return ServicesTable{}, err
		}
		return s.GetServiceById(id)
	}
	if copy, err := find(); !errors.Is(err, pgx.ErrNoRows) {
		return copy, err
	}
	copy, err := s.CreateService(ownerId, src.ProjectId, environmentId, src.Name, src.Image, nil, src.Port, src.Public)
	if err != nil {
		if copy, err := find(); err == nil {
			return copy, nil
		}
		return ServicesTable{}, err
	}
	return copy, nil
}

// EnsureGithubServiceCopy is EnsureServiceCopy for a GitHub service.
func (s *Store) EnsureGithubServiceCopy(ownerId string, src GithubServicesTable, environmentId string) (GithubServicesTable, error) {
	if src.GithubConnectionId == "" {
		return GithubServicesTable{}, errors.New("github service " + src.Id + " is detached from its GitHub connection")
	}
	find := func() (GithubServicesTable, error) {
		return queryOne[GithubServicesTable](s, `
			update services s set is_public = $3
			from github_services g
			where s.environment_id = $1 and s.name = $2 and g.service_id = s.id
			returning `+githubServiceColumns,
			environmentId, src.Name, src.Public)
	}
	if copy, err := find(); !errors.Is(err, pgx.ErrNoRows) {
		return copy, err
	}
	copy, err := s.CreateGithubService(ownerId, src.ProjectId, environmentId, src.Name, src.GithubConnectionId, src.RepoName, src.RepoId, src.RootDir, src.Branch, nil, src.Port, src.Public)
	if err != nil {
		if copy, err := find(); err == nil {
			return copy, nil
		}
		return GithubServicesTable{}, err
	}
	return copy, nil
}

// EnsureDatabaseCopy returns an empty database like src in another environment.
func (s *Store) EnsureDatabaseCopy(ownerId string, src DatabasesTable, environmentId string) (DatabasesTable, error) {
	find := func() (DatabasesTable, error) {
		return queryOne[DatabasesTable](s, `
			select `+databaseColumns+` from services s
			join databases d on d.service_id = s.id
			where s.environment_id = $1 and s.name = $2`,
			environmentId, src.Name)
	}
	if copy, err := find(); !errors.Is(err, pgx.ErrNoRows) {
		return copy, err
	}
	copy, err := s.CreateDatabase(ownerId, src.ProjectId, environmentId, src.Name, src.Engine, src.Port, src.StorageGB)
	if err != nil {
		if copy, err := find(); err == nil {
			return copy, nil
		}
		return DatabasesTable{}, err
	}
	return copy, nil
}
