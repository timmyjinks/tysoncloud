package store

import "github.com/jackc/pgx/v5"

func (s *Store) GetServiceImages() ([]string, error) {
	return queryStrings(s, `select distinct image from services where image <> ''`)
}

func (s *Store) GetGithubServiceResourceNames() ([]string, error) {
	return queryStrings(s, `select g.kubernetes_name from github_services g`)
}

func queryStrings(s *Store, sql string) ([]string, error) {
	rows, _ := s.db.Query(ctx(), sql)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
