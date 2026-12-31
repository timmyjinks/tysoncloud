package store

import (
	"errors"

	"github.com/jackc/pgx/v5"
)

func (s *Store) GetPreviewCommentID(repoId int64, pr int) (int64, error) {
	var id int64
	err := s.db.QueryRow(ctx(), `select comment_id from preview_comments where repo_id = $1 and pr = $2`, repoId, pr).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *Store) SetPreviewCommentID(repoId int64, pr int, commentId int64) error {
	return exec(s, `
		insert into preview_comments (repo_id, pr, comment_id) values ($1, $2, $3)
		on conflict (repo_id, pr) do update set comment_id = excluded.comment_id, updated_at = now()`,
		repoId, pr, commentId)
}

func (s *Store) DeletePreviewComment(repoId int64, pr int) error {
	return exec(s, `delete from preview_comments where repo_id = $1 and pr = $2`, repoId, pr)
}
