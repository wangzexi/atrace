package view

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// record is one version of a record, as the core stored it.
type record struct {
	kind       string
	fields     map[string]any
	receivedAt int64
}

func decode(kind, body string, at int64) (*record, error) {
	var m map[string]any
	d := json.NewDecoder(stringReader(body))
	d.UseNumber()
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	return &record{kind: kind, fields: m, receivedAt: at}, nil
}

// empty is a record whose content is gone: only type, source and id.
func (r *record) empty() bool { return len(r.fields) == 3 }

func (r *record) text(k string) string {
	s, _ := r.fields[k].(string)
	return s
}

// latest is the version that reads now; nil if the core has no such record.
func (v *View) latest(source, id string) (*record, error) {
	var kind, body string
	var at int64
	err := v.cdb.QueryRow(`SELECT r.type, x.body, x.received_at FROM record r JOIN version x ON x.record = r.n
		WHERE r.source = ? AND r.id = ? ORDER BY x.n DESC LIMIT 1`, source, id).Scan(&kind, &body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decode(kind, body, at)
}

// versions are all of them, oldest first.
func (v *View) versions(source, id string) ([]*record, error) {
	rows, err := v.cdb.Query(`SELECT r.type, x.body, x.received_at FROM record r JOIN version x ON x.record = r.n
		WHERE r.source = ? AND r.id = ? ORDER BY x.n`, source, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*record
	for rows.Next() {
		var kind, body string
		var at int64
		if err := rows.Scan(&kind, &body, &at); err != nil {
			return nil, err
		}
		r, err := decode(kind, body, at)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// entry is what the cache knows of a record: enough to find it, not to show it.
type entry struct {
	source, id, kind string
	rec              int64
	author, session  string
	ref              string
	ts               *int64
	firstAt          int64
	gone             bool
}

// when is the time a record is placed at on the timeline: when it happened, else when it first arrived.
func (e *entry) when() int64 {
	if e.ts != nil {
		return *e.ts
	}
	return e.firstAt
}

const entryColumns = `source, id, kind, rec, COALESCE(author, ''), COALESCE(session, ''), COALESCE(ref, ''), ts, first_at, gone`

type scanner interface{ Scan(...any) error }

func scanEntry(r scanner) (*entry, error) {
	e := &entry{}
	var gone int
	err := r.Scan(&e.source, &e.id, &e.kind, &e.rec, &e.author, &e.session, &e.ref, &e.ts, &e.firstAt, &gone)
	e.gone = gone == 1
	return e, err
}

func (v *View) entryOf(source, id string) (*entry, error) {
	e, err := scanEntry(v.vdb.QueryRow(`SELECT `+entryColumns+` FROM cache_entry WHERE source = ? AND id = ?`, source, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return e, err
}

func (v *View) entries(query string, args ...any) ([]*entry, error) {
	rows, err := v.vdb.Query(`SELECT `+entryColumns+` FROM cache_entry `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// day is the archive's day of a time: it starts at midnight in UTC+8.
func day(ms int64) string {
	return time.UnixMilli(ms).In(time.FixedZone("CST", 8*3600)).Format("20060102")
}
