package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	d := t.TempDir()
	db := filepath.Join(d, "a.db")
	blobs := filepath.Join(d, "blobs")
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
	runArgs("sh", "--db", db, "--blobs", blobs, "ls")
	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(out.String())
	}
	runArgs("backup", "--db", db, "--blobs", blobs, "--to", filepath.Join(d, "backup"))
}
