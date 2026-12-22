package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	return settings{home: home, directory: filepath.Join(home, "sources"), file: filepath.Join(home, "source-server"), server: "http://127.0.0.1:8184", env: map[string]string{"PATH": os.Getenv("PATH"), "ATRACE_TOKEN": "fixture-token"}}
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
	for _, input := range []string{"https://example.com/", "http://localhost:8184", "http://[::1]:8184"} {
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
	if err := writeConfig(filepath.Join(root, "config.json"), appConfig{Server: "https://example.com", Token: "fixture-secret"}); err != nil {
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
	if saved.Token != "fixture-secret" {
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
	if isolated.server != "http://127.0.0.1:8184" {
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
	c.enqueue(job{source: a, target: "first"})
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
