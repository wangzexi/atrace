package store

import (
	"context"
	"database/sql"
)

// ImportPerson preserves the v1 person identity for account links.
func (s *Store) ImportPerson(ctx context.Context, id int64, name string) error {
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `INSERT INTO person(id,name) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name`, id, name)
		return e
	})
}

// EntryID resolves a source-native identity to its local ID.
func (s *Store) EntryID(ctx context.Context, source, native string) (int64, error) {
	var id int64
	e := s.reader.QueryRowContext(ctx, `SELECT id FROM entry WHERE source=? AND native_id=?`, source, native).Scan(&id)
	return id, e
}
