//go:build view

package behavior

import "testing"

// TestView holds what the view layer must do (docs/view.md). It runs with: go test -tags view ./behavior
func TestView(t *testing.T) { playAll(t, "view") }
