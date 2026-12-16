package store

import (
	"context"
	"database/sql"
	"strings"
)

type Container struct {
	ID           int64   `json:"id"`
	Source       string  `json:"source"`
	NativeID     string  `json:"native_id"`
	Kind         string  `json:"kind"`
	Title        string  `json:"title"`
	HeadNativeID *string `json:"head_native_id,omitempty"`
	CreatedAt    int64   `json:"created_at"`
	UpdatedAt    int64   `json:"updated_at"`
}

func containerFilter(scope string) (string, []any, error) {
	if scope == "admin" {
		return "1", nil, nil
	}
	if scope == "read:feed" {
		return "c.kind='feed'", nil, nil
	}
	if strings.HasPrefix(scope, "read:source:") && len(scope) > len("read:source:") {
		return "c.source=?", []any{strings.TrimPrefix(scope, "read:source:")}, nil
	}
	return "", nil, ErrForbidden
}
func scanContainer(r interface{ Scan(...any) error }) (Container, error) {
	var c Container
	e := r.Scan(&c.ID, &c.Source, &c.NativeID, &c.Kind, &c.Title, &c.HeadNativeID, &c.CreatedAt, &c.UpdatedAt)
	return c, e
}

const containerCols = `c.id,c.source,c.native_id,c.kind,c.title,c.head_native_id,c.created_at,c.updated_at`

func sessionKind(kind string) string {
	if kind == "ai" {
		return "session"
	}
	return kind
}

func (s *Store) ListContainers(ctx context.Context, scope, kindFilter string, limit int) ([]Container, error) {
	f, a, e := containerFilter(scope)
	if e != nil {
		return nil, e
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT ` + containerCols + ` FROM container c WHERE ` + f
	if kindFilter != "" {
		q += ` AND c.kind=?`
		a = append(a, sessionKind(kindFilter))
	}
	q += ` ORDER BY c.updated_at DESC,c.id DESC LIMIT ?`
	a = append(a, limit)
	rows, e := s.reader.QueryContext(ctx, q, a...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Container{}
	for rows.Next() {
		c, e := scanContainer(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func readEntries(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, c Container, all bool) ([]Entry, error) {
	rows, e := q.QueryContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.container_id=? ORDER BY e.ts,e.seq,e.id`, c.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	allEntries := []Entry{}
	byID := map[string]Entry{}
	for rows.Next() {
		x, e := scanEntry(rows)
		if e != nil {
			return nil, e
		}
		allEntries = append(allEntries, x)
		byID[x.NativeID] = x
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	out := []Entry{}
	if !all && c.HeadNativeID != nil && *c.HeadNativeID != "" {
		seen := map[string]bool{}
		id := *c.HeadNativeID
		for id != "" && !seen[id] {
			seen[id] = true
			x, ok := byID[id]
			if !ok {
				break
			}
			if x.State != "deleted" {
				out = append(out, x)
			}
			if x.RefNativeID == nil {
				break
			}
			id = *x.RefNativeID
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		return out, nil
	}
	for _, x := range allEntries {
		if x.State != "deleted" {
			out = append(out, x)
		}
	}
	return out, nil
}
func (s *Store) ReadContainerEntries(ctx context.Context, scope string, id int64, allBranches bool) ([]Entry, error) {
	f, a, e := containerFilter(scope)
	if e != nil {
		return nil, e
	}
	a = append(a, id)
	c, e := scanContainer(s.reader.QueryRowContext(ctx, `SELECT `+containerCols+` FROM container c WHERE `+f+` AND c.id=?`, a...))
	if e == sql.ErrNoRows {
		return nil, ErrForbidden
	}
	if e != nil {
		return nil, e
	}
	return readEntries(ctx, s.reader, c, allBranches)
}

func (s *Store) CanReadBlob(ctx context.Context, scope, hash string) (string, bool) {
	f, a, e := scopeFilter(scope)
	if e != nil {
		return "", false
	}
	a = append(a, hash)
	var mime string
	e = s.reader.QueryRowContext(ctx, `SELECT eb.mime FROM entry_blob eb JOIN entry e ON e.id=eb.entry_id JOIN container c ON c.id=e.container_id WHERE e.state<>'deleted' AND `+f+` AND eb.sha256=? LIMIT 1`, a...).Scan(&mime)
	return mime, e == nil
}
