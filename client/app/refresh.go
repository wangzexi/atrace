package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type streamEvent struct {
	job
	online bool
}

func request(ctx context.Context, cfg settings, method, path string, body io.Reader) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, cfg.server+path, body)
	if err != nil {
		return nil, err
	}
	if token := cfg.env["ATRACE_TOKEN"]; token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return http.DefaultClient.Do(r)
}

func answer(ctx context.Context, cfg settings, id, status string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := request(ctx, cfg, "POST", "/v1/refresh/"+url.PathEscape(id), strings.NewReader(`{"status":"`+status+`"}`))
	if err == nil {
		resp.Body.Close()
	}
}

func subscribe(ctx context.Context, cfg settings, s *sourceState, events chan<- streamEvent) {
	send := func(ev streamEvent) {
		select {
		case events <- ev:
		case <-ctx.Done():
		}
	}
	delay := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		resp, err := request(ctx, cfg, "GET", "/v1/refresh/stream?source="+url.QueryEscape(s.ID), nil)
		if err == nil {
			if resp.StatusCode == 200 {
				send(streamEvent{job: job{source: s}, online: true})
				scan := bufio.NewScanner(resp.Body)
				refresh := false
				for scan.Scan() {
					line := scan.Text()
					if line == "" {
						refresh = false
					}
					if event, ok := strings.CutPrefix(line, "event:"); ok {
						refresh = strings.TrimSpace(event) == "refresh"
					}
					data, ok := strings.CutPrefix(line, "data:")
					if !refresh || !ok {
						continue
					}
					var ev struct {
						ID      string
						Targets []string
					}
					if json.Unmarshal([]byte(data), &ev) != nil || ev.ID == "" || len(ev.Targets) == 0 {
						continue
					}
					slices.Sort(ev.Targets)
					send(streamEvent{job: job{source: s, target: strings.Join(slices.Compact(ev.Targets), ","), id: ev.ID}})
				}
				send(streamEvent{job: job{source: s}})
			}
			resp.Body.Close()
		}
		if time.Since(started) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, time.Minute)
	}
}
