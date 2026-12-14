package store

import (
	"context"
	"strings"
	"unicode"
)

// Entry is a stored archive item. IDs are private to the archive.
type Entry struct {
	ID          int64   `json:"id"`
	Source      string  `json:"source"`
	NativeID    string  `json:"native_id"`
	ContainerID int64   `json:"container_id"`
	Kind        string  `json:"kind"`
	ActorID     int64   `json:"actor_id"`
	RefNativeID *string `json:"ref_native_id,omitempty"`
	TS          int64   `json:"ts"`
	Seq         int64   `json:"seq"`
	Text        string  `json:"text"`
	Attrs       *string `json:"attrs,omitempty"`
	State       string  `json:"state"`
	ObservedAt  int64   `json:"observed_at"`
}

func isCJK(r rune) bool { return unicode.Is(unicode.Han, r) }

// tokenize produces adjacent Han bigrams and preserves punctuation boundaries.
func tokenize(s string) []string {
	r := []rune(s)
	var tokens []string
	for i := 0; i < len(r); {
		if isCJK(r[i]) {
			j := i + 1
			for j < len(r) && isCJK(r[j]) {
				j++
			}
			if j-i == 1 {
				tokens = append(tokens, string(r[i]))
			} else {
				for k := i; k < j-1; k++ {
					tokens = append(tokens, string(r[k:k+2]))
				}
			}
			i = j
			continue
		}
		if unicode.IsLetter(r[i]) || unicode.IsNumber(r[i]) {
			j := i + 1
			for j < len(r) && !isCJK(r[j]) && (unicode.IsLetter(r[j]) || unicode.IsNumber(r[j]) || unicode.IsMark(r[j])) {
				j++
			}
			tokens = append(tokens, string(r[i:j]))
			i = j
			continue
		}
		if unicode.IsPunct(r[i]) || unicode.IsSymbol(r[i]) || r[i] == '\n' || r[i] == '\r' {
			tokens = append(tokens, "\uE000")
		}
		i++
	}
	return tokens
}

func scopeFilter(scope string) (string, []any, error) {
	if scope == "admin" {
		return "1", nil, nil
	}
	if scope == "read:feed" {
		return "c.kind = 'feed'", nil, nil
	}
	const prefix = "read:source:"
	if strings.HasPrefix(scope, prefix) && len(scope) > len(prefix) {
		return "e.source = ?", []any{strings.TrimPrefix(scope, prefix)}, nil
	}
	return "", nil, ErrForbidden
}

func scanEntry(rows interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	err := rows.Scan(&e.ID, &e.Source, &e.NativeID, &e.ContainerID, &e.Kind, &e.ActorID, &e.RefNativeID, &e.TS, &e.Seq, &e.Text, &e.Attrs, &e.State, &e.ObservedAt)
	return e, err
}

const entryColumns = `e.id,e.source,e.native_id,e.container_id,e.kind,e.actor_id,e.ref_native_id,e.ts,e.seq,e.text,e.attrs,e.state,e.observed_at`

// Search applies the scope filter in the same SQL statement as the search.
func (s *Store) Search(ctx context.Context, scope, query string, limit int) ([]Entry, error) {
	filter, args, err := scopeFilter(scope)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	tokens := tokenize(query)
	if len(tokens) == 0 {
		return []Entry{}, nil
	}
	var sqlText string
	runes := []rune(query)
	if len(runes) == 1 && isCJK(runes[0]) {
		sqlText = `SELECT ` + entryColumns + ` FROM entry e JOIN container c ON c.id=e.container_id WHERE e.state <> 'deleted' AND ` + filter + ` AND instr(e.text,?)>0 ORDER BY e.ts DESC,e.id DESC LIMIT ?`
		args = append(args, query, limit)
	} else {
		sqlText = `SELECT ` + entryColumns + ` FROM entry e JOIN container c ON c.id=e.container_id JOIN entry_fts f ON f.rowid=e.id WHERE e.state <> 'deleted' AND ` + filter + ` AND entry_fts MATCH ? ORDER BY e.ts DESC,e.id DESC LIMIT ?`
		args = append(args, `"`+strings.ReplaceAll(strings.Join(tokens, " "), `"`, `""`)+`"`, limit)
	}
	rows, err := s.reader.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
