// Package rawlog writes optional, one-way cold archives of source observations.
package rawlog

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var mu sync.Mutex

type record struct {
	Source     string          `json:"source"`
	NativeID   string          `json:"native_id"`
	ObservedAt int64           `json:"observed_at"`
	Raw        json.RawMessage `json:"raw"`
}
type BatchWriter struct {
	dir    string
	groups map[string][]record
}

func NewBatchWriter(dir string) *BatchWriter {
	return &BatchWriter{dir: dir, groups: make(map[string][]record)}
}
func (b *BatchWriter) Append(source, nativeID string, observedAt int64, raw json.RawMessage) error {
	if source == "" || source == "." || source == ".." || strings.ContainsAny(source, `/\`+"\x00") || nativeID == "" || !json.Valid(raw) {
		return fmt.Errorf("invalid raw observation")
	}
	name := filepath.Join(source, time.UnixMilli(observedAt).UTC().Format("2006-01")+".jsonl.gz")
	b.groups[name] = append(b.groups[name], record{source, nativeID, observedAt, append(json.RawMessage(nil), raw...)})
	return nil
}
func (b *BatchWriter) Close() error {
	mu.Lock()
	defer mu.Unlock()
	for name, records := range b.groups {
		path := filepath.Join(b.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		z := gzip.NewWriter(f)
		enc := json.NewEncoder(z)
		for _, rec := range records {
			if err = enc.Encode(rec); err != nil {
				break
			}
		}
		if e := z.Close(); err == nil {
			err = e
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		delete(b.groups, name)
	}
	return nil
}
func Append(dir, source, nativeID string, observedAt int64, raw json.RawMessage) error {
	b := NewBatchWriter(dir)
	if err := b.Append(source, nativeID, observedAt, raw); err != nil {
		return err
	}
	return b.Close()
}
