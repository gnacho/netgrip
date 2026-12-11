package modules

import (
	"os"
	"testing"
)

// The pre-handoff snapshot on the AX9000 had no servers at all (dnsmasq was
// using the WAN resolvers from resolv.conf.auto), so adGuardFallbackUpstreams
// returned nothing and the guard never engaged (#1184). These tests pin the
// second source and the live-port probe.

func TestParseNameservers(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"wan", "search lan\nnameserver 100.90.1.1\nnameserver 100.100.1.1\n", []string{"100.90.1.1", "100.100.1.1"}},
		{"loopback skipped", "nameserver 127.0.0.1\nnameserver ::1\nnameserver 9.9.9.9\n", []string{"9.9.9.9"}},
		{"duplicates", "nameserver 9.9.9.9\nnameserver 9.9.9.9\n", []string{"9.9.9.9"}},
		{"empty", "# no servers here\n", nil},
	}
	for _, c := range cases {
		got := parseNameservers(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
}

func TestAdGuardForwarderPort(t *testing.T) {
	// The live forwarder wins even when the snapshot says another port: the
	// AX9000 backup still had 5353 while AdGuard listened on 3053.
	st := dnsmasqState{servers: []string{"100.90.1.1", "127.0.0.1#3053", "9.9.9.9"}}
	if got := adGuardForwarderPort(st); got != 3053 {
		t.Fatalf("port = %d, want 3053", got)
	}
	if got := adGuardForwarderPort(dnsmasqState{servers: []string{"9.9.9.9"}}); got != 0 {
		t.Fatalf("port without a forwarder = %d, want 0", got)
	}
}

func TestAdGuardFallbackUpstreamsNowFallsBackToWAN(t *testing.T) {
	dir := t.TempDir()
	oldBackup, oldResolv := adGuardBackupPath, wanResolvFile
	adGuardBackupPath = dir + "/backup.json"
	wanResolvFile = dir + "/resolv.conf.auto"
	t.Cleanup(func() { adGuardBackupPath, wanResolvFile = oldBackup, oldResolv })

	// Default OpenWrt: no snapshot servers, WAN resolvers present.
	if err := os.WriteFile(adGuardBackupPath, []byte(`{"version":1,"servers":[],"noresolv":"0","port":5353}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wanResolvFile, []byte("nameserver 100.90.1.1\nnameserver 100.100.1.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := adGuardFallbackUpstreamsNow()
	if len(got) != 2 || got[0] != "100.90.1.1" {
		t.Fatalf("upstreams = %v, want the WAN resolvers", got)
	}

	// Snapshot wins when it has something (a handoff from a configured dnsmasq).
	if err := os.WriteFile(adGuardBackupPath, []byte(`{"version":1,"servers":["1.1.1.1"],"noresolv":"1","port":3053}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got = adGuardFallbackUpstreamsNow()
	if len(got) != 1 || got[0] != "1.1.1.1" {
		t.Fatalf("upstreams = %v, want the snapshotted server", got)
	}

	// Nothing anywhere: nil, and the status says so.
	if err := os.WriteFile(adGuardBackupPath, []byte(`{"version":1,"servers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(wanResolvFile); err != nil {
		t.Fatal(err)
	}
	got = adGuardFallbackUpstreamsNow()
	if len(got) != 0 {
		t.Fatalf("upstreams = %v, want none", got)
	}
	status := adGuardFallbackStatusFor(dnsmasqState{servers: []string{"127.0.0.1#3053"}}, adGuardFallbackState{})
	if !status.Protected || !status.NoUpstreams {
		t.Fatalf("status = %+v, want protected with no_upstreams", status)
	}
}
