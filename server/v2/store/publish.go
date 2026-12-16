package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"regexp"
	"time"
)

type PublicBlob struct {
	SHA256 string `json:"sha256"`
	Name   string `json:"name,omitempty"`
	MIME   string `json:"mime,omitempty"`
	Kind   string `json:"kind"`
}
type Publication struct {
	Ref         string  `json:"ref"`
	Alias       *string `json:"alias,omitempty"`
	PublishedAt int64   `json:"published_at"`
	// Also lists the entries that were published along with it (what a comment, repost, quote, like or bookmark points at).
	Also []int64 `json:"also,omitempty"`
}

var aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (s *Store) publish(ctx context.Context, id int64, alias string, container bool) (Publication, error) {
	var out Publication
	if alias != "" && (!aliasPattern.MatchString(alias) || alias == "p" || alias == "media" || alias == "index.html" || alias == "index.json") {
		return out, fmt.Errorf("invalid alias")
	}
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		if container {
			c, e := scanContainer(tx.QueryRowContext(ctx, `SELECT `+containerCols+` FROM container c WHERE c.id=?`, id))
			if e != nil {
				return e
			}
			if c.Kind == "feed" {
				return fmt.Errorf("cannot publish feed container")
			}
		} else if _, e := scanEntry(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.id=? AND e.state<>'deleted'`, id)); e != nil {
			return e
		}
		var bytes [6]byte
		if _, e := rand.Read(bytes[:]); e != nil {
			return e
		}
		const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
		ref := make([]byte, 8)
		for i := 0; i < 8; i++ {
			bit := i * 6
			v := uint16(bytes[bit/8]) << 8
			if bit/8+1 < len(bytes) {
				v |= uint16(bytes[bit/8+1])
			}
			ref[i] = alphabet[(v>>uint(10-bit%8))&63]
		}
		out = Publication{Ref: string(ref), PublishedAt: time.Now().UnixMilli()}
		if alias != "" {
			out.Alias = &alias
		}
		var entryID, containerID any
		if container {
			containerID = id
		} else {
			entryID = id
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO publication(ref,entry_id,container_id,alias,published_at) VALUES(?,?,?,?,?)`, out.Ref, entryID, containerID, nullable(alias), out.PublishedAt)
		return e
	})
	return out, err
}

// PublishEntryAlone marks one entry public and nothing else (the importer restores exactly what was public).
func (s *Store) PublishEntryAlone(ctx context.Context, id int64, alias string) (Publication, error) {
	return s.publish(ctx, id, alias, false)
}

// PublishEntry makes an entry public. A comment, repost or quote points at another post, and a visitor would
// read it as an answer to nothing, so the post it points at is published too, and the one that post points
// at, and so on. Unpublishing does not cascade.
func (s *Store) PublishEntry(ctx context.Context, id int64, alias string) (Publication, error) {
	out, err := s.PublishEntryAlone(ctx, id, alias)
	if err != nil {
		return out, err
	}
	for {
		from, e := scanEntry(s.reader.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.id=?`, id))
		if e != nil {
			return out, e
		}
		target, e := s.WebTarget(ctx, &from)
		if e != nil {
			return out, e
		}
		if target == nil {
			break
		}
		if ref, _, e := s.WebPublication(ctx, "entry", target.ID); e != nil {
			return out, e
		} else if ref != "" {
			break
		}
		if _, e = s.publish(ctx, target.ID, "", false); e != nil {
			return out, e
		}
		out.Also = append(out.Also, target.ID)
		id = target.ID
	}
	return out, nil
}
func (s *Store) PublishContainer(ctx context.Context, id int64, alias string) (Publication, error) {
	return s.publish(ctx, id, alias, true)
}

// Unpublish takes a publication away. It refuses (*DependentsError) while public entries point at the entry,
// unless confirmed: they would be left answering nothing.
func (s *Store) Unpublish(ctx context.Context, ref string, confirm bool) error {
	var entry sql.NullInt64
	if e := s.reader.QueryRowContext(ctx, `SELECT entry_id FROM publication WHERE ref=?`, ref).Scan(&entry); e != nil {
		return e
	}
	if entry.Valid {
		if e := s.checkDependents(ctx, entry.Int64, confirm); e != nil {
			return e
		}
	}
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		r, e := tx.ExecContext(ctx, `DELETE FROM publication WHERE ref=?`, ref)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e == nil && n == 0 {
			return sql.ErrNoRows
		}
		return e
	})
}
func (s *Store) ListPublications(ctx context.Context) ([]Publication, error) {
	rows, e := s.reader.QueryContext(ctx, `SELECT ref,alias,published_at FROM publication ORDER BY published_at DESC,id DESC`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Publication{}
	for rows.Next() {
		var p Publication
		if e = rows.Scan(&p.Ref, &p.Alias, &p.PublishedAt); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// IsPublicBlob reports whether a visitor may read the blob: it is attached to a published entry, or to an entry
// of a published conversation, and is not a draft.
func (s *Store) IsPublicBlob(ctx context.Context, hash string) bool {
	var n int
	err := s.reader.QueryRowContext(ctx, `SELECT count(*) FROM entry_blob b JOIN entry e ON e.id=b.entry_id WHERE b.sha256=? AND b.kind<>'draft' AND e.state<>'deleted' AND (e.id IN (SELECT entry_id FROM publication WHERE entry_id IS NOT NULL) OR e.container_id IN (SELECT container_id FROM publication WHERE container_id IS NOT NULL))`, hash).Scan(&n)
	return err == nil && n > 0
}

// DependentsError says that public entries point at the entry (comments, reposts, quotes, likes, bookmarks):
// taking it away leaves them answering nothing.
type DependentsError struct {
	Count int `json:"count"`
}

func (e *DependentsError) Error() string {
	return fmt.Sprintf("%d public entries point at this one", e.Count)
}

// checkDependents returns a *DependentsError when public entries point at the entry and the caller has not confirmed.
func (s *Store) checkDependents(ctx context.Context, id int64, confirm bool) error {
	if confirm {
		return nil
	}
	var n int
	err := s.reader.QueryRowContext(ctx, `SELECT count(*) FROM entry t JOIN entry d ON d.source=t.source AND d.ref_native_id=t.native_id WHERE t.id=? AND d.state<>'deleted' AND d.id IN (SELECT entry_id FROM publication WHERE entry_id IS NOT NULL)`, id).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return &DependentsError{Count: n}
	}
	return nil
}
