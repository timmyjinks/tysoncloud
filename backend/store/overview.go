package store

import "fmt"

type OverviewScope struct {
	UserId      string
	Project     string
	Environment string
}

const overviewProjectFilter = `p.user_id = $1 and ($2 = '' or p.name = $2 or p.id::text = $2)`

const overviewFilter = overviewProjectFilter + ` and ($3 = '' or e.name = $3 or e.id::text = $3)`

func (s *Store) GetOverviewProjects(scope OverviewScope) ([]ProjectsTable, error) {
	return queryAll[ProjectsTable](s, `
		select `+projectColumns+` from projects p
		where `+overviewProjectFilter+`
		order by p.created_at desc`,
		scope.UserId, scope.Project)
}

func (s *Store) GetOverviewEnvironments(scope OverviewScope) ([]EnvironmentsTable, error) {
	return queryAll[EnvironmentsTable](s, `
		select `+environmentColumns+` from environments e
		join projects p on p.id = e.project_id
		where `+overviewFilter+`
		order by `+environmentOrder,
		scope.UserId, scope.Project, scope.Environment)
}

func (s *Store) GetOverviewServices(scope OverviewScope) ([]ServicesTable, error) {
	return queryOverview[ServicesTable](s, serviceColumns, "services", "s", scope)
}

func (s *Store) GetOverviewGithubServices(scope OverviewScope) ([]GithubServicesTable, error) {
	return queryOverview[GithubServicesTable](s, githubServiceColumns, "github_services", "g", scope)
}

func (s *Store) GetOverviewDatabases(scope OverviewScope) ([]DatabasesTable, error) {
	return queryOverview[DatabasesTable](s, databaseColumns, "databases", "d", scope)
}

func queryOverview[T any](s *Store, columns, table, alias string, scope OverviewScope) ([]T, error) {
	return queryAll[T](s, fmt.Sprintf(`
		select %[1]s from %[2]s %[3]s
		join environments e on e.id = %[3]s.environment_id
		join projects p on p.id = e.project_id
		where %[4]s
		order by %[3]s.created_at desc`, columns, table, alias, overviewFilter),
		scope.UserId, scope.Project, scope.Environment)
}
