package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// lanRouter stands in for a gateway with a static LAN: uci exports a known
// text per config, records every write and keeps what is imported. calls
// returns the writes, one per line; reloads the services SetLAN reloaded.
func lanRouter(t *testing.T) (calls func() []string, importDir string, reloads *[]string) {
	t.Helper()
	pendingTestbed(t)
	configDirWith(t, "network", "wireless", "dhcp")
	bin := t.TempDir()
	importDir = t.TempDir()
	logPath := filepath.Join(bin, "calls.log")
	script := "#!/bin/sh\n" +
		"case \"$*\" in\n" +
		"'-q get network.lan.proto') echo static; exit 0;;\n" +
		"export*) echo \"original $2\"; exit 0;;\n" +
		"-q*|show*) exit 1;;\n" +
		"import*) cat > " + importDir + "/\"$2\";;\n" +
		"esac\n" +
		"echo \"$*\" >> " + logPath + "\n"
	for name, body := range map[string]string{"uci": script, "wifi": "#!/bin/sh\nexit 0\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	modules.SetClientsSeamsForTest(t, modules.ClientsSeams{ServiceEnabled: func(string) bool { return true }})
	reloads = &[]string{}
	modules.SetLANReloadForTest(t, func(service string) error {
		*reloads = append(*reloads, service)
		return nil
	})
	return func() []string {
		return strings.Split(strings.TrimSpace(readCalls(t, logPath)), "\n")
	}, importDir, reloads
}

type lanAnswer struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Confirm struct {
		ID string `json:"id"`
	} `json:"confirm"`
}

func postLAN(t *testing.T, s *Server, body string) lanAnswer {
	t.Helper()
	rec := doAs(t, s, http.MethodPost, "/api/lan", body, "")
	var out lanAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("answered %d: %s", rec.Code, rec.Body.String())
	}
	return out
}

const lanDHCPBody = `{"ipaddr":"192.168.5.1","netmask":"255.255.255.0","confirm":true,` +
	`"dhcp":{"enabled":true,"start":50,"limit":20,"lease_time":60}}`

// The address and the DHCP settings of one save are applied together, and the
// window covers both: reverting puts back the two configs (#1715).
func TestLANChangeWithDHCPIsOneOperation(t *testing.T) {
	calls, importDir, reloads := lanRouter(t)
	s := newTokenServer(t)

	res := postLAN(t, s, lanDHCPBody)
	if res.Status != "applied" || res.Confirm.ID == "" {
		t.Fatalf("answer = %+v, want applied with a window", res)
	}
	got := calls()
	for _, want := range []string{
		"set network.lan.ipaddr=192.168.5.1", "commit network",
		"set dhcp.lan.start=50", "set dhcp.lan.limit=20", "commit dhcp",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("uci never ran %q, only %q", want, got)
		}
	}
	// dnsmasq works out the range from the address the LAN has, so it goes last.
	if !slices.Equal(*reloads, []string{"network", "dnsmasq"}) {
		t.Errorf("reloaded %v, want network and then dnsmasq", *reloads)
	}
	if p, ok := readApplyPending(); !ok || p.Blobs["network"] == "" || p.Blobs["dhcp"] == "" {
		t.Errorf("the marker on flash does not cover both configs: %+v", p)
	}

	if c := modules.ListChanges().Changes; len(c) != 1 || !slices.Equal(c[0].Reloads, []string{"network", "dhcp"}) {
		t.Errorf("the history entry is %+v, want one that reloads network and dhcp", c)
	}

	if !s.revertConfirm(res.Confirm.ID) {
		t.Fatal("the window could not be reverted")
	}
	for _, config := range []string{"network", "wireless", "dhcp"} {
		if b, err := os.ReadFile(filepath.Join(importDir, config)); err != nil || string(b) != "original "+config+"\n" {
			t.Errorf("%s after the revert = %q (%v), want the original", config, b, err)
		}
	}
}

// Without the field the request does what it always did, and a revert leaves
// dhcp alone.
func TestLANChangeWithoutDHCPLeavesItAlone(t *testing.T) {
	calls, _, reloads := lanRouter(t)
	s := newTokenServer(t)

	res := postLAN(t, s, `{"ipaddr":"192.168.5.1","netmask":"255.255.255.0","confirm":true}`)
	if res.Status != "applied" || res.Confirm.ID == "" {
		t.Fatalf("answer = %+v, want applied with a window", res)
	}
	want := []string{"set network.lan.ipaddr=192.168.5.1", "set network.lan.netmask=255.255.255.0", "commit network"}
	if got := calls(); !slices.Equal(got, want) {
		t.Errorf("uci ran %q, want %q", got, want)
	}
	if !slices.Equal(*reloads, []string{"network"}) {
		t.Errorf("reloaded %v, want only network", *reloads)
	}
	s.revertConfirm(res.Confirm.ID)
	for _, c := range calls() {
		if strings.Contains(c, "dhcp") {
			t.Errorf("dhcp was touched: %q", c)
		}
	}
}

// DHCP settings that are not valid stop the whole change before it starts.
func TestLANChangeWithBadDHCPAppliesNothing(t *testing.T) {
	calls, _, reloads := lanRouter(t)
	s := newTokenServer(t)

	res := postLAN(t, s, strings.Replace(lanDHCPBody, `"limit":20`, `"limit":250`, 1))
	if res.Status == "applied" || !strings.Contains(res.Error, "DHCP range") {
		t.Errorf("answer = %+v, want the range refused", res)
	}
	if got := calls(); !slices.Equal(got, []string{""}) || len(*reloads) != 0 {
		t.Errorf("uci ran %q and reloaded %v, want nothing", got, *reloads)
	}
	if _, _, pending := s.confirmStatus(); pending {
		t.Error("a window was left open")
	}
}

// When dnsmasq does not take the new settings, both configs go back.
func TestLANChangeUndoesBothWhenDnsmasqFails(t *testing.T) {
	_, importDir, _ := lanRouter(t)
	refused := false
	modules.SetLANReloadForTest(t, func(service string) error {
		if service == "dnsmasq" && !refused {
			refused = true
			return os.ErrInvalid
		}
		return nil
	})
	s := newTokenServer(t)

	if res := postLAN(t, s, lanDHCPBody); res.Status != "rolled_back" {
		t.Errorf("answer = %+v, want rolled_back", res)
	}
	for _, config := range []string{"network", "dhcp"} {
		if b, err := os.ReadFile(filepath.Join(importDir, config)); err != nil || string(b) != "original "+config+"\n" {
			t.Errorf("%s = %q (%v), want the original", config, b, err)
		}
	}
	if _, _, pending := s.confirmStatus(); pending {
		t.Error("a window was left open")
	}
}
