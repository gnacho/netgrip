package modules

import (
	"strings"
	"testing"
)

// Fuzz targets for the parsers of output produced by other programs (#1050).
// The seeds are the fixtures the unit tests already use, so `go test ./...`
// runs them as regular cases, and `go test -fuzz=FuzzParsePing -fuzztime=30s`
// explores the space a firmware change could hand us.

func FuzzParsePing(f *testing.F) {
	f.Add(busyboxPing)
	f.Add(iputilsPing)
	f.Add("")
	f.Add("PING 1.1.1.1: 56 data bytes\n64 bytes from 1.1.1.1: time=\n")
	f.Fuzz(func(t *testing.T, out string) {
		sent, received, loss, samples := parsePing(out)
		if sent < 0 || received < 0 {
			t.Fatalf("negative counters: %d/%d", sent, received)
		}
		if loss < 0 || loss > 100 {
			t.Fatalf("loss out of range: %v", loss)
		}
		for _, s := range samples {
			if s.TimeMs < 0 {
				t.Fatalf("negative sample: %v", s)
			}
		}
	})
}

func FuzzParseTraceroute(f *testing.F) {
	f.Add("traceroute to 8.8.8.8 (8.8.8.8), 30 hops max, 38 byte packets\n 1  192.168.1.1  1.234 ms\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, out string) {
		for _, hop := range parseTraceroute(out) {
			if hop.Hop < 0 {
				t.Fatalf("negative hop: %d", hop.Hop)
			}
		}
	})
}

func FuzzParseResolverAnswers(f *testing.F) {
	f.Add("Server:\t\t192.168.1.1\nAddress:\t192.168.1.1:53\n\nName:\texample.com\nAddress: 93.184.216.34\n")
	f.Add("example.com.\t\t300\tIN\tA\t93.184.216.34\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, out string) {
		_ = parseNslookup(out)
		_ = parseDig(out)
	})
}

func FuzzParseUCIShow(f *testing.F) {
	f.Add("network.lan=interface\nnetwork.lan.proto='static'\nnetwork.lan.dns='1.1.1.1' '8.8.8.8'\n")
	f.Add("network.wan=interface\nnetwork.wan.proto='dhcp'\n")
	f.Add("network.lan.proto=\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, out string) {
		seen := parseUCIShow(out, "network")
		for name, section := range seen {
			if name == "" {
				t.Fatalf("empty section name from %q", out)
			}
			for opt := range section.Options {
				if opt == "" {
					t.Fatalf("empty option name in section %q", name)
				}
			}
		}
		for _, line := range strings.Split(out, "\n") {
			_ = parseUCIValues(line)
		}
	})
}

// Regression cases the fuzzers found (#1050).
func TestParsersSurviveFuzzFindings(t *testing.T) {
	t.Run("nslookup answer that Fields splits away", func(t *testing.T) {
		// \v is not in Go's \S, so the regex captures it and Fields drops it.
		if got := parseNslookup("Name:0\nAddress:\v"); len(got) != 0 {
			t.Fatalf("got %v, want no answers", got)
		}
	})
	t.Run("uci line with no section name", func(t *testing.T) {
		if got := parseUCIShow(" network.=0", "network"); len(got) != 0 {
			t.Fatalf("got %v, want no sections", got)
		}
	})
	t.Run("uci option with no name", func(t *testing.T) {
		if got := parseUCIShow("network.lan=\nnetwork.lan.=0", "network"); len(got["lan"].Options) != 0 {
			t.Fatalf("got %v, want no options", got["lan"].Options)
		}
	})
	t.Run("ping with an impossible loss value", func(t *testing.T) {
		_, _, loss, _ := parsePing("000000110% packet loss")
		if loss != 0 {
			t.Fatalf("loss = %v, want 0", loss)
		}
	})
}
