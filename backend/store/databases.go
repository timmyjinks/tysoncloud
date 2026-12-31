package store

import "time"

type DatabasesTable struct {
	Id             string    `json:"id" db:"id"`
	ProjectId      string    `json:"project_id" db:"project_id"`
	EnvironmentId  string    `json:"environment_id" db:"environment_id"`
	Namespace      string    `json:"namespace" db:"namespace"`
	Name           string    `json:"name" db:"name"`
	Engine         string    `json:"engine" db:"engine"`
	ResourceName   string    `json:"resource_name" db:"kubernetes_name"`
	InternalDomain string    `json:"internal_domain" db:"internal_domain"`
	Port           int32     `json:"port" db:"port"`
	StorageGB      int32     `json:"storage" db:"storage"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
}

const databaseColumns = "d.id, (select project_id from environments where id = d.environment_id) as project_id, d.environment_id, d.namespace, d.name, d.engine, d.kubernetes_name, d.internal_domain, d.port, d.storage, d.created_at"

func (s *Store) GetDatabase(id, userId string) (DatabasesTable, error) {
	return queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		join environments e on e.id = d.environment_id
		join projects p on p.id = e.project_id
		where d.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetDatabases(environmentId string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		where d.environment_id = $1
		order by d.created_at desc`,
		environmentId)
}

func (s *Store) GetProjectDatabases(projectId, environment string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		join environments e on e.id = d.environment_id
		where e.project_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by d.created_at desc`,
		projectId, environment)
}

func (s *Store) GetUserDatabases(userId, environment string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		join environments e on e.id = d.environment_id
		join projects p on p.id = e.project_id
		where p.user_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by d.created_at desc`,
		userId, environment)
}

// CreateDatabase creates it in production when environmentId is empty.
func (s *Store) CreateDatabase(userId, projectId, environmentId, name, engine string, port, storageGB int32) (DatabasesTable, error) {
	res, err := queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from create_database(
			p_project_id => $1, p_user_id => $2, p_name => $3, p_engine => $4, p_port => $5, p_storage_gb => $6,
			p_environment_id => $7
		) d`,
		projectId, userId, name, engine, port, storageGB, nullable(environmentId))
	if err != nil {
		return DatabasesTable{}, rpcError("create_database", err)
	}
	return res, nil
}

func (s *Store) UpdateDatabase(id, userId, name string, storageGB int32) (DatabasesTable, error) {
	res, err := queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from update_database(p_id => $1, p_user_id => $2, p_name => $3, p_storage_gb => $4) d`,
		id, userId, name, storageGB)
	if err != nil {
		return DatabasesTable{}, rpcError("update_database", err)
	}
	return res, nil
}

func (s *Store) DeleteDatabase(id, userId string) error {
	if err := exec(s, `select delete_database(p_id => $1, p_user_id => $2)`, id, userId); err != nil {
		return rpcError("delete_database", err)
	}
	return nil
}
