package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"sort"
	"sync"
	"time"
)

const refreshWindow = 5 * time.Second

type RefreshEvent struct {
	ID      string   `json:"id"`
	Targets []string `json:"targets"`
}
type target struct{ source, native string }
type pendingRefresh struct {
	source  string
	done    chan struct{}
	updated bool
	expires *time.Timer
}

// RefreshHub is shared by the archive's web and write handlers.
type RefreshHub struct {
	mu      sync.Mutex
	streams map[chan RefreshEvent]string
	recent  map[target]*pendingRefresh
	pending map[string]*pendingRefresh
}

func (h *RefreshHub) Subscribe(source string) (<-chan RefreshEvent, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.streams == nil {
		h.streams = make(map[chan RefreshEvent]string)
		h.recent = make(map[target]*pendingRefresh)
		h.pending = make(map[string]*pendingRefresh)
	}
	ch := make(chan RefreshEvent, 64)
	h.streams[ch] = source
	return ch, func() { h.mu.Lock(); delete(h.streams, ch); h.mu.Unlock() }
}

// Online lists the sources that hold a refresh stream open, each once.
func (h *RefreshHub) Online() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, source := range h.streams {
		if !seen[source] {
			seen[source] = true
			out = append(out, source)
		}
	}
	sort.Strings(out)
	return out
}

func (h *RefreshHub) trigger(key target) *pendingRefresh {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, source := range h.streams {
		if source != key.source {
			continue
		}
		if p := h.recent[key]; p != nil {
			return p
		}
		id := rand.Text()
		select {
		case ch <- RefreshEvent{id, []string{key.native}}:
			p := &pendingRefresh{source: source, done: make(chan struct{})}
			h.recent[key] = p
			h.pending[id] = p
			time.AfterFunc(refreshWindow, func() { h.mu.Lock(); delete(h.recent, key); h.mu.Unlock() })
			// Bound the lifetime of unanswered requests, including queued jobs.
			p.expires = time.AfterFunc(2*time.Hour, func() { h.mu.Lock(); delete(h.pending, id); h.mu.Unlock() })
			return p
		default:
		}
	}
	return nil
}

// Trigger reports whether the caller should reload its archived item.
func (h *RefreshHub) Trigger(ctx context.Context, source, native string, wait time.Duration) bool {
	p := h.trigger(target{source, native})
	if p == nil || wait <= 0 {
		return false
	}
	select {
	case <-p.done:
		return p.updated
	case <-time.After(wait):
		return false
	case <-ctx.Done():
		return false
	}
}

func (h *RefreshHub) Answer(scope, id, status string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pending[id]
	if p == nil {
		return sql.ErrNoRows
	}
	if !CanWrite(scope, p.source) {
		return ErrForbidden
	}
	select {
	case <-p.done:
	default:
		p.updated = status == "updated"
		close(p.done)
	}
	if status != "queued" {
		p.expires.Stop()
		delete(h.pending, id)
	}
	return nil
}
