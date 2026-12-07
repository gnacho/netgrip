package modules

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestDNSResponseCheck(t *testing.T) {
	q := buildDNSQuery(0x1234, "example.com")
	if len(q) < 12 || binary.BigEndian.Uint16(q[4:6]) != 1 {
		t.Fatalf("query = % x", q)
	}
	// A response: same id, QR set.
	resp := append([]byte(nil), q...)
	resp[2] = 0x81
	if !dnsResponseOK(resp, 0x1234) {
		t.Fatal("a matching response was rejected")
	}
	if dnsResponseOK(resp, 0x9999) {
		t.Fatal("a response with another id was accepted")
	}
	if dnsResponseOK(resp[:5], 0x1234) {
		t.Fatal("a truncated message was accepted")
	}
	answer := append([]byte(nil), q...)
	if dnsResponseOK(answer, 0x1234) {
		t.Fatal("a query (QR clear) was accepted as a response")
	}
}

func TestProbeAdGuardDNS(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			resp := append([]byte(nil), buf[:n]...)
			resp[2] = 0x81 // QR: response
			_, _ = conn.WriteTo(resp, addr)
		}
	}()

	if err := probeAdGuardDNS(conn.LocalAddr().String(), adGuardProbeDomain, time.Second); err != nil {
		t.Fatalf("probe against a live listener: %v", err)
	}

	// And a port nobody answers on: the guard must see the failure.
	dead, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.LocalAddr().String()
	_ = dead.Close()
	if err := probeAdGuardDNS(deadAddr, adGuardProbeDomain, 200*time.Millisecond); err == nil {
		t.Fatal("probe against a closed port must fail")
	}
}

func TestObserveAntiFlap(t *testing.T) {
	st := adGuardFallbackState{}
	if engage, release := st.observe(false); engage || release {
		t.Fatalf("one failure must not engage: %+v", st)
	}
	engage, _ := st.observe(false)
	if !engage {
		t.Fatalf("two consecutive failures must engage: %+v", st)
	}
	st.Engaged = true

	if _, release := st.observe(true); release {
		t.Fatalf("one success must not release: %+v", st)
	}
	if _, release := st.observe(false); release {
		t.Fatalf("a failure must reset the recovery count: %+v", st)
	}
	if _, release := st.observe(true); release {
		t.Fatalf("one success after the reset must not release: %+v", st)
	}
	if _, release := st.observe(true); !release {
		t.Fatalf("two consecutive successes must release: %+v", st)
	}
}

func TestAdGuardFallbackOps(t *testing.T) {
	up := []string{"9.9.9.9", "1.1.1.1"}
	add := adGuardFallbackOps(true, up)
	if len(add) != 2 || add[0].Kind != "uci_add_list" || add[0].Args[0] != "dhcp.@dnsmasq[0].server" || add[0].Args[1] != "9.9.9.9" {
		t.Fatalf("add ops = %+v", add)
	}
	del := adGuardFallbackOps(false, up)
	if len(del) != 2 || del[0].Kind != "uci_del_list" {
		t.Fatalf("del ops = %+v", del)
	}
}

func TestAdGuardFallbackUpstreams(t *testing.T) {
	if got := adGuardFallbackUpstreams(nil); got != nil {
		t.Fatalf("no backup must mean no upstreams, got %v", got)
	}
	backup := &adGuardDNSBackup{Servers: []string{"127.0.0.1#5353", "9.9.9.9", " ", "1.1.1.1"}}
	got := adGuardFallbackUpstreams(backup)
	want := []string{"9.9.9.9", "1.1.1.1"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("upstreams = %v, want %v", got, want)
	}
}
