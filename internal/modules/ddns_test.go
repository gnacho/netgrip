package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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

// The updater a forced update starts is fire-and-forget, but it still has to
// be reaped when it exits: a child nobody waits for stays a zombie until the
// panel restarts (#1599).
func TestForceDDNSUpdateReapsItsChild(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skipf("no /proc on this platform: %v", err)
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("no true binary: %v", err)
	}
	// A symlink gives the child a process name nothing else here uses,
	// without executing a file this process has just written.
	const comm = "ngddnsreap"
	fake := filepath.Join(t.TempDir(), comm)
	if err := os.Symlink(trueBin, fake); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	origPath, origExists := ddnsUpdaterPath, ddnsSectionExists
	ddnsUpdaterPath = fake
	ddnsSectionExists = func(string) bool { return true }
	defer func() { ddnsUpdaterPath, ddnsSectionExists = origPath, origExists }()

	if _, err := ForceDDNSUpdate("netgrip_reap_test"); err != nil {
		t.Fatalf("ForceDDNSUpdate: %v", err)
	}

	// The child exists by the time the call returns and exits at once, so it
	// stays in /proc exactly as long as nobody has waited for it.
	deadline := time.Now().Add(10 * time.Second)
	for {
		pid, state, found := childByComm(comm)
		if !found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("updater child %d was never reaped (state %s)", pid, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// childByComm looks in /proc for a child of this process named comm and
// returns its pid and state.
func childByComm(comm string) (int, string, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, "", false
	}
	self := strconv.Itoa(os.Getpid())
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...
		stat := string(raw)
		open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
		if open < 0 || end < open || stat[open+1:end] != comm {
			continue
		}
		fields := strings.Fields(stat[end+1:])
		if len(fields) < 2 || fields[1] != self {
			continue
		}
		return pid, fields[0], true
	}
	return 0, "", false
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
