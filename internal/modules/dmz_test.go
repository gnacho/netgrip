package modules

import (
	"strings"
	"testing"
)

func TestDMZOpsCreatesRedirectAndForwarding(t *testing.T) {
	ops := dmzOps("192.168.8.50")
	var kinds []string
	for _, op := range ops {
		kinds = append(kinds, op.Kind+" "+strings.Join(op.Args, " "))
	}
	joined := strings.Join(kinds, "\n")

	for _, want := range []string{
		"firewall.netgrip_dmz_redirect redirect",
		"firewall.netgrip_dmz_redirect.src wan",
		"firewall.netgrip_dmz_redirect.dest lan",
		"firewall.netgrip_dmz_redirect.dest_ip 192.168.8.50",
		"firewall.netgrip_dmz_redirect.target DNAT",
		"firewall.netgrip_dmz_forwarding forwarding",
		"uci_commit firewall",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
	// The forwarding is what lets the traffic through after the DNAT.
	if !strings.Contains(joined, "firewall.netgrip_dmz_forwarding.src wan") ||
		!strings.Contains(joined, "firewall.netgrip_dmz_forwarding.dest lan") {
		t.Errorf("forwarding zones missing:\n%s", joined)
	}
}

func TestDMZOpsWithoutHostRemovesBoth(t *testing.T) {
	ops := dmzOps("")
	for _, op := range ops {
		if op.Kind == "uci_set" {
			t.Errorf("removing must not set anything: %v", op)
		}
	}
	joined := ""
	for _, op := range ops {
		joined += op.Kind + " " + strings.Join(op.Args, " ") + "\n"
	}
	if !strings.Contains(joined, "uci_delete firewall.netgrip_dmz_redirect") ||
		!strings.Contains(joined, "uci_delete firewall.netgrip_dmz_forwarding") {
		t.Errorf("both sections must be deleted:\n%s", joined)
	}
}

func TestSameSubnet(t *testing.T) {
	cases := []struct {
		ip, router, mask string
		want             bool
	}{
		{"192.168.8.50", "192.168.8.1", "255.255.255.0", true},
		{"192.168.9.50", "192.168.8.1", "255.255.255.0", false},
		{"10.1.2.3", "10.1.0.1", "255.255.0.0", true},
		// Sin máscara no se puede comprobar: se deja pasar y el llamante
		// ya habrá validado la dirección por su cuenta.
		{"192.168.8.50", "", "", true},
	}
	for _, c := range cases {
		if got := sameSubnet(c.ip, c.router, c.mask); got != c.want {
			t.Errorf("sameSubnet(%q,%q,%q) = %v, want %v", c.ip, c.router, c.mask, got, c.want)
		}
	}
}

func TestDMZProbeReadsOwnSections(t *testing.T) {
	show := `firewall.@zone[0]=zone
firewall.@zone[0].name='lan'
firewall.@zone[1]=zone
firewall.@zone[1].name='wan'
firewall.@zone[1].masq='1'
firewall.netgrip_dmz_redirect=redirect
firewall.netgrip_dmz_redirect.src='wan'
firewall.netgrip_dmz_redirect.dest='lan'
firewall.netgrip_dmz_redirect.dest_ip='192.168.8.50'
firewall.netgrip_dmz_forwarding=forwarding
firewall.netgrip_dmz_forwarding.src='wan'
firewall.netgrip_dmz_forwarding.dest='lan'
`
	secs := parseUCIShow(show, "firewall")
	p := &DMZProbe{}
	for name, sec := range secs {
		if name == dmzRedirect {
			p.Enabled = true
			p.Host = sec.Option("dest_ip")
		}
	}
	if !p.Enabled || p.Host != "192.168.8.50" {
		t.Fatalf("probe = %+v", p)
	}
}

// A DMZ set up outside the panel is reported, never adopted.
func TestDMZProbeDetectsForeign(t *testing.T) {
	show := `firewall.mi_regla=redirect
firewall.mi_regla.src='wan'
firewall.mi_regla.dest='lan'
firewall.mi_regla.dest_ip='192.168.8.77'
`
	foreign := false
	for name, sec := range parseUCIShow(show, "firewall") {
		if name == dmzRedirect || name == dmzForwarding {
			continue
		}
		if sec.Type == "redirect" && sec.Option("src") == "wan" && sec.Option("dest") == "lan" &&
			sec.Option("dest_ip") != "" && sec.Option("dest_port") == "" && sec.Option("src_dport") == "" {
			foreign = true
		}
	}
	if !foreign {
		t.Fatal("a wan-to-lan catch-all redirect is a DMZ and must be reported")
	}
}

// A port forward (with ports) is not a DMZ.
func TestDMZIgnoresPortForward(t *testing.T) {
	show := `firewall.web=redirect
firewall.web.src='wan'
firewall.web.dest='lan'
firewall.web.dest_ip='192.168.8.77'
firewall.web.dest_port='80'
firewall.web.src_dport='8080'
`
	for _, sec := range parseUCIShow(show, "firewall") {
		isDMZ := sec.Type == "redirect" && sec.Option("src") == "wan" && sec.Option("dest") == "lan" &&
			sec.Option("dest_ip") != "" && sec.Option("dest_port") == "" && sec.Option("src_dport") == ""
		if isDMZ {
			t.Fatal("a port forward is not a DMZ")
		}
	}
}

func TestDMZAddressPattern(t *testing.T) {
	if reDMZAddr.MatchString("192.168.8") || reDMZAddr.MatchString("no") || reDMZAddr.MatchString("300.1.1.1x") {
		t.Fatal("invalid addresses accepted")
	}
	if !reDMZAddr.MatchString("192.168.8.50") {
		t.Fatal("valid address rejected")
	}
}
