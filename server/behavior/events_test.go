//go:build view

package behavior

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestEvents: GET /api/events says "entries" when what a reader can see in the timeline changed, and "sources"
// (owner only) when a data source wrote something. A visitor hears nothing about private content: not even that
// something happened.
func TestEvents(t *testing.T) {
	srv := launch(t)
	owner, source := srv.token("admin"), srv.token("write:weibo")
	do := func(token, method, path, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.base+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s %s: %v %v", method, path, err, res)
		}
		res.Body.Close()
	}
	listen := func(token string) <-chan string {
		req, _ := http.NewRequest("GET", srv.base+"/api/events", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("events: %v %v", err, res)
		}
		t.Cleanup(func() { res.Body.Close() })
		names := make(chan string, 100)
		ready := make(chan struct{})
		go func() {
			lines := bufio.NewScanner(res.Body)
			for lines.Scan() {
				line := lines.Text()
				if line == ": connected" {
					close(ready)
				}
				if name, ok := strings.CutPrefix(line, "event: "); ok {
					names <- name
				}
			}
		}()
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("no events stream")
		}
		return names
	}
	hears := func(who string, names <-chan string, want string) {
		t.Helper()
		select {
		case got := <-names:
			if got != want {
				t.Errorf("%s heard %q, want %q", who, got, want)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s heard nothing, want %q", who, want)
		}
	}
	silent := func(who string, names <-chan string) {
		t.Helper()
		select {
		case got := <-names:
			t.Errorf("%s heard %q, want nothing", who, got)
		case <-time.After(700 * time.Millisecond):
		}
	}

	do(source, "POST", "/api/records", `{"type":"account","source":"weibo","id":"me","name":"阿青","raw":null}`)
	do(owner, "POST", "/admin/people", `{"name":"阿青","accounts":[{"source":"weibo","id":"me"}]}`)
	visitor, mine := listen(""), listen(owner)

	// a private post: the owner sees it arrive, the visitor hears nothing
	do(source, "POST", "/api/records", `{"type":"post","source":"weibo","id":"p","author":"me","text":"爬山","title":null,"url":null,"files":[],"ts":1000,"raw":null}`)
	names := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case got := <-mine:
			names[got] = true
		case <-time.After(3 * time.Second):
			t.Fatal("the owner heard too little")
		}
	}
	if !names["entries"] || !names["sources"] {
		t.Errorf("the owner heard %v, want entries and sources", names)
	}
	silent("the visitor", visitor)

	// publishing is a change the visitor can see; so is taking it back
	ref := func() string {
		req, _ := http.NewRequest("GET", srv.base+"/admin/items/weibo/p", nil)
		req.Header.Set("Authorization", "Bearer "+owner)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var got struct{ Ref string }
		if err := json.NewDecoder(res.Body).Decode(&got); err != nil || got.Ref == "" {
			t.Fatal("ref: ", err)
		}
		return got.Ref
	}()
	do(owner, "PATCH", "/admin/items/"+ref, `{"state":"public"}`)
	hears("the visitor", visitor, "entries")
	hears("the owner", mine, "entries")
	do(owner, "PATCH", "/admin/items/"+ref, `{"state":"private"}`)
	hears("the visitor", visitor, "entries")
	hears("the owner", mine, "entries")

	// private to deleted: nothing a visitor sees has changed
	do(owner, "PATCH", "/admin/items/"+ref, `{"state":"deleted"}`)
	hears("the owner", mine, "entries")
	silent("the visitor", visitor)

	// the visitor never hears of data sources
	do(source, "POST", "/api/records", `{"type":"account","source":"weibo","id":"u2","name":"路人","raw":null}`)
	hears("the owner", mine, "sources")
	silent("the visitor", visitor)
}
