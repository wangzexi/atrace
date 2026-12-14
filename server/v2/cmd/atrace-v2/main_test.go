package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	d := t.TempDir()
	db := filepath.Join(d, "a.db")
	blobs := filepath.Join(d, "blobs")
	logs := filepath.Join(d, "logs")
	os.Mkdir(logs, 0700)
	os.WriteFile(filepath.Join(logs, "s.jsonl"), []byte("{\"type\":\"session\",\"id\":\"s\"}\n{\"type\":\"message\",\"id\":\"m\",\"message\":{\"role\":\"user\",\"content\":\"hello world\"}}\n"), 0600)
	var out bytes.Buffer
	runArgs := func(a ...string) {
		t.Helper()
		out.Reset()
		if e := run(context.Background(), a, &out); e != nil {
			t.Fatal(a, e)
		}
	}
	runArgs("token", "create", "--db", db, "--blobs", blobs, "--scope", "admin")
	if strings.TrimSpace(out.String()) == "" {
		t.Fatal("token missing")
	}
	runArgs("sync-pi", "--db", db, "--blobs", blobs, "--dir", logs, "--source", "pi")
	runArgs("sh", "--db", db, "--blobs", blobs, "ls")
	if !strings.Contains(out.String(), "\"native_id\":\"s\"") {
		t.Fatal(out.String())
	}
	runArgs("sh", "--db", db, "--blobs", blobs, "cat", "1")
	runArgs("sh", "--db", db, "--blobs", blobs, "grep", "hello")
	if !strings.Contains(out.String(), "hello") {
		t.Fatal(out.String())
	}
	runArgs("publish", "--db", db, "--blobs", blobs, "--out", filepath.Join(d, "public"), "--container", "1")
	runArgs("backup", "--db", db, "--blobs", blobs, "--to", filepath.Join(d, "backup"))
	runArgs("sh", "--db", filepath.Join(d, "backup", "archive.sqlite"), "--blobs", filepath.Join(d, "backup", "blobs"), "grep", "hello")
	if !strings.Contains(out.String(), "hello") {
		t.Fatal(out.String())
	}
}
