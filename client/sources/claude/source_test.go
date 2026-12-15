package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func lines(t *testing.T, rs []record) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range rs {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestSessionKeepsWordsAndToolNamesOnly(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	rs, err := parse("testdata/project/session1.jsonl", "claude-laptop", "laptop", nil)
	if err != nil {
		t.Fatal(err)
	}
	all := string(bytes.Join(func() [][]byte {
		var bs [][]byte
		for _, r := range lines(t, rs) {
			b, _ := json.Marshal(r)
			bs = append(bs, b)
		}
		return bs
	}(), []byte("\n")))
	for _, leaked := range []string{"hidden", "secret.txt", "sk-abcdef", "giant tool output", "sub-agent", "Caveat", "command-name"} {
		if strings.Contains(all, leaked) {
			t.Fatalf("%q leaked into the records: %s", leaked, all)
		}
	}
	ls := lines(t, rs)
	if len(ls) != 7 { // two accounts, the container, then user, tool event, answer, user
		t.Fatalf("got %d records: %s", len(ls), all)
	}
	container := ls[2]
	meta := container["meta"].(map[string]any)
	if container["title"] != "Fix the login bug" || meta["platform"] != "Claude Code" || meta["device"] != "laptop" || meta["cwd"] != "/Users/alex/work/app" {
		t.Fatalf("container %v", container)
	}
	if ls[0]["name"] != "Alex" || ls[0]["is_self"] != true || ls[1]["name"] != "Claude" {
		t.Fatalf("accounts %v %v", ls[0], ls[1])
	}
	// The tool call is an event with the tool's name only, and the chain walks past the dropped tool result.
	tool, answer := ls[4], ls[5]
	if tool["kind"] != "event" || tool["attrs"].(map[string]any)["tools"].([]any)[0] != "Bash" {
		t.Fatalf("tool %v", tool)
	}
	if answer["ref_native_id"] != "session1/a2" || answer["text"] != "The bug was a missing check. Fixed." {
		t.Fatalf("answer %v", answer)
	}
}

func TestTitleFallsBackToTheFirstWords(t *testing.T) {
	rs, err := parse("testdata/project/session2.jsonl", "claude-laptop", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	title := lines(t, rs)[2]["title"].(string)
	if !strings.HasPrefix(title, "Explain what this project is for") || !strings.HasSuffix(title, "…") || len([]rune(title)) != 61 {
		t.Fatalf("title %q", title)
	}
}

func TestStableAndTargeted(t *testing.T) {
	a, _ := parse("testdata/project/session1.jsonl", "s", "d", nil)
	b, _ := parse("testdata/project/session1.jsonl", "s", "d", nil)
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if string(x) != string(y) {
		t.Fatal("unstable output")
	}
	if rs, _ := parse("testdata/project/session1.jsonl", "s", "d", map[string]bool{"other": true}); len(rs) != 0 {
		t.Fatal("a target that is not this session must skip it")
	}
}

func TestSyncReadsSessionsNotSubAgents(t *testing.T) {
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
	if err := syncDir(context.Background(), "testdata", "claude-laptop", "laptop", server.URL, "token", ""); err != nil {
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
		t.Fatalf("want the two sessions and no sub-agent run, got %d containers", containers)
	}
}

func TestGolden(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	var all []record
	for _, name := range []string{"session1", "session2"} {
		rs, err := parse("testdata/project/"+name+".jsonl", "claude-laptop", "laptop", nil)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, rs...)
	}
	var out bytes.Buffer
	for _, r := range all {
		b, _ := json.Marshal(r)
		out.Write(b)
		out.WriteByte('\n')
	}
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		os.WriteFile("testdata/golden.ndjson", out.Bytes(), 0o644)
	}
	want, _ := os.ReadFile("testdata/golden.ndjson")
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("golden differs; run UPDATE_GOLDEN=1 go test and review the diff\n%s", out.String())
	}
}
