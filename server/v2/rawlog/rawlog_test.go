package rawlog

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConcatenatedMembers(t *testing.T) {
	d := t.TempDir()
	for _, id := range []string{"one", "two"} {
		if err := Append(d, "source", id, 0, json.RawMessage(`{"value":1}`)); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(filepath.Join(d, "source", "1970-01.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "\n") != 2 || !strings.Contains(string(b), `"native_id":"two"`) {
		t.Fatal(string(b))
	}
	if err = Append(d, "../escape", "x", 0, json.RawMessage(`{}`)); err == nil {
		t.Fatal("accepted unsafe source")
	}
}
