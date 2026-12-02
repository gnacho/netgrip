package modules

import (
	"testing"
	"time"
)

func TestShouldSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		last time.Time
		want bool
	}{
		{"one day", now.Add(-24 * time.Hour), true},
		{"twenty three hours", now.Add(-23 * time.Hour), false},
		{"just now", now, false},
		{"future clock", now.Add(2 * time.Hour), false},
	}
	for _, c := range cases {
		if got := shouldSnapshot(c.last, now, snapshotInterval); got != c.want {
			t.Fatalf("%s: got %v", c.name, got)
		}
	}
	if shouldSnapshot(now.Add(-48*time.Hour), now, 0) {
		t.Fatal("un intervalo cero no debe disparar nunca")
	}
}
