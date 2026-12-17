package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type BrowserItem struct {
	Type          string       `json:"type"`
	TS            int64        `json:"ts"`
	Entry         *Entry       `json:"entry,omitempty"`
	Container     *Container   `json:"container,omitempty"`
	ActorName     string       `json:"actor_name,omitempty"`
	IsSelf        bool         `json:"is_self,omitempty"`
	PersonName    string       `json:"person_name,omitempty"`
	PublishedRef  string       `json:"published_ref,omitempty"`
	TargetPreview string       `json:"target_preview,omitempty"`
	Blobs         []PublicBlob `json:"blobs,omitempty"`
	Meta          string       `json:"meta,omitempty"`
	MessageCount  int          `json:"message_count,omitempty"`
	Day           string       `json:"day,omitempty"`
}

// Only messages with something to display contribute to a session's day card.
const sessionMessage = `e.kind='message' AND (trim(e.text)<>'' OR EXISTS(SELECT 1 FROM entry_blob b WHERE b.entry_id=e.id AND b.kind<>'draft'))`

func (s *Store) BrowserTimeline(ctx context.Context, scope string, limit, offset int, source, kind string) ([]BrowserItem, error) {
	return s.browserTimeline(ctx, scope, limit, offset, source, kind, nil)
}

type WebFilter struct {
	Types, Query, Visibility string
	// Visitor limits what a search matches to the words a visitor can read: a quoted post and the replies only count when they are public themselves.
	Visitor         bool
	Regex           *regexp.Regexp
	Person, EntryID int64
}

func (s *Store) WebTimeline(ctx context.Context, limit, offset int, filter WebFilter) ([]BrowserItem, error) {
	return s.browserTimeline(ctx, "admin", limit, offset, "", "", &filter)
}

func (s *Store) browserTimeline(ctx context.Context, scope string, limit, offset int, source, kind string, web *WebFilter) ([]BrowserItem, error) {
	f, a, e := scopeFilter(scope)
	if e != nil {
		return nil, e
	}
	cf, ca, e := containerFilter(scope)
	if e != nil {
		return nil, e
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		return nil, fmt.Errorf("invalid offset")
	}
	feedText, chatText := "", ""
	if web != nil && web.Query != "" {
		onlyPublic := func(alias string) string {
			if !web.Visitor {
				return ""
			}
			return " AND " + alias + ".id IN (SELECT entry_id FROM publication WHERE entry_id IS NOT NULL)"
		}
		feedText = ` ,
    e.text || char(10) || coalesce(json_extract(e.attrs,'$.title'),'') || char(10) ||
    coalesce((SELECT coalesce(nullif(p.name,''),a.name) FROM account a LEFT JOIN person p ON p.id=a.person_id WHERE a.id=e.actor_id),'') || char(10) ||
    coalesce((SELECT t.text || char(10) || coalesce(json_extract(t.attrs,'$.title'),'') || char(10) || ta.name FROM entry t JOIN account ta ON ta.id=t.actor_id WHERE t.source=e.source AND t.native_id=e.ref_native_id AND t.state<>'deleted' AND t.id NOT IN (SELECT entry_id FROM web_hidden)` + onlyPublic("t") + `),'') || char(10) ||
    coalesce((SELECT group_concat(r.text,char(10)) FROM entry r WHERE r.source=e.source AND r.ref_native_id=e.native_id AND r.kind='comment' AND r.state<>'deleted' AND r.id NOT IN (SELECT entry_id FROM web_hidden)` + onlyPublic("r") + `),'') searchable`
		chatText = `,c.title || char(10) || c.source || char(10) || group_concat(e.text,char(10)) searchable`
	}
	eq := `SELECT 'entry' typ,e.id,e.ts,'' day` + feedText + ` FROM entry e JOIN container c ON c.id=e.container_id WHERE e.state<>'deleted' AND c.kind='feed' AND ` + f
	const sessionDay = "strftime('%Y-%m-%d',e.ts/1000,'unixepoch','+8 hours')"
	cq := `SELECT 'container' typ,c.id,MAX(e.ts) ts,` + sessionDay + ` day
 FROM container c JOIN entry e ON e.container_id=c.id WHERE c.kind='session' AND e.state<>'deleted' AND ` + sessionMessage + ` AND ` + cf
	if source != "" {
		eq += ` AND e.source=?`
		a = append(a, source)
		cq += ` AND c.source=?`
		ca = append(ca, source)
	}
	if kind != "" {
		eq += ` AND e.kind=?`
		a = append(a, kind)
		cq += ` AND c.kind=?`
		ca = append(ca, kind)
	}
	var match func(string) bool
	if web != nil {
		eq += " AND e.id NOT IN (SELECT entry_id FROM web_hidden)"
		if web.EntryID > 0 {
			eq += " AND e.id=?"
			a = append(a, web.EntryID)
		} else {
			eq += " AND e.actor_id IN (SELECT id FROM account WHERE "
			if web.Person > 0 {
				eq += "person_id=?)"
				a = append(a, web.Person)
			} else {
				eq += "is_self=1)"
			}
		}
		selected := func(t string) bool { return strings.Contains(","+web.Types+",", ","+t+",") }
		if web.Types != "" {
			var kinds []string
			for _, pair := range [][2]string{{"Create", "post"}, {"Reply", "comment"}, {"Announce", "repost"}, {"Like", "like"}, {"Add", "bookmark"}} {
				if selected(pair[0]) {
					kinds = append(kinds, "?")
					a = append(a, pair[1])
				}
			}
			if len(kinds) == 0 {
				eq += " AND 0"
			} else {
				eq += " AND e.kind IN (" + strings.Join(kinds, ",") + ")"
			}
		}
		cq = `SELECT 'slice' typ,c.id,MAX(e.ts) ts,` + sessionDay + ` day` + chatText + ` FROM container c JOIN entry e ON e.container_id=c.id WHERE c.kind='session' AND e.state<>'deleted' AND ` + sessionMessage
		ca = nil
		if !selected("Session") || web.Person > 0 {
			cq += " AND 0"
		}
		if web.Visibility == "public" || web.Visibility == "private" {
			op := " IN "
			if web.Visibility == "private" {
				op = " NOT IN "
			}
			eq += " AND e.id" + op + "(SELECT entry_id FROM publication WHERE entry_id IS NOT NULL)"
			cq += " AND c.id" + op + "(SELECT container_id FROM publication WHERE container_id IS NOT NULL)"
		}
		if web.Query != "" {
			// Match before loading attachments and individual actors. Preserve the full day's timestamp.
			needle := strings.ToLower(web.Query)
			match = func(text string) bool { return strings.Contains(strings.ToLower(text), needle) }
			if web.Regex != nil {
				match = web.Regex.MatchString
			}
		}
	}
	cq += " GROUP BY c.id,day"
	args := append(a, ca...)
	cols := "typ,id,ts,day"
	suffix := " LIMIT ? OFFSET ?"
	if match != nil {
		cols += ",searchable"
		suffix = ""
	} else {
		args = append(args, limit, offset)
	}
	rows, e := s.reader.QueryContext(ctx, "SELECT "+cols+" FROM ("+eq+" UNION ALL "+cq+") ORDER BY ts DESC,id DESC,typ DESC,day DESC"+suffix, args...)
	if e != nil {
		return nil, e
	}
	type key struct {
		typ    string
		id, ts int64
		day    string
	}
	keys := []key{}
	for rows.Next() {
		var k key
		var text string
		fields := []any{&k.typ, &k.id, &k.ts, &k.day}
		if match != nil {
			fields = append(fields, &text)
		}
		if e = rows.Scan(fields...); e != nil {
			rows.Close()
			return nil, e
		}
		if match != nil {
			if !match(text) {
				continue
			}
			if offset > 0 {
				offset--
				continue
			}
		}
		keys = append(keys, k)
		if len(keys) == limit {
			break
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	out := make([]BrowserItem, 0, len(keys))
	for _, k := range keys {
		item := BrowserItem{Type: k.typ, TS: k.ts, Day: k.day}
		if k.typ == "entry" {
			x, err := scanEntry(s.reader.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entry e WHERE e.id=?`, k.id))
			if err != nil {
				return nil, err
			}
			item.Entry = &x
			err = s.reader.QueryRowContext(ctx, `SELECT a.name,a.is_self,COALESCE(p.name,''),COALESCE(pub.ref,''),COALESCE((SELECT substr(t.text,1,300) FROM entry t WHERE t.source=e.source AND t.native_id=e.ref_native_id AND t.state<>'deleted'),'') FROM entry e JOIN account a ON a.id=e.actor_id LEFT JOIN person p ON p.id=a.person_id LEFT JOIN publication pub ON pub.entry_id=e.id WHERE e.id=?`, k.id).Scan(&item.ActorName, &item.IsSelf, &item.PersonName, &item.PublishedRef, &item.TargetPreview)
			if err != nil {
				return nil, err
			}
			item.Blobs, err = s.EntryMedia(ctx, k.id)
			if err != nil {
				return nil, err
			}
		} else {
			c, err := scanContainer(s.reader.QueryRowContext(ctx, `SELECT `+containerCols+` FROM container c WHERE c.id=?`, k.id))
			if err != nil {
				return nil, err
			}
			item.Container = &c
			if k.typ == "slice" {
				out = append(out, item)
				continue
			}
			err = s.reader.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM entry WHERE container_id=? AND state<>'deleted'),COALESCE((SELECT ref FROM publication WHERE container_id=?),''),COALESCE((SELECT meta FROM container WHERE id=?),'{}')`, k.id, k.id, k.id).Scan(&item.MessageCount, &item.PublishedRef, &item.Meta)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// EntryMedia lists the archived media attached to an entry. Callers authorize the entry first.
func (s *Store) EntryMedia(ctx context.Context, id int64) ([]PublicBlob, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT sha256,name,mime,kind,COALESCE(still_sha256,''),original_url FROM entry_blob WHERE entry_id=? AND sha256 IS NOT NULL ORDER BY idx`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var media []PublicBlob
	for rows.Next() {
		var blob PublicBlob
		if err := rows.Scan(&blob.SHA256, &blob.Name, &blob.MIME, &blob.Kind, &blob.StillSHA256, &blob.OriginalURL); err != nil {
			return nil, err
		}
		media = append(media, blob)
	}
	return media, rows.Err()
}

type BrowserStats struct {
	Entries        int            `json:"entries"`
	Publications   int            `json:"publications"`
	Blobs          int            `json:"blobs"`
	Sources        map[string]int `json:"sources"`
	ContainerKinds map[string]int `json:"container_kinds"`
}

func (s *Store) BrowserStats(ctx context.Context, scope string) (BrowserStats, error) {
	x := BrowserStats{Sources: map[string]int{}, ContainerKinds: map[string]int{}}
	if scope != "admin" {
		return x, ErrForbidden
	}
	err := s.reader.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM entry WHERE state<>'deleted'),(SELECT count(*) FROM publication),(SELECT count(*) FROM blob)`).Scan(&x.Entries, &x.Publications, &x.Blobs)
	if err != nil {
		return x, err
	}
	for _, v := range []struct {
		q string
		m map[string]int
	}{{`SELECT source,count(*) FROM entry WHERE state<>'deleted' GROUP BY source`, x.Sources}, {`SELECT kind,count(*) FROM container GROUP BY kind`, x.ContainerKinds}} {
		rows, e := s.reader.QueryContext(ctx, v.q)
		if e != nil {
			return x, e
		}
		for rows.Next() {
			var k string
			var n int
			if e = rows.Scan(&k, &n); e != nil {
				rows.Close()
				return x, e
			}
			v.m[k] = n
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return x, e
		}
	}
	return x, nil
}

func (s *Store) BrowserContainers(ctx context.Context, scope string) ([]BrowserItem, error) {
	f, a, e := containerFilter(scope)
	if e != nil {
		return nil, e
	}
	rows, e := s.reader.QueryContext(ctx, `SELECT `+containerCols+`,(SELECT count(*) FROM entry e WHERE e.container_id=c.id AND e.state<>'deleted'),COALESCE((SELECT ref FROM publication p WHERE p.container_id=c.id),''),COALESCE(c.meta,'{}') FROM container c WHERE c.kind<>'feed' AND `+f+` ORDER BY c.updated_at DESC,c.id DESC`, a...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []BrowserItem{}
	for rows.Next() {
		var c Container
		var x BrowserItem
		e = rows.Scan(&c.ID, &c.Source, &c.NativeID, &c.Kind, &c.Title, &c.HeadNativeID, &c.CreatedAt, &c.UpdatedAt, &x.MessageCount, &x.PublishedRef, &x.Meta)
		if e != nil {
			return nil, e
		}
		x.Type = "container"
		x.TS = c.CreatedAt
		x.Container = &c
		out = append(out, x)
	}
	return out, rows.Err()
}
