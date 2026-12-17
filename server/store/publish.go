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
	SHA256      string `json:"sha256"`
	Name        string `json:"name,omitempty"`
	MIME        string `json:"mime,omitempty"`
	Kind        string `json:"kind"`
	StillSHA256 string `json:"still_sha256,omitempty"`
	OriginalURL string `json:"original_url,omitempty"`
}
type Publication struct {
	Ref         string  `json:"ref"`
	Alias       *string `json:"alias,omitempty"`
	PublishedAt int64   `json:"published_at"`
	// Also lists the entries that were published along with it (what a comment, repost, quote, like or bookmark points at).
	Also []int64 `json:"also,omitempty"`
}

var (
	aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
	refPattern   = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	// an address that would be read as something else: an entry or a conversation by its number, a page of the site
	reservedAlias = regexp.MustCompile(`^([ce][0-9]+|d[0-9]+-[0-9]+|login|settings|index)$`)
)

// ValidAlias says whether a readable address is allowed: lower case, digits and hyphens, three to forty
// characters, and neither a name the site already uses nor one that looks like a random ref.
func ValidAlias(alias string) bool {
	return aliasPattern.MatchString(alias) && !refPattern.MatchString(alias) && !reservedAlias.MatchString(alias)
}

// newRef is a random ref: eight letters and digits, the ones an address can hold.
func newRef() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	ref := make([]byte, 0, 8)
	var b [16]byte
	for len(ref) < 8 {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		for _, c := range b {
			// 62 does not divide 256: bytes past the last multiple would favour the first names.
			if c < 248 && len(ref) < 8 {
				ref = append(ref, alphabet[int(c)%62])
			}
		}
	}
	return string(ref), nil
}

// insertPublication writes one public address inside the caller's transaction.
func insertPublication(ctx context.Context, tx *sql.Tx, id int64, ref, alias string, container bool) (Publication, error) {
	var out Publication
	if alias != "" && !ValidAlias(alias) {
		return out, fmt.Errorf("invalid alias")
	}
	if ref != "" && !refPattern.MatchString(ref) {
		return out, fmt.Errorf("invalid ref")
	}
	if container {
		c, err := scanContainer(tx.QueryRowContext(ctx, `SELECT `+containerCols+` FROM container c WHERE c.id=?`, id))
		if err != nil {
			return out, err
		}
		if c.Kind == "feed" {
			return out, fmt.Errorf("cannot publish feed container")
		}
	} else if err := tx.QueryRowContext(ctx, `SELECT id FROM entry WHERE id=? AND state<>'deleted'`, id).Scan(&id); err != nil {
		return out, err
	}
	if ref == "" {
		var err error
		if ref, err = newRef(); err != nil {
			return out, err
		}
	}
	out = Publication{Ref: ref, PublishedAt: time.Now().UnixMilli()}
	if alias != "" {
		out.Alias = &alias
	}
	var entryID, containerID any
	if container {
		containerID = id
	} else {
		entryID = id
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO publication(ref,entry_id,container_id,alias,published_at) VALUES(?,?,?,?,?)`, out.Ref, entryID, containerID, nullable(alias), out.PublishedAt)
	return out, err
}

func (s *Store) publish(ctx context.Context, id int64, ref, alias string, container bool) (Publication, error) {
	var out Publication
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = insertPublication(ctx, tx, id, ref, alias, container)
		return err
	})
	return out, err
}

// PublishEntryAs reserves an existing public address. An import reserves every address before
// publishing references, so a referenced entry keeps its original address even if it is imported later.
func (s *Store) PublishEntryAs(ctx context.Context, id int64, ref, alias string) (Publication, error) {
	return s.publish(ctx, id, ref, alias, false)
}

// publishReferenceTargets shares the available references reachable from one publication, or from
// all entry publications when root is nil. UNION visits each entry once even if references cycle.
func publishReferenceTargets(ctx context.Context, tx *sql.Tx, root *int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `
WITH RECURSIVE linked(id) AS (
  SELECT p.entry_id FROM publication p JOIN entry e ON e.id=p.entry_id
  WHERE (? IS NULL OR p.entry_id=?) AND e.state<>'deleted'
    AND NOT EXISTS (SELECT 1 FROM web_hidden h WHERE h.entry_id=e.id)
  UNION
  SELECT target.id FROM linked
  JOIN entry current ON current.id=linked.id
  JOIN entry target ON target.source=current.source AND target.native_id=current.ref_native_id
  JOIN container c ON c.id=target.container_id AND c.kind='feed'
  WHERE target.state<>'deleted' AND NOT EXISTS (SELECT 1 FROM web_hidden h WHERE h.entry_id=target.id)
)
SELECT id FROM linked
WHERE NOT EXISTS (SELECT 1 FROM publication p WHERE p.entry_id=linked.id)
ORDER BY id`, root, root)
	if err != nil {
		return nil, err
	}
	var targets []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, id := range targets {
		if _, err := insertPublication(ctx, tx, id, "", "", false); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

// PublishEntry makes an entry and the posts it points at public in the same transaction.
func (s *Store) PublishEntry(ctx context.Context, id int64, alias string) (Publication, error) {
	var out Publication
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = insertPublication(ctx, tx, id, "", alias, false)
		if err != nil {
			return err
		}
		out.Also, err = publishReferenceTargets(ctx, tx, &id)
		return err
	})
	return out, err
}

// PublishImportedReferences applies the publication rule after all imported addresses are reserved.
func (s *Store) PublishImportedReferences(ctx context.Context) (int, error) {
	var count int
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		targets, err := publishReferenceTargets(ctx, tx, nil)
		count = len(targets)
		return err
	})
	return count, err
}

func (s *Store) PublishContainer(ctx context.Context, id int64, alias string) (Publication, error) {
	return s.publish(ctx, id, "", alias, true)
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
