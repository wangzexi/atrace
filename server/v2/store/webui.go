package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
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
	rows, err := s.reader.QueryContext(ctx, `SELECT ref,COALESCE(alias,''),COALESCE(entry_id,0),COALESCE(container_id,0),snapshot_json,published_at FROM publication ORDER BY published_at DESC,id DESC`)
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
