package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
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
type PublicEntry struct {
	Source string       `json:"source"`
	ID     int64        `json:"id"`
	Kind   string       `json:"kind"`
	TS     int64        `json:"ts"`
	Text   string       `json:"text"`
	Blobs  []PublicBlob `json:"blobs"`
}
type Snapshot struct {
	EntryIDs []int64       `json:"entry_ids"`
	Title    string        `json:"title,omitempty"`
	Entries  []PublicEntry `json:"entries"`
}
type Publication struct {
	Ref         string          `json:"ref"`
	Alias       *string         `json:"alias,omitempty"`
	Snapshot    json.RawMessage `json:"snapshot"`
	PublishedAt int64           `json:"published_at"`
}

var aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (s *Store) publish(ctx context.Context, id int64, alias string, container bool) (Publication, error) {
	var out Publication
	if alias != "" && (!aliasPattern.MatchString(alias) || alias == "p" || alias == "media" || alias == "index.html" || alias == "index.json") {
		return out, fmt.Errorf("invalid alias")
	}
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		snap := Snapshot{EntryIDs: []int64{}, Entries: []PublicEntry{}}
		var entries []Entry
		var err error
		if container {
			c, e := scanContainer(tx.QueryRowContext(ctx, `SELECT `+containerCols+` FROM container c WHERE c.id=?`, id))
			if e != nil {
				return e
			}
			if c.Kind == "feed" {
				return fmt.Errorf("cannot publish feed container")
			}
			snap.Title = c.Title
			entries, err = readEntries(ctx, tx, c, false)
		} else {
			var x Entry
			x, err = scanEntry(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.id=? AND e.state<>'deleted'`, id))
			entries = []Entry{x}
		}
		if err != nil {
			return err
		}
		for _, x := range entries {
			p := PublicEntry{Source: x.Source, ID: x.ID, Kind: x.Kind, TS: x.TS, Text: x.Text, Blobs: []PublicBlob{}}
			rows, e := tx.QueryContext(ctx, `SELECT sha256,name,mime,kind FROM entry_blob WHERE entry_id=? AND kind<>'draft' AND sha256 IS NOT NULL ORDER BY idx`, x.ID)
			if e != nil {
				return e
			}
			for rows.Next() {
				var b PublicBlob
				if e = rows.Scan(&b.SHA256, &b.Name, &b.MIME, &b.Kind); e != nil {
					rows.Close()
					return e
				}
				p.Blobs = append(p.Blobs, b)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			snap.EntryIDs = append(snap.EntryIDs, x.ID)
			snap.Entries = append(snap.Entries, p)
		}
		raw, e := json.Marshal(snap)
		if e != nil {
			return e
		}
		var bytes [6]byte
		if _, e = rand.Read(bytes[:]); e != nil {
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
		out = Publication{Ref: string(ref), Snapshot: raw, PublishedAt: time.Now().UnixMilli()}
		if alias != "" {
			out.Alias = &alias
		}
		var entryID, containerID any
		if container {
			containerID = id
		} else {
			entryID = id
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO publication(ref,entry_id,container_id,alias,snapshot_json,published_at) VALUES(?,?,?,?,?,?)`, out.Ref, entryID, containerID, nullable(alias), string(raw), out.PublishedAt)
		return e
	})
	return out, err
}
func (s *Store) PublishEntry(ctx context.Context, id int64, alias string) (Publication, error) {
	return s.publish(ctx, id, alias, false)
}
func (s *Store) PublishContainer(ctx context.Context, id int64, alias string) (Publication, error) {
	return s.publish(ctx, id, alias, true)
}
func (s *Store) Unpublish(ctx context.Context, ref string) error {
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
	rows, e := s.reader.QueryContext(ctx, `SELECT ref,alias,snapshot_json,published_at FROM publication WHERE entry_id IS NULL OR entry_id NOT IN (SELECT entry_id FROM web_hidden) ORDER BY published_at DESC,id DESC`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Publication{}
	for rows.Next() {
		var p Publication
		var raw string
		if e = rows.Scan(&p.Ref, &p.Alias, &raw, &p.PublishedAt); e != nil {
			return nil, e
		}
		p.Snapshot = json.RawMessage(raw)
		out = append(out, p)
	}
	return out, rows.Err()
}
