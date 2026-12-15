package main

import (
	"bufio"
	"encoding/json"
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
	rs, e := parse(filepath.Join(sessions, "session.jsonl"), "codex-mini-eu", "laptop")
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
	a, _ := parse("testdata/session.jsonl", "source", "device")
	b, _ := parse("testdata/session.jsonl", "source", "device")
	if string(canonical(a)) != string(canonical(b)) {
		t.Fatal("unstable output")
	}
	if !strings.Contains(string(canonical(a)), "environment_context") || len(a) != 6 {
		t.Fatal("envelope should be container metadata only")
	}
}
