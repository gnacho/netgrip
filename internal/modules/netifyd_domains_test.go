package modules

import "testing"

// The site table keeps the domain even when nDPI already named the app: the
// app label is what the traffic is, the domain is where it went (#1010).
func TestNetifydDomainsKeepsTheSiteNextToTheApp(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("abc", "amazon-aws", "HTTPS", "")
	tbl.setFlowHost("abc", "www.amazon.es")
	tbl.addStats("abc", 1000, 2000, 3000, 10)
	tbl.addStats("abc", 1500, 2500, 4000, 15)

	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "amazon-aws" || apps[0].Bytes != 4000 {
		t.Fatalf("apps changed: %#v", apps)
	}

	domains := tbl.Domains()
	if len(domains) != 1 {
		t.Fatalf("expected 1 domain, got %d: %#v", len(domains), domains)
	}
	d := domains[0]
	if d.Name != "www.amazon.es" || d.Bytes != 4000 || d.LocalBytes != 1500 || d.OtherBytes != 2500 {
		t.Fatalf("domain counters wrong: %#v", d)
	}
	if d.Flows != 1 {
		t.Fatalf("expected the flow counted once, got %d", d.Flows)
	}
}

// Bytes moved before the name arrived still belong to the flow.
func TestNetifydDomainsBackfillsBytesSeenBeforeTheName(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.addStats("abc", 100, 200, 300, 3)
	tbl.setFlowHost("abc", "github.com")
	tbl.addStats("abc", 150, 250, 400, 4)

	domains := tbl.Domains()
	if len(domains) != 1 || domains[0].Bytes != 400 {
		t.Fatalf("expected 400 bytes on github.com, got %#v", domains)
	}
}

func TestDomainNameFiltersWhatIsNotASite(t *testing.T) {
	cases := map[string]string{
		"commt.idealista.com":          "commt.idealista.com",
		"CommT.Idealista.COM":          "commt.idealista.com",
		"github.com:443":               "github.com",
		"netgrip.cloudless.club.":      "netgrip.cloudless.club",
		"ryzen-ai.local":               "",
		"sonoff-cam2._rtsp._tcp.local": "",
		"192.168.1.5":                  "",
		"fe80::1":                      "",
		"Unknown":                      "",
		"":                             "",
		"_shelly._tcp.local":           "",
		"printer.lan":                  "",
	}
	for in, want := range cases {
		if got := domainName(in); got != want {
			t.Errorf("domainName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A reused digest starts a new flow: its traffic goes to the new domain, and
// the previous domain keeps what it really moved.
func TestNetifydDomainsFollowTheDigestReuse(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowHost("abc", "github.com")
	tbl.addStats("abc", 100, 100, 200, 2)

	// Counters go backwards: same digest, new flow, no name yet.
	tbl.addStats("abc", 10, 10, 20, 1)
	if d := tbl.Domains(); len(d) != 1 || d[0].Name != "github.com" || d[0].Bytes != 200 {
		t.Fatalf("the new flow must not land on the old domain: %#v", d)
	}

	tbl.setFlowHost("abc", "openwrt.org")
	tbl.addStats("abc", 15, 15, 30, 2)
	d := tbl.Domains()
	if len(d) != 2 {
		t.Fatalf("expected two domains, got %#v", d)
	}
	byName := map[string]int64{}
	for _, x := range d {
		byName[x.Name] = x.Bytes
	}
	if byName["github.com"] != 200 || byName["openwrt.org"] != 30 {
		t.Fatalf("domain bytes wrong: %#v", byName)
	}
}
