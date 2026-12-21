package core

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// The raw archive keeps what platforms returned, for people: nothing in the program reads it back and
// no interface serves it. It is lines appended to raw.jsonl; a full file is sealed as raw-NNNN.jsonl.zst
// and never touched again. It names records of the core, which knows nothing of it, so it can be moved
// or deleted at any time.
type rawArchive struct {
	dir     string
	limit   int64
	last    map[[2]string][32]byte // (source, id) -> hash of the data last written to raw.jsonl
	sealing sync.WaitGroup
}

type rawLine struct {
	Source     string          `json:"source"`
	ID         string          `json:"id"`
	ReceivedAt int64           `json:"received_at"`
	Data       json.RawMessage `json:"data"`
}

const rawLimit = 1 << 30

func (a *rawArchive) current() string { return filepath.Join(a.dir, "raw.jsonl") }

// openRaw remembers what raw.jsonl already holds, drops a line cut short by a crash, and finishes any
// sealing that was interrupted.
func openRaw(dir string) (*rawArchive, error) {
	a := &rawArchive{dir: dir, limit: rawLimit, last: map[[2]string][32]byte{}}
	f, err := os.Open(a.current())
	if err == nil {
		defer f.Close()
		r := bufio.NewReader(f)
		var whole int64
		for {
			line, err := r.ReadBytes('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			if err != nil { // no newline: the write did not finish
				if len(line) > 0 {
					if err := os.Truncate(a.current(), whole); err != nil {
						return nil, err
					}
				}
				break
			}
			whole += int64(len(line))
			var l rawLine
			if json.Unmarshal(line, &l) == nil {
				a.last[[2]string{l.Source, l.ID}] = sha256.Sum256(l.Data)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	left, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, path := range left {
		a.seal(path)
	}
	return a, nil
}

// add appends data unless it is what was last written for the record. The caller holds the write lock.
func (a *rawArchive) add(source, id string, data []byte, receivedAt int64) error {
	key, sum := [2]string{source, id}, sha256.Sum256(data)
	if a.last[key] == sum {
		return nil
	}
	var line bytes.Buffer
	enc := json.NewEncoder(&line) // ends the line
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rawLine{source, id, receivedAt, data}); err != nil {
		return err
	}
	// Opened for each line, so that a file moved away is simply started anew.
	f, err := os.OpenFile(a.current(), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := f.Write(line.Bytes()); err != nil {
		return errors.Join(err, f.Truncate(info.Size())) // no half lines in the middle
	}
	a.last[key] = sum
	if info.Size()+int64(line.Len()) >= a.limit {
		return a.rotate()
	}
	return nil
}

func (a *rawArchive) rotate() error {
	for n := 1; ; n++ {
		path := filepath.Join(a.dir, fmt.Sprintf("raw-%04d.jsonl", n))
		if exists(path) || exists(path+".zst") {
			continue
		}
		if err := os.Rename(a.current(), path); err != nil {
			return err
		}
		clear(a.last)
		a.seal(path)
		return nil
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// seal compresses a full file in the background. Until it succeeds the plain file stays.
func (a *rawArchive) seal(path string) {
	a.sealing.Add(1)
	go func() {
		defer a.sealing.Done()
		if err := compress(path); err != nil {
			log.Printf("core: seal %s: %v", filepath.Base(path), err)
		}
	}()
}

func compress(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path+".zst.tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	// A 32 MiB window finds repeats far apart and stays within what zstd reads by default.
	z, err := zstd.NewWriter(out, zstd.WithEncoderLevel(zstd.SpeedBestCompression), zstd.WithWindowSize(32<<20))
	if err != nil {
		return err
	}
	if _, err := io.Copy(z, in); err != nil {
		z.Close()
		return err
	}
	if err := errors.Join(z.Close(), out.Sync()); err != nil {
		return err
	}
	if err := os.Rename(out.Name(), path+".zst"); err != nil {
		return err
	}
	return os.Remove(path)
}
