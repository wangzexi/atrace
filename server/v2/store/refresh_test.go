package store

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestRefreshWindowAndTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hub RefreshHub
		a, closeA := hub.Subscribe("notes")
		b, closeB := hub.Subscribe("notes")
		other, closeOther := hub.Subscribe("other")
		defer closeOther()
		start := time.Now()
		if hub.Trigger(t.Context(), "notes", "abc", time.Second) || time.Since(start) != time.Second {
			t.Fatal("unanswered read should time out")
		}
		hub.Trigger(t.Context(), "notes", "abc", 0)
		if len(a)+len(b) != 1 || len(other) != 0 {
			t.Fatal("expected one delivery")
		}
		time.Sleep(refreshWindow)
		hub.Trigger(t.Context(), "notes", "abc", 0)
		if len(a)+len(b) != 2 {
			t.Fatal("window did not expire")
		}
		closeA()
		closeB()
		start = time.Now()
		hub.Trigger(t.Context(), "notes", "abc", 5*time.Second)
		if time.Since(start) != 0 || len(other) != 0 {
			t.Fatal("offline read should return immediately")
		}
	})
}
