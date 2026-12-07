package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The quota counters are read on every client list render: a wedged nft must
// cost the deadline, not the page (#1046).
func TestReadQuotaCountersEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if _, err := readQuotaCounters(); err == nil {
		t.Fatal("a hung nft must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("readQuotaCounters took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change what is parsed: `nft -j` output still reaches
// json.Unmarshal untouched.
func TestReadQuotaCountersKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"nftables\":[]}\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	counters, err := readQuotaCounters()
	if err != nil {
		t.Fatalf("readQuotaCounters = %v, want no error from valid JSON", err)
	}
	if len(counters) != 0 {
		t.Fatalf("counters = %v, want an empty table", counters)
	}
}

// banip reads its global options on every Probes page render: a wedged uci
// must cost the deadline, not the page (#1046).
func TestBanipGlobalEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if opts := banipGlobal(); opts != nil {
		t.Fatalf("a hung uci must return no options, got %v", opts)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("banipGlobal took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change the parsed result: the same `uci show` text
// still ends up as section options.
func TestBanipGlobalKeepsParsing(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf \"banip.global=banip\\nbanip.global.enabled='1'\\n\"\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	opts := banipGlobal()
	if opts == nil {
		t.Fatal("banipGlobal returned nil for valid uci output")
	}
	if !optHas(opts, "enabled", "1") {
		t.Fatalf("opts = %v, want enabled=1", opts)
	}
}

// Parental reads the firewall MAC rules while rendering the clients page: a
// wedged uci must cost the deadline, not the page (#1046).
func TestCableParentalSetEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sh"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if got := cableParentalSet(); len(got) != 0 {
		t.Fatalf("a hung shell must return no MACs, got %v", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("cableParentalSet took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change the parsed result: the same firewall lines
// still become the parental MAC set.
func TestCableParentalSetKeepsParsing(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
printf "firewall.netgrip_parental_AA_BB_CC_DD_EE_FF=rule\n"
printf "firewall.netgrip_parental_AA_BB_CC_DD_EE_FF.src_mac='aa:bb:cc:dd:ee:ff'\n"
printf "firewall.netgrip_block_11_22_33_44_55_66.src_mac='11:22:33:44:55:66'\n"
`
	if err := os.WriteFile(filepath.Join(bin, "sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got := cableParentalSet()
	if !got["aa:bb:cc:dd:ee:ff"] {
		t.Fatalf("got %v, want the parental MAC only", got)
	}
	if got["11:22:33:44:55:66"] {
		t.Fatalf("got %v, a manual block must not be reported as parental", got)
	}
}

// ensureTc probes `tc -V` before deciding tc works: a wedged tc must cost the
// deadline, not the page that flipped the storm switch (#1046).
func TestTcInstalledEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tc"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if tcInstalled() {
		t.Fatal("a hung tc must not be reported as working")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("tcInstalled took %s, the deadline did not cut the child", elapsed)
	}
}

// The QoS snapshot is parsed back on rollback: stdout must survive the
// conversion untouched.
func TestSnapshotNftRulesetKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'table inet netgrip_qos {\\n}\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got, err := snapshotNftRuleset()
	if err != nil {
		t.Fatalf("snapshotNftRuleset: %v", err)
	}
	if !strings.Contains(got, "table inet netgrip_qos") {
		t.Fatalf("snapshot = %q, want the ruleset text", got)
	}
	if strings.Contains(got, "warning") {
		t.Fatalf("snapshot = %q, stderr leaked into the ruleset", got)
	}
}

// hostSections reads the DHCP hosts list on every clients render: a wedged
// uci must cost the deadline, not the page (#1046).
func TestHostSectionsEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if got := hostSections(); len(got) != 0 {
		t.Fatalf("a hung uci must return no hosts, got %v", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("hostSections took %s, the deadline did not cut the child", elapsed)
	}
}

// The gateway probe parses stdout only: the warning must not become the
// gateway address.
func TestGatewayAddrKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '192.168.1.1\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if got := gatewayAddr(); got != "192.168.1.1" {
		t.Fatalf("gatewayAddr = %q, want 192.168.1.1", got)
	}
}

// The tailscale status probe runs on every Tailscale page render: a wedged
// tailscale must cost the deadline, not the page (#1046).
func TestTSStatusEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if st := tsStatusNow(); st != nil {
		t.Fatalf("a hung tailscale must return nil, got %+v", st)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("tsStatusNow took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change what is parsed: a valid status JSON still
// reaches json.Unmarshal.
func TestTSStatusKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"BackendState\":\"Running\"}\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	st := tsStatusNow()
	if st == nil {
		t.Fatal("tsStatusNow returned nil for valid JSON")
	}
	if st.BackendState != "Running" {
		t.Fatalf("BackendState = %q, want Running", st.BackendState)
	}
}

// The self-update schedule is read on every settings save and on the timer:
// a wedged uci must cost the deadline, not the page or the scheduler (#1046).
func TestSelfUpdateUCIGetEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if got := selfUpdateUCIGet("enabled"); got != "" {
		t.Fatalf("a hung uci must read as empty, got %q", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("selfUpdateUCIGet took %s, the deadline did not cut the child", elapsed)
	}
}

// The mode check runs while deciding whether a rollback is needed: a wedged
// shell must cost the deadline, not the decision (#1046).
func TestRouterAliveEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sh"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if routerAlive() {
		t.Fatal("a hung shell must not report the router alive")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("routerAlive took %s, the deadline did not cut the child", elapsed)
	}
}

// The traffic tables parse nlbw stdout: a warning on stderr must not appear
// as a host line.
func TestNlbwmonTopHostsKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '192.168.1.50  123456\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "nlbw"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got := NlbwmonTopHosts(5)
	if got != "192.168.1.50  123456" {
		t.Fatalf("NlbwmonTopHosts = %q", got)
	}
}

// probeReservations runs on every Local network render: a wedged uci must
// cost the deadline, not the page (#1046).
func TestProbeReservationsEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if got := probeReservations(); len(got) != 0 {
		t.Fatalf("a hung uci must return no reservations, got %v", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("probeReservations took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change the parsed result: one lease still becomes
// one reservation.
func TestProbeReservationsKeepsParsing(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
printf "dhcp.@host[0]=host\n"
printf "dhcp.@host[0].mac='AA:BB:CC:DD:EE:FF'\n"
printf "dhcp.@host[0].ip='192.168.1.50'\n"
printf "dhcp.@host[0].name='tv'\n"
`
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got := probeReservations()
	if len(got) != 1 {
		t.Fatalf("probeReservations = %v, want one reservation", got)
	}
	if got[0].MAC != "aa:bb:cc:dd:ee:ff" || got[0].IP != "192.168.1.50" || got[0].Name != "tv" {
		t.Fatalf("reservation = %+v", got[0])
	}
}

// SQM presence is probed while rendering Internet: a wedged tc must cost the
// deadline, not the page (#1046).
func TestSqmCakePresentEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tc"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if sqmCakePresent("wan") {
		t.Fatal("a hung tc must not report cake present")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("sqmCakePresent took %s, the deadline did not cut the child", elapsed)
	}
}

func TestSqmCakePresentParses(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'qdisc cake 8001: root refcnt 2 bandwidth 500Mbit\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "tc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if !sqmCakePresent("wan") {
		t.Fatal("a cake qdisc must be reported as present")
	}
}

// CheckUpdate runs while rendering the update page: a wedged owut (it talks
// to the ASU server) must cost the deadline (#1046).
func TestCheckUpdateEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "owut"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineAction
	deadlineAction = 200 * time.Millisecond
	t.Cleanup(func() { deadlineAction = old })

	start := time.Now()
	check := CheckUpdate()
	if check.OwutPresent {
		t.Fatal("a hung owut must not be reported as present")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("CheckUpdate took %s, the deadline did not cut the child", elapsed)
	}
}
