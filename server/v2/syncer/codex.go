package syncer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wangzexi/atrace/server/v2/store"
)

type sink func(context.Context, []store.PutRecord) error

func SyncCodexToStore(ctx context.Context, dir, source, device string, st *store.Store) error {
	return syncDir(ctx, dir, source, device, false, func(ctx context.Context, r []store.PutRecord) error { return st.PutBatch(ctx, "admin", r) })
}
func SyncPiToStore(ctx context.Context, dir, source, device string, st *store.Store) error {
	return syncDir(ctx, dir, source, device, true, func(ctx context.Context, r []store.PutRecord) error { return st.PutBatch(ctx, "admin", r) })
}
func SyncCodexHTTP(ctx context.Context, dir, source, device, server, token string) error {
	return syncDir(ctx, dir, source, device, false, httpSink(server, token))
}
func SyncPiHTTP(ctx context.Context, dir, source, device, server, token string) error {
	return syncDir(ctx, dir, source, device, true, httpSink(server, token))
}
func httpSink(server, token string) sink {
	return func(ctx context.Context, rs []store.PutRecord) error {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		for _, r := range rs {
			if err := enc.Encode(r); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(server, "/")+"/v1/put", &b)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/x-ndjson")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return fmt.Errorf("put: %s: %s", resp.Status, body)
		}
		return nil
	}
}
func syncDir(ctx context.Context, dir, source, device string, pi bool, put sink) error {
	if source == "" {
		return fmt.Errorf("source required")
	}
	// Codex keeps the names of its sessions in an index beside the sessions directory.
	var names map[string]string
	if !pi {
		names = codexNames(filepath.Join(filepath.Dir(filepath.Clean(dir)), "session_index.jsonl"))
	}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		rs, err := parse(path, source, device, names, pi)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for len(rs) > 0 {
			n, size := 0, 0
			for n < len(rs) && n < 500 {
				b, err := json.Marshal(rs[n])
				if err != nil {
					return err
				}
				if len(b)+1 > 4<<20 {
					return fmt.Errorf("record exceeds API size limit")
				}
				if size+len(b)+1 > 4<<20 {
					break
				}
				size += len(b) + 1
				n++
			}
			if err = put(ctx, rs[:n]); err != nil {
				return err
			}
			rs = rs[n:]
		}
		return nil
	})
}
func str(v any) string         { s, _ := v.(string); return s }
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func millis(v any) int64 {
	t, e := time.Parse(time.RFC3339Nano, str(v))
	if e != nil {
		return 0
	}
	return t.UnixMilli()
}
func blocks(v any) (string, []string) {
	if s, ok := v.(string); ok {
		return redact(s), nil
	}
	var texts, names []string
	if a, ok := v.([]any); ok {
		for _, x := range a {
			m := obj(x)
			switch str(m["type"]) {
			case "input_text", "output_text", "text":
				texts = append(texts, redact(str(m["text"])))
			case "toolCall", "tool_call":
				names = append(names, redact(str(m["name"])))
			}
		}
	}
	return strings.Join(texts, "\n"), names
}
func parse(path, source, device string, names map[string]string, pi bool) ([]store.PutRecord, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 32<<20)
	var id, cwd, title, head string
	var created int64
	var entries []store.PutRecord
	parentOf := map[string]string{}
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
		p := obj(m["payload"])
		if (!pi && typ == "session_meta") || (pi && typ == "session") {
			if pi {
				p = m
			}
			id = str(p["id"])
			cwd = redact(str(p["cwd"]))
			created = millis(m["timestamp"])
			continue
		}
		if id == "" {
			continue
		}
		if pi {
			if nid := str(m["id"]); nid != "" {
				parentOf[nid] = str(m["parentId"])
			}
			if typ == "session_info" {
				title = redact(str(m["name"]))
				continue
			}
		}
		var text, actor, ref, item string
		var names []string
		kind := "message"
		ts := millis(m["timestamp"])
		if pi {
			item = str(m["id"])
			if item == "" {
				continue
			}
			switch typ {
			case "message":
				msg := obj(m["message"])
				actor = str(msg["role"])
				if actor != "user" && actor != "assistant" {
					continue
				}
				text, names = blocks(msg["content"])
			case "compaction", "branch_summary":
				kind = "event"
				actor = "system"
				text = redact(str(m["summary"]))
			default:
				continue
			}
			// Walk past skipped Pi nodes (model_change, thinking_level_change, toolResult) so the active branch chain stays unbroken.
			for cur, steps := str(m["parentId"]), 0; cur != "" && steps < 4096; cur, steps = parentOf[cur], steps+1 {
				if kept[cur] {
					ref = id + "/" + cur
					break
				}
			}
		} else {
			if typ != "response_item" {
				continue
			}
			sub := str(p["type"])
			item = str(p["id"])
			if item == "" {
				item = fmt.Sprint(seq)
			}
			ref = head
			switch sub {
			case "message":
				actor = str(p["role"])
				if actor != "user" && actor != "assistant" {
					continue
				}
				text, names = blocks(p["content"])
			case "function_call", "custom_tool_call":
				actor = "assistant"
				kind = "event"
				names = []string{redact(str(p["name"]))}
			default:
				continue
			}
		}
		if text == "" && len(names) == 0 {
			continue
		}
		attrs := json.RawMessage(nil)
		if len(names) > 0 {
			a, _ := json.Marshal(map[string]any{"tools": names})
			attrs = a
			if text == "" {
				kind = "event"
			}
		}
		native := id + "/" + item
		if pi {
			kept[item] = true
		}
		entries = append(entries, store.PutRecord{Type: "entry", Source: source, NativeID: native, ContainerNativeID: id, ActorNativeID: actor, Kind: kind, RefNativeID: ref, TS: ts, Seq: seq, ObservedAt: ts, Text: text, Attrs: attrs})
		head = native
	}
	if e = sc.Err(); e != nil {
		return nil, e
	}
	if id == "" {
		return nil, nil
	}
	// What the source says about itself: the platform it reads, the device it runs on, the directory
	// the session worked in. The page shows these as they are and never parses the source's name.
	marks := map[string]string{"platform": "codex", "cwd": cwd}
	if pi {
		marks["platform"] = "pi"
	}
	if device != "" {
		marks["device"] = device
	}
	meta, _ := json.Marshal(marks)
	// A session without a name is called by what it began with: the first line of the owner's words.
	if title == "" {
		title = names[id]
	}
	if title == "" {
		for _, r := range entries {
			if r.Kind == "message" && r.ActorNativeID == "user" && !envelope(r.Text) {
				first, _, _ := strings.Cut(strings.TrimSpace(r.Text), "\n")
				if t := []rune(first); len(t) > 60 {
					first = string(t[:60]) + "…"
				}
				title = first
				break
			}
		}
	}
	selfName := strings.TrimSpace(os.Getenv("ATRACE_SELF_NAME"))
	if selfName == "" {
		selfName = "Me"
	}
	assistantName := "Codex"
	if pi {
		assistantName = "Pi"
	}
	header := []store.PutRecord{
		{Type: "account", Source: source, NativeID: "user", Name: selfName, IsSelf: true},
		{Type: "account", Source: source, NativeID: "assistant", Name: assistantName},
		{Type: "container", Source: source, NativeID: id, Kind: "ai", Title: title, HeadNativeID: head, Meta: meta, CreatedAt: created, UpdatedAt: created},
	}
	return append(header, entries...), nil
}

// codexNames reads the names Codex gave its sessions, by session id; no index means no names.
func codexNames(path string) map[string]string {
	names := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return names
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var m struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(sc.Bytes(), &m) == nil && m.ID != "" && m.Name != "" {
			names[m.ID] = redact(m.Name)
		}
	}
	return names
}

// envelope reports whether a user turn is the runtime's own context and not the owner's words.
func envelope(text string) bool {
	text = strings.TrimSpace(text)
	for _, tag := range []string{"environment_context", "permissions instructions", "user_instructions", "system-reminder"} {
		if strings.HasPrefix(text, "<"+tag+">") {
			return true
		}
	}
	return strings.HasPrefix(text, "The following is the Codex agent history whose")
}
