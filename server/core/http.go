package core

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxRecord = 4 << 20
	maxFile   = 1 << 30
)

// Scope resolves a request's token to its scope: "admin" (the owner), "write:<source>" or "write:*".
// An error means there is no usable token.
type Scope func(*http.Request) (string, error)

var mimeType = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*/[a-z0-9][a-z0-9.+-]*$`)

// Register adds the four interfaces to mux.
func (c *Core) Register(mux *http.ServeMux, scope Scope) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		who, err := scope(r)
		if err != nil {
			reject(w, refuse(http.StatusUnauthorized, "unauthorized", "没有可用的令牌", "加请求头 Authorization: Bearer <令牌>"))
			return
		}
		var no *refusal
		switch path := r.URL.Path; {
		case path == "/api/records" && r.Method == http.MethodPost:
			no, err = c.submit(w, r, who)
		case strings.HasPrefix(path, "/api/records/") && r.Method == http.MethodGet:
			no, err = c.read(w, r, who)
		case strings.HasPrefix(path, "/api/files/"):
			no, err = c.file(w, r, who, strings.TrimPrefix(path, "/api/files/"))
		default:
			no = noRoute()
		}
		if err != nil {
			log.Printf("core: %s %s: %v", r.Method, r.URL.Path, err)
			no = refuse(http.StatusInternalServerError, "internal", "服务端出错", "稍后原样重试")
		}
		if no != nil {
			reject(w, no)
		}
	}
	mux.HandleFunc("/api/records", handler)
	mux.HandleFunc("/api/records/", handler)
	mux.HandleFunc("/api/files/", handler)
}

func noRoute() *refusal {
	return refuse(http.StatusNotFound, "not_found", "没有这个接口", "接口见 docs/core.md")
}

func reject(w http.ResponseWriter, no *refusal) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(no.status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": no.issues})
}

func respond(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func canWrite(who string) bool { return who == "admin" || strings.HasPrefix(who, "write:") }

func forbidden() *refusal {
	return refuse(http.StatusForbidden, "forbidden", "这个令牌不能做这件事", "读内容要用主人的令牌")
}

func tooLarge(what string, limit int64) *refusal {
	return refuse(http.StatusRequestEntityTooLarge, "too_large", what+"太大", "上限 "+strconv.FormatInt(limit>>20, 10)+" MiB")
}

func (c *Core) submit(w http.ResponseWriter, r *http.Request, who string) (*refusal, error) {
	if !canWrite(who) {
		return forbidden(), nil
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRecord))
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		return tooLarge("记录", maxRecord), nil
	}
	if err != nil {
		return nil, err
	}
	allowed := ""
	if source, ok := strings.CutPrefix(who, "write:"); ok && source != "*" {
		allowed = source
	}
	result, no, err := c.put(body, allowed)
	if no != nil || err != nil {
		return no, err
	}
	if result != "duplicate" && c.OnChange != nil {
		var head struct{ Type, Source, ID string }
		_ = json.Unmarshal(body, &head)
		c.OnChange(head.Source, head.ID, head.Type)
	}
	return nil, respond(w, map[string]string{"result": result})
}

func notFound() *refusal {
	return refuse(http.StatusNotFound, "not_found", "没有这条记录或文件", "检查来源和 ID，或先提交")
}

func (c *Core) read(w http.ResponseWriter, r *http.Request, who string) (*refusal, error) {
	if who != "admin" {
		return forbidden(), nil
	}
	history := false
	for key, values := range r.URL.Query() {
		if key != "history" {
			return refuse(http.StatusBadRequest, "unknown", "不认识查询参数 "+key, "只有 ?history=1"), nil
		}
		if len(values) != 1 || values[0] != "1" {
			no := refuse(http.StatusBadRequest, "invalid", "history 只能是 1", "写 ?history=1，或整个去掉")
			no.issues[0].Expected, no.issues[0].Got = "1", strings.Join(values, ",")
			return no, nil
		}
		history = true
	}
	source, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/records/"), "/")
	if !history {
		v, err := c.latest(source, id)
		if err != nil || v == nil {
			return notFound(), err
		}
		return nil, respond(w, json.RawMessage(v.body))
	}
	versions, err := c.history(source, id)
	if err != nil || len(versions) == 0 {
		return notFound(), err
	}
	out := make([]map[string]json.RawMessage, len(versions))
	for i, v := range versions {
		if err := json.Unmarshal(v.body, &out[i]); err != nil {
			return nil, err
		}
		out[i]["received_at"] = json.RawMessage(strconv.FormatInt(v.receivedAt, 10))
	}
	return nil, respond(w, map[string]any{"versions": out})
}

func (c *Core) file(w http.ResponseWriter, r *http.Request, who, hash string) (*refusal, error) {
	switch {
	case r.Method != http.MethodPut && r.Method != http.MethodGet && r.Method != http.MethodHead:
		return noRoute(), nil
	case r.Method == http.MethodGet && who != "admin", !canWrite(who):
		return forbidden(), nil
	case !validHash(hash):
		no := refuse(http.StatusBadRequest, "invalid", "地址里要文件的 SHA-256", "写 64 位小写十六进制")
		no.issues[0].Expected, no.issues[0].Got = "sha256", hash
		return no, nil
	}
	if r.Method != http.MethodPut {
		mime, err := c.fileType(hash)
		if err != nil || mime == "" {
			return notFound(), err
		}
		f, err := os.Open(c.path(hash))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Uploaded bytes must never run as a page of this site.
		w.Header().Set("Content-Security-Policy", "sandbox")
		http.ServeContent(w, r, "", info.ModTime(), f)
		return nil, nil
	}
	if r.ContentLength > maxFile {
		return tooLarge("文件", maxFile), nil
	}
	mime := r.Header.Get("Content-Type")
	if mime == "" || !mimeType.MatchString(mime) || mime == "application/x-www-form-urlencoded" {
		code, message := "invalid", "Content-Type 写法不对"
		if mime == "" {
			code, message = "missing", "上传要带 Content-Type"
		}
		no := refuse(http.StatusBadRequest, code, message, "写成文件真实的类型，如 image/jpeg、video/mp4，不带参数；curl 要加 -H 'Content-Type: …'")
		no.issues[0].Expected, no.issues[0].Got = "Content-Type", mime
		return no, nil
	}
	err := c.putFile(hash, mime, http.MaxBytesReader(w, r.Body, maxFile))
	var wrong mismatch
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &wrong):
		no := refuse(http.StatusBadRequest, "hash_mismatch", "内容和地址里的哈希对不上", "用内容的 SHA-256 作地址")
		no.issues[0].Expected, no.issues[0].Got = hash, wrong.got
		return no, nil
	case errors.As(err, &big):
		return tooLarge("文件", maxFile), nil
	case err != nil:
		return nil, err
	}
	w.WriteHeader(http.StatusCreated)
	return nil, nil
}
