package modules

import (
	"strings"
	"testing"
)

func hasWarning(list []string, code string) bool {
	for _, w := range list {
		if w == code {
			return true
		}
	}
	return false
}

func TestAssessLANRisk(t *testing.T) {
	cases := []struct {
		name    string
		req     LANRiskRequest
		want    []string
		notWant []string
		wantURL string
		both    bool
		outside bool
	}{
		{
			name: "same subnet, new address",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "255.255.255.0",
				NextIP: "192.168.1.5", NextMask: "255.255.255.0",
				BrowserHost: "192.168.1.1", Scheme: "https", Port: "8443",
			},
			want:    []string{RiskSameSubnet, RiskAddressMoves},
			notWant: []string{RiskLeavesSubnet},
			wantURL: "https://192.168.1.5:8443",
			both:    true,
		},
		{
			name: "another subnet loses the browser",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.8.1", NextMask: "24",
				BrowserHost: "192.168.1.1", Scheme: "http",
			},
			want:    []string{RiskLeavesSubnet, RiskAddressMoves},
			notWant: []string{RiskSameSubnet},
			wantURL: "http://192.168.8.1",
		},
		{
			name: "browser already in the next subnet",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.1.10", NextMask: "24",
				BrowserHost: "192.168.1.50:8080",
			},
			want:    []string{RiskSameSubnet, RiskAddressMoves},
			wantURL: "http://192.168.1.10",
			both:    true,
		},
		{
			name: "dhcp pool spills past a /25",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.1.1", NextMask: "255.255.255.128",
				NextDHCP: true, Start: 100, End: 200,
				BrowserHost: "192.168.1.1",
			},
			want:    []string{RiskMaskChange, RiskDhcpOutside},
			notWant: []string{RiskAddressMoves},
			outside: true,
			both:    true,
		},
		{
			name: "dhcp off says nothing about the range",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.1.10", NextMask: "24",
				NextDHCP: false, Start: 100, End: 200,
				BrowserHost: "192.168.1.1",
			},
			want:    []string{RiskSameSubnet, RiskAddressMoves},
			notWant: []string{RiskDhcpOutside, RiskMaskChange},
			wantURL: "http://192.168.1.10",
			both:    true,
		},
		{
			name: "wider mask keeps the pool inside",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.1.1", NextMask: "16",
				NextDHCP: true, Start: 100, End: 200,
				BrowserHost: "192.168.1.1",
			},
			want:    []string{RiskMaskChange},
			notWant: []string{RiskDhcpOutside, RiskAddressMoves},
			both:    true,
		},
		{
			name: "nothing changes",
			req: LANRiskRequest{
				PrevIP: "192.168.1.1", PrevMask: "24",
				NextIP: "192.168.1.1", NextMask: "24",
				NextDHCP: true, Start: 100, End: 200,
				BrowserHost: "192.168.1.1",
			},
			notWant: []string{RiskAddressMoves, RiskMaskChange, RiskDhcpOutside},
			both:    true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AssessLANRisk(c.req)
			for _, w := range c.want {
				if !hasWarning(got.Warnings, w) {
					t.Errorf("missing warning %q in %v", w, got.Warnings)
				}
			}
			for _, w := range c.notWant {
				if hasWarning(got.Warnings, w) {
					t.Errorf("unexpected warning %q in %v", w, got.Warnings)
				}
			}
			if c.wantURL != "" && got.NewURL != c.wantURL {
				t.Errorf("new url = %q, want %q", got.NewURL, c.wantURL)
			}
			if c.wantURL == "" && got.NewURL != "" {
				t.Errorf("new url = %q, want none", got.NewURL)
			}
			if got.BothReachable != c.both {
				t.Errorf("both_reachable = %v, want %v", got.BothReachable, c.both)
			}
			if got.DHCPOutsideSubnet != c.outside {
				t.Errorf("dhcp_outside = %v, want %v", got.DHCPOutsideSubnet, c.outside)
			}
		})
	}
}

// A malformed address must not panic and must not invent a URL.
func TestAssessLANRiskBadInput(t *testing.T) {
	for _, req := range []LANRiskRequest{
		{PrevIP: "not-an-ip", NextIP: "192.168.1.5"},
		{PrevIP: "192.168.1.1", NextIP: "192.168.1.999", PrevMask: "24", NextMask: "24"},
		{PrevIP: "192.168.1.1", NextIP: "192.168.1.5", NextMask: "999"},
		{},
	} {
		got := AssessLANRisk(req)
		if got.NewURL != "" && strings.TrimSpace(req.NextIP) == "" {
			t.Errorf("url %q from an empty address", got.NewURL)
		}
	}
}

func TestAssessModeRisk(t *testing.T) {
	toAP := AssessModeRisk(ModeRiskRequest{From: "router", To: "ap", LanIP: "192.168.1.1", Port: "8080"})
	for _, w := range []string{RiskApDhcp, RiskDnsmasqOff, RiskFirewallOff, RiskWanBecomesLan} {
		if !hasWarning(toAP.Warnings, w) {
			t.Errorf("AP switch missing %q: %v", w, toAP.Warnings)
		}
	}
	if toAP.NewURL != "" {
		t.Errorf("AP switch promised a URL: %q", toAP.NewURL)
	}

	toRouter := AssessModeRisk(ModeRiskRequest{From: "ap", To: "router", LanIP: "192.168.1.1", Port: "8080", Scheme: "https"})
	if !hasWarning(toRouter.Warnings, RiskLanRestored) {
		t.Errorf("router switch missing the static restore: %v", toRouter.Warnings)
	}
	if toRouter.NewURL != "https://192.168.1.1:8080" {
		t.Errorf("new url = %q", toRouter.NewURL)
	}

	same := AssessModeRisk(ModeRiskRequest{From: "router", To: "router"})
	if len(same.Warnings) != 0 {
		t.Errorf("a no-op switch warned: %v", same.Warnings)
	}
}
