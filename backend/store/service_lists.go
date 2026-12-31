package store

type ServiceScope struct {
	UserId      string
	ProjectId   string
	Environment string
}

const (
	projectScope = `p.user_id = $1 and ($2 = '' or p.id::text = $2)`
	serviceScope = projectScope + ` and ($3 = '' or e.name = $3 or e.id::text = $3)`
)

type NamedEnvironment struct {
	EnvironmentsTable
	ProjectName string `db:"project_name"`
}

func (s *Store) ListEnvironments(userId, projectId string) ([]NamedEnvironment, error) {
	return queryAll[NamedEnvironment](s, `
		select `+environmentColumns+`, p.name as project_name from environments e
		join projects p on p.id = e.project_id
		where `+projectScope+`
		order by p.created_at desc, p.id, `+environmentOrder,
		userId, projectId)
}

func (s *Store) ListDockerServices(scope ServiceScope) ([]ServicesTable, error) {
	return queryScope[ServicesTable](s, serviceColumns, "services", "s", scope)
}

func (s *Store) ListGithubServices(scope ServiceScope) ([]GithubServicesTable, error) {
	return queryScope[GithubServicesTable](s, githubServiceColumns, "github_services", "g", scope)
}

func (s *Store) ListDatabases(scope ServiceScope) ([]DatabasesTable, error) {
	return queryScope[DatabasesTable](s, databaseColumns, "databases", "d", scope)
}

func queryScope[T any](s *Store, columns, table, alias string, scope ServiceScope) ([]T, error) {
	return queryAll[T](s, `
		select `+columns+` from `+table+` `+alias+`
		join environments e on e.id = `+alias+`.environment_id
		join projects p on p.id = e.project_id
		where `+serviceScope+`
		order by `+alias+`.created_at desc`,
		scope.UserId, scope.ProjectId, scope.Environment)
}
