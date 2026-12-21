package modules

import "testing"

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		tag, current string
		want         bool
	}{
		{"v0.22.1", "0.22.0", true},
		{"v0.22.1", "0.23.0", false},
		{"v0.23.0", "0.23.0", false},
		{"v0.23.0", "0.23.0-r1", false}, // r = package iteration, same app version
		{"0.24.0", "v0.23.9", true},
		{"v1.0.0", "0.99.99", true},
		{"", "0.22.0", false},
		{"v0.22.1", "dev", true},
		{"nonsense", "0.22.0", true},
		{"0.22.0", "0.22.0", false},

		// A pre-release loses to the version it leads up to (#1442). Before
		// this the suffix was dropped before comparing, so a box running a
		// preview of a version never saw that version ship.
		{"v0.92.0", "0.92.0-preview5", true},
		{"v0.92.0", "0.92.0-rc1", true},
		{"v0.92.1", "0.92.0-preview5", true},
		// ...and the release never looks like an update to a preview of the
		// next one, which would be a downgrade.
		{"v0.92.0", "0.92.1-preview1", false},
		{"v0.92.0-preview5", "0.92.0", false},
		// Two builds of the same pre-release are not news. Ordering preview5
		// against preview6 is deliberately not attempted.
		{"v0.92.0-preview5", "0.92.0-preview5", false},
		// -r<N> is a package rebuild, not a pre-release: these boxes run the
		// same application and must not be nagged (the case on line 13 above,
		// kept honest from the other direction too).
		{"v0.23.0", "0.23.0-r2", false},
		{"v0.23.0-r1", "0.23.0", false},
		{"v0.24.0", "0.23.0-r1", true},
		// Build metadata does not affect precedence (semver 10).
		{"v0.92.0", "0.92.0+abc1234", false},
	}
	for _, c := range cases {
		if got := isNewerVersion(c.tag, c.current); got != c.want {
			t.Fatalf("isNewerVersion(%q, %q) = %v, want %v", c.tag, c.current, got, c.want)
		}
	}
}
