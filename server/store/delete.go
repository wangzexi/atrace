package store

import (
	"context"
	"database/sql"
	"os"
)

func (s *Store) eraseEntry(ctx context.Context, tx *sql.Tx, id int64, hashes map[string]bool) error {
	rows, e := tx.QueryContext(ctx, `SELECT sha256 FROM entry_blob WHERE entry_id=?1 AND sha256 IS NOT NULL UNION SELECT sha256 FROM entry_revision_blob WHERE entry_id=?1 AND sha256 IS NOT NULL`, id)
	if e != nil {
		return e
	}
	for rows.Next() {
		var h string
		if e = rows.Scan(&h); e != nil {
			rows.Close()
			return e
		}
		hashes[h] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM publication WHERE entry_id=?`, id); e != nil {
		return e
	}
	for _, q := range []string{`UPDATE entry SET state='deleted',text='',attrs=NULL WHERE id=?`, `DELETE FROM entry_revision WHERE entry_id=?`, `DELETE FROM entry_blob WHERE entry_id=?`, `DELETE FROM entry_fts WHERE rowid=?`} {
		if _, e = tx.ExecContext(ctx, q, id); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) delete(ctx context.Context, id int64, container bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.writer.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	ids := []int64{}
	if container {
		var exists int
		if e = tx.QueryRowContext(ctx, `SELECT 1 FROM container WHERE id=?`, id).Scan(&exists); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE container SET title='',meta=NULL WHERE id=?`, id); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `DELETE FROM publication WHERE container_id=?`, id); e != nil {
			return e
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM entry WHERE container_id=?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var x int64
			if e = rows.Scan(&x); e != nil {
				rows.Close()
				return e
			}
			ids = append(ids, x)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	} else {
		var exists int
		if e = tx.QueryRowContext(ctx, `SELECT 1 FROM entry WHERE id=?`, id).Scan(&exists); e != nil {
			return e
		}
		ids = append(ids, id)
	}
	hashes := map[string]bool{}
	for _, x := range ids {
		if e = s.eraseEntry(ctx, tx, x, hashes); e != nil {
			return e
		}
	}
	for h := range hashes {
		n, e := blobUses(ctx, tx, h)
		if e != nil {
			return e
		}
		if n == 0 {
			if _, e = tx.ExecContext(ctx, `DELETE FROM blob WHERE sha256=?`, h); e != nil {
				return e
			}
			p, err := s.blobPath(h)
			if err != nil {
				return err
			}
			if e = os.Remove(p); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	var busy, log, checkpointed int
	if e = s.writer.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &checkpointed); e != nil {
		return e
	}
	if busy != 0 {
		return sql.ErrConnDone
	}
	return nil
}

// DeleteEntry erases an entry. It refuses (*DependentsError) while public entries point at it, unless confirmed.
func (s *Store) DeleteEntry(ctx context.Context, id int64, confirm bool) error {
	if e := s.checkDependents(ctx, id, confirm); e != nil {
		return e
	}
	return s.delete(ctx, id, false)
}
func (s *Store) DeleteContainer(ctx context.Context, id int64) error { return s.delete(ctx, id, true) }
