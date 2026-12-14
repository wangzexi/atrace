package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
)

func (s *Store) eraseEntry(ctx context.Context, tx *sql.Tx, id int64, hashes map[string]bool) error {
	rows, e := tx.QueryContext(ctx, `SELECT sha256 FROM entry_blob WHERE entry_id=? AND sha256 IS NOT NULL`, id)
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
	rows, e = tx.QueryContext(ctx, `SELECT id,entry_id,snapshot_json FROM publication WHERE EXISTS (SELECT 1 FROM json_each(snapshot_json,'$.entry_ids') WHERE value=?)`, id)
	if e != nil {
		return e
	}
	type pub struct {
		id    int64
		entry sql.NullInt64
		raw   string
	}
	var pubs []pub
	for rows.Next() {
		var p pub
		if e = rows.Scan(&p.id, &p.entry, &p.raw); e != nil {
			rows.Close()
			return e
		}
		pubs = append(pubs, p)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, p := range pubs {
		if p.entry.Valid {
			_, e = tx.ExecContext(ctx, `DELETE FROM publication WHERE id=?`, p.id)
		} else {
			var snap Snapshot
			if e = json.Unmarshal([]byte(p.raw), &snap); e != nil {
				return e
			}
			ids := []int64{}
			entries := []PublicEntry{}
			for _, v := range snap.EntryIDs {
				if v != id {
					ids = append(ids, v)
				}
			}
			for _, v := range snap.Entries {
				if v.ID != id {
					entries = append(entries, v)
				}
			}
			snap.EntryIDs = ids
			snap.Entries = entries
			var b []byte
			b, e = json.Marshal(snap)
			if e == nil {
				_, e = tx.ExecContext(ctx, `UPDATE publication SET snapshot_json=? WHERE id=?`, string(b), p.id)
			}
		}
		if e != nil {
			return e
		}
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
		var n int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM entry_blob WHERE sha256=?`, h).Scan(&n); e != nil {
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
func (s *Store) DeleteEntry(ctx context.Context, id int64) error     { return s.delete(ctx, id, false) }
func (s *Store) DeleteContainer(ctx context.Context, id int64) error { return s.delete(ctx, id, true) }
