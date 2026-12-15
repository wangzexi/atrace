package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/wangzexi/atrace/server/v2/store"
)

func streamRefresh(w http.ResponseWriter, r *http.Request, st *store.Store, scope string) {
	source := r.URL.Query().Get("source")
	if source == "" {
		http.Error(w, "source required", 400)
		return
	}
	if !store.CanWrite(scope, source) {
		http.Error(w, "forbidden", 403)
		return
	}
	events, unsubscribe := st.Refresh.Subscribe(source)
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	ctrl := http.NewResponseController(w)
	fmt.Fprint(w, ": connected\n\n")
	for ctrl.Flush() == nil {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
		case event := <-events:
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: refresh\ndata: %s\n\n", data)
		}
	}
}

func answerRefresh(r *http.Request, st *store.Store, scope, id string) error {
	var reply struct {
		Status string `json:"status"`
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 1024))
	d.DisallowUnknownFields()
	if d.Decode(&reply) != nil || d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid answer")
	}
	switch reply.Status {
	case "updated", "not_modified", "gone", "inaccessible", "queued", "error":
		return st.Refresh.Answer(scope, id, reply.Status)
	}
	return fmt.Errorf("invalid status")
}

func refreshItem(r *http.Request, st *store.Store, item store.BrowserItem) bool {
	seconds, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	wait := time.Duration(min(5, max(0, seconds))) * time.Second
	if e := item.Entry; e != nil {
		return st.Refresh.Trigger(e.Source, e.NativeID, wait, r.Context().Done())
	}
	c := item.Container
	return st.Refresh.Trigger(c.Source, c.NativeID, wait, r.Context().Done())
}
