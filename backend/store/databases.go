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

const databaseColumns = "s.id, (select project_id from environments where id = s.environment_id) as project_id, s.environment_id, s.namespace, s.name, d.engine, s.kubernetes_name, s.private_domain as internal_domain, s.port, d.storage, s.created_at"

func (s *Store) GetDatabase(id, userId string) (DatabasesTable, error) {
	return queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from services s
		join databases d on d.service_id = s.id
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where s.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetDatabases(environmentId string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from services s
		join databases d on d.service_id = s.id
		where s.environment_id = $1
		order by s.created_at desc`,
		environmentId)
}

func (s *Store) GetProjectDatabases(projectId, environment string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from services s
		join databases d on d.service_id = s.id
		join environments e on e.id = s.environment_id
		where e.project_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		projectId, environment)
}

func (s *Store) GetUserDatabases(userId, environment string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from services s
		join databases d on d.service_id = s.id
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where p.user_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		userId, environment)
}

func (s *Store) GetDatabaseById(id string) (DatabasesTable, error) {
	return queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from services s
		join databases d on d.service_id = s.id
		where s.id = $1`,
		id)
}

// CreateDatabase creates it in production when environmentId is empty.
func (s *Store) CreateDatabase(userId, projectId, environmentId, name, engine string, port, storageGB int32) (DatabasesTable, error) {
	databaseId, err := s.writeService(nil, `
		select create_database(
			p_project_id => $1, p_user_id => $2, p_name => $3, p_engine => $4, p_port => $5, p_storage_gb => $6,
			p_environment_id => $7
		)`,
		projectId, userId, name, engine, port, storageGB, nullable(environmentId))
	if err != nil {
		return DatabasesTable{}, rpcError("create_database", err)
	}
	return s.GetDatabaseById(databaseId)
}

func (s *Store) UpdateDatabase(id, userId, name string, storageGB int32) (DatabasesTable, error) {
	databaseId, err := s.writeService(nil, `
		select update_database(p_id => $1, p_user_id => $2, p_name => $3, p_storage_gb => $4)`,
		id, userId, name, storageGB)
	if err != nil {
		return DatabasesTable{}, rpcError("update_database", err)
	}
	return s.GetDatabaseById(databaseId)
}

func (s *Store) DeleteDatabase(id, userId string) error {
	if err := exec(s, `select delete_service(p_id => $1, p_user_id => $2, p_kind => 'database')`, id, userId); err != nil {
		return rpcError("delete_service", err)
	}
	return nil
}
