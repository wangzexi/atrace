package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testSettings(t *testing.T) settings {
	t.Helper()
	home := t.TempDir()
	return settings{home: home, directory: filepath.Join(home, "sources"), file: filepath.Join(home, "source-server"), server: "http://127.0.0.1:8183", env: map[string]string{"PATH": os.Getenv("PATH"), "ATRACE_TOKEN": "fixture-token"}}
}
func putSource(t *testing.T, cfg settings, p sourceConfig, script string) {
	t.Helper()
	folder := filepath.Join(cfg.directory, p.ID)
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p)
	if err := os.WriteFile(filepath.Join(folder, "config.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "index.mjs"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixtureSource() sourceConfig {
	return sourceConfig{ID: "fixture", Cron: "0 * * * *"}
}
func TestSettingsAddressAndTokens(t *testing.T) {
	for _, input := range []string{"http://evil.example", "https://user:pass@example.com", "https://example.com/path", "https://example.com/?token=x", "https://example.com/#x", ""} {
		if _, err := serverAddress(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, input := range []string{"https://example.com/", "http://localhost:8183", "http://[::1]:8183"} {
		if _, err := serverAddress(input); err != nil {
			t.Errorf("rejected %q", input)
		}
	}
	cfg := testSettings(t)
	cfg.server = "https://example.com"

	if err := cfg.saveServer(cfg.server); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg.file)
	var saved appConfig
	_ = json.Unmarshal(b, &saved)
	if saved.Server != cfg.server {
		t.Fatal("server not saved")
	}
}
func TestSourceCancellationReapsProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `sleep 120 & echo $! > "$1"; wait`, "fixture", pidFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	_, code := executeSource(ctx, cmd)
	if code == 0 {
		t.Fatal("cancelled source succeeded")
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	fmt.Sscan(string(raw), &pid)
	// A reaped parent may leave a short-lived zombie for init; it cannot keep working.
	if err := syscall.Kill(pid, 0); err == nil {
		out, _ := exec.Command("ps", "-p", fmt.Sprint(pid), "-o", "stat=").Output()
		if !strings.Contains(string(out), "Z") && strings.TrimSpace(string(out)) != "" {
			t.Fatalf("source child still alive: %d %s", pid, out)
		}
	}
}
func TestBundledBunWorksWithoutUserShellPath(t *testing.T) {
	cfg := testSettings(t)
	cfg.bin = filepath.Join(cfg.home, "Atrace.app", "Contents", "MacOS")
	bin := filepath.Join(cfg.home, "Atrace.app", "Contents", "Resources", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "bun"), []byte("#!/bin/sh\nprintf '{\"bundled\":true}\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	cfg.env["PATH"] = "/usr/bin:/bin"
	p := fixtureSource()
	putSource(t, cfg, p, "")
	c := newSources(cfg, func(string) {})
	c.reload(cfg)
	res := run(t.Context(), cfg, c.states[p.ID], "")
	if res.code != 0 || strings.TrimSpace(res.output) != `{"bundled":true}` {
		t.Fatal(res)
	}
}

func TestSettingsIsolationAndPersistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ATRACE_HOME", "")
	t.Setenv("ATRACE_SERVER", "")
	t.Setenv("ATRACE_SOURCES", "")
	root := filepath.Join(home, ".atrace")
	if err := writeConfig(filepath.Join(root, "config.json"), appConfig{Server: "https://example.com", Token: "fixture-secret", DevHost: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.server != "https://example.com" || cfg.directory != filepath.Join(root, "sources") {
		t.Fatal("wrong settings")
	}
	if err := cfg.saveServer("https://other.example"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg.file)
	var saved appConfig
	json.Unmarshal(raw, &saved)
	if saved.Token != "fixture-secret" || saved.DevHost != "127.0.0.1" {
		t.Fatal("save lost settings")
	}
	t.Setenv("ATRACE_SOURCES", filepath.Join(home, "custom"))
	t.Setenv("ATRACE_TOKEN", "override")
	t.Setenv("ATRACE_HOME", filepath.Join(home, "isolated"))
	isolated, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if isolated.directory != filepath.Join(home, "custom") || isolated.env["ATRACE_TOKEN"] != "override" {
		t.Fatal("environment ignored")
	}
	if isolated.server != "http://127.0.0.1:8183" {
		t.Fatal("isolation imported production settings")
	}
	raw, _ = os.ReadFile(isolated.file)
	var blank appConfig
	json.Unmarshal(raw, &blank)
	if blank.Token != "" {
		t.Fatal("isolation imported credentials")
	}
}

func TestCronUsesWallClockBoundaries(t *testing.T) {
	cfg := testSettings(t)
	p := sourceConfig{ID: "fixture", Cron: "0 */6 * * *"}
	putSource(t, cfg, p, "")
	c := newSources(cfg, func(string) {})
	c.reload(cfg)
	state := c.states[p.ID]
	if state == nil {
		t.Fatal("cron source was not discovered")
	}
	due := state.next
	if due.Hour()%6 != 0 || due.Minute() != 0 || due.Second() != 0 {
		t.Fatalf("expected a six-hour wall-clock boundary, got %s", due)
	}
}

func TestSourceNeedsConfigCronAndEntry(t *testing.T) {
	cfg := testSettings(t)
	// a package.json alone, the old layout, is not a source
	dir := filepath.Join(cfg.directory, "old")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"old","scripts":{"start":"bun index.mjs"},"atrace":{"cron":"0 */6 * * *"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	// config without index.mjs is not a source either
	putSource(t, cfg, sourceConfig{ID: "noentry", Cron: "0 */6 * * *"}, "")
	if err := os.Remove(filepath.Join(cfg.directory, "noentry", "index.mjs")); err != nil {
		t.Fatal(err)
	}
	// a bad cron is skipped
	putSource(t, cfg, sourceConfig{ID: "badcron", Cron: "not a cron"}, "")
	c := newSources(cfg, func(string) {})
	c.reload(cfg)
	if len(c.states) != 0 {
		t.Fatalf("expected no sources, got %v", c.states)
	}
}

func TestFIFO(t *testing.T) {
	cfg := testSettings(t)
	putSource(t, cfg, fixtureSource(), "")
	putSource(t, cfg, sourceConfig{ID: "other", Cron: "0 * * * *"}, "")
	c := newSources(cfg, func(string) {})
	c.reload(cfg)
	a, b := c.states["fixture"], c.states["other"]
	now := time.Now()
	a.next = now
	b.next = now.Add(-time.Minute)
	c.running = job{source: b, target: "busy"}
	c.enqueue(job{source: a, target: "first"})
	c.due(now)
	c.enqueue(job{source: a, target: "first", id: "duplicate"})
	c.enqueue(c.running)
	c.enqueue(job{source: b, target: "last"})
	if len(c.queue) != 4 || c.queue[0].target != "first" || c.queue[1].source != b || c.queue[2].source != a || c.queue[3].target != "last" || c.running.target != "busy" {
		t.Fatal(c.queue)
	}
}

func TestExitCodesAndReload(t *testing.T) {
	cfg := testSettings(t)
	p := fixtureSource()
	c := newSources(cfg, func(string) {})
	for _, tc := range []struct {
		code     int
		state    string
		eligible bool
	}{{10, "login", false}, {11, "blocked", false}, {1, "error", true}, {0, "ok", true}} {
		putSource(t, cfg, p, fmt.Sprintf("console.error('captcha not logged in'); process.exit(%d)", tc.code))
		c.reload(cfg)
		s := c.states[p.ID]
		if !s.eligible() {
			t.Fatal("change did not reset state")
		}
		res := run(t.Context(), cfg, s, "")
		c.finish(cfg, job{source: s}, res)
		c.reload(cfg)
		if res.code != tc.code || c.states[p.ID].state != tc.state || s.eligible() != tc.eligible {
			t.Fatal(tc, res, s.state)
		}
		if tc.code == 1 {
			first := s.next
			c.finish(cfg, job{source: s, target: "abc"}, res)
			if !s.next.After(first) || time.Until(first) < 14*time.Minute {
				t.Fatal("missing backoff")
			}
			c.due(s.next)
			if len(c.queue) != 1 || c.queue[0].target != "abc" {
				t.Fatal("retry lost target")
			}
		}
	}
	p.Paused = true
	putSource(t, cfg, p, "")
	c.reload(cfg)
	if c.states[p.ID].eligible() {
		t.Fatal("paused")
	}
}

func TestRefreshRoundTripAndServerSwitch(t *testing.T) {
	cfg := testSettings(t)
	cfg.env["ATRACE_DEVICE"] = "desktop"
	putSource(t, cfg, fixtureSource(), "process.exit(1)")
	script := `#!/bin/sh
test "$ATRACE_SOURCE:$ATRACE_TARGET:$ATRACE_TOKEN:$ATRACE_DEVICE" = "fixture:a,b:fixture-token:desktop" && test -f config.json && test -n "$ATRACE_SERVER" && test -z "$ATRACE_FULL"
`
	if err := os.WriteFile(filepath.Join(cfg.directory, "fixture", "run"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	replies := make(chan string, 10)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("wrong token")
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /v1/refresh/stream?source=fixture":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": heartbeat\n\nevent: refresh\ndata: {\"id\":\"one\",\"targets\":[\"a\",\"b\"]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "POST /v1/refresh/one":
			var v struct{ Status string }
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Error(err)
			}
			replies <- r.Host + " " + v.Status
			w.WriteHeader(204)
		default:
			t.Error(r.URL)
		}
	})
	first := httptest.NewServer(handler)
	defer first.Close()
	second := httptest.NewServer(handler)
	defer second.Close()
	cfg.server = first.URL
	c := newSources(cfg, func(string) {})
	c.start()
	defer c.stop()
	for _, server := range []string{first.URL, second.URL} {
		if err := c.setServer(server); err != nil {
			t.Fatal(err)
		}
		for _, status := range []string{"queued", "updated"} {
			select {
			case got := <-replies:
				if "http://"+got != server+" "+status {
					t.Fatal(got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing", status)
			}
		}
	}
}

func TestRefreshCoalescesQueuedTargets(t *testing.T) {
	cfg := testSettings(t)
	putSource(t, cfg, fixtureSource(), `
 const fs=require('node:fs')
 if(process.env.ATRACE_TARGET==='first'){
   while(!fs.existsSync('../ready')) Bun.sleepSync(10)
 } else {
   fs.appendFileSync('../runs',process.env.ATRACE_TARGET+'\n')
   process.exit(1)
 }
 `)
	replies := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, data := range []string{`{"id":"one","targets":["first"]}`, `{"id":"two","targets":["a","b"]}`, `{"id":"three","targets":["b","a"]}`} {
				fmt.Fprintf(w, "event: refresh\ndata: %s\n\n", data)
			}
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		var v struct{ Status string }
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			t.Error(err)
		}
		replies <- filepath.Base(r.URL.Path) + " " + v.Status
		w.WriteHeader(204)
	}))
	defer srv.Close()
	cfg.server = srv.URL
	c := newSources(cfg, func(string) {})
	c.start()
	defer c.stop()
	expect := func(want ...string) {
		t.Helper()
		remaining := map[string]bool{}
		for _, v := range want {
			remaining[v] = true
		}
		for len(remaining) > 0 {
			select {
			case got := <-replies:
				if !remaining[got] {
					t.Fatalf("unexpected answer %s", got)
				}
				delete(remaining, got)
			case <-time.After(3 * time.Second):
				t.Fatal("missing", remaining)
			}
		}
	}
	expect("one queued", "two queued", "three queued")
	if err := os.WriteFile(filepath.Join(cfg.directory, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	expect("one updated", "two error")
	if raw, err := os.ReadFile(filepath.Join(cfg.directory, "runs")); err != nil || string(raw) != "a,b\n" {
		t.Fatal(string(raw), err)
	}
}
