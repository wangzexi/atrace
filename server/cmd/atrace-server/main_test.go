package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	db := filepath.Join(t.TempDir(), "a.db")
	var out bytes.Buffer
	if e := run([]string{"token", "create", "--db", db, "--scope", "admin"}, &out); e != nil || strings.TrimSpace(out.String()) == "" {
		t.Fatal("token missing", e)
	}
	if e := run([]string{"token", "create", "--db", db, "--scope", "read:everything"}, &out); e == nil {
		t.Fatal("a scope that does not exist must be refused")
	}
	if e := run([]string{"serve", "--db", db}, &out); e == nil {
		t.Fatal("serve without --core-dir must be refused")
	}
}
