package behavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// visitorRoutes lists every way a visitor can read. A new visitor route must be added here.
// {ref} and {file} are tried with every ref and file hash that exists, visible or not.
var visitorRoutes = []string{
	"/api/timeline",
	"/index.md",
	"/index.md?q=secret&regex=1",
	"/index.md?types=session",
	"/{ref}.md",
	"/",      // as Markdown, by the Accept header sent with every request
	"/{ref}", // the same
	"/api/site",
	"/admin/sources",
	"/api/timeline?types=post,quote,comment,repost,like,bookmark,session,message,account",
	"/api/timeline?types=session",
	"/api/timeline?q=secret&regex=1",
	"/api/timeline?person=1",
	"/admin/people",
	"/api/timeline?state=private",
	"/api/timeline?state=deleted",
	"/api/items/{ref}",
	"/api/items/{ref}?history=1",
	"/files/{file}",
	"/admin/items/weibo/open",
	"/admin/items/weibo/secret-private-id",
}

// TestNothingPrivateLeaks puts a different secret in every place a visitor must not see,
// then reads everything a visitor can read.
func TestNothingPrivateLeaks(t *testing.T) {
	srv := launch(t)
	source, owner := srv.token("write:weibo"), srv.token("admin")
	call := func(token, method, path, mime, body string) (int, string) {
		req, err := http.NewRequest(method, srv.base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if mime != "" {
			req.Header.Set("Content-Type", mime)
		}
		req.Header.Set("Accept", "text/markdown")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(got)
	}

	var secrets, files []string
	secret := func(where string) string {
		s := "secret-" + where
		secrets = append(secrets, s)
		return s
	}
	upload := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])
		if status, body := call(source, "PUT", "/api/files/"+hash, "image/png", content); status != 201 {
			t.Fatal("upload: ", status, body)
		}
		files = append(files, hash)
		return hash
	}
	image := func(hash string, name, origin any) []any {
		return []any{map[string]any{"kind": "image", "sha256": hash, "original_url": origin, "name": name, "still_sha256": nil}}
	}
	put := func(r map[string]any) {
		b, _ := json.Marshal(r)
		if status, body := call(source, "POST", "/api/records", "application/json", string(b)); status != 200 {
			t.Fatal("submit: ", status, body)
		}
	}
	record := func(kind, id string, fields map[string]any) map[string]any {
		r := map[string]any{"type": kind, "source": "weibo", "id": id, "raw": nil}
		for k, v := range fields {
			r[k] = v
		}
		return r
	}
	account := func(id, name string) {
		put(record("account", id, map[string]any{"name": name}))
	}
	post := func(id, author string, text, title, link any, attached []any) {
		put(record("post", id, map[string]any{"author": author, "text": text, "title": title, "url": link, "files": attached, "ts": 1000}))
	}
	reply := func(kind, id, author, ref string, text any) {
		put(record(kind, id, map[string]any{"author": author, "ref": ref, "text": text, "url": nil, "files": []any{}, "ts": 1001}))
	}
	message := func(id, text string) {
		put(record("message", id, map[string]any{"author": "me", "session": "chat", "ref": nil, "text": text, "files": []any{}, "tools": []any{}, "ts": 1000}))
	}

	refs := map[string]string{} // id → ref
	ref := func(id string) {
		status, body := call(owner, "GET", "/admin/items/weibo/"+id, "", "")
		var got struct{ Ref string }
		if _ = json.Unmarshal([]byte(body), &got); status != 200 || got.Ref == "" {
			t.Fatal("ref of ", id, ": ", status, body)
		}
		refs[id] = got.Ref
	}
	state := func(id, value string) {
		if status, body := call(owner, "PATCH", "/admin/items/"+refs[id], "application/json", `{"state":"`+value+`"}`); status != 200 {
			t.Fatal("state of ", id, ": ", status, body)
		}
	}

	account("me", "阿青")
	account("stranger", secret("stranger-name"))
	account("quoted", "路人")
	if status, body := call(owner, "POST", "/admin/people", "application/json", `{"name":"阿青","accounts":[{"source":"weibo","id":"me"}]}`); status != 200 {
		t.Fatal("person: ", status, body)
	}

	// public
	post("open", "me", "公开的词", nil, nil, []any{})
	post("original-v", "quoted", secret("original-old-version"), nil, nil, []any{})
	post("original-v", "quoted", "原帖现在的样子", nil, nil, []any{}) // latest shows through the repost
	reply("repost", "share", "me", "original-v", "转一下")
	reply("comment", "private-reply", "stranger", "open", secret("private-reply"))
	reply("comment", "private-on-original", "stranger", "original-v", secret("reply-to-original"))
	put(record("session", "chat", map[string]any{"title": "公开的聊天", "head": nil, "ts": 1000,
		"meta": map[string]any{"platform": secret("meta-platform"), "cwd": secret("meta-cwd"), "device": secret("meta-device"), "environment": secret("meta-environment")}}))
	message("chat/1", "聊天里的话")

	// private
	privateFile := upload(secret("file-bytes"))
	secrets = append(secrets, privateFile)
	post(secret("private-id"), "stranger", secret("private-text"), secret("private-title"), "https://example.com/"+secret("private-url"),
		image(privateFile, secret("file-name"), "https://example.com/"+secret("file-origin")))

	// deleted by the owner, every version
	oldFile, newFile := upload(secret("gone-bytes-old")), upload(secret("gone-bytes-new"))
	secrets = append(secrets, oldFile, newFile)
	post("gone", "me", secret("deleted-old"), nil, nil, image(oldFile, nil, nil))
	post("gone", "me", secret("deleted-new"), nil, nil, image(newFile, nil, nil))
	reply("repost", "share-gone", "me", "gone", "转一条后来删掉的")

	for _, id := range []string{"open", "share", "share-gone", "chat", "chat/1", "original-v", "private-reply", "private-on-original", "secret-private-id", "gone"} {
		ref(id)
	}
	for _, id := range []string{"open", "share", "share-gone", "chat"} {
		state(id, "public")
	}
	state("gone", "public")
	state("gone", "deleted")

	visible := map[string]bool{} // what may be listed
	for _, id := range []string{"open", "share", "share-gone", "chat", "chat/1"} {
		visible[refs[id]] = true
	}
	for _, r := range refs {
		if !visible[r] {
			secrets = append(secrets, r)
		}
	}

	clean := func(path, body string) {
		t.Helper()
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("访客读 %s 看到了 %s", path, s)
			}
		}
	}
	if status, body := call("", "GET", "/", "", ""); status != 200 || !strings.HasPrefix(body, "# ") {
		t.Fatal("Accept: text/markdown 应得到 Markdown：", status, body)
	}
	for _, route := range visitorRoutes {
		paths := []string{route}
		for name, values := range map[string][]string{"{ref}": values(refs), "{file}": files} {
			if strings.Contains(route, name) {
				paths = nil
				for _, v := range values {
					paths = append(paths, strings.ReplaceAll(route, name, v))
				}
			}
		}
		for _, path := range paths {
			_, body := call("", "GET", path, "", "")
			clean(path, body)
		}
	}

	// The timeline, a page at a time: everything public, nothing else, and no count of the rest.
	listed, after := map[string]bool{}, ""
	for page := 0; ; page++ {
		path := "/api/timeline?limit=1"
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}
		status, body := call("", "GET", path, "", "")
		var got map[string]json.RawMessage
		var items []struct{ Ref string }
		var next string
		if status != 200 || json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal(got["items"], &items) != nil {
			t.Fatal("timeline: ", status, body)
		}
		for key := range got {
			if key != "items" && key != "next" {
				t.Error("时间线只能有 items 和 next，多了 ", key)
			}
		}
		clean("/api/timeline 分页", body)
		for _, item := range items {
			if !visible[item.Ref] {
				t.Error("时间线列出了看不见的 ", item.Ref)
			}
			listed[item.Ref] = true
		}
		_ = json.Unmarshal(got["next"], &next)
		if after = next; after == "" {
			break
		}
		if page > 20 {
			t.Fatal("翻页停不下来")
		}
	}
	for _, id := range []string{"open", "share", "share-gone", "chat"} {
		if !listed[refs[id]] {
			t.Error("时间线里少了公开的 ", id)
		}
	}

	// Searching for a secret must look exactly like searching for nothing.
	search := func(word string) string {
		status, body := call("", "GET", "/api/timeline?q="+url.QueryEscape(word), "", "")
		if status != 200 {
			t.Fatal("search: ", status, body)
		}
		return body
	}
	if !strings.Contains(search("公开的词"), refs["open"]) {
		t.Error("搜不到公开的内容")
	}
	nothing := search("没有这个词")
	for _, s := range secrets {
		if got := search(s); got != nothing {
			t.Errorf("搜 %s 和搜不存在的词结果不同：%.200s", s, got)
		}
	}
}

func values(m map[string]string) (all []string) {
	for _, v := range m {
		all = append(all, v)
	}
	return all
}
