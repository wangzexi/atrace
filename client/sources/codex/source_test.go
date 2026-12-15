package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clean(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, w := range x {
			if clean(w) == nil {
				delete(x, k)
			}
		}
		return x
	case []any:
		for i := range x {
			clean(x[i])
		}
		return x
	case string:
		if x == "" {
			return nil
		}
	case float64:
		if x == 0 {
			return nil
		}
	case bool:
		if !x {
			return nil
		}
	}
	return v
}
func canonical(v any) []byte { clean(v); b, _ := json.Marshal(v); return b }
func TestGolden(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	d := t.TempDir()
	sessions := filepath.Join(d, "sessions")
	if e := os.Mkdir(sessions, 0700); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile("testdata/session.jsonl")
	if e := os.WriteFile(filepath.Join(sessions, "session.jsonl"), b, 0600); e != nil {
		t.Fatal(e)
	}
	rs, e := parse(filepath.Join(sessions, "session.jsonl"), "codex-mini-eu", "laptop", nil)
	if e != nil {
		t.Fatal(e)
	}
	golden, _ := os.Open("testdata/golden.ndjson")
	defer golden.Close()
	sc := bufio.NewScanner(golden)
	for i, r := range rs {
		if !sc.Scan() {
			t.Fatalf("golden ended at %d", i)
		}
		var want, got any
		json.Unmarshal(sc.Bytes(), &want)
		actual, _ := json.Marshal(r)
		json.Unmarshal(actual, &got)
		if string(canonical(got)) != string(canonical(want)) {
			t.Fatalf("record %d differs: %s", i, actual)
		}
	}
	if sc.Scan() {
		t.Fatal("golden has extra records")
	}
}
func TestStableIDs(t *testing.T) {
	a, _ := parse("testdata/session.jsonl", "source", "device", nil)
	b, _ := parse("testdata/session.jsonl", "source", "device", nil)
	if string(canonical(a)) != string(canonical(b)) {
		t.Fatal("unstable output")
	}
	if !strings.Contains(string(canonical(a)), "environment_context") || len(a) != 6 {
		t.Fatal("envelope should be container metadata only")
	}
}

func TestTarget(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile("testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	const id = "session-codex"
	header, _, _ := bytes.Cut(data, []byte("\n"))
	other := append(bytes.ReplaceAll(header, []byte(id), []byte("other")), []byte("\ninvalid body")...)
	for file, raw := range map[string][]byte{"a.jsonl": other, "b.jsonl": data, "c.jsonl": []byte("unread")} {
		if err := os.WriteFile(filepath.Join(dir, file), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	received := make(chan string, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/put" {
			t.Error(r.Method, r.URL.Path)
		}
		scan := bufio.NewScanner(r.Body)
		for scan.Scan() {
			var rec struct {
				Type      string
				ID        string `json:"native_id"`
				Container string `json:"container_native_id"`
			}
			if err := json.Unmarshal(scan.Bytes(), &rec); err != nil {
				t.Error(err)
			}
			if rec.Type == "container" {
				received <- rec.ID
			}
			if rec.Type == "entry" && rec.Container != id {
				t.Error(rec.Container)
			}
		}
	}))
	defer srv.Close()
	if err := syncDir(t.Context(), dir, "notes", "desktop", srv.URL, "", id); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 || <-received != id {
		t.Fatal("wrong session")
	}
}
