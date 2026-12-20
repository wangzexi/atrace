//go:build spec

// Package behavior holds what the server must do, as HTTP requests and expected answers in testdata.
// It builds the real server and imports none of its packages. Run with: go test -tags spec ./behavior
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
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// launch starts an empty server; token makes one of a scope.
var launch = func(t *testing.T) (base string, token func(scope string) string) {
	dir := t.TempDir()
	store := []string{"--db", filepath.Join(dir, "archive.sqlite"), "--blobs", filepath.Join(dir, "blobs")}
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
	t.Cleanup(func() { _ = proc.Process.Kill(); _ = proc.Wait() })
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not start: " + log.String())
		}
	}
	return "http://" + addr, func(scope string) string {
		out, err := exec.Command(binary, append([]string{"token", "create", "--scope", scope}, store...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("token: %v %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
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
	line                 int
	who, method, path    string
	body                 []string
	status               int
	want, save, location string
}

var (
	request = regexp.MustCompile(`^(主人|访客|源:[a-z]+) (GET|HEAD|PUT|POST) (\S+)(?: (.*))?$`)
	answer  = regexp.MustCompile(`^=> (\d{3})(?: (.*?))?(?: -> \$(\w+))?$`)
	sha     = regexp.MustCompile(`sha\(([^)]*)\)`)
)

func TestSpec(t *testing.T) {
	files, err := filepath.Glob("testdata/*.http")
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
					s.want, s.save = m[2], m[3]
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
		base, token := launch(t)
		tokens, refs := map[string]string{}, map[string]string{}
		fill := func(s string) string {
			s = sha.ReplaceAllStringFunc(s, func(m string) string {
				sum := sha256.Sum256([]byte(sha.FindStringSubmatch(m)[1]))
				return hex.EncodeToString(sum[:])
			})
			for k, v := range refs {
				s = strings.ReplaceAll(s, "$"+k, v)
			}
			return s
		}
		for _, s := range steps {
			req, err := http.NewRequest(s.method, base+fill(s.path), strings.NewReader(fill(strings.Join(s.body, "\n"))))
			if err != nil {
				t.Fatal(err)
			}
			if s.who != "访客" {
				scope := "admin"
				if source, ok := strings.CutPrefix(s.who, "源:"); ok {
					scope = "write:" + source
				}
				if tokens[scope] == "" {
					tokens[scope] = token(scope)
				}
				req.Header.Set("Authorization", "Bearer "+tokens[scope])
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != s.status {
				t.Fatalf("第 %d 行 %s %s：状态 %d，应为 %d（%.120s）", s.line, s.method, s.path, res.StatusCode, s.status, body)
			}
			want := fill(s.want)
			var w, g any
			if strings.HasPrefix(want, "{") {
				if err := json.Unmarshal([]byte(want), &w); err != nil {
					t.Fatalf("第 %d 行期望不是 JSON：%v", s.line, err)
				}
				if err := json.Unmarshal(body, &g); err != nil || !contains(g, w) {
					t.Fatalf("第 %d 行 %s %s：得到 %s，应包含 %s", s.line, s.method, s.path, body, want)
				}
			} else if want != "" && string(body) != want {
				t.Fatalf("第 %d 行 %s %s：得到 %q，应为 %q", s.line, s.method, s.path, body, want)
			}
			if s.save != "" {
				var got struct{ Ref string }
				if err := json.Unmarshal(body, &got); err != nil || got.Ref == "" {
					t.Fatalf("第 %d 行没有返回 ref：%s", s.line, body)
				}
				if old, ok := refs[s.save]; ok && old != got.Ref {
					t.Fatalf("第 %d 行：同一条记录的 ref 变了，%s 变成 %s", s.line, old, got.Ref)
				}
				refs[s.save] = got.Ref
			}
		}
	})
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
