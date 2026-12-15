package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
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
	p := filepath.Join(d, "session.jsonl")
	b, _ := os.ReadFile("testdata/session.jsonl")
	os.WriteFile(p, b, 0600)
	rs, e := parse(p, "pi-mini-eu", "desktop")
	if e != nil {
		t.Fatal(e)
	}
	f, _ := os.Open("testdata/golden.ndjson")
	defer f.Close()
	sc := bufio.NewScanner(f)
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
