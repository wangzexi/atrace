package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

var ErrForbidden = errors.New("forbidden")

type MissingError struct {
	MissingContainers []string `json:"missing_containers"`
	MissingBlobs      []string `json:"missing_blobs"`
}

func (e *MissingError) Error() string { return "missing containers or blobs" }

type ConflictError struct {
	Source   string `json:"source"`
	NativeID string `json:"native_id"`
}

func (e *ConflictError) Error() string { return "entry belongs to another container" }

type PutBlob struct {
	Idx         int    `json:"idx"`
	Kind        string `json:"kind"`
	SHA256      string `json:"sha256"`
	Name        string `json:"name"`
	MIME        string `json:"mime"`
	StillSHA256 string `json:"still_sha256,omitempty"`
	OriginalURL string `json:"original_url,omitempty"`
}
type PutRecord struct {
	Raw               json.RawMessage `json:"raw,omitempty"`
	Type              string          `json:"type"`
	Source            string          `json:"source"`
	NativeID          string          `json:"native_id"`
	Kind              string          `json:"kind"`
	Name              string          `json:"name"`
	IsSelf            bool            `json:"is_self"`
	PersonID          *int64          `json:"person_id"`
	Title             string          `json:"title"`
	HeadNativeID      string          `json:"head_native_id"`
	Meta              json.RawMessage `json:"meta"`
	CreatedAt         int64           `json:"created_at"`
	UpdatedAt         int64           `json:"updated_at"`
	ContainerNativeID string          `json:"container_native_id"`
	ActorNativeID     string          `json:"actor_native_id"`
	RefNativeID       string          `json:"ref_native_id"`
	TS                int64           `json:"ts"`
	Seq               int64           `json:"seq"`
	Text              string          `json:"text"`
	Attrs             json.RawMessage `json:"attrs"`
	State             string          `json:"state"`
	ObservedAt        int64           `json:"observed_at"`
	Blobs             []PutBlob       `json:"blobs"`
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func cleanJSON(b json.RawMessage) (any, error) {
	if len(b) == 0 || string(b) == "null" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	var clean func(any) any
	clean = func(x any) any {
		switch v := x.(type) {
		case string:
			return strings.ReplaceAll(v, "\x00", "")
		case []any:
			for i := range v {
				v[i] = clean(v[i])
			}
		case map[string]any:
			m := map[string]any{}
			for k, w := range v {
				m[strings.ReplaceAll(k, "\x00", "")] = clean(w)
			}
			return m
		}
		return x
	}
	b, err := json.Marshal(clean(v))
	return string(b), err
}
func (s *Store) PutBatch(ctx context.Context, scope string, records []PutRecord) error {
	if scope != "admin" && !(strings.HasPrefix(scope, "write:") && len(scope) > len("write:")) {
		return ErrForbidden
	}
	for i := range records {
		r := &records[i]
		validationRecord := *r
		validationRecord.Raw = nil
		raw, err := json.Marshal(validationRecord)
		if err != nil || !utf8.Valid(raw) {
			return fmt.Errorf("invalid UTF-8")
		} // Marshal replaces invalid UTF-8, so check the original strings too.
		for _, v := range []string{r.Type, r.Source, r.NativeID, r.Kind, r.Name, r.Title, r.HeadNativeID, r.ContainerNativeID, r.ActorNativeID, r.RefNativeID, r.Text, r.State} {
			if !utf8.ValidString(v) {
				return fmt.Errorf("invalid UTF-8")
			}
		}
		if !utf8.Valid(r.Attrs) || !utf8.Valid(r.Meta) {
			return fmt.Errorf("invalid UTF-8")
		}
		for _, b := range r.Blobs {
			if !utf8.ValidString(b.Kind + b.SHA256 + b.Name + b.MIME + b.StillSHA256 + b.OriginalURL) {
				return fmt.Errorf("invalid UTF-8")
			}
		}
		r.Type = strings.ReplaceAll(r.Type, "\x00", "")
		r.Source = strings.ReplaceAll(r.Source, "\x00", "")
		r.NativeID = strings.ReplaceAll(r.NativeID, "\x00", "")
		r.Kind = strings.ReplaceAll(r.Kind, "\x00", "")
		r.Name = strings.ReplaceAll(r.Name, "\x00", "")
		r.Title = strings.ReplaceAll(r.Title, "\x00", "")
		r.HeadNativeID = strings.ReplaceAll(r.HeadNativeID, "\x00", "")
		r.ContainerNativeID = strings.ReplaceAll(r.ContainerNativeID, "\x00", "")
		r.ActorNativeID = strings.ReplaceAll(r.ActorNativeID, "\x00", "")
		r.RefNativeID = strings.ReplaceAll(r.RefNativeID, "\x00", "")
		r.Text = strings.ReplaceAll(r.Text, "\x00", "")
		r.State = strings.ReplaceAll(r.State, "\x00", "")
		for j := range r.Blobs {
			b := &r.Blobs[j]
			b.Kind = strings.ReplaceAll(b.Kind, "\x00", "")
			b.SHA256 = strings.ReplaceAll(b.SHA256, "\x00", "")
			b.Name = strings.ReplaceAll(b.Name, "\x00", "")
			b.MIME = strings.ReplaceAll(b.MIME, "\x00", "")
			b.StillSHA256 = strings.ReplaceAll(b.StillSHA256, "\x00", "")
			b.OriginalURL = strings.ReplaceAll(b.OriginalURL, "\x00", "")
		}
		if r.Source == "" || r.NativeID == "" {
			return fmt.Errorf("source and native_id required")
		}
		if !CanWrite(scope, r.Source) {
			return ErrForbidden
		}
	}
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		// Containers and accounts may appear anywhere in the batch.
		for _, r := range records {
			switch r.Type {
			case "account":
				_, err := tx.ExecContext(ctx, `INSERT INTO account(source,native_id,name,is_self,person_id) VALUES(?,?,?,?,?) ON CONFLICT(source,native_id) DO UPDATE SET name=excluded.name,is_self=excluded.is_self,person_id=COALESCE(excluded.person_id,account.person_id)`, r.Source, r.NativeID, r.Name, r.IsSelf, r.PersonID)
				if err != nil {
					return err
				}
			case "container":
				meta, err := cleanJSON(r.Meta)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `INSERT INTO container(source,native_id,kind,title,head_native_id,meta,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(source,native_id) DO UPDATE SET kind=excluded.kind,title=excluded.title,head_native_id=excluded.head_native_id,meta=excluded.meta,updated_at=max(container.updated_at,excluded.updated_at)`, r.Source, r.NativeID, r.Kind, r.Title, nullable(r.HeadNativeID), meta, r.CreatedAt, r.UpdatedAt)
				if err != nil {
					return err
				}
			case "entry":
			default:
				return fmt.Errorf("unknown record type %q", r.Type)
			}
		}
		missing := &MissingError{MissingContainers: []string{}, MissingBlobs: []string{}}
		mc := map[string]bool{}
		mb := map[string]bool{}
		for _, r := range records {
			if r.Type != "entry" {
				continue
			}
			var existingState string
			err := tx.QueryRowContext(ctx, `SELECT state FROM entry WHERE source=? AND native_id=?`, r.Source, r.NativeID).Scan(&existingState)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			if existingState == "deleted" {
				continue
			}
			var id int64
			err = tx.QueryRowContext(ctx, `SELECT id FROM container WHERE source=? AND native_id=?`, r.Source, r.ContainerNativeID).Scan(&id)
			if err == sql.ErrNoRows {
				k := r.Source + ":" + r.ContainerNativeID
				if !mc[k] {
					missing.MissingContainers = append(missing.MissingContainers, k)
					mc[k] = true
				}
			} else if err != nil {
				return err
			}
			for _, b := range r.Blobs {
				if b.SHA256 == "" {
					continue
				}
				var n int
				if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM blob WHERE sha256=?`, b.SHA256).Scan(&n); err != nil {
					return err
				}
				if n == 0 && !mb[b.SHA256] {
					missing.MissingBlobs = append(missing.MissingBlobs, b.SHA256)
					mb[b.SHA256] = true
				}
			}
		}
		if len(missing.MissingContainers)+len(missing.MissingBlobs) > 0 {
			return missing
		}
		for _, r := range records {
			if r.Type != "entry" {
				continue
			}
			var cid, aid, id, oldcid, obs, oldts int64
			var oldtext, state string
			var oldattrs sql.NullString
			err := tx.QueryRowContext(ctx, `SELECT id,container_id,text,attrs,state,observed_at,ts FROM entry WHERE source=? AND native_id=?`, r.Source, r.NativeID).Scan(&id, &oldcid, &oldtext, &oldattrs, &state, &obs, &oldts)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			exists := err == nil
			if exists && state == "deleted" {
				continue
			}
			if err := tx.QueryRowContext(ctx, `SELECT id FROM container WHERE source=? AND native_id=?`, r.Source, r.ContainerNativeID).Scan(&cid); err != nil {
				return err
			}
			if exists && oldcid != cid {
				return &ConflictError{r.Source, r.NativeID}
			}
			if exists && r.ObservedAt < obs {
				continue
			}
			if r.ActorNativeID == "" {
				return fmt.Errorf("actor_native_id required")
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO account(source,native_id) VALUES(?,?) ON CONFLICT DO NOTHING`, r.Source, r.ActorNativeID); err != nil {
				return err
			}
			if err = tx.QueryRowContext(ctx, `SELECT id FROM account WHERE source=? AND native_id=?`, r.Source, r.ActorNativeID).Scan(&aid); err != nil {
				return err
			}
			attrs, err := cleanJSON(r.Attrs)
			if err != nil {
				return err
			}
			// A record is a snapshot of the entry. The time is the exception: a source that does not know
			// when (a like has no time of its own) never erases a time that is known.
			if exists && r.TS == 0 {
				r.TS = oldts
			}
			if r.State == "" {
				r.State = "live"
			}
			if r.State == "deleted" {
				return fmt.Errorf("use delete to erase entries")
			}
			blobs := slices.SortedFunc(slices.Values(r.Blobs), func(x, y PutBlob) int { return x.Idx - y.Idx })
			replaceBlobs := !exists
			if exists {
				var a any
				if oldattrs.Valid {
					a = oldattrs.String
				}
				oldBlobs, err := entryBlobs(ctx, tx, id)
				if err != nil {
					return err
				}
				replaceBlobs = !slices.Equal(oldBlobs, blobs)
				if replaceBlobs || oldtext != r.Text || a != attrs {
					if err = saveRevision(ctx, tx, id, oldtext, a, obs); err != nil {
						return err
					}
				}
				_, err = tx.ExecContext(ctx, `UPDATE entry SET kind=?,actor_id=?,ref_native_id=?,ts=?,seq=?,text=?,attrs=?,state=?,observed_at=? WHERE id=?`, r.Kind, aid, nullable(r.RefNativeID), r.TS, r.Seq, r.Text, attrs, r.State, r.ObservedAt, id)
			} else {
				res, e := tx.ExecContext(ctx, `INSERT INTO entry(source,native_id,container_id,kind,actor_id,ref_native_id,ts,seq,text,attrs,state,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.Source, r.NativeID, cid, r.Kind, aid, nullable(r.RefNativeID), r.TS, r.Seq, r.Text, attrs, r.State, r.ObservedAt)
				err = e
				if err == nil {
					id, err = res.LastInsertId()
				}
			}
			if err != nil {
				return err
			}
			if replaceBlobs {
				if _, err = tx.ExecContext(ctx, `DELETE FROM entry_blob WHERE entry_id=?`, id); err != nil {
					return err
				}
				for _, b := range blobs {
					if _, err = tx.ExecContext(ctx, `INSERT INTO entry_blob(entry_id,idx,kind,sha256,name,mime,still_sha256,original_url) VALUES(?,?,?,?,?,?,?,?)`, id, b.Idx, b.Kind, nullable(b.SHA256), b.Name, b.MIME, nullable(b.StillSHA256), b.OriginalURL); err != nil {
						return err
					}
				}
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM entry_fts WHERE rowid=?`, id); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO entry_fts(rowid,tokens) VALUES(?,?)`, id, strings.Join(tokenize(r.Text), " ")); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE container SET updated_at=max(updated_at,?) WHERE id=?`, r.TS, cid); err != nil {
				return err
			}
		}
		return nil
	})
}

// entryBlobs lists an entry's attachments by idx.
func entryBlobs(ctx context.Context, tx *sql.Tx, id int64) ([]PutBlob, error) {
	rows, err := tx.QueryContext(ctx, `SELECT idx,kind,COALESCE(sha256,''),name,mime,COALESCE(still_sha256,''),original_url FROM entry_blob WHERE entry_id=? ORDER BY idx`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var blobs []PutBlob
	for rows.Next() {
		var b PutBlob
		if err = rows.Scan(&b.Idx, &b.Kind, &b.SHA256, &b.Name, &b.MIME, &b.StillSHA256, &b.OriginalURL); err != nil {
			return nil, err
		}
		blobs = append(blobs, b)
	}
	return blobs, rows.Err()
}

// saveRevision keeps the entry as it is now, attachments included.
func saveRevision(ctx context.Context, tx *sql.Tx, id int64, text string, attrs any, observedAt int64) error {
	var rev int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO entry_revision(entry_id,rev,text,attrs,observed_at) VALUES(?,(SELECT COALESCE(max(rev),0)+1 FROM entry_revision WHERE entry_id=?),?,?,?) RETURNING rev`, id, id, text, attrs, observedAt).Scan(&rev); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO entry_revision_blob(entry_id,rev,idx,kind,sha256,name,mime,still_sha256,original_url) SELECT entry_id,?,idx,kind,sha256,name,mime,still_sha256,original_url FROM entry_blob WHERE entry_id=?`, rev, id)
	return err
}
