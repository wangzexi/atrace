package migrate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wangzexi/atrace/server/rawlog"
	"github.com/wangzexi/atrace/server/store"
	_ "modernc.org/sqlite"
)

type Stats struct{ Persons, Accounts, Versions, Activities, Blobs, Publications int }

// split separates a V1 id, <source>:<type>:<id>, into the source and the native id. The type is dropped, except
// where the data source keeps it in the native id because the type is needed to read the item again: a Zhihu
// answer, article, pin or highlight is answer:<id> and so on.
// observed is when V1 first saw an activity; with no record of it, the time the activity says it happened.
func observed(seen, published string) int64 {
	if at := tm(seen); at > 0 {
		return at
	}
	if at := tm(published); at > 0 {
		return at
	}
	return 1
}

var typed = map[string]map[string]bool{
	"zhihu":    {"answer": true, "article": true, "pin": true, "highlight": true},
	"bilibili": {"video": true, "dynamic": true},
}

func split(s string) (string, string) {
	p := strings.SplitN(s, ":", 3)
	if len(p) == 3 {
		// Where one platform's ids are only unique within a type, the data source keeps the type in the id.
		if typed[p[0]][p[1]] {
			return p[0], p[1] + ":" + p[2]
		}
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
	return MigrateV1WithRaw(ctx, path, files, "", dst)
}

func MigrateV1WithRaw(ctx context.Context, path, files, rawDir string, dst *store.Store) (stats Stats, err error) {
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
	accountRecords := map[string]store.PutRecord{}
	accountBatch := make([]store.PutRecord, 0, 500)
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
		rec := store.PutRecord{Type: "account", Source: src, NativeID: native, Name: n, PersonID: &id, IsSelf: self}
		accountRecords[a] = rec
		accountBatch = append(accountBatch, rec)
		if len(accountBatch) == 500 {
			e = dst.PutBatch(ctx, "admin", accountBatch)
			accountBatch = accountBatch[:0]
		}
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
	if len(accountBatch) > 0 {
		if e = dst.PutBatch(ctx, "admin", accountBatch); e != nil {
			return stats, e
		}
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
	urlToObjects := map[string][]string{}
	stills := map[string]map[string]string{}
	batch := make([]store.PutRecord, 0, 500)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := dst.PutBatch(ctx, "admin", batch)
		batch = batch[:0]
		return err
	}
	queue := func(r store.PutRecord) error {
		batch = append(batch, r)
		if len(batch) >= 500 {
			return flush()
		}
		return nil
	}
	rows, e = db.QueryContext(ctx, `SELECT ov.id,ov.object_id,COALESCE(ov.type,''),ov.document,COALESCE(ov.attributed_to,''),COALESCE(ov.in_reply_to,''),COALESCE(ov.quote_of,''),COALESCE(ov.published_at,''),COALESCE((SELECT max(observed_at) FROM observation o WHERE o.version_id=ov.id),ov.updated_at,ov.published_at,''),EXISTS(SELECT 1 FROM object_gone g WHERE g.object_id=ov.object_id) FROM object_version ov ORDER BY ov.object_id,ov.id`)
	if e != nil {
		return stats, e
	}
	for rows.Next() {
		var n int64
		var id, typ, doc, actor, reply, quote, pub, obs string
		var gone bool
		if e = rows.Scan(&n, &id, &typ, &doc, &actor, &reply, &quote, &pub, &obs, &gone); e != nil {
			rows.Close()
			return stats, e
		}
		src, native := split(id)
		var d map[string]any
		if e = json.Unmarshal([]byte(doc), &d); e != nil {
			rows.Close()
			return stats, e
		}
		if typ == "" {
			typ, _ = d["type"].(string)
		}
		if typ == "Collection" {
			continue
		}
		if typ == "Person" {
			name, _ := d["name"].(string)
			if name == "" {
				name, _ = d["preferredUsername"].(string)
			}
			rec, ok := accountRecords[id]
			if !ok {
				rec = store.PutRecord{Type: "account", Source: src, NativeID: native}
			}
			if name != "" {
				rec.Name = name
			}
			accountRecords[id] = rec
			if e = queue(rec); e != nil {
				rows.Close()
				return stats, e
			}
			stats.Accounts++
			continue
		}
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
		attrs := map[string]any{}
		if v, ok := d["name"].(string); ok && v != "" {
			attrs["title"] = v
		}
		if v, ok := d["url"].(string); ok && v != "" {
			attrs["url"] = v
		}
		// A description that was the whole of an item (a video, a repository) is its text.
		if summary, ok := d["summary"].(string); ok && text == "" {
			text = summary
		}
		if attachments, ok := d["attachment"].([]any); ok {
			for _, item := range attachments {
				if a, ok := item.(map[string]any); ok {
					if u, ok := a["url"].(string); ok && u != "" {
						urlToObjects[u] = append(urlToObjects[u], id)
						preview, _ := a["preview"].(map[string]any)
						still, _ := preview["url"].(string)
						if a["type"] == "Video" && preview["type"] == "Image" && still != "" {
							if stills[id] == nil {
								stills[id] = make(map[string]string)
							}
							stills[id][u] = still
						}
					}
				}
			}
		}
		compact, er := json.Marshal(attrs)
		if er != nil {
			rows.Close()
			return stats, er
		}
		r := store.PutRecord{Type: "entry", Source: src, NativeID: native, ContainerNativeID: "public", ActorNativeID: a, Kind: kind, RefNativeID: ref, TS: tm(pub), ObservedAt: observed, Text: text, Attrs: compact, State: state}
		if e = queue(r); e != nil {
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
	if e = flush(); e != nil {
		return stats, e
	}
	// Attach locally available media referenced in object documents and private drafts.
	add := func(id, name, mime, kind, hash, originalURL string, b []byte) error {
		r, ok := latest[id]
		if !ok {
			return nil
		}
		if _, e := dst.PutBlob(hash, bytes.NewReader(b)); e != nil {
			return e
		}
		r.Blobs = append(r.Blobs, store.PutBlob{Idx: len(r.Blobs), Kind: kind, SHA256: hash, Name: name, MIME: mime, OriginalURL: originalURL})
		if e := queue(r); e != nil {
			return e
		}
		latest[id] = r
		stats.Blobs++
		return nil
	}
	mediaHashes := map[string]string{}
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
		hash := fmt.Sprintf("%x", sha256.Sum256(b))
		mediaHashes[url] = hash
		kind := "file"
		for _, k := range []string{"image", "video", "audio"} {
			if strings.HasPrefix(mime, k+"/") {
				kind = k
			}
		}
		seen := map[string]bool{}
		for _, id := range urlToObjects[url] {
			if seen[id] {
				continue
			}
			seen[id] = true
			if e = add(id, filepath.Base(ref), mime, kind, hash, url, b); e != nil {
				rows.Close()
				return stats, e
			}
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	for id, pairs := range stills {
		record := latest[id]
		images := make(map[string]bool)
		for _, blob := range record.Blobs {
			if blob.Kind == "image" {
				images[blob.SHA256] = true
			}
		}
		motions := make(map[string]string)
		for motion, still := range pairs {
			if image := mediaHashes[still]; images[image] {
				motions[mediaHashes[motion]] = image
			}
		}
		paired := false
		for i, blob := range record.Blobs {
			if still := motions[blob.SHA256]; blob.Kind == "video" && still != "" {
				record.Blobs[i].StillSHA256 = still
				paired = true
			}
		}
		if paired {
			latest[id] = record
			if e = queue(record); e != nil {
				return stats, e
			}
		}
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
		if e = add(id, p, "text/plain", "draft", fmt.Sprintf("%x", sha256.Sum256([]byte(c))), "", []byte(c)); e != nil {
			rows.Close()
			return stats, e
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return stats, e
	}
	if e = flush(); e != nil {
		return stats, e
	}
	rows, e = db.QueryContext(ctx, `SELECT a.id,a.type,a.kind,a.actor,a.object,COALESCE(a.published_at,''),COALESCE(a.announce_id,''),COALESCE(a.target,''),EXISTS(SELECT 1 FROM activity_hidden h WHERE h.activity_id=a.id),EXISTS(SELECT 1 FROM activity_dropped d WHERE d.activity_id=a.id),EXISTS(SELECT 1 FROM activity_public p WHERE p.activity_id=a.id),COALESCE((SELECT o.observed_at FROM observation o WHERE o.activity_id=a.id),'') FROM activity a ORDER BY a.id`)
	if e != nil {
		return stats, e
	}
	activityRawIDs := map[int64][2]string{}
	publicationRoots := make(map[int64]bool)
	for rows.Next() {
		var id int64
		var typ, kind, actor, object, pub, announce, targetID, seen string
		var hidden, dropped, public bool
		if e = rows.Scan(&id, &typ, &kind, &actor, &object, &pub, &announce, &targetID, &hidden, &dropped, &public, &seen); e != nil {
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
		k := map[string]string{"Like": "like", "Add": "bookmark", "Announce": "repost"}[kind]
		// The ids the data sources write: a like or a bookmark is one fact of who did it to what, however many
		// times it was done and undone; a repost is named by the post it made.
		native := fmt.Sprintf("%s:%s:%s", k, a, target)
		if kind == "Announce" {
			native = "announce/" + announce
		}
		if kind == "Create" {
			if _, ok := latest[object]; !ok {
				continue
			}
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
		state := "live"
		if typ == "Undo" || typ == "Remove" || dropped {
			state = "undone"
		}
		r := store.PutRecord{Type: "entry", Source: src, NativeID: native, ContainerNativeID: "public", ActorNativeID: a, Kind: k, TS: tm(pub), ObservedAt: observed(seen, pub), State: state}
		if kind != "Create" {
			r.RefNativeID = target
		} else if old, ok := latest[object]; ok {
			r = old
			r.ActorNativeID = a
			if tm(pub) != 0 {
				r.TS = tm(pub)
			}
		}
		if e = queue(r); e != nil {
			rows.Close()
			return stats, e
		}
		activityRawIDs[id] = [2]string{src, native}
		stats.Activities++
		if !hidden && !public {
			continue
		}
		if e = flush(); e != nil {
			rows.Close()
			return stats, e
		}
		eid, er := dst.EntryID(ctx, src, native)
		if er != nil {
			rows.Close()
			return stats, er
		}
		if hidden {
			publicationRoots[eid] = false
			if e = dst.DeleteEntry(ctx, eid, true); e != nil {
				rows.Close()
				return stats, e
			}
		} else if _, seen := publicationRoots[eid]; !seen {
			publicationRoots[eid] = true
		}
	}
	e = rows.Err()
	rows.Close()
	if e == nil {
		e = flush()
	}
	if e != nil {
		return stats, e
	}
	// The entire graph must exist before publishing any entry or its references.
	for id, public := range publicationRoots {
		if !public {
			continue
		}
		ref, _, err := dst.WebPublication(ctx, "entry", id)
		if err != nil {
			return stats, err
		}
		if ref != "" {
			continue // A previously shared entry already published this reference.
		}
		publication, err := dst.PublishEntry(ctx, id, "")
		if err != nil {
			return stats, err
		}
		stats.Publications += 1 + len(publication.Also)
	}
	if rawDir == "" {
		return stats, nil
	}
	rows, e = db.QueryContext(ctx, `SELECT COALESCE(ov.object_id,''), COALESCE(o.activity_id,0), o.observed_at, o.raw FROM observation o LEFT JOIN object_version ov ON ov.id=o.version_id WHERE o.raw IS NOT NULL ORDER BY o.id`)
	if e != nil {
		return stats, e
	}
	defer rows.Close()
	batchRaw := rawlog.NewBatchWriter(rawDir)
	count := 0
	for rows.Next() {
		var object, observed, raw string
		var activityID int64
		if e = rows.Scan(&object, &activityID, &observed, &raw); e != nil {
			return stats, e
		}
		src, native := split(object)
		if activityID != 0 {
			pair, ok := activityRawIDs[activityID]
			if !ok {
				continue
			}
			src, native = pair[0], pair[1]
		}
		if e = batchRaw.Append(src, native, tm(observed), json.RawMessage(raw)); e != nil {
			return stats, e
		}
		count++
		if count == 500 {
			if e = batchRaw.Close(); e != nil {
				return stats, e
			}
			count = 0
		}
	}
	if e = rows.Err(); e != nil {
		return stats, e
	}
	e = batchRaw.Close()
	return stats, e
}
