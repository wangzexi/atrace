package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
)

type sourceConfig struct {
	ID     string `json:"-"`
	Cron   string `json:"cron"`
	Paused bool   `json:"paused"`
}

func sourceEntry(path string) string {
	for _, file := range []string{"run", "index.mjs"} {
		info, err := os.Stat(filepath.Join(path, file))
		if err == nil && info.Mode().IsRegular() && (file == "index.mjs" || info.Mode()&0111 != 0) {
			return file
		}
	}
	return ""
}

func readSourceConfig(path string) (sourceConfig, error) {
	var p sourceConfig
	raw, err := os.ReadFile(filepath.Join(path, "config.json"))
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(raw, &p)
	p.ID = filepath.Base(path)
	return p, err
}

type sourceState struct {
	sourceConfig
	schedule      cron.Schedule
	folder, entry string
	files         map[string]time.Time
	state         string
	next          time.Time
	failures      int
	retryTarget   string
	cancel        context.CancelFunc
	online        bool
}

func (s *sourceState) eligible() bool { return !s.Paused && s.state != "blocked" && s.state != "login" }

type job struct {
	source     *sourceState
	target, id string
	queued     chan struct{}
}
type result struct {
	code   int
	output string
	took   time.Duration
}

// One session owns a server connection and all its workers. Switching server cancels
// and reaps the old session before starting another, so work cannot cross destinations.
type sources struct {
	lifecycle         sync.Mutex
	closed            bool
	mu                sync.Mutex
	cfg               settings
	cancel            context.CancelFunc
	done              chan struct{}
	states            map[string]*sourceState
	queue             []job
	problems          map[string]string
	running           job
	connectionChanged func(string)
}

func newSources(cfg settings, changed func(string)) *sources {
	return &sources{cfg: cfg, states: map[string]*sourceState{}, problems: map[string]string{}, connectionChanged: changed}
}
func (c *sources) config() settings { c.mu.Lock(); defer c.mu.Unlock(); return c.cfg }
func (c *sources) start()           { c.lifecycle.Lock(); defer c.lifecycle.Unlock(); c.startSession() }
func (c *sources) startSession() {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	cfg := c.config()
	go func() {
		defer close(c.done)
		c.schedule(ctx, cfg)
	}()
}
func (c *sources) stopSession() {
	if c.cancel != nil {
		c.cancel()
		<-c.done
		c.cancel = nil
	}
}
func (c *sources) stop() {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	c.closed = true
	c.stopSession()
}
func (c *sources) setServer(address string) error {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	if c.closed {
		return errors.New("数据源已退出")
	}
	cfg := c.config()
	if cfg.server == address {
		return nil
	}
	if err := cfg.saveServer(address); err != nil {
		return err
	}
	c.stopSession()
	c.mu.Lock()
	c.cfg.server = address
	for _, s := range c.states {
		s.cancel = nil
		s.online = false
	}
	c.queue = nil
	c.running = job{}
	c.mu.Unlock()
	c.connectionChanged("正在连接…")
	c.startSession()
	return nil
}

func (c *sources) reload(cfg settings) {
	folders, _ := os.ReadDir(cfg.directory)
	next := map[string]*sourceState{}
	problems := map[string]string{}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	for _, folder := range folders {
		if !folder.IsDir() || strings.HasPrefix(folder.Name(), ".") {
			continue
		}
		path := filepath.Join(cfg.directory, folder.Name())
		p, err := readSourceConfig(path)
		if err != nil {
			problems[folder.Name()] = "ignored: config.json: " + err.Error()
			continue
		}
		schedule, err := parser.Parse(p.Cron)
		if err != nil {
			problems[folder.Name()] = "ignored: cron " + strconv.Quote(p.Cron) + ": " + err.Error()
			continue
		}
		if schedule.Next(time.Now()).IsZero() {
			problems[folder.Name()] = "ignored: cron " + strconv.Quote(p.Cron) + " never runs"
			continue
		}
		entry := sourceEntry(path)
		if entry == "" {
			problems[folder.Name()] = "ignored: no executable run or index.mjs"
			continue
		}
		files := map[string]time.Time{}
		_ = filepath.WalkDir(path, func(name string, entry os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if entry.IsDir() && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if !entry.IsDir() {
				if info, err := entry.Info(); err == nil {
					files[name] = info.ModTime()
				}
			}
			return nil
		})
		if old := c.states[p.ID]; old != nil && old.sourceConfig == p && old.entry == entry && maps.Equal(old.files, files) {
			next[p.ID] = old
			continue
		}
		next[p.ID] = &sourceState{sourceConfig: p, schedule: schedule, folder: path, entry: entry, files: files, state: "idle", next: schedule.Next(time.Now())}
		what := "loaded"
		if c.states[p.ID] != nil {
			what = "changed"
		}
		logEvent(cfg, "load", p.ID, what+": cron "+strconv.Quote(p.Cron)+", paused "+strconv.FormatBool(p.Paused))
	}
	// A problem is written once, when it appears or changes, not on every pass (a pass is every 3 seconds).
	for name, text := range problems {
		if c.problems[name] != text {
			logEvent(cfg, "load", name, text)
		}
	}
	for name, old := range c.states {
		if next[name] != old && old.cancel != nil {
			old.cancel()
		}
		if next[name] == nil && problems[name] == "" {
			logEvent(cfg, "load", name, "removed")
		}
	}
	c.problems = problems
	c.states = next
}

// Only the session loop mutates source state and the FIFO. The child runs
// independently so cron and refresh can both join the queue while it works.
func (c *sources) schedule(ctx context.Context, cfg settings) {
	var workers sync.WaitGroup
	defer workers.Wait()
	events := make(chan streamEvent)
	finished := make(chan result, 1)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	c.reload(cfg)
	label := ""
	for ctx.Err() == nil {
		status := "未连接"
		var problems []string
		for _, s := range c.states {
			if s.eligible() && s.cancel == nil {
				sub, cancel := context.WithCancel(ctx)
				s.cancel = cancel
				workers.Go(func() { subscribe(sub, cfg, s, events) })
			}
			if s.online {
				status = "已连接"
			}
			if s.state == "login" {
				problems = append(problems, s.ID+" 未登录")
			}
			if s.state == "blocked" {
				problems = append(problems, s.ID+" 已被平台限制")
			}
		}
		if len(problems) > 0 {
			slices.Sort(problems)
			status = strings.Join(problems, " · ")
		}
		if status != label {
			label = status
			c.connectionChanged(label)
		}
		c.due(time.Now())
		if c.running.source == nil && len(c.queue) > 0 {
			j := c.queue[0]
			c.queue = c.queue[1:]
			if c.states[j.source.ID] != j.source || !j.source.eligible() {
				if j.id != "" {
					workers.Go(func() { <-j.queued; answer(ctx, cfg, j.id, "error") })
				}
				continue
			}
			c.running = j
			workers.Go(func() { finished <- run(ctx, cfg, j.source, j.target) })
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c.reload(cfg)
		case ev := <-events:
			if c.states[ev.source.ID] != ev.source || !ev.source.eligible() {
				continue
			}
			if ev.id == "" {
				ev.source.online = ev.online
				continue
			}
			ev.queued = make(chan struct{})
			c.enqueue(ev.job)
			workers.Go(func() { defer close(ev.queued); answer(ctx, cfg, ev.id, "queued") })
		case res := <-finished:
			j := c.running
			c.running = job{}
			if c.states[j.source.ID] == j.source {
				c.finish(cfg, j, res)
			}
			if j.id != "" {
				status := "error"
				if res.code == 0 {
					status = "updated"
				}
				workers.Go(func() { <-j.queued; answer(ctx, cfg, j.id, status) })
			}
		}
	}
}

func (c *sources) enqueue(j job) {
	same := func(other job) bool { return j.source == other.source && j.target == other.target }
	if (j.target == "" || !same(c.running)) && !slices.ContainsFunc(c.queue, same) {
		c.queue = append(c.queue, j)
	}
}

func (c *sources) due(now time.Time) {
	var due []*sourceState
	for _, s := range c.states {
		if s.eligible() && !s.next.After(now) {
			due = append(due, s)
		}
	}
	slices.SortFunc(due, func(a, b *sourceState) int { return cmp.Or(a.next.Compare(b.next), cmp.Compare(a.ID, b.ID)) })
	for _, s := range due {
		c.enqueue(job{source: s, target: s.retryTarget})
		s.retryTarget = ""
		s.next = s.schedule.Next(now)
	}
}

func (c *sources) finish(cfg settings, j job, res result) {
	s := j.source
	switch res.code {
	case 0:
		s.state = "ok"
		s.failures = 0
		if s.retryTarget != "" && s.retryTarget == j.target {
			s.retryTarget = ""
			s.next = s.schedule.Next(time.Now())
		}
	case 10:
		s.state = "login"
	case 11:
		s.state = "blocked"
	default:
		s.state = "error"
		s.retryTarget = j.target
		s.next = time.Now().Add(min(15*time.Minute<<min(s.failures, 7), 24*time.Hour))
		s.failures++
		c.queue = slices.DeleteFunc(c.queue, func(other job) bool { return other.source == s && other.target == "" })
	}
	if !s.eligible() && s.cancel != nil {
		s.cancel()
		s.cancel = nil
		s.online = false
	}
	trigger := "schedule"
	if j.target != "" {
		trigger = "open " + j.target
	}
	logEvent(cfg, "run", s.ID, trigger+" "+s.state+" "+res.took.String()+" "+runSummary(res.output, res.code == 0))
}

const sourceTimeout = time.Hour

func run(ctx context.Context, cfg settings, s *sourceState, target string) result {
	childCtx, cancel := context.WithTimeout(ctx, sourceTimeout)
	defer cancel()
	cmd := exec.CommandContext(childCtx, "./run")
	if s.entry == "index.mjs" {
		cmd = exec.CommandContext(childCtx, "bun", s.entry)
	}
	cmd.Dir = s.folder
	// A separate process group also owns helper processes started by the source.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	env := maps.Clone(cfg.env)
	env["PATH"] = strings.Join([]string{filepath.Clean(filepath.Join(cfg.bin, "../Resources/bin")), cfg.bin, filepath.Join(cfg.home, ".local/bin"), filepath.Join(cfg.home, ".bun/bin"), "/opt/homebrew/bin", "/usr/local/bin", env["PATH"]}, string(os.PathListSeparator))
	env["PWD"] = s.folder
	env["ATRACE_SERVER"] = cfg.server
	env["ATRACE_SOURCE"] = s.ID
	delete(env, "ATRACE_TARGET")
	delete(env, "ATRACE_FULL")
	if target != "" {
		env["ATRACE_TARGET"] = target
	}
	// exec.Command resolves against the parent's PATH, which Finder does not
	// populate with our bundled Bun. Resolve against the child's PATH instead.
	if s.entry == "index.mjs" {
		for _, dir := range filepath.SplitList(env["PATH"]) {
			path := filepath.Join(dir, "bun")
			if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
				cmd.Path, cmd.Err = path, nil
				break
			}
		}
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	started := time.Now()
	output, code := executeSource(childCtx, cmd)
	return result{code, output, time.Since(started).Round(time.Second)}
}
func executeSource(ctx context.Context, cmd *exec.Cmd) (string, int) {
	var log *os.File
	var err error
	root := ""
	for _, pair := range cmd.Env {
		if strings.HasPrefix(pair, "ATRACE_HOME=") {
			root = strings.TrimPrefix(pair, "ATRACE_HOME=")
			break
		}
	}
	if root != "" {
		log, err = os.OpenFile(filepath.Join(root, "logs", filepath.Base(cmd.Dir)+".log"), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0600)
	} else {
		log, err = os.CreateTemp("", "atrace-source-*.log")
	}
	if err != nil {
		return err.Error(), -1
	}
	if root == "" {
		defer os.Remove(log.Name())
	}
	defer log.Close()
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		return err.Error(), -1
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var result error
	select {
	case result = <-done:
	case <-ctx.Done():
		// CommandContext sends SIGTERM; always kill the group after the grace period,
		// including helpers that outlive their parent.
		select {
		case result = <-done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			result = <-done
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	end, _ := log.Seek(0, io.SeekEnd)
	_, _ = log.Seek(max(0, end-65536), io.SeekStart)
	raw, _ := io.ReadAll(log)
	if ctx.Err() != nil {
		return string(raw) + "\nSource stopped or timed out", -1
	}
	if result != nil {
		return string(raw), cmd.ProcessState.ExitCode()
	}
	return string(raw), 0
}
