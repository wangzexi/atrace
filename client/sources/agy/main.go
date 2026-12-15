package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type blob struct {
	Idx                      int `json:"idx"`
	Kind, SHA256, Name, MIME string
}
type record struct {
	Type, Source, NativeID, Kind, Name                                 string
	IsSelf                                                             bool `json:"is_self,omitempty"`
	Title, HeadNativeID, ContainerNativeID, ActorNativeID, RefNativeID string
	Meta                                                               json.RawMessage `json:"meta,omitempty"`
	CreatedAt, UpdatedAt, TS, Seq, ObservedAt                          int64
	Text                                                               string
	Attrs                                                              json.RawMessage
	Blobs                                                              []blob
}

func (r record) MarshalJSON() ([]byte, error) {
	type wire struct {
		Type              string          `json:"type"`
		Source            string          `json:"source"`
		NativeID          string          `json:"native_id"`
		Kind              string          `json:"kind"`
		Name              string          `json:"name,omitempty"`
		IsSelf            bool            `json:"is_self"`
		Title             string          `json:"title,omitempty"`
		HeadNativeID      string          `json:"head_native_id,omitempty"`
		Meta              json.RawMessage `json:"meta,omitempty"`
		CreatedAt         int64           `json:"created_at,omitempty"`
		UpdatedAt         int64           `json:"updated_at,omitempty"`
		ContainerNativeID string          `json:"container_native_id,omitempty"`
		ActorNativeID     string          `json:"actor_native_id,omitempty"`
		RefNativeID       string          `json:"ref_native_id,omitempty"`
		TS                int64           `json:"ts,omitempty"`
		Seq               int64           `json:"seq,omitempty"`
		Text              string          `json:"text,omitempty"`
		Attrs             json.RawMessage `json:"attrs,omitempty"`
		ObservedAt        int64           `json:"observed_at,omitempty"`
		Blobs             []blob          `json:"blobs,omitempty"`
	}
	return json.Marshal(wire{r.Type, r.Source, r.NativeID, r.Kind, r.Name, r.IsSelf, r.Title, r.HeadNativeID, r.Meta, r.CreatedAt, r.UpdatedAt, r.ContainerNativeID, r.ActorNativeID, r.RefNativeID, r.TS, r.Seq, r.Text, r.Attrs, r.ObservedAt, r.Blobs})
}

var secretPatterns = []*regexp.Regexp{regexp.MustCompile(`(?s)-----BEGIN [^-\n]*PRIVATE KEY-----.*?-----END [^-\n]*PRIVATE KEY-----`), regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]+|ghp_[A-Za-z0-9_]+|gho_[A-Za-z0-9_]+|AKIA[0-9A-Z]{16})\b`)}

func redact(s string) string {
	for _, r := range secretPatterns {
		s = r.ReplaceAllString(s, "[REDACTED_SECRET]")
	}
	return s
}
func str(v any) string         { s, _ := v.(string); return s }
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func millis(v any) int64       { t, _ := time.Parse(time.RFC3339Nano, str(v)); return t.UnixMilli() }

// Antigravity stores each step as a protobuf message. This reader follows a path of field numbers and returns
// the length-delimited values found there; no protobuf library is needed for the few fields used.
func varint(b []byte) (uint64, int) {
	var v uint64
	for i, c := range b {
		if i > 9 {
			break
		}
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// fields lists the length-delimited values and the varint values of one message by field number.
func fields(b []byte) (bytesOf map[int][][]byte, numbers map[int]uint64) {
	bytesOf, numbers = map[int][][]byte{}, map[int]uint64{}
	for len(b) > 0 {
		tag, n := varint(b)
		if n == 0 {
			return
		}
		b = b[n:]
		field, wire := int(tag>>3), tag&7
		switch wire {
		case 0:
			v, n := varint(b)
			if n == 0 {
				return
			}
			numbers[field] = v
			b = b[n:]
		case 1:
			if len(b) < 8 {
				return
			}
			b = b[8:]
		case 5:
			if len(b) < 4 {
				return
			}
			b = b[4:]
		case 2:
			l, n := varint(b)
			if n == 0 || uint64(len(b)-n) < l {
				return
			}
			bytesOf[field] = append(bytesOf[field], b[n:n+int(l)])
			b = b[n+int(l):]
		default:
			return
		}
	}
	return
}

// at follows a path of field numbers into nested messages and returns the first value there.
func at(b []byte, path ...int) []byte {
	for _, f := range path {
		vs, _ := fields(b)
		if len(vs[f]) == 0 {
			return nil
		}
		b = vs[f][0]
	}
	return b
}

func stepTime(meta []byte) int64 {
	_, numbers := fields(at(meta, 1))
	return int64(numbers[1])*1000 + int64(numbers[2])/1e6
}

// The step types read: 14 the owner's input, 15 the assistant's reply, 132 a tool call. Others are internal.
const (
	stepUser      = 14
	stepAssistant = 15
	stepTool      = 132
)

type summary struct {
	title, cwd string
	nested     bool
}

func summaries(dir string) map[string]summary {
	out := map[string]summary{}
	db, e := sql.Open("sqlite", "file:"+filepath.Join(dir, "..", "conversation_summaries.db")+"?mode=ro")
	if e != nil {
		return out
	}
	defer db.Close()
	rows, e := db.Query("select conversation_id, title, workspace_uris, parent_conversation_id from conversation_summaries")
	if e != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, uris, parent string
		if rows.Scan(&id, &title, &uris, &parent) != nil {
			continue
		}
		var list []string
		json.Unmarshal([]byte(uris), &list)
		cwd := ""
		if len(list) > 0 {
			cwd = redact(strings.TrimPrefix(list[0], "file://"))
		}
		out[id] = summary{title: redact(title), cwd: cwd, nested: parent != ""}
	}
	return out
}

func parse(path, source, device string, known map[string]summary, targets map[string]bool) ([]record, error) {
	id := strings.TrimSuffix(filepath.Base(path), ".db")
	info := known[id]
	if info.nested || (len(targets) > 0 && !targets[id]) {
		return nil, nil
	}
	delete(targets, id)
	db, e := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if e != nil {
		return nil, e
	}
	defer db.Close()
	rows, e := db.Query("select idx, step_type, metadata, step_payload from steps order by idx")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []record
	var created, last int64
	head := ""
	for rows.Next() {
		var idx, kind int
		var meta, payload []byte
		if e = rows.Scan(&idx, &kind, &meta, &payload); e != nil {
			return nil, e
		}
		var text, actor string
		var tools []string
		switch kind {
		case stepUser:
			text, actor = redact(string(at(payload, 19, 2))), "user"
		case stepAssistant:
			text, actor = redact(string(at(payload, 20, 1))), "assistant"
		case stepTool:
			if name := redact(string(at(payload, 5, 4, 2))); name != "" {
				tools, actor = []string{name}, "assistant"
			}
		}
		if (text == "" && len(tools) == 0) || actor == "" {
			continue
		}
		ts := stepTime(meta)
		if created == 0 {
			created = ts
		}
		last = ts
		entryKind := "message"
		var attrs json.RawMessage
		if len(tools) > 0 {
			attrs, _ = json.Marshal(map[string]any{"tools": tools})
			entryKind = "event"
		}
		native := fmt.Sprintf("%s/%d", id, idx)
		out = append(out, record{Type: "entry", Source: source, NativeID: native, ContainerNativeID: id, ActorNativeID: actor, Kind: entryKind, RefNativeID: head, TS: ts, Seq: int64(idx), ObservedAt: ts, Text: text, Attrs: attrs})
		head = native
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if len(out) == 0 {
		return nil, nil
	}
	marks := map[string]string{"platform": "Antigravity"}
	if info.cwd != "" {
		marks["cwd"] = info.cwd
	}
	if device != "" {
		marks["device"] = device
	}
	meta, _ := json.Marshal(marks)
	title := info.title
	// A conversation without a title is called by what it began with: the first line of the owner's words.
	if title == "" {
		for _, r := range out {
			if r.ActorNativeID == "user" && r.Kind == "message" {
				title = strings.Split(strings.TrimSpace(r.Text), "\n")[0]
				if t := []rune(title); len(t) > 60 {
					title = string(t[:60]) + "…"
				}
				break
			}
		}
	}
	selfName := strings.TrimSpace(os.Getenv("ATRACE_SELF_NAME"))
	if selfName == "" {
		selfName = "Me"
	}
	return append([]record{{Type: "account", Source: source, NativeID: "user", Name: selfName, IsSelf: true}, {Type: "account", Source: source, NativeID: "assistant", Name: "Antigravity"}, {Type: "container", Source: source, NativeID: id, Kind: "ai", Title: title, HeadNativeID: head, Meta: meta, CreatedAt: created, UpdatedAt: last}}, out...), nil
}
func put(ctx context.Context, server, token string, rs []record) error {
	var b bytes.Buffer
	for _, r := range rs {
		if err := json.NewEncoder(&b).Encode(r); err != nil {
			return err
		}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/v1/put", &b)
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("put: %s: %s", resp.Status, string(body))
	}
	return nil
}
func syncDir(ctx context.Context, dir, source, device, server, token, target string) error {
	if source == "" || server == "" {
		return fmt.Errorf("server and source required")
	}
	targets := map[string]bool{}
	if target != "" {
		for _, id := range strings.Split(target, ",") {
			targets[id] = true
		}
	}
	files, e := filepath.Glob(filepath.Join(dir, "*.db"))
	if e != nil {
		return e
	}
	sort.Strings(files)
	known := summaries(dir)
	for _, path := range files {
		rs, e := parse(path, source, device, known, targets)
		if e != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), e)
		}
		for len(rs) > 0 {
			n, size := 0, 0
			for n < len(rs) && n < 1000 {
				b, _ := json.Marshal(rs[n])
				if len(b)+1 > 4<<20 {
					return fmt.Errorf("record exceeds API size limit")
				}
				if size+len(b)+1 > 4<<20 {
					break
				}
				size += len(b) + 1
				n++
			}
			if e = put(ctx, server, token, rs[:n]); e != nil {
				return e
			}
			rs = rs[n:]
		}
		if target != "" && len(targets) == 0 {
			break
		}
	}
	return nil
}
func main() {
	if len(os.Args) < 2 || os.Args[1] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: agy-source sync")
		os.Exit(2)
	}
	f := flag.NewFlagSet("sync", flag.ExitOnError)
	home, _ := os.UserHomeDir()
	server := f.String("server", os.Getenv("ATRACE_SERVER"), "server")
	token := f.String("token", os.Getenv("ATRACE_TOKEN"), "token")
	source := f.String("source", os.Getenv("ATRACE_SOURCE"), "source")
	device := f.String("device", os.Getenv("ATRACE_DEVICE"), "device")
	target := f.String("target", os.Getenv("ATRACE_TARGET"), "session native ID")
	dir := f.String("dir", filepath.Join(home, ".gemini", "antigravity-cli", "conversations"), "conversations directory")
	_ = f.Parse(os.Args[2:])
	if e := syncDir(context.Background(), *dir, *source, *device, *server, *token, *target); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
