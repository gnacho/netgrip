package modules

import (
	"errors"
	"testing"
)

// fakeUci answers the given key/value table and fails every other option the
// way `uci -q get` does on a router without that section.
func fakeUci(t *testing.T, values map[string]string) {
	t.Helper()
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) >= 2 && args[len(args)-2] == "get" {
			if v, ok := values[args[len(args)-1]]; ok {
				return []byte(v + "\n"), nil
			}
		}
		return nil, errors.New("Entry not found")
	})
}

// The bug in #912: on an AX9000 with no netgrip section at all, the card
// reported 8080 - the default of an option nothing ever wrote - while the
// init script served the panel on 8090. Both sides now share the option and
// the default.
func TestPanelPortDefaultsTo8090WithoutUciSection(t *testing.T) {
	fakeUci(t, nil)

	p := probePanelAccess()
	if p.HTTPPort != defaultPanelPort {
		t.Fatalf("HTTPPort = %d, want %d: the init script's fallback", p.HTTPPort, defaultPanelPort)
	}
	if defaultPanelPort != 8090 {
		t.Fatalf("the init script's fallback is 8090, the card says %d", defaultPanelPort)
	}
}

// A configured port is the one reported, which is the value the init script
// will pick up on its next start.
func TestPanelPortReadsTheOptionTheInitScriptReads(t *testing.T) {
	fakeUci(t, map[string]string{"netgrip.main.port": "8091", "netgrip.main.https": "1"})

	p := probePanelAccess()
	if p.HTTPPort != 8091 {
		t.Fatalf("HTTPPort = %d, want 8091 (netgrip.main.port)", p.HTTPPort)
	}
	if !p.HTTPSEnabled {
		t.Error("HTTPSEnabled must follow netgrip.main.https")
	}
}

// A leftover or non-numeric value must not be shown as if it were live: the
// init script would fall back too, so the card has to agree with it.
func TestPanelPortIgnoresUnusableValues(t *testing.T) {
	for _, v := range []string{"", "no", "0", "-1", "70000"} {
		fakeUci(t, map[string]string{"netgrip.main.port": v})
		if got := probePanelAccess().HTTPPort; got != defaultPanelPort {
			t.Errorf("port %q: got %d, want the %d fallback", v, got, defaultPanelPort)
		}
	}
}

// The configured port and the running one can differ until the panel is
// restarted, and when they do both are reported rather than one pretending to
// be the other.
func TestProbeAccessReportsTheRunningListener(t *testing.T) {
	fakeUci(t, map[string]string{"netgrip.main.port": "8091", "netgrip.main.https": "1"})

	p := ProbeAccessServing(8090, true)
	if p.Panel.HTTPPort != 8091 || p.Panel.ServingPort != 8090 {
		t.Fatalf("configured=%d serving=%d, want 8091 and 8090", p.Panel.HTTPPort, p.Panel.ServingPort)
	}
	if !p.Panel.ServingHTTPS {
		t.Error("ServingHTTPS must follow the running listener")
	}
}

// A server that does not know its listener (tests, or an older call path)
// reports 0, which the card reads as unknown instead of guessing a scheme.
func TestProbeAccessServingZeroMeansUnknown(t *testing.T) {
	fakeUci(t, nil)

	p := ProbeAccessServing(0, true)
	if p.Panel.ServingPort != 0 {
		t.Fatalf("ServingPort = %d, want 0", p.Panel.ServingPort)
	}
	if p.Panel.ServingHTTPS {
		t.Error("ServingHTTPS must not claim TLS when no listener was reported")
	}
}

// WithServing is the same stamp used on save responses, so a save and a fresh
// read answer the same shape.
func TestWithServingStampsSaveResponses(t *testing.T) {
	fakeUci(t, map[string]string{"netgrip.main.port": "8095"})

	p := WithServing(ProbeAccess(), 8095, false)
	if p.Panel.ServingPort != 8095 || p.Panel.ServingHTTPS {
		t.Fatalf("serving = %d/%v, want 8095/http", p.Panel.ServingPort, p.Panel.ServingHTTPS)
	}
}
