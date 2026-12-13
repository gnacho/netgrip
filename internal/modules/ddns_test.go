package modules

import (
	"strings"
	"testing"
)

func TestValidDDNSSection(t *testing.T) {
	valid := []string{"a", "9", "casa_duckdns_org", "A9_z", "a-b", "a@b", "x:y"}
	for _, s := range valid {
		if !validDDNSSection(s) {
			t.Errorf("section %q should be valid", s)
		}
	}
	invalid := []string{"", "bad section", "a.b", "semi;colon", "a/b", "a\nb", "é", strings.Repeat("a", 65)}
	for _, s := range invalid {
		if validDDNSSection(s) {
			t.Errorf("section %q should be invalid", s)
		}
	}
}

func TestForceDDNSUpdateInvalidSection(t *testing.T) {
	_, err := ForceDDNSUpdate("bad section!")
	if err == nil || !strings.Contains(err.Error(), "invalid section name") {
		t.Fatalf("expected invalid section name error, got %v", err)
	}
}

func TestForceDDNSUpdateMissingSection(t *testing.T) {
	orig := ddnsSectionExists
	ddnsSectionExists = func(string) bool { return false }
	defer func() { ddnsSectionExists = orig }()

	_, err := ForceDDNSUpdate("valid_section")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
}

func TestDdnsEntryOpsToggleOnPreservesExisting(t *testing.T) {
	ops, err := ddnsEntryOps(DDNSConfig{Enabled: true, Domain: "host.example.org"}, "casa_example_org", true)
	if err != nil {
		t.Fatalf("ddnsEntryOps: %v", err)
	}
	var sawEnable bool
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			if op.Args[0] == "ddns.casa_example_org.enabled" && op.Args[1] == "1" {
				sawEnable = true
			}
			if strings.HasSuffix(op.Args[0], ".ip_network") {
				t.Fatalf("toggle-on unexpectedly overwrote ip_network: %+v", op)
			}
		}
	}
	if !sawEnable {
		t.Fatalf("expected enabled=1 op, got %+v", ops)
	}
}

func TestDdnsEntryOpsIPv6SetsUseIPv6AndHTTPS(t *testing.T) {
	ops, err := ddnsEntryOps(DDNSConfig{
		Enabled:     true,
		ServiceName: "cloudflare.com-v4",
		Domain:      "host@example.org",
		Username:    "Bearer",
		Password:    "tok",
		UseIPv6:     true,
	}, "host_example_org", false)
	if err != nil {
		t.Fatalf("ddnsEntryOps: %v", err)
	}
	got := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			got[op.Args[0]] = op.Args[1]
		}
	}
	if got["ddns.host_example_org.use_ipv6"] != "1" {
		t.Fatalf("use_ipv6 = %q, want 1", got["ddns.host_example_org.use_ipv6"])
	}
	if got["ddns.host_example_org.use_https"] != "1" || got["ddns.host_example_org.cacert"] != "/etc/ssl/certs" {
		t.Fatalf("expected cloudflare https options, got %+v", got)
	}
}
