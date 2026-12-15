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
func envelope(s string) bool {
	s = strings.TrimSpace(s)
	for _, tag := range []string{"environment_context", "permissions instructions", "user_instructions", "system-reminder"} {
		if strings.HasPrefix(s, "<"+tag+">") {
			return true
		}
	}
	return strings.HasPrefix(s, "The following is the Codex agent history whose")
}
func names(path string) map[string]string {
	out := map[string]string{}
	f, e := os.Open(path)
	if e != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var v struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Thread string `json:"thread_name"`
		}
		if json.Unmarshal(sc.Bytes(), &v) == nil && v.ID != "" {
			out[v.ID] = redact(v.Thread)
		}
	}
	return out
}
func parse(path, source, device string, targets map[string]bool) ([]record, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 32<<20)
	var id, cwd, title, head, environment string
	var created int64
	var out []record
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
		p := obj(m["payload"])
		if typ == "session_meta" {
			id = str(p["id"])
			if len(targets) > 0 && !targets[id] {
				return nil, nil
			}
			delete(targets, id)
			cwd = redact(str(p["cwd"]))
			created = millis(m["timestamp"])
			continue
		}
		if id == "" || typ != "response_item" {
			continue
		}
		ptype := str(p["type"])
		item := str(p["id"])
		if item == "" {
			item = fmt.Sprint(seq)
		}
		var text, actor string
		var tools []string
		switch ptype {
		case "message":
			actor = str(p["role"])
			if actor != "user" && actor != "assistant" {
				continue
			}
			text, tools = blocks(p["content"])
		case "function_call", "custom_tool_call":
			actor = "assistant"
			tools = []string{redact(str(p["name"]))}
		default:
			continue
		}
		if text == "" && len(tools) == 0 {
			continue
		}
		if envelope(text) {
			if environment == "" {
				environment = text
			}
			continue
		}
		kind := "message"
		var attrs json.RawMessage
		if len(tools) > 0 {
			attrs, _ = json.Marshal(map[string]any{"tools": tools})
			if text == "" {
				kind = "event"
			}
		}
		native := id + "/" + item
		out = append(out, record{Type: "entry", Source: source, NativeID: native, ContainerNativeID: id, ActorNativeID: actor, Kind: kind, RefNativeID: head, TS: millis(m["timestamp"]), Seq: seq, ObservedAt: millis(m["timestamp"]), Text: text, Attrs: attrs})
		head = native
	}
	if e = sc.Err(); e != nil {
		return nil, e
	}
	if id == "" {
		return nil, nil
	}
	marks := map[string]string{"platform": "Codex", "cwd": cwd}
	if device != "" {
		marks["device"] = device
	}
	if environment != "" {
		marks["environment"] = environment
	}
	meta, _ := json.Marshal(marks)
	titleMap := names(filepath.Join(filepath.Dir(filepath.Clean(path)), "..", "session_index.jsonl"))
	if title == "" {
		title = titleMap[id]
	}
	if title == "" {
		for _, r := range out {
			if r.ActorNativeID == "user" {
				title = strings.Split(strings.TrimSpace(r.Text), "\n")[0]
				break
			}
		}
	}
	selfName := strings.TrimSpace(os.Getenv("ATRACE_SELF_NAME"))
	if selfName == "" {
		selfName = "Me"
	}
	return append([]record{{Type: "account", Source: source, NativeID: "user", Name: selfName, IsSelf: true}, {Type: "account", Source: source, NativeID: "assistant", Name: "Codex"}, {Type: "container", Source: source, NativeID: id, Kind: "ai", Title: title, HeadNativeID: head, Meta: meta, CreatedAt: created, UpdatedAt: created}}, out...), nil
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
			return filepath.SkipAll
		}
		return nil
	})
}
func main() {
	if len(os.Args) < 2 || os.Args[1] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: codex-source sync")
		os.Exit(2)
	}
	f := flag.NewFlagSet("sync", flag.ExitOnError)
	home, _ := os.UserHomeDir()
	server := f.String("server", os.Getenv("ATRACE_SERVER"), "server")
	token := f.String("token", os.Getenv("ATRACE_TOKEN"), "token")
	source := f.String("source", os.Getenv("ATRACE_SOURCE"), "source")
	device := f.String("device", os.Getenv("ATRACE_DEVICE"), "device")
	target := f.String("target", os.Getenv("ATRACE_TARGET"), "session native ID")
	dir := f.String("dir", filepath.Join(home, ".codex", "sessions"), "sessions directory")
	_ = f.Parse(os.Args[2:])
	if e := syncDir(context.Background(), *dir, *source, *device, *server, *token, *target); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
