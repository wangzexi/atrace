package view

import (
	"database/sql"
	"encoding/json"
	"sync"
)

// sync reads the versions the core has taken in since last time into cache_ tables. They only hold what is
// needed to find things (who wrote, what it answers, which files it uses); the words are read from the core.
func (v *View) sync() error {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	var done int64
	if err := v.vdb.QueryRow(`SELECT COALESCE((SELECT version FROM cache_cursor), 0)`).Scan(&done); err != nil {
		return err
	}
	for {
		rows, err := v.cdb.Query(`SELECT v.n, r.n, r.source, r.id, r.type, v.body, v.received_at
			FROM version v JOIN record r ON r.n = v.record WHERE v.n > ? ORDER BY v.n LIMIT 2000`, done)
		if err != nil {
			return err
		}
		type row struct {
			n, rec, at int64
			source, id string
			kind, body string
		}
		var batch []row
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.n, &x.rec, &x.source, &x.id, &x.kind, &x.body, &x.at); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, x)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		tx, err := v.vdb.Begin()
		if err != nil {
			return err
		}
		for _, x := range batch {
			if err := apply(tx, x.rec, x.source, x.id, x.kind, x.body, x.at); err != nil {
				tx.Rollback()
				return err
			}
			done = x.n
		}
		if _, err := tx.Exec(`INSERT INTO cache_cursor(only, version) VALUES(1, ?) ON CONFLICT(only) DO UPDATE SET version = excluded.version`, done); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
}

// apply folds one version in. An empty record (content gone) keeps what the earlier versions said.
func apply(tx *sql.Tx, rec int64, source, id, kind, body string, at int64) error {
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return err
	}
	gone := 0
	if len(m) == 3 {
		gone = 1
	}
	text := func(k string) any {
		if s, ok := m[k].(string); ok {
			return s
		}
		return nil
	}
	quote := 0
	if kind == "repost" && text("text") != nil {
		quote = 1
	}
	var ts any
	if n, ok := m["ts"].(float64); ok {
		ts = int64(n)
	}
	if _, err := tx.Exec(`INSERT INTO cache_entry(source, id, kind, rec, author, session, ref, quote, ts, first_at, gone) VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(source, id) DO UPDATE SET gone = excluded.gone,
		  author = CASE WHEN excluded.gone = 1 THEN author ELSE excluded.author END,
		  session = CASE WHEN excluded.gone = 1 THEN session ELSE excluded.session END,
		  ref = CASE WHEN excluded.gone = 1 THEN ref ELSE excluded.ref END,
		  quote = CASE WHEN excluded.gone = 1 THEN quote ELSE excluded.quote END,
		  ts = CASE WHEN excluded.gone = 1 THEN ts ELSE excluded.ts END`,
		source, id, kind, rec, text("author"), text("session"), text("ref"), quote, ts, at, gone); err != nil {
		return err
	}
	if files, ok := m["files"].([]any); ok {
		for _, f := range files {
			item, _ := f.(map[string]any)
			for _, k := range []string{"sha256", "still_sha256"} {
				if h, ok := item[k].(string); ok {
					if _, err := tx.Exec(`INSERT OR IGNORE INTO cache_use(hash, source, id) VALUES(?,?,?)`, h, source, id); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// hub carries the events to whoever is listening.
type hub struct {
	mu   sync.Mutex
	subs map[chan string]who
}

func (h *hub) subscribe(w who) (chan string, func()) {
	ch := make(chan string, 64)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan string]who{}
	}
	h.subs[ch] = w
	h.mu.Unlock()
	return ch, func() { h.mu.Lock(); delete(h.subs, ch); h.mu.Unlock() }
}

// send says an event to the owners, and to the visitors when they are meant to hear it.
func (h *hub) send(event string, visitors bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, w := range h.subs {
		if w == owner || (visitors && event != "sources") {
			select {
			case ch <- event:
			default: // a reader that does not read hears the next one
			}
		}
	}
}

// changed is called when the core stored a new version.
func (v *View) changed(source, id, kind string) {
	if err := v.sync(); err != nil {
		return
	}
	if kind == "account" {
		v.hub.send("sources", false)
		return
	}
	v.hub.send("sources", false)
	v.hub.send("entries", v.reaches(source, id))
}
