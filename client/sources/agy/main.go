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

	_ "modernc.org/sqlite"
)

// The records, in the shape of docs/core.md: every key of a type is written, null or [] for nothing.
type account struct {
	Type   string `json:"type"`
	Source string `json:"source"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Raw    any    `json:"raw"`
}

type session struct {
	Type   string  `json:"type"`
	Source string  `json:"source"`
	ID     string  `json:"id"`
	Title  *string `json:"title"`
	Head   *string `json:"head"`
	Meta   meta    `json:"meta"`
	TS     *int64  `json:"ts"`
	Raw    any     `json:"raw"`
}

type meta struct {
	Platform    *string `json:"platform"`
	CWD         *string `json:"cwd"`
	Device      *string `json:"device"`
	Environment *string `json:"environment"`
}

type message struct {
	Type    string   `json:"type"`
	Source  string   `json:"source"`
	ID      string   `json:"id"`
	Author  string   `json:"author"`
	Session string   `json:"session"`
	Ref     *string  `json:"ref"`
	Text    *string  `json:"text"`
	Files   []any    `json:"files"`
	Tools   []string `json:"tools"`
	TS      *int64   `json:"ts"`
	Raw     any      `json:"raw"`
}

// text and moment give null for what is not there.
func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func moment(ms int64) *int64 {
	if ms <= 0 {
		return nil
	}
	return &ms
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

func parse(path, source, device string, known map[string]summary, targets map[string]bool) ([]any, error) {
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
	var out []any
	var created int64
	var first string
	head := ""
	for rows.Next() {
		var idx, kind int
		var meta, payload []byte
		if e = rows.Scan(&idx, &kind, &meta, &payload); e != nil {
			return nil, e
		}
		var words, actor string
		var tools []string
		switch kind {
		case stepUser:
			words, actor = redact(string(at(payload, 19, 2))), "user"
		case stepAssistant:
			words, actor = redact(string(at(payload, 20, 1))), "assistant"
		case stepTool:
			if name := redact(string(at(payload, 5, 4, 2))); name != "" {
				tools, actor = []string{name}, "assistant"
			}
		}
		if (words == "" && len(tools) == 0) || actor == "" {
			continue
		}
		ts := stepTime(meta)
		if created == 0 {
			created = ts
		}
		if tools == nil {
			tools = []string{}
		}
		if first == "" && actor == "user" && len(tools) == 0 {
			first = words
		}
		native := fmt.Sprintf("%s/%d", id, idx)
		out = append(out, message{Type: "message", Source: source, ID: native, Author: actor, Session: id, Ref: text(head), Text: text(words), Files: []any{}, Tools: tools, TS: moment(ts)})
		head = native
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if len(out) == 0 {
		return nil, nil
	}
	title := info.title
	// A conversation without a title is called by what it began with: the first line of the owner's words.
	if title == "" {
		title = strings.Split(strings.TrimSpace(first), "\n")[0]
		if t := []rune(title); len(t) > 60 {
			title = string(t[:60]) + "…"
		}
	}
	selfName := strings.TrimSpace(os.Getenv("ATRACE_SELF_NAME"))
	if selfName == "" {
		selfName = "Me"
	}
	return append([]any{
		account{Type: "account", Source: source, ID: "user", Name: selfName},
		account{Type: "account", Source: source, ID: "assistant", Name: "Antigravity"},
		session{Type: "session", Source: source, ID: id, Title: text(title), Head: text(head), Meta: meta{Platform: text("Antigravity"), CWD: text(info.cwd), Device: text(device)}, TS: moment(created)},
	}, out...), nil
}

// submit sends one record. A refusal is returned as the server worded it: it names what to fix.
func submit(ctx context.Context, server, token string, record any) error {
	body, e := json.Marshal(record)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/api/records", bytes.NewReader(body))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	answer, e := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if e != nil {
		return e
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("submit: %s: %s", resp.Status, answer)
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
		for _, r := range rs {
			if e = submit(ctx, server, token, r); e != nil {
				return e
			}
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
