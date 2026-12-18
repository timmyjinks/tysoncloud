package store

import (
	"time"

	"github.com/timmyjinks/tysoncloud/util"
)

type DatabasesTable struct {
	Id             string    `json:"id" db:"id"`
	ProjectId      string    `json:"project_id" db:"project_id"`
	Name           string    `json:"name" db:"name"`
	Engine         string    `json:"engine" db:"engine"`
	ResourceName   string    `json:"resource_name" db:"resource_name"`
	InternalDomain string    `json:"internal_domain" db:"internal_domain"`
	Port           int32     `json:"port" db:"port"`
	StorageGB      int32     `json:"storage" db:"storage"`
	Production     *bool     `json:"production,omitempty" db:"-"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
}

const databaseColumns = "d.id, d.project_id, d.name, d.engine, d.resource_name, d.internal_domain, d.port, d.storage, d.created_at"

func (s *Store) GetDatabase(id, userId string) (DatabasesTable, error) {
	return queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		join projects p on p.id = d.project_id
		where d.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetDatabaseById(id string) (DatabasesTable, error) {
	return queryOne[DatabasesTable](s, `select `+databaseColumns+` from databases d where d.id = $1`, id)
}

func (s *Store) GetDatabases(projectId, userId string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		join projects p on p.id = d.project_id
		where d.project_id = $1 and p.user_id = $2
		order by d.created_at desc`,
		projectId, userId)
}

func (s *Store) GetDatabasesByProjectId(projectId string) ([]DatabasesTable, error) {
	return queryAll[DatabasesTable](s, `
		select `+databaseColumns+` from databases d
		where d.project_id = $1
		order by d.created_at desc`,
		projectId)
}

func (s *Store) GetProductionDatabasesByProjectId(projectId string) ([]DatabasesTable, error) {
	all, err := s.GetDatabasesByProjectId(projectId)
	if err != nil {
		return nil, err
	}
	out := make([]DatabasesTable, 0, len(all))
	for _, db := range all {
		if IsProductionRow(db.Production) {
			out = append(out, db)
		}
	}
	return out, nil
}

func (s *Store) CreateDatabase(userId, projectId, name, engine string, port, storageGB int32) (DatabasesTable, error) {
	res, err := queryOne[DatabasesTable](s, `
		select `+databaseColumns+` from create_database(
			p_project_id => $1, p_user_id => $2, p_name => $3, p_engine => $4, p_port => $5, p_storage_gb => $6
		) d`,
		projectId, userId, name, engine, port, storageGB)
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

func (s *Store) GetProductionDatabases(projectId, userId string) ([]DatabasesTable, error) {
	databases, err := s.GetDatabases(projectId, userId)
	if err != nil {
		return nil, err
	}
	copies, err := s.GetPreviewCopyIDs(projectId)
	if err != nil {
		return databases, nil
	}
	return util.FilterPreviewCopies(databases, func(v DatabasesTable) string { return v.Id }, copies), nil
}
