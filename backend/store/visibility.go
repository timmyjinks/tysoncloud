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
	Namespace    string `db:"namespace"`
	ResourceName string `db:"kubernetes_name"`
	PublicDomain string `db:"public_domain"`
	Port         int32  `db:"port"`
}

// HidePreviewCopies makes the copies of a service in open previews private. It
// changes nothing unless environmentId is the environment that previews copy.
func (s *Store) HidePreviewCopies(sourceType, environmentId, name string) ([]PreviewCopy, error) {
	table := "services"
	if sourceType == "github_service" {
		table = "github_services"
	}
	return queryAll[PreviewCopy](s, `
		update `+table+` s set is_public = false
		from environments preview, environments e
		join projects p on p.id = e.project_id
		where e.id = $1 and `+isPreviewBase("e")+`
		  and preview.project_id = p.id and preview.pr is not null
		  and s.environment_id = preview.id and s.name = $2
		returning s.id, s.namespace, s.kubernetes_name, s.public_domain, s.port`,
		environmentId, name)
}
