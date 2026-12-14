package syncer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wangzexi/atrace/server/v2/api"
	"github.com/wangzexi/atrace/server/v2/store"
)

type handlerTransport struct{ handler http.Handler }

func (h handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	return w.Result(), nil
}
func TestSessions(t *testing.T) {
	t.Setenv("ATRACE_SELF_NAME", "Alex")
	ctx := context.Background()
	d := t.TempDir()
	s, e := store.Open(filepath.Join(d, "a.db"), filepath.Join(d, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	logs := filepath.Join(d, "logs")
	os.Mkdir(logs, 0700)
	data := `{"type":"session","id":"s","cwd":"/tmp","timestamp":"2026-01-01T00:00:00Z"}
{"type":"model_change","id":"mc1","parentId":null,"provider":"anthropic","modelId":"opus"}
{"type":"session_info","id":"si1","parentId":"mc1","name":"My session"}
{"type":"message","id":"a","parentId":"si1","message":{"role":"user","content":"hello sk-secret"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hidden"},{"type":"toolCall","name":"shell","arguments":{"command":"secret stdout"}}]}}
{"type":"message","id":"tr1","parentId":"b","message":{"role":"toolResult","content":"giant tool stdout"}}
{"type":"message","id":"c","parentId":"tr1","message":{"role":"assistant","content":[{"type":"text","text":"after tool"}]}}
{"type":"message","id":"d","parentId":"a","message":{"role":"assistant","content":[{"type":"text","text":"branch"}]}}
`
	if e = os.WriteFile(filepath.Join(logs, "s.jsonl"), []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = SyncPiToStore(ctx, logs, "pi", s); e != nil {
			t.Fatal(e)
		}
	}
	cs, e := s.ListContainers(ctx, "admin", "ai", 10)
	if e != nil || len(cs) != 1 {
		t.Fatalf("%v %v", cs, e)
	}
	if self, peer, err := s.WebChatNames(ctx, cs[0].ID); err != nil || self != "Alex" || peer != "Pi" {
		t.Fatalf("participant names: %q, %q, %v", self, peer, err)
	}
	all, e := s.ReadContainerEntries(ctx, "admin", cs[0].ID, true)
	if e != nil || len(all) != 4 {
		t.Fatalf("%v %v", all, e)
	}
	// Verify skipped toolResult relinked c -> b (not broken at tr1)
	if all[2].RefNativeID == nil || *all[2].RefNativeID != "s/b" {
		t.Fatalf("expected c to relink to s/b across skipped toolResult, got %+v", all[2].RefNativeID)
	}
	branch, e := s.ReadContainerEntries(ctx, "admin", cs[0].ID, false)
	if e != nil || len(branch) != 2 || !strings.Contains(branch[0].Text, "[REDACTED_SECRET]") {
		t.Fatalf("%v %v", branch, e)
	}
	if all[1].Attrs != nil && strings.Contains(*all[1].Attrs, "secret stdout") {
		t.Fatal("tool output retained")
	}
	tok, e := s.CreateToken("write:codex")
	if e != nil {
		t.Fatal(e)
	}
	oldTransport := http.DefaultClient.Transport
	http.DefaultClient.Transport = handlerTransport{api.NewHandler(s, "")}
	defer func() { http.DefaultClient.Transport = oldTransport }()
	os.Remove(filepath.Join(logs, "s.jsonl"))
	data = `{"type":"session_meta","timestamp":"2026-01-01T00:00:00Z","payload":{"id":"c","cwd":"/tmp"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello ghp_secret"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"exec","arguments":"private"}}
{"type":"response_item","payload":{"type":"function_call_output","output":"giant"}}
`
	os.WriteFile(filepath.Join(logs, "c.jsonl"), []byte(data), 0600)
	if e = SyncCodexHTTP(ctx, logs, "codex", "http://archive.test", tok); e != nil {
		t.Fatal(e)
	}
	cs, e = s.ListContainers(ctx, "admin", "ai", 10)
	if e != nil || len(cs) != 2 {
		t.Fatalf("%v %v", cs, e)
	}
}
