package store

import (
	"fmt"
	"time"
)

type ProjectsTable struct {
	Id     string `json:"id" db:"id"`
	UserId string `json:"user_id" db:"user_id"`
	Name   string `json:"name" db:"name"`
	// PreviewBaseEnvironmentId is empty when previews copy production.
	PreviewBaseEnvironmentId string    `json:"preview_base_environment_id" db:"preview_base_environment_id"`
	CreatedAt                time.Time `json:"created_at" db:"created_at"`
}

const projectColumns = "p.id, p.user_id, p.name, coalesce(p.preview_base_environment_id::text, '') as preview_base_environment_id, p.created_at"

func (s *Store) GetProject(id string, userId string) (ProjectsTable, error) {
	return queryOne[ProjectsTable](s, `
		select `+projectColumns+` from projects p
		where p.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetProjects(userId string) ([]ProjectsTable, error) {
	return queryAll[ProjectsTable](s, `
		select `+projectColumns+` from projects p
		where p.user_id = $1
		order by p.created_at desc`,
		userId)
}

func (s *Store) CreateProject(userId, name string) (ProjectsTable, error) {
	return queryOne[ProjectsTable](s, `
		insert into projects as p (user_id, name) values ($1, $2)
		returning `+projectColumns,
		userId, name)
}

func (s *Store) UpdateProject(id, userId, name string) error {
	return exec(s, `update projects set name = $3 where id = $1 and user_id = $2`, id, userId, name)
}

func (s *Store) GetProjectOwnerId(projectId string) (string, error) {
	var userId string
	if err := s.db.QueryRow(ctx(), `select user_id from projects where id = $1`, projectId).Scan(&userId); err != nil {
		return "", err
	}
	if userId == "" {
		return "", fmt.Errorf("project %s has no owner", projectId)
	}
	return userId, nil
}

func (s *Store) DeleteProject(userId, id string) error {
	return exec(s, `delete from projects where id = $1 and user_id = $2`, id, userId)
}
