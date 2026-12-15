package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pbVarint(v uint64) []byte {
	var b []byte
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}
func pbBytes(field int, data []byte) []byte {
	return append(append(pbVarint(uint64(field<<3|2)), pbVarint(uint64(len(data)))...), data...)
}
func pbNumber(field int, v uint64) []byte { return append(pbVarint(uint64(field<<3)), pbVarint(v)...) }
func pbText(field int, s string) []byte   { return pbBytes(field, []byte(s)) }
func cat(parts ...[]byte) []byte          { return bytes.Join(parts, nil) }

type step struct {
	idx, kind int
	at        uint64
	payload   []byte
}

func writeConversation(t *testing.T, dir, id string, steps []step) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, id+".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("create table steps (idx integer primary key, step_type integer, metadata blob, step_payload blob)"); err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		meta := pbBytes(1, cat(pbNumber(1, s.at), pbNumber(2, 500000000)))
		if _, err := db.Exec("insert into steps values (?,?,?,?)", s.idx, s.kind, meta, s.payload); err != nil {
			t.Fatal(err)
		}
	}
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "conversations")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	userStep := func(text string) []byte { return pbBytes(19, cat(pbText(2, text), pbBytes(3, pbText(1, text)))) }
	reply := func(text string) []byte { return pbBytes(20, cat(pbText(1, text), pbText(3, "private reasoning"))) }
	tool := pbBytes(5, pbBytes(4, cat(pbText(1, "call_1"), pbText(2, "run_command"), pbText(3, `{"CommandLine":"cat secret sk-abcdef"}`))))
	writeConversation(t, dir, "c1", []step{
		{0, 14, 1767323045, userStep("Check the build")},
		{1, 15, 1767323046, reply("")}, // reasoning only: nothing said
		{2, 132, 1767323047, tool},
		{3, 17, 1767323048, pbText(24, "RESOURCE_EXHAUSTED internal error")},
		{4, 15, 1767323049, reply("The build passes.")},
	})
	writeConversation(t, dir, "c2", []step{
		{0, 14, 1767400000, userStep("Explain what this project is for, in a long first line that goes on and on and on and on and on")},
		{1, 15, 1767400001, reply("It is an app.")},
	})
	writeConversation(t, dir, "c3", []step{{0, 14, 1767500000, userStep("a sub-agent run")}})
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"create table conversation_summaries (conversation_id text, title text, workspace_uris text, parent_conversation_id text)",
		`insert into conversation_summaries values ('c1','Build check','["file:///Users/alex/work/app"]','')`,
		`insert into conversation_summaries values ('c3','','[]','c1')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func lines(t *testing.T, rs []record) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range rs {
		b, _ := json.Marshal(r)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestConversationKeepsWordsAndToolNamesOnly(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	dir := fixture(t)
	rs, err := parse(filepath.Join(dir, "c1.db"), "agy-laptop", "laptop", summaries(dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	ls := lines(t, rs)
	raw, _ := json.Marshal(ls)
	for _, leaked := range []string{"private reasoning", "secret", "sk-abcdef", "RESOURCE_EXHAUSTED", "CommandLine"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("%q leaked: %s", leaked, raw)
		}
	}
	if len(ls) != 6 { // two accounts, the container, the question, the tool call, the answer
		t.Fatalf("got %d records: %s", len(ls), raw)
	}
	meta := ls[2]["meta"].(map[string]any)
	if ls[2]["title"] != "Build check" || meta["platform"] != "Antigravity" || meta["cwd"] != "/Users/alex/work/app" || meta["device"] != "laptop" {
		t.Fatalf("container %v", ls[2])
	}
	if ls[0]["name"] != "Alex" || ls[1]["name"] != "Antigravity" {
		t.Fatalf("accounts %v %v", ls[0], ls[1])
	}
	tool, answer := ls[4], ls[5]
	if tool["kind"] != "event" || tool["attrs"].(map[string]any)["tools"].([]any)[0] != "run_command" {
		t.Fatalf("tool %v", tool)
	}
	if answer["text"] != "The build passes." || answer["ref_native_id"] != "c1/2" || answer["ts"].(float64) != 1767323049500 {
		t.Fatalf("answer %v", answer)
	}
}

func TestTitleFallsBackToTheFirstWordsAndNestedRunsAreSkipped(t *testing.T) {
	dir := fixture(t)
	rs, err := parse(filepath.Join(dir, "c2.db"), "agy-laptop", "", summaries(dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	title := lines(t, rs)[2]["title"].(string)
	if !strings.HasPrefix(title, "Explain what this project is for") || !strings.HasSuffix(title, "…") || len([]rune(title)) != 61 {
		t.Fatalf("title %q", title)
	}
	if rs, _ := parse(filepath.Join(dir, "c3.db"), "agy-laptop", "", summaries(dir), nil); len(rs) != 0 {
		t.Fatal("a sub-agent run is not a conversation of its own")
	}
	if rs, _ := parse(filepath.Join(dir, "c1.db"), "agy-laptop", "", summaries(dir), map[string]bool{"other": true}); len(rs) != 0 {
		t.Fatal("a target that is not this conversation must skip it")
	}
}

func TestSyncPutsEachConversationOnce(t *testing.T) {
	dir := fixture(t)
	var puts [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/put" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		var b bytes.Buffer
		b.ReadFrom(r.Body)
		puts = append(puts, b.Bytes())
	}))
	defer server.Close()
	if err := syncDir(context.Background(), dir, "agy-laptop", "laptop", server.URL, "token", ""); err != nil {
		t.Fatal(err)
	}
	containers := 0
	for _, p := range puts {
		sc := bufio.NewScanner(bytes.NewReader(p))
		for sc.Scan() {
			var m map[string]any
			json.Unmarshal(sc.Bytes(), &m)
			if m["type"] == "container" {
				containers++
			}
		}
	}
	if containers != 2 {
		t.Fatalf("want two conversations (the nested run skipped), got %d", containers)
	}
}

func TestGolden(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	dir := fixture(t)
	var out bytes.Buffer
	for _, name := range []string{"c1", "c2"} {
		rs, err := parse(filepath.Join(dir, name+".db"), "agy-laptop", "laptop", summaries(dir), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			b, _ := json.Marshal(r)
			out.Write(b)
			out.WriteByte('\n')
		}
	}
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile("testdata/golden.ndjson", out.Bytes(), 0o644)
	}
	want, _ := os.ReadFile("testdata/golden.ndjson")
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("golden differs; run UPDATE_GOLDEN=1 go test and review the diff\n%s", out.String())
	}
}
