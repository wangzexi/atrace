package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type WebAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type WebPerson struct {
	ID       int64        `json:"id"`
	Name     string       `json:"name"`
	Owner    bool         `json:"owner"`
	Accounts []WebAccount `json:"accounts"`
}

func (s *Store) WebPeople(ctx context.Context) ([]WebPerson, []WebAccount, error) {
	rows, e := s.reader.QueryContext(ctx, `SELECT p.id,p.name,EXISTS(SELECT 1 FROM account a WHERE a.person_id=p.id AND a.is_self=1) FROM person p LEFT JOIN person_order po ON po.person_id=p.id ORDER BY 3 DESC,COALESCE(po.position,9223372036854775807),p.id`)
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	people := []WebPerson{}
	for rows.Next() {
		var p WebPerson
		if e = rows.Scan(&p.ID, &p.Name, &p.Owner); e != nil {
			return nil, nil, e
		}
		p.Accounts = []WebAccount{}
		people = append(people, p)
	}
	if e = rows.Err(); e != nil {
		return nil, nil, e
	}
	rows.Close()
	rows, e = s.reader.QueryContext(ctx, `SELECT source,native_id,name,COALESCE(person_id,0) FROM account ORDER BY id`)
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	offered := []WebAccount{}
	for rows.Next() {
		var source, native, name string
		var id int64
		if e = rows.Scan(&source, &native, &name, &id); e != nil {
			return nil, nil, e
		}
		a := WebAccount{source + ":" + native, name}
		if a.Name == "" {
			a.Name = native
		}
		if id == 0 {
			offered = append(offered, a)
		} else {
			for i := range people {
				if people[i].ID == id {
					people[i].Accounts = append(people[i].Accounts, a)
					break
				}
			}
		}
	}
	return people, offered, rows.Err()
}
func (s *Store) WebSavePerson(ctx context.Context, id int64, name string, accounts []string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("name required")
	}
	err := s.withWrite(ctx, func(tx *sql.Tx) error {
		if id == 0 {
			r, e := tx.ExecContext(ctx, `INSERT INTO person(name) VALUES(?)`, name)
			if e != nil {
				return e
			}
			id, e = r.LastInsertId()
			if e != nil {
				return e
			}
		} else {
			r, e := tx.ExecContext(ctx, `UPDATE person SET name=? WHERE id=?`, name, id)
			if e != nil {
				return e
			}
			n, _ := r.RowsAffected()
			if n == 0 {
				return sql.ErrNoRows
			}
		}
		if _, e := tx.ExecContext(ctx, `UPDATE account SET person_id=NULL WHERE person_id=?`, id); e != nil {
			return e
		}
		for _, a := range accounts {
			parts := strings.SplitN(a, ":", 2)
			if len(parts) != 2 {
				return fmt.Errorf("invalid account")
			}
			r, e := tx.ExecContext(ctx, `UPDATE account SET person_id=? WHERE source=? AND native_id=?`, id, parts[0], parts[1])
			if e != nil {
				return e
			}
			n, _ := r.RowsAffected()
			if n == 0 {
				return fmt.Errorf("unknown account")
			}
		}
		return nil
	})
	return id, err
}
func (s *Store) WebDeletePerson(ctx context.Context, id int64) error {
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		r, e := tx.ExecContext(ctx, `DELETE FROM person WHERE id=?`, id)
		if e != nil {
			return e
		}
		n, _ := r.RowsAffected()
		if n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
}
func (s *Store) WebPersonOf(ctx context.Context, account string) (int64, error) {
	p := strings.SplitN(account, ":", 2)
	if len(p) != 2 {
		return 0, nil
	}
	var id int64
	e := s.reader.QueryRowContext(ctx, `SELECT COALESCE(person_id,0) FROM account WHERE source=? AND native_id=?`, p[0], p[1]).Scan(&id)
	if e == sql.ErrNoRows {
		return 0, nil
	}
	return id, e
}
func (s *Store) WebActor(ctx context.Context, id int64) (name, account string, self bool, person int64, err error) {
	var source, native string
	err = s.reader.QueryRowContext(ctx, `SELECT a.source,a.native_id,COALESCE(NULLIF(p.name,''),NULLIF(a.name,''),a.native_id),a.is_self,COALESCE(a.person_id,0) FROM account a LEFT JOIN person p ON p.id=a.person_id WHERE a.id=?`, id).Scan(&source, &native, &name, &self, &person)
	account = source + ":" + native
	return
}
func (s *Store) WebPublication(ctx context.Context, typ string, id int64) (ref, alias string, err error) {
	col := "entry_id"
	if typ == "container" {
		col = "container_id"
	}
	err = s.reader.QueryRowContext(ctx, `SELECT ref,COALESCE(alias,'') FROM publication WHERE `+col+`=?`, id).Scan(&ref, &alias)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}
func (s *Store) WebResolve(ctx context.Context, ref string) (typ string, id int64, err error) {
	err = s.reader.QueryRowContext(ctx, `SELECT CASE WHEN entry_id IS NULL THEN 'container' ELSE 'entry' END,COALESCE(entry_id,container_id) FROM publication WHERE ref=? OR alias=?`, ref, ref).Scan(&typ, &id)
	return
}
func (s *Store) WebAlias(ctx context.Context, ref, alias string) error {
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE publication SET alias=? WHERE ref=?`, nullable(alias), ref)
		return e
	})
}

type WebPublic struct {
	Ref, Alias           string
	EntryID, ContainerID int64
	Snapshot             Snapshot
	PublishedAt          int64
}

func (s *Store) WebPublications(ctx context.Context) ([]WebPublic, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT ref,COALESCE(alias,''),COALESCE(entry_id,0),COALESCE(container_id,0),snapshot_json,published_at FROM publication WHERE entry_id IS NULL OR entry_id NOT IN (SELECT entry_id FROM web_hidden) ORDER BY published_at DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebPublic{}
	for rows.Next() {
		var p WebPublic
		var snap string
		if err = rows.Scan(&p.Ref, &p.Alias, &p.EntryID, &p.ContainerID, &snap, &p.PublishedAt); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(snap), &p.Snapshot); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) WebOrderPeople(ctx context.Context, ids []int64) error {
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM person`).Scan(&n); err != nil {
			return err
		}
		if len(ids) != n {
			return fmt.Errorf("order must include every person")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM person_order`); err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `INSERT INTO person_order(person_id,position) VALUES(?,?)`, id, i); err != nil {
				return err
			}
		}
		return nil
	})
}

// WebConversation retrieves a non-feed container and its list metadata.
func (s *Store) WebConversation(ctx context.Context, id int64) (BrowserItem, error) {
	var c Container
	var x BrowserItem
	err := s.reader.QueryRowContext(ctx, `SELECT `+containerCols+`,(SELECT count(*) FROM entry e WHERE e.container_id=c.id AND e.state<>'deleted'),COALESCE((SELECT ref FROM publication p WHERE p.container_id=c.id),''),COALESCE(c.meta,'{}') FROM container c WHERE c.id=? AND c.kind<>'feed'`, id).Scan(&c.ID, &c.Source, &c.NativeID, &c.Kind, &c.Title, &c.HeadNativeID, &c.CreatedAt, &c.UpdatedAt, &x.MessageCount, &x.PublishedRef, &x.Meta)
	x.Container = &c
	return x, err
}

func (s *Store) WebDayEntries(ctx context.Context, id int64, day string, limit int) ([]Entry, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.container_id=? AND e.state<>'deleted' AND e.ts>=? AND e.ts<? ORDER BY e.ts,e.seq,e.id LIMIT ?`, id, dayStart(day), dayStart(day)+86400000, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func dayStart(day string) int64 {
	t, _ := time.ParseInLocation("2006-01-02", day, time.FixedZone("CST", 8*3600))
	return t.UnixMilli()
}

func (s *Store) WebConversations(ctx context.Context, source, query string, limit int) ([]BrowserItem, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	sqlText := `SELECT ` + containerCols + `,(SELECT count(*) FROM entry e WHERE e.container_id=c.id AND e.state<>'deleted'),COALESCE(p.ref,''),COALESCE(c.meta,'{}') FROM container c LEFT JOIN publication p ON p.container_id=c.id WHERE c.kind<>'feed'`
	args := []any{}
	if source != "" {
		sqlText += ` AND c.source=?`
		args = append(args, source)
	}
	if query != "" {
		tokens := tokenize(query)
		if len(tokens) > 0 && !(len([]rune(query)) == 1 && isCJK([]rune(query)[0])) {
			sqlText += ` AND (instr(lower(c.title),lower(?))>0 OR EXISTS (SELECT 1 FROM entry e JOIN entry_fts f ON f.rowid=e.id WHERE e.container_id=c.id AND e.state<>'deleted' AND entry_fts MATCH ?))`
			args = append(args, query, `"`+strings.ReplaceAll(strings.Join(tokens, " "), `"`, `""`)+`"`)
		} else {
			sqlText += ` AND (instr(lower(c.title),lower(?))>0 OR EXISTS (SELECT 1 FROM entry e WHERE e.container_id=c.id AND e.state<>'deleted' AND instr(lower(e.text),lower(?))>0))`
			args = append(args, query, query)
		}
	}
	sqlText += ` ORDER BY c.updated_at DESC,c.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.reader.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BrowserItem{}
	for rows.Next() {
		var c Container
		var x BrowserItem
		if err = rows.Scan(&c.ID, &c.Source, &c.NativeID, &c.Kind, &c.Title, &c.HeadNativeID, &c.CreatedAt, &c.UpdatedAt, &x.MessageCount, &x.PublishedRef, &x.Meta); err != nil {
			return nil, err
		}
		x.Container = &c
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) WebPreview(ctx context.Context, id int64) (string, error) {
	var text string
	err := s.reader.QueryRowContext(ctx, `SELECT text FROM entry WHERE container_id=? AND state<>'deleted' AND trim(text)<>'' ORDER BY ts,seq,id LIMIT 1`, id).Scan(&text)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return text, err
}

func (s *Store) WebDaySummary(ctx context.Context, id int64, day string) (count int, latest string, latestAt int64, err error) {
	start := dayStart(day)
	err = s.reader.QueryRowContext(ctx, `
 WITH messages AS (
 SELECT e.text,e.ts,e.seq,e.id FROM entry e
 WHERE e.container_id=? AND e.state<>'deleted' AND e.ts>=? AND e.ts<?
 AND e.kind<>'event' AND trim(e.text)<>''
 )
 SELECT count(*),COALESCE((SELECT text FROM messages ORDER BY ts DESC,seq DESC,id DESC LIMIT 1),''),COALESCE(max(ts),0) FROM messages`, id, start, start+86400000).Scan(&count, &latest, &latestAt)
	return count, latest, latestAt, err
}

// WebSetHidden leaves the archived entry, its attachments and its publication intact.
func (s *Store) WebSetHidden(ctx context.Context, id int64, hidden bool) error {
	return s.withWrite(ctx, func(tx *sql.Tx) error {
		if !hidden {
			_, err := tx.ExecContext(ctx, "DELETE FROM web_hidden WHERE entry_id=?", id)
			return err
		}
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT e.state FROM entry e JOIN container c ON c.id=e.container_id WHERE e.id=? AND c.kind='feed'`, id).Scan(&state); err != nil {
			return err
		}
		if state != "gone" && state != "undone" {
			return fmt.Errorf("only removed or withdrawn activities can be hidden")
		}
		_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO web_hidden(entry_id) VALUES (?)", id)
		return err
	})
}

// WebTarget resolves the original post within its source, including text beyond the browser excerpt.
func (s *Store) WebTarget(ctx context.Context, parent *Entry) (*Entry, error) {
	if parent.RefNativeID == nil {
		return nil, nil
	}
	e, err := scanEntry(s.reader.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entry e JOIN container c ON c.id=e.container_id WHERE c.kind='feed' AND e.source=? AND e.native_id=? AND e.state<>'deleted' AND e.id NOT IN (SELECT entry_id FROM web_hidden)`, parent.Source, *parent.RefNativeID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &e, err
}

func (s *Store) WebComments(ctx context.Context, parent *Entry) ([]Entry, error) {
	rows, err := s.reader.QueryContext(ctx, `WITH RECURSIVE thread(native_id) AS (
  SELECT ? UNION SELECT r.native_id FROM entry r JOIN thread t ON t.native_id=r.ref_native_id
  WHERE r.source=? AND r.container_id=? AND r.kind='comment' AND r.state<>'deleted'
  AND r.id NOT IN (SELECT entry_id FROM web_hidden)
 ) SELECT `+entryColumns+` FROM entry e JOIN thread t ON t.native_id=e.native_id WHERE e.source=? AND e.id<>? ORDER BY e.ts,e.seq,e.id`, parent.NativeID, parent.Source, parent.ContainerID, parent.Source, parent.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var replies []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		replies = append(replies, e)
	}
	return replies, rows.Err()
}

// WebChatNames looks across the conversation because one day can contain only one side.
func (s *Store) WebChatNames(ctx context.Context, id int64) (string, string, error) {
	var self, peer string
	err := s.reader.QueryRowContext(ctx, `
 WITH participants AS (
  SELECT a.is_self, COALESCE(NULLIF(p.name,''),NULLIF(a.name,''),a.native_id) AS name
  FROM account a LEFT JOIN person p ON p.id=a.person_id
  WHERE a.id IN (SELECT DISTINCT actor_id FROM entry WHERE container_id=? AND kind='message' AND state<>'deleted')
 )
 SELECT COALESCE(MAX(CASE WHEN is_self=1 THEN name END),'我'),
   COALESCE(CASE WHEN count(DISTINCT CASE WHEN is_self=0 THEN name END)=1 THEN MAX(CASE WHEN is_self=0 THEN name END) END,'')
 FROM participants`, id).Scan(&self, &peer)
	return self, peer, err
}

// WebSource is one data source as the archive knows it: what it has written.
type WebSource struct {
	Name         string `json:"name"`
	Entries      int    `json:"entries"`
	LastObserved int64  `json:"lastObserved"`
}

// WebSources lists every source with entries, the most recently written first.
func (s *Store) WebSources(ctx context.Context) ([]WebSource, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT source,count(*),max(observed_at) FROM entry WHERE state<>'deleted' GROUP BY source ORDER BY max(observed_at) DESC,source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebSource{}
	for rows.Next() {
		var x WebSource
		if err = rows.Scan(&x.Name, &x.Entries, &x.LastObserved); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
