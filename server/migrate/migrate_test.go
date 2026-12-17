package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"github.com/wangzexi/atrace/server/store"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationReadOnly(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	path := filepath.Join(d, "v1.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	schema, e := os.ReadFile("testdata/v1-schema.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(string(schema)); e != nil {
		t.Fatal(e)
	}
	sqls := []string{`INSERT INTO person VALUES(1,'Owner'); INSERT INTO site(id,owner) VALUES(1,1); INSERT INTO person_account VALUES('x:user:alice',1)`, `INSERT INTO object_version(object_id,document,content_hash,attributed_to,published_at) VALUES('x:post:one','{"type":"Note","content":"first"}','a','x:user:alice','2026-01-01T00:00:00Z'),('x:post:one','{"type":"Note","content":"second","attachment":[{"url":"https://example.test/a"},{"type":"Video","url":"https://example.test/motion","preview":{"type":"Image","url":"https://example.test/a"}},{"type":"Video","url":"https://example.test/other"}]}','b','x:user:alice','2026-01-02T00:00:00Z')`, `INSERT INTO object_version(object_id,document,content_hash,attributed_to) VALUES('x:post:gone','{"type":"Note","content":"gone text"}','c','x:user:alice'),('x:post:hidden','{"type":"Note","content":"hidden secret"}','d','x:user:alice')`, `INSERT INTO object_version(object_id,document,content_hash) VALUES('x:user:alice','{"type":"Person","name":"Alice"}','person1'),('x:user:bob','{"type":"Person","preferredUsername":"bob"}','person2'),('x:collection:home','{"type":"Collection","name":"Home"}','collection'),('x:post:article','{"type":"Article","name":"A title","content":"An article"}','article')`, `UPDATE object_version SET quote_of='x:post:article' WHERE object_id='x:post:one' AND content_hash='b';
	UPDATE object_version SET quote_of='x:post:hidden' WHERE object_id='x:post:article';
	INSERT INTO object_gone VALUES('x:post:gone','2026-01-03T00:00:00Z')`, `INSERT INTO archive_attachment VALUES('x:post:one','draft.txt','private draft')`, `INSERT INTO media VALUES('https://example.test/a','sha256:abc','image/png'),('https://example.test/motion','sha256:def','video/quicktime'),('https://example.test/other','sha256:ghi','video/mp4')`, `INSERT INTO activity(type,kind,actor,object,published_at,document,ref) VALUES('Create','Create','x:user:alice','x:post:one','2026-01-01T00:00:00Z','{}','02iVPltV')`, `INSERT INTO activity(type,kind,actor,object,document) VALUES('Like','Like','x:user:alice','x:post:gone','{}'),('Undo','Like','x:user:alice','x:post:gone','{}'),('Like','Like','x:user:alice','x:post:one','{}'),('Create','Create','x:user:alice','x:post:hidden','{}')`, `INSERT INTO activity_dropped VALUES(4,'2026-01-04T00:00:00Z'); INSERT INTO activity_hidden VALUES(5,'2026-01-04T00:00:00Z')`, `INSERT INTO activity_public VALUES(1,'2026-01-03T00:00:00Z'); INSERT INTO activity_alias VALUES(1,'hello')`}
	for _, q := range sqls {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	files := filepath.Join(d, "files")
	os.Mkdir(files, 0700)
	os.WriteFile(filepath.Join(files, "abc"), []byte("image"), 0600)
	os.WriteFile(filepath.Join(files, "def"), []byte("motion"), 0600)
	os.WriteFile(filepath.Join(files, "ghi"), []byte("other video"), 0600)
	s, e := store.Open(filepath.Join(d, "archive.db"), filepath.Join(d, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	stats, e := MigrateV1(ctx, path, files, s)
	if e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(path)
	if sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatal("v1 database changed")
	}
	if stats.Versions != 5 || stats.Blobs != 4 || stats.Publications != 2 {
		t.Fatalf("%+v", stats)
	}
	cs, e := s.ListContainers(ctx, "admin", "feed", 10)
	if e != nil || len(cs) != 1 {
		t.Fatalf("%v %v", cs, e)
	}
	entries, e := s.ReadContainerEntries(ctx, "admin", cs[0].ID, true)
	if e != nil || len(entries) != 5 {
		t.Fatalf("%v %v", entries, e)
	}
	var gone, undone, post bool
	for _, v := range entries {
		if v.NativeID == "gone" && v.State == "gone" {
			gone = true
		}
		if v.Kind == "like" && v.State == "undone" {
			undone = true
		}
		if v.NativeID == "one" && v.Text == "second" {
			post = true
		}
	}
	if !gone || !undone || !post {
		t.Fatalf("entries: %+v", entries)
	}
	check, e := sql.Open("sqlite", filepath.Join(d, "archive.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer check.Close()
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM entry_revision WHERE text='first'`, 1},
		{`SELECT count(*) FROM account WHERE native_id='alice' AND name='Alice' AND is_self=1 AND person_id=1`, 1},
		{`SELECT count(*) FROM account WHERE native_id='bob' AND name='bob'`, 1},
		{`SELECT count(*) FROM entry WHERE native_id IN ('alice','bob','home')`, 0},
		{`SELECT count(*) FROM entry WHERE native_id='article' AND json_extract(attrs,'$.title')='A title'`, 1},
		{`SELECT count(*) FROM entry_blob WHERE kind='draft'`, 1},
		{`SELECT count(*) FROM entry_blob WHERE kind='image'`, 1},
		{`SELECT count(*) FROM entry_blob WHERE kind='video' AND still_sha256 IS NULL`, 1},
		{`SELECT count(*) FROM entry_blob motion JOIN entry_blob still ON motion.entry_id=still.entry_id AND motion.still_sha256=still.sha256 WHERE motion.kind='video' AND still.kind='image'`, 1},
		{`SELECT count(*) FROM entry WHERE state='deleted' AND text='' AND attrs IS NULL`, 1},
		{`SELECT count(*) FROM entry WHERE kind='like' AND state='undone'`, 2},
		{`SELECT count(*) FROM entry WHERE native_id='like:alice:one' AND ref_native_id='one'`, 1},
		{`SELECT count(*) FROM entry WHERE native_id LIKE 'activity/%'`, 0},
		{`SELECT count(*) FROM account WHERE source='x' AND native_id='alice' AND is_self=1`, 1},
	} {
		var n int
		if e = check.QueryRow(tc.query).Scan(&n); e != nil || n != tc.want {
			t.Fatalf("%s: %d %v", tc.query, n, e)
		}
	}
	for _, item := range []struct {
		native, ref, alias string
		public             bool
	}{
		{native: "one", ref: "02iVPltV", alias: "hello", public: true},
		{native: "article", public: true},
		{native: "hidden"},
	} {
		id, err := s.EntryID(ctx, "x", item.native)
		if err != nil {
			t.Fatal(err)
		}
		ref, alias, err := s.WebPublication(ctx, "entry", id)
		if err != nil || (ref != "") != item.public || (item.ref != "" && item.ref != ref) || alias != item.alias {
			t.Fatalf("publication of %s: %q, %q (%v)", item.native, ref, alias, err)
		}
	}
}

func TestBatchVersions(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	path := filepath.Join(d, "v1.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile("testdata/v1-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 502; i++ {
		doc := fmt.Sprintf(`{"type":"Note","content":"version %d"}`, i)
		if _, err = db.Exec(`INSERT INTO object_version(object_id,document,content_hash) VALUES('x:post:one',?,?)`, doc, fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := store.Open(filepath.Join(d, "archive.db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = MigrateV1(ctx, path, "", s); err != nil {
		t.Fatal(err)
	}
	check, err := sql.Open("sqlite", filepath.Join(d, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var n int
	var first, last string
	if err = check.QueryRow(`SELECT count(*),min(CASE WHEN rev=1 THEN text END),min(CASE WHEN rev=501 THEN text END) FROM entry_revision`).Scan(&n, &first, &last); err != nil {
		t.Fatal(err)
	}
	if n != 501 || first != "version 0" || last != "version 500" {
		t.Fatalf("revisions %d %q %q", n, first, last)
	}
}

func TestSplitKeepsTheTypeWhereTheSourceDoes(t *testing.T) {
	for in, want := range map[string][2]string{
		"weibo:post:123":      {"weibo", "123"},
		"github:repo:a/b":     {"github", "a/b"},
		"zhihu:answer:2076":   {"zhihu", "answer:2076"},
		"zhihu:pin:17":        {"zhihu", "pin:17"},
		"zhihu:highlight:9":   {"zhihu", "highlight:9"},
		"zhihu:user:abcdef01": {"zhihu", "abcdef01"},
		"plain":               {"v1", "plain"},
	} {
		if source, native := split(in); source != want[0] || native != want[1] {
			t.Errorf("%s -> %s %s, want %v", in, source, native, want)
		}
	}
}

// A migrated item must carry the id its data source writes for it: if it did not, the first run of the source
// would write every item again as a new one.
func TestMigratedIdsAreTheIdsTheSourcesWrite(t *testing.T) {
	for v1, want := range map[string][2]string{
		"weibo:post:4055275600239132":               {"weibo", "4055275600239132"},
		"weibo:comment:4132110313375168":            {"weibo", "4132110313375168"},
		"x:post:2084721463089902074":                {"x", "2084721463089902074"},
		"xiaohongshu:note:6ab624cd0000000018029f04": {"xiaohongshu", "6ab624cd0000000018029f04"},
		"douyin:video:7177731116768480527":          {"douyin", "7177731116768480527"},
		"github:repo:iutinvg/compass":               {"github", "iutinvg/compass"},
		"zhihu:answer:156171761":                    {"zhihu", "answer:156171761"},
		"zhihu:highlight:2099500473053197557":       {"zhihu", "highlight:2099500473053197557"},
		"bilibili:video:BV1WqpS66E7w":               {"bilibili", "video:BV1WqpS66E7w"},
		"bilibili:dynamic:1113557107180830724":      {"bilibili", "dynamic:1113557107180830724"},
	} {
		if src, native := split(v1); src != want[0] || native != want[1] {
			t.Errorf("%s migrates to %s %s, the source writes %s %s", v1, src, native, want[0], want[1])
		}
	}
}
