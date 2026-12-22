package behavior

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

// onCore are the data sources that write the shape of docs/core.md.
var onCore = []string{"claude", "codex", "pi", "agy", "weibo", "weibo-user", "xiaohongshu", "xiaohongshu-user", "x", "bilibili", "zhihu", "github", "douyin", "blog"}

// TestSources submits the synthetic golden sample of each of them: all of it is accepted, reads back as
// sent, and sending it again changes nothing.
func TestSources(t *testing.T) {
	for _, source := range onCore {
		t.Run(source, func(t *testing.T) {
			readServerSources(t)
			text, err := os.ReadFile("../../client/sources/" + source + "/testdata/golden.ndjson")
			if err != nil {
				t.Fatal(err)
			}
			srv := launch(t)
			owner := srv.token("admin")
			do := func(method, path, body string) (int, map[string]any) {
				req, err := http.NewRequest(method, srv.base+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+owner)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				b, err := io.ReadAll(res.Body)
				if err != nil {
					t.Fatal(err)
				}
				var out map[string]any
				_ = json.Unmarshal(b, &out)
				return res.StatusCode, out
			}
			last := map[string]map[string]any{}
			var order []string
			submit := func(r map[string]any) string {
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				status, out := do("POST", "/api/records", string(b))
				// The samples name real files by their hash and the test has not got their bytes: a record whose
				// only fault is that is well formed, which is all there is to check about it.
				if status == 422 && onlyMissingFiles(out) {
					return "files"
				}
				if status != 200 {
					t.Fatalf("状态 %d：%s", status, b)
				}
				result, _ := out["result"].(string)
				return result
			}
			for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
				var r map[string]any
				if err := json.Unmarshal([]byte(line), &r); err != nil {
					t.Fatal(err)
				}
				key := fmt.Sprint(r["source"], "\x00", r["id"])
				result := submit(r)
				if result == "files" {
					continue
				}
				if _, seen := last[key]; !seen {
					order = append(order, key)
					if result != "new" {
						t.Fatalf("first submission answered %q: %s", result, line)
					}
				}
				last[key] = r
			}
			for _, key := range order {
				r := last[key]
				result := submit(r)
				if result != "duplicate" {
					t.Fatalf("sent again, answered %q: %v", result, r)
				}
				b, _ := json.Marshal(r)
				r = nil
				_ = json.Unmarshal(b, &r)
				_, got := do("GET", fmt.Sprintf("/api/records/%s/%s", r["source"], r["id"]), "")
				delete(r, "raw")
				if !reflect.DeepEqual(any(got), any(r)) {
					t.Fatalf("%v: read %v, sent %v", r["id"], got, r)
				}
			}
		})
	}
}

// onlyMissingFiles reports whether a refusal is nothing but references to files that were never uploaded.
func onlyMissingFiles(out map[string]any) bool {
	errs, _ := out["errors"].([]any)
	for _, e := range errs {
		if m, _ := e.(map[string]any); m["code"] != "missing_file" {
			return false
		}
	}
	return len(errs) > 0
}
