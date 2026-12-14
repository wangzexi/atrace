package migrate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wangzexi/atrace/server/v2/store"
	_ "modernc.org/sqlite"
)

type Stats struct{ Persons, Accounts, Versions, Activities, Blobs, Publications int }

func split(s string) (string, string) {
	p := strings.SplitN(s, ":", 3)
	if len(p) == 3 {
		return p[0], p[2]
	}
	if len(p) == 2 {
		return p[0], p[1]
	}
	return "v1", s
}
func tm(s string) int64 {
	t, e := time.Parse(time.RFC3339Nano, s)
	if e != nil {
		return 0
	}
	return t.UnixMilli()
}
func MigrateV1(ctx context.Context, path, files string, dst *store.Store) (stats Stats, err error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return stats, e
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return stats, e
	}
	defer db.Close()
	if e = db.PingContext(ctx); e != nil {
		return stats, e
	}
	rows, e := db.QueryContext(ctx, `SELECT id,name FROM person`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var id int64
		var name string
		if e = rows.Scan(&id, &name); e != nil {
			rows.Close()
			return stats, e
		}
		if e = dst.ImportPerson(ctx, id, name); e != nil {
			rows.Close()
			return stats, e
		}
		stats.Persons++
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	accountSources := map[string]bool{}
	rows, e = db.QueryContext(ctx, `SELECT pa.account,pa.person_id,p.name,COALESCE(s.owner=pa.person_id,0) FROM person_account pa JOIN person p ON p.id=pa.person_id LEFT JOIN site s ON s.id=1`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var a, n string
		var id int64
		var self bool
		if e = rows.Scan(&a, &id, &n, &self); e != nil {
			rows.Close()
			return stats, e
		}
		src, native := split(a)
		accountSources[src] = true
		e = dst.PutBatch(ctx, "admin", []store.PutRecord{{Type: "account", Source: src, NativeID: native, Name: n, PersonID: &id, IsSelf: self}})
		if e != nil {
			rows.Close()
			return stats, e
		}
		stats.Accounts++
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	containers := map[string]bool{}
	ensure := func(src string) error {
		if containers[src] {
			return nil
		}
		e := dst.PutBatch(ctx, "admin", []store.PutRecord{{Type: "container", Source: src, NativeID: "public", Kind: "feed"}})
		if e == nil {
			containers[src] = true
		}
		return e
	}
	for src := range accountSources {
		if e = ensure(src); e != nil {
			return stats, e
		}
	}
	latest := map[string]store.PutRecord{}
	lastObserved := map[string]int64{}
	rows, e = db.QueryContext(ctx, `SELECT ov.id,ov.object_id,ov.document,COALESCE(ov.attributed_to,''),COALESCE(ov.in_reply_to,''),COALESCE(ov.quote_of,''),COALESCE(ov.published_at,''),COALESCE(o.observed_at,ov.updated_at,ov.published_at,''),EXISTS(SELECT 1 FROM object_gone g WHERE g.object_id=ov.object_id) FROM object_version ov LEFT JOIN observation o ON o.version_id=ov.id ORDER BY ov.object_id,ov.id`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var n int64
		var id, doc, actor, reply, quote, pub, obs string
		var gone bool
		if e = rows.Scan(&n, &id, &doc, &actor, &reply, &quote, &pub, &obs, &gone); e != nil {
			rows.Close()
			return stats, e
		}
		src, native := split(id)
		if e = ensure(src); e != nil {
			rows.Close()
			return stats, e
		}
		_, a := split(actor)
		if a == "" {
			a = "unknown"
		}
		ref := reply
		if ref == "" {
			ref = quote
		}
		if ref != "" {
			_, ref = split(ref)
		}
		var d map[string]any
		if e = json.Unmarshal([]byte(doc), &d); e != nil {
			rows.Close()
			return stats, e
		}
		text, _ := d["content"].(string)
		kind := "post"
		if reply != "" {
			kind = "comment"
		}
		state := "live"
		if gone {
			state = "gone"
		}
		observed := tm(obs)
		if observed == 0 {
			observed = n
		}
		if observed <= lastObserved[id] {
			observed = lastObserved[id] + 1
		}
		lastObserved[id] = observed
		r := store.PutRecord{Type: "entry", Source: src, NativeID: native, ContainerNativeID: "public", ActorNativeID: a, Kind: kind, RefNativeID: ref, TS: tm(pub), ObservedAt: observed, Text: text, Attrs: json.RawMessage(doc), State: state}
		if e = dst.PutBatch(ctx, "admin", []store.PutRecord{r}); e != nil {
			rows.Close()
			return stats, e
		}
		latest[id] = r
		stats.Versions++
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	// Attach locally available media referenced in object documents and private drafts.
	add := func(id, name, mime, kind string, b []byte) error {
		r, ok := latest[id]
		if !ok {
			return nil
		}
		h := sha256.Sum256(b)
		hash := hex.EncodeToString(h[:])
		if _, e := dst.PutBlob(hash, bytes.NewReader(b)); e != nil {
			return e
		}
		r.Blobs = append(r.Blobs, store.PutBlob{Idx: len(r.Blobs), Kind: kind, SHA256: hash, Name: name, MIME: mime})
		if e := dst.PutBatch(ctx, "admin", []store.PutRecord{r}); e != nil {
			return e
		}
		latest[id] = r
		stats.Blobs++
		return nil
	}
	rows, e = db.QueryContext(ctx, `SELECT url,file_ref,mime FROM media`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var url, ref, mime string
		if e = rows.Scan(&url, &ref, &mime); e != nil {
			rows.Close()
			return stats, e
		}
		if files == "" {
			continue
		}
		base, er := filepath.Abs(files)
		if er != nil {
			rows.Close()
			return stats, er
		}
		base, er = filepath.EvalSymlinks(base)
		if er != nil {
			rows.Close()
			return stats, er
		}
		p := filepath.Join(base, strings.TrimPrefix(ref, "sha256:"))
		resolved, er := filepath.EvalSymlinks(p)
		if er != nil {
			if os.IsNotExist(er) {
				continue
			}
			rows.Close()
			return stats, er
		}
		rel, er := filepath.Rel(base, resolved)
		if er != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rows.Close()
			return stats, fmt.Errorf("media path outside files directory")
		}
		b, er := os.ReadFile(resolved)
		if er != nil {
			rows.Close()
			return stats, er
		}
		kind := "file"
		for _, k := range []string{"image", "video", "audio"} {
			if strings.HasPrefix(mime, k+"/") {
				kind = k
			}
		}
		for id, r := range latest {
			if strings.Contains(string(r.Attrs), url) {
				if e = add(id, filepath.Base(ref), mime, kind, b); e != nil {
					rows.Close()
					return stats, e
				}
			}
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	rows, e = db.QueryContext(ctx, `SELECT object_id,path,content FROM archive_attachment`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var id, p, c string
		if e = rows.Scan(&id, &p, &c); e != nil {
			rows.Close()
			return stats, e
		}
		if e = add(id, p, "text/plain", "draft", []byte(c)); e != nil {
			rows.Close()
			return stats, e
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	rows, e = db.QueryContext(ctx, `SELECT a.id,a.type,a.kind,a.actor,a.object,COALESCE(a.published_at,''),COALESCE(a.announce_id,''),COALESCE(a.target,''),EXISTS(SELECT 1 FROM activity_hidden h WHERE h.activity_id=a.id),EXISTS(SELECT 1 FROM activity_dropped d WHERE d.activity_id=a.id),EXISTS(SELECT 1 FROM activity_public p WHERE p.activity_id=a.id),COALESCE((SELECT alias FROM activity_alias al WHERE al.activity_id=a.id),'') FROM activity a ORDER BY a.id`)
	if e != nil {
		return stats, e
	}
	activityIDs := map[string]string{}
	for rows.Next() {
		var id int64
		var typ, kind, actor, object, pub, announce, targetID, alias string
		var hidden, dropped, public bool
		if e = rows.Scan(&id, &typ, &kind, &actor, &object, &pub, &announce, &targetID, &hidden, &dropped, &public, &alias); e != nil {
			rows.Close()
			return stats, e
		}
		src, a := split(actor)
		if a == "" {
			a = "unknown"
		}
		if e = ensure(src); e != nil {
			rows.Close()
			return stats, e
		}
		_, target := split(object)
		native := fmt.Sprintf("activity/%d", id)
		key := actor + "\x00" + kind + "\x00" + object + "\x00" + targetID + "\x00" + announce
		if typ == "Undo" || typ == "Remove" {
			if previous := activityIDs[key]; previous != "" {
				native = previous
			}
		} else {
			activityIDs[key] = native
		}
		k := map[string]string{"Like": "like", "Add": "bookmark", "Announce": "repost"}[kind]
		if kind == "Create" {
			src, native = split(object)
			if e = ensure(src); e != nil {
				rows.Close()
				return stats, e
			}
			k = "post"
			if r, ok := latest[object]; ok {
				k = r.Kind
			}
		}
		if k == "" {
			continue
		}
		if kind == "Announce" && announce != "" {
			native = "announce/" + announce
		}
		state := "live"
		if typ == "Undo" || typ == "Remove" || dropped {
			state = "undone"
		}
		r := store.PutRecord{Type: "entry", Source: src, NativeID: native, ContainerNativeID: "public", ActorNativeID: a, Kind: k, TS: tm(pub), ObservedAt: time.Now().UnixMilli(), State: state}
		if kind != "Create" {
			r.RefNativeID = target
		} else if old, ok := latest[object]; ok {
			r = old
			r.ActorNativeID = a
			if tm(pub) != 0 {
				r.TS = tm(pub)
			}
		}
		if e = dst.PutBatch(ctx, "admin", []store.PutRecord{r}); e != nil {
			rows.Close()
			return stats, e
		}
		eid, er := dst.EntryID(ctx, src, native)
		if er != nil {
			rows.Close()
			return stats, er
		}
		if hidden {
			if e = dst.DeleteEntry(ctx, eid); e != nil {
				rows.Close()
				return stats, e
			}
		} else if public {
			if _, e = dst.PublishEntry(ctx, eid, alias); e != nil {
				rows.Close()
				return stats, e
			}
			stats.Publications++
		}
		stats.Activities++
	}
	e = rows.Err()
	rows.Close()
	return stats, e
}
