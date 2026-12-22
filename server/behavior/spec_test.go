// Package behavior holds what the server must do, as HTTP requests and expected answers in testdata.
// It builds the real server and imports none of its packages. Run with: go test ./behavior
package behavior

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "atrace-spec")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "atrace-server")
	build := exec.Command("go", "build", "-o", binary, "../cmd/atrace-server")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// server is one running archive.
type server struct {
	base    string
	token   func(scope string) string
	restart func() string // same data, new process; returns the new base
}

// launch starts an empty server.
var launch = func(t *testing.T) server {
	dir := t.TempDir()
	store := []string{"--db", filepath.Join(dir, "archive.sqlite"), "--blobs", filepath.Join(dir, "blobs"), "--core-dir", filepath.Join(dir, "core")}
	var stop func()
	start := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close()
		var log bytes.Buffer
		proc := exec.Command(binary, append([]string{"serve", "--addr", addr, "--web-dir", t.TempDir()}, store...)...)
		proc.Stdout, proc.Stderr = &log, &log
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		stop = func() { _ = proc.Process.Kill(); _ = proc.Wait() }
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if c, err := net.Dial("tcp", addr); err == nil {
				c.Close()
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("server did not start: " + log.String())
			}
		}
		return "http://" + addr
	}
	base := start()
	t.Cleanup(func() { stop() })
	return server{base: base,
		restart: func() string { stop(); return start() },
		token: func(scope string) string {
			out, err := exec.Command(binary, append([]string{"token", "create", "--scope", scope}, store...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("token: %v %s", err, out)
			}
			return strings.TrimSpace(string(out))
		}}
}

// Go caches a passing test until something it read changes; the server is built by a child process.
func readServerSources(t *testing.T) {
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".sql") || d.Name() == "go.mod") {
			return err
		}
		_, err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

type step struct {
	line              int
	who, method, path string
	body              []string
	status            int
	want              string
}

var (
	request = regexp.MustCompile(`^(主人|访客|网页|源:[a-z]+) (GET|HEAD|PUT|POST|PATCH|DELETE) (\S+)(?: (.*))?$`)
	answer  = regexp.MustCompile(`^=> (\d{3})(?: (.*?))?$`)
	sha     = regexp.MustCompile(`sha\(([^)]*)\)`)
)

func TestSpec(t *testing.T) { playAll(t, "testdata") }

// playAll plays every case of every .http file in dir.
func playAll(t *testing.T, dir string) {
	files, err := filepath.Glob(dir + "/*.http")
	if err != nil || len(files) == 0 {
		t.Fatal("no fixtures", err)
	}
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(strings.TrimSuffix(filepath.Base(file), ".http"), func(t *testing.T) {
			var name string
			var steps []step
			flush := func() {
				if name != "" {
					play(t, name, steps)
				}
				steps = nil
			}
			for i, line := range strings.Split(string(text), "\n") {
				line = strings.TrimSpace(line)
				switch {
				case line == "" || strings.HasPrefix(line, "# "):
				case line == "重启":
					steps = append(steps, step{line: i + 1, method: "restart"})
				case strings.HasPrefix(line, "记 "): // 记 name path: keep a value of the last answer as $name
					f := strings.Fields(line)
					steps = append(steps, step{line: i + 1, method: "save", path: f[2], want: f[1]})
				case strings.HasPrefix(line, "不含 "):
					steps = append(steps, step{line: i + 1, method: "without", body: strings.Fields(line)[1:]})
				case strings.HasPrefix(line, "含 "):
					steps = append(steps, step{line: i + 1, method: "with", body: strings.Fields(line)[1:]})
				case strings.HasPrefix(line, "匹配 "): // 匹配 path regex: the value is a string that matches
					f := strings.Fields(line)
					steps = append(steps, step{line: i + 1, method: "match", path: f[1], want: f[2]})
				case strings.HasPrefix(line, "近 "): // 近 path: the value is a time in Unix milliseconds, from just now
					steps = append(steps, step{line: i + 1, method: "recent", path: strings.Fields(line)[1]})
				case strings.HasPrefix(line, "类型 "): // 类型 text/markdown: the Content-Type begins so
					steps = append(steps, step{line: i + 1, method: "type", want: strings.Fields(line)[1]})
				case line == "同上一次": // status and bytes equal the answer before
					steps = append(steps, step{line: i + 1, method: "same"})
				case strings.HasPrefix(line, "## "):
					flush()
					name = line[3:]
				case strings.HasPrefix(line, "{"): // one more record in the body
					steps[len(steps)-1].body = append(steps[len(steps)-1].body, line)
				case strings.HasPrefix(line, "=> "):
					m := answer.FindStringSubmatch(line)
					if m == nil {
						t.Fatalf("%s:%d: %q", file, i+1, line)
					}
					s := &steps[len(steps)-1]
					s.status, _ = strconv.Atoi(m[1])
					s.want = m[2]
				default:
					m := request.FindStringSubmatch(line)
					if m == nil {
						t.Fatalf("%s:%d: %q", file, i+1, line)
					}
					s := step{line: i + 1, who: m[1], method: m[2], path: m[3]}
					if m[4] != "" {
						s.body = []string{m[4]}
					}
					steps = append(steps, s)
				}
			}
			flush()
		})
	}
}

// play runs one case against its own empty server.
func play(t *testing.T, name string, steps []step) {
	t.Run(name, func(t *testing.T) {
		readServerSources(t)
		srv := launch(t)
		tokens := map[string]string{}
		saved := map[string]string{}
		var last, before string // status and body of the last two answers
		var lastBody []byte
		var lastType string
		jar, _ := cookiejar.New(nil) // the web page: a login is kept in a cookie
		browser := &http.Client{Jar: jar}
		tokens["admin"] = srv.token("admin")
		saved["token"] = tokens["admin"]
		fill := func(s string) string {
			names := make([]string, 0, len(saved))
			for name := range saved {
				names = append(names, name)
			}
			sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) }) // $rr before $r
			for _, name := range names {
				s = strings.ReplaceAll(s, "$"+name, saved[name])
			}
			s = sha.ReplaceAllStringFunc(s, func(m string) string {
				sum := sha256.Sum256([]byte(sha.FindStringSubmatch(m)[1]))
				return hex.EncodeToString(sum[:])
			})
			// bytes a text file cannot hold
			s = strings.ReplaceAll(s, "<ff>", "\xff")
			return strings.ReplaceAll(s, "<5MB>", strings.Repeat("a", 5<<20))
		}
		for _, s := range steps {
			switch s.method {
			case "restart":
				srv.base = srv.restart()
				continue
			case "with":
				for _, word := range s.body {
					if !strings.Contains(string(lastBody), fill(word)) {
						t.Fatalf("第 %d 行：回应里没有 %s：%.300s", s.line, word, lastBody)
					}
				}
				continue
			case "type":
				if !strings.HasPrefix(lastType, s.want) {
					t.Fatalf("第 %d 行：Content-Type 是 %q，应以 %s 开头", s.line, lastType, s.want)
				}
				continue
			case "match":
				text, _ := valueAt(lastBody, s.path).(string)
				if ok, _ := regexp.MatchString("^(?:"+s.want+")$", text); !ok {
					t.Fatalf("第 %d 行：%s 是 %q，应匹配 %s", s.line, s.path, text, s.want)
				}
				continue
			case "recent":
				at, _ := valueAt(lastBody, s.path).(float64)
				if age := time.Since(time.UnixMilli(int64(at))); age < -time.Minute || age > time.Minute {
					t.Fatalf("第 %d 行：%s 不是刚才的时间（Unix 毫秒）：%v", s.line, s.path, at)
				}
				continue
			case "save":
				v := valueAt(lastBody, s.path)
				text, ok := v.(string)
				if number, isNumber := v.(float64); isNumber { // an integer, written without a fraction
					text, ok = strconv.FormatInt(int64(number), 10), true
				}
				if !ok || text == "" {
					t.Fatalf("第 %d 行：回应里没有 %s：%.200s", s.line, s.path, lastBody)
				}
				saved[s.want] = text
				continue
			case "without":
				for _, word := range s.body {
					if strings.Contains(string(lastBody), fill(word)) {
						t.Fatalf("第 %d 行：回应里出现了 %s：%.300s", s.line, word, lastBody)
					}
				}
				continue
			case "same":
				if last != before {
					t.Fatalf("第 %d 行：两次回应不同：%.200s / %.200s", s.line, before, last)
				}
				continue
			}
			text, mime := strings.Join(s.body, "\n"), ""
			if s.method == "PUT" && strings.HasPrefix(s.path, "/api/files/") { // PUT path 文件类型 内容; "-" sends no type
				mime, text, _ = strings.Cut(text, " ")
			}
			req, err := http.NewRequest(s.method, srv.base+fill(s.path), strings.NewReader(fill(text)))
			if err != nil {
				t.Fatal(err)
			}
			if mime != "" && mime != "-" {
				req.Header.Set("Content-Type", mime)
			}
			client := http.DefaultClient
			if s.who == "网页" {
				client = browser
			}
			if s.who != "访客" && s.who != "网页" {
				scope := "admin"
				if source, ok := strings.CutPrefix(s.who, "源:"); ok {
					scope = "write:" + source
				}
				if tokens[scope] == "" {
					tokens[scope] = srv.token(scope)
				}
				req.Header.Set("Authorization", "Bearer "+tokens[scope])
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			lastType = res.Header.Get("Content-Type")
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			lastBody = body
			before, last = last, strconv.Itoa(res.StatusCode)+" "+string(body)
			if res.StatusCode != s.status {
				t.Fatalf("第 %d 行 %s %s：状态 %d，应为 %d（%.120s）", s.line, s.method, s.path, res.StatusCode, s.status, body)
			}
			// Every refusal says, for every problem, what is wrong and how to fix it.
			if res.StatusCode >= 400 && s.method != "HEAD" {
				var refusal struct {
					Errors []struct{ Code, Message, Hint string }
				}
				_ = json.Unmarshal(body, &refusal)
				if len(refusal.Errors) == 0 {
					t.Fatalf("第 %d 行：拒绝时没有 errors：%.200s", s.line, body)
				}
				for _, e := range refusal.Errors {
					if e.Code == "" || e.Message == "" || e.Hint == "" {
						t.Fatalf("第 %d 行：错误缺 code、message 或 hint：%.200s", s.line, body)
					}
				}
			}
			// A file comes back with its type: compared as "type content".
			if s.method == "GET" && res.StatusCode == 200 && strings.HasPrefix(s.path, "/api/files/") {
				body = append([]byte(res.Header.Get("Content-Type")+" "), body...)
			}
			want, exact := strings.CutPrefix(fill(s.want), "= ")
			var w, g any
			if strings.HasPrefix(want, "{") {
				if err := json.Unmarshal([]byte(want), &w); err != nil {
					t.Fatalf("第 %d 行期望不是 JSON：%v", s.line, err)
				}
				err := json.Unmarshal(body, &g)
				if strings.Contains(s.path, "?history=1") && res.StatusCode == 200 {
					stripReceived(t, s.line, g)
				}
				if err != nil || (exact && !reflect.DeepEqual(g, w)) || !contains(g, w) {
					t.Fatalf("第 %d 行 %s %s：得到 %s，应为 %s", s.line, s.method, s.path, body, want)
				}
			} else if want != "" && string(body) != want {
				t.Fatalf("第 %d 行 %s %s：得到 %q，应为 %q", s.line, s.method, s.path, body, want)
			}
		}
	})
}

// stripReceived checks that each version says when it arrived, and removes it: the rest is as sent.
func stripReceived(t *testing.T, line int, history any) {
	h, _ := history.(map[string]any)
	versions, _ := h["versions"].([]any)
	for _, v := range versions {
		m, _ := v.(map[string]any)
		at, _ := m["received_at"].(float64)
		if age := time.Since(time.UnixMilli(int64(at))); age < -time.Minute || age > time.Minute {
			t.Fatalf("第 %d 行：版本缺少 received_at（入库时间，Unix 毫秒）：%v", line, m)
		}
		delete(m, "received_at")
	}
}

// contains: every field wanted is there; a list has exactly the wanted length, in order.
func contains(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if !contains(g[k], v) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !contains(g[i], w[i]) {
				return false
			}
		}
		return true
	}
	return got == want
}

// valueAt follows a dotted path (keys, list positions) into a JSON body.
func valueAt(body []byte, path string) any {
	var v any
	_ = json.Unmarshal(body, &v)
	for _, key := range strings.Split(path, ".") {
		switch at := v.(type) {
		case map[string]any:
			v = at[key]
		case []any:
			if n, err := strconv.Atoi(key); err == nil && n < len(at) {
				v = at[n]
			} else {
				v = nil
			}
		default:
			v = nil
		}
	}
	return v
}
