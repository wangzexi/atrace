package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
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

func str(v any) string         { s, _ := v.(string); return s }
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func millis(v any) int64 {
	t, err := time.Parse(time.RFC3339Nano, str(v))
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

var secretPatterns = []*regexp.Regexp{regexp.MustCompile(`(?s)-----BEGIN [^-\n]*PRIVATE KEY-----.*?-----END [^-\n]*PRIVATE KEY-----`), regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]+|ghp_[A-Za-z0-9_]+|gho_[A-Za-z0-9_]+|AKIA[0-9A-Z]{16})\b`)}

func redact(s string) string {
	for _, r := range secretPatterns {
		s = r.ReplaceAllString(s, "[REDACTED_SECRET]")
	}
	return s
}
func blocks(v any) (string, []string) {
	if s, ok := v.(string); ok {
		return redact(s), nil
	}
	var text string
	var tools []string
	for _, x := range v.([]any) {
		m := obj(x)
		switch str(m["type"]) {
		case "input_text", "output_text", "text":
			text += redact(str(m["text"]))
		case "toolCall", "tool_call":
			tools = append(tools, redact(str(m["name"])))
		}
	}
	return text, tools
}
func parse(path, source, device string, targets map[string]bool) ([]any, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 32<<20)
	var id, cwd, title, head, environment, first string
	system := false
	var created int64
	var out []any
	parents := map[string]string{}
	kept := map[string]bool{}
	seq := int64(0)
	for sc.Scan() {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		seq++
		var m map[string]any
		if e = json.Unmarshal(raw, &m); e != nil {
			return nil, e
		}
		typ := str(m["type"])
		if typ == "session" {
			id = str(m["id"])
			if len(targets) > 0 && !targets[id] {
				return nil, nil
			}
			delete(targets, id)
			cwd = redact(str(m["cwd"]))
			created = millis(m["timestamp"])
			continue
		}
		if id == "" {
			continue
		}
		if nid := str(m["id"]); nid != "" {
			parents[nid] = str(m["parentId"])
		}
		if typ == "session_info" {
			title = redact(str(m["name"]))
			continue
		}
		item := str(m["id"])
		if item == "" {
			continue
		}
		var words, actor string
		var tools []string
		switch typ {
		case "message":
			msg := obj(m["message"])
			actor = str(msg["role"])
			if actor != "user" && actor != "assistant" {
				continue
			}
			words, tools = blocks(msg["content"])
		case "compaction", "branch_summary":
			actor = "system"
			system = true
			words = redact(str(m["summary"]))
		default:
			continue
		}
		if words == "" && len(tools) == 0 {
			continue
		}
		var ref string
		for cur := str(m["parentId"]); cur != ""; cur = parents[cur] {
			if kept[cur] {
				ref = id + "/" + cur
				break
			}
		}
		if tools == nil {
			tools = []string{}
		}
		native := id + "/" + item
		if strings.HasPrefix(strings.TrimSpace(words), "<environment_context>") {
			if environment == "" {
				environment = words
			}
			continue
		}
		kept[item] = true
		if first == "" && actor == "user" {
			first = words
		}
		out = append(out, message{Type: "message", Source: source, ID: native, Author: actor, Session: id, Ref: text(ref), Text: text(words), Files: []any{}, Tools: tools, TS: moment(millis(m["timestamp"]))})
		head = native
	}
	if e = sc.Err(); e != nil {
		return nil, e
	}
	if id == "" {
		return nil, nil
	}
	if title == "" {
		title = strings.Split(strings.TrimSpace(first), "\n")[0]
	}
	selfName := strings.TrimSpace(os.Getenv("ATRACE_SELF_NAME"))
	if selfName == "" {
		selfName = "Me"
	}
	accounts := []any{
		account{Type: "account", Source: source, ID: "user", Name: selfName},
		account{Type: "account", Source: source, ID: "assistant", Name: "Pi"},
	}
	if system {
		accounts = append(accounts, account{Type: "account", Source: source, ID: "system", Name: "System"})
	}
	accounts = append(accounts, session{Type: "session", Source: source, ID: id, Title: text(title), Head: text(head), Meta: meta{Platform: text("Pi"), CWD: text(cwd), Device: text(device), Environment: text(environment)}, TS: moment(created)})
	return append(accounts, out...), nil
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
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		rs, e := parse(path, source, device, targets)
		if e != nil {
			return e
		}
		if len(rs) == 0 {
			return nil
		}

		for _, r := range rs {
			if e = submit(ctx, server, token, r); e != nil {
				return e
			}
		}
		if target != "" && len(targets) == 0 {
			return filepath.SkipAll
		}
		return nil
	})
}
func main() {
	if len(os.Args) < 2 || os.Args[1] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: pi-source sync")
		os.Exit(2)
	}
	f := flag.NewFlagSet("sync", flag.ExitOnError)
	home, _ := os.UserHomeDir()
	server := f.String("server", os.Getenv("ATRACE_SERVER"), "server")
	token := f.String("token", os.Getenv("ATRACE_TOKEN"), "token")
	source := f.String("source", os.Getenv("ATRACE_SOURCE"), "source")
	device := f.String("device", os.Getenv("ATRACE_DEVICE"), "device")
	target := f.String("target", os.Getenv("ATRACE_TARGET"), "session native ID")
	dir := f.String("dir", filepath.Join(home, ".pi", "agent", "sessions"), "sessions directory")
	_ = f.Parse(os.Args[2:])
	if e := syncDir(context.Background(), *dir, *source, *device, *server, *token, *target); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
