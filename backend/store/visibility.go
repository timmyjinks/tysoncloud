package store

import "github.com/jackc/pgx/v5"

// writeService runs a create or update function that returns the service's id,
// and sets the visibility in the same transaction unless public is nil.
func (s *Store) writeService(table string, public *bool, sql string, args ...any) (string, error) {
	var id string
	err := pgx.BeginFunc(ctx(), s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx(), sql, args...).Scan(&id); err != nil {
			return err
		}
		if public == nil {
			return nil
		}
		_, err := tx.Exec(ctx(), `update `+pgx.Identifier{table}.Sanitize()+` set is_public = $2 where id = $1`, id, *public)
		return err
	})
	return id, err
}

func (s *Store) InheritServiceVisibility(copyId, sourceId string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `
		update services s set is_public = src.is_public
		from services src
		where s.id = $1 and src.id = $2
		returning `+serviceColumns, copyId, sourceId)
}

func (s *Store) InheritGithubServiceVisibility(copyId, sourceId string) (GithubServicesTable, error) {
	return queryOne[GithubServicesTable](s, `
		update github_services g set is_public = src.is_public
		from github_services src
		where g.id = $1 and src.id = $2
		returning `+githubServiceColumns, copyId, sourceId)
}

func (s *Store) IsServicePublic(id string) (bool, error) {
	service, err := s.GetServiceById(id)
	return service.Public, err
}

func (s *Store) IsGithubServicePublic(id string) (bool, error) {
	service, err := s.GetGithubServiceById(id)
	return service.Public, err
}

type PreviewCopy struct {
	Id           string `db:"id"`
	ResourceName string `db:"resource_name"`
	Port         int32  `db:"port"`
}

func (s *Store) HidePreviewCopies(sourceType, projectId, copyName string) ([]PreviewCopy, error) {
	table := "services"
	if sourceType == "github_service" {
		table = "github_services"
	}
	return queryAll[PreviewCopy](s, `
		update `+table+` set is_public = false
		where project_id = $1 and name = $2
		returning id, resource_name, port`,
		projectId, copyName)
}
