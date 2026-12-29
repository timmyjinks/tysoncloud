package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Store {
	return &Store{
		db: db,
	}
}

func queryOne[T any](s *Store, sql string, args ...any) (T, error) {
	rows, _ := s.db.Query(ctx(), sql, args...)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[T])
}

func queryAll[T any](s *Store, sql string, args ...any) ([]T, error) {
	rows, _ := s.db.Query(ctx(), sql, args...)
	return pgx.CollectRows(rows, pgx.RowToStructByName[T])
}

func exec(s *Store, sql string, args ...any) error {
	_, err := s.db.Exec(ctx(), sql, args...)
	return err
}

// nullable turns an empty string into null.
func nullable(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func ctx() context.Context {
	return context.Background()
}
