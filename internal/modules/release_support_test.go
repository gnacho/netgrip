package modules

import "testing"

// The whole point of this probe is not to lie: supported, out of support, or
// cannot tell. Each case below is one way the answer could be wrong.
func TestReleaseSupportFor(t *testing.T) {
	cases := []struct {
		name     string
		distrib  string
		newest   string
		newestOK bool
		state    string
		reason   string
	}{
		{"current series is supported", "25.12.6", "25.12", true, releaseStateSupported, ""},
		{"older series is eol", "24.10.9", "25.12", true, releaseStateEOL, ""},
		{"numeric, not lexical: 9.9 is older than 25.12", "9.9.9", "25.12", true, releaseStateEOL, ""},
		{"newer than the index is not eol", "25.12.99", "25.12", true, releaseStateSupported, ""},
		{"offline is unknown, never eol", "24.10.5", "", false, releaseStateUnknown, "offline"},
		{"snapshot is unknown", "SNAPSHOT", "25.12", true, releaseStateUnknown, "unstable_release"},
		{"rc is unknown, not a stable series", "25.12.0-rc1", "25.12", true, releaseStateUnknown, "unstable_release"},
		{"empty release is unknown", "", "25.12", true, releaseStateUnknown, "unstable_release"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := releaseSupportFor(c.distrib, c.newest, c.newestOK)
			if p.State != c.state {
				t.Fatalf("state = %q, want %q", p.State, c.state)
			}
			if p.Reason != c.reason {
				t.Fatalf("reason = %q, want %q", p.Reason, c.reason)
			}
		})
	}
}

func TestSeriesOf(t *testing.T) {
	ok := map[string]string{"25.12.6": "25.12", "25.12": "25.12", "24.10.0": "24.10"}
	for in, want := range ok {
		if got, valid := seriesOf(in); !valid || got != want {
			t.Fatalf("seriesOf(%q) = %q,%v want %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{"SNAPSHOT", "25.12-rc1", "", "abc"} {
		if _, valid := seriesOf(bad); valid {
			t.Fatalf("seriesOf(%q) should not be a stable series", bad)
		}
	}
}

// The index mixes series and point releases and can carry an rc; the newest
// *final series* is what counts.
func TestNewestSeriesFrom(t *testing.T) {
	index := `<a href="24.10.8/">24.10.8/</a>
<a href="24.10.9/">24.10.9/</a>
<a href="25.12.0-rc1/">25.12.0-rc1/</a>
<a href="25.12.6/">25.12.6/</a>
<a href="23.05.5/">23.05.5/</a>`
	got, ok := newestSeriesFrom(index)
	if !ok || got != "25.12" {
		t.Fatalf("newest = %q,%v want 25.12", got, ok)
	}
}

func TestNewestSeriesFromEmpty(t *testing.T) {
	if _, ok := newestSeriesFrom("no links here"); ok {
		t.Fatal("empty index must report not ok, not a made-up series")
	}
}
