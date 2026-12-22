package behavior

import "testing"

// TestView holds what the view layer must do (docs/view.md). It runs with the rest: go test ./behavior
func TestView(t *testing.T) { playAll(t, "view") }
