package store

import (
	"regexp"
	"testing"
)

func TestRefsAndAliasesAreAddresses(t *testing.T) {
	alnum := regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		ref, err := newRef()
		if err != nil || !alnum.MatchString(ref) || seen[ref] {
			t.Fatalf("a ref must be eight letters and digits, and new: %q %v", ref, err)
		}
		seen[ref] = true
	}
	for alias, want := range map[string]bool{
		"my-post": true, "post2": true, "a-b": true,
		"ab": false, "-ab": false, "ab-": false, "My-Post": false, "a_b": false,
		"e12": false, "c08": false, "d1-20261214": false, "login": false, "settings": false, "index": false,
		"abcd1234": false, // looks like a ref
	} {
		if got := ValidAlias(alias); got != want {
			t.Errorf("ValidAlias(%q) = %v, want %v", alias, got, want)
		}
	}
}
