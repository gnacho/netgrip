package modules

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// Fixtures here stay fake on purpose. With Digi, and with most Spanish ISPs,
// the PPPoE username is the subscriber's phone number, so a fixture pasted
// from a working `uci show network` puts a real account identifier in a
// public repository - which is what happened in #1348 and took until #1417 to
// notice. 600000000 is not an assigned number, and a capture used for a new
// fixture gets its username, keys and public addresses replaced first.

// The uplink of a router carrying a tagged WAN, as `uci show network`
// prints it. Taken from a device in use, which is where #1330 was measured:
// the VLAN is a device section, the interface only points at the device it
// defines, and there is no `option vlanid` anywhere.
const taggedPPPoEWAN = `network.wan=interface
network.wan.device='wan.20'
network.wan.proto='pppoe'
network.wan.username='600000000@isp'
network.wan.password='secret'
network.wan.ipv6='0'
network.wan.metric='10'
network.wan.mtu='1492'
network.wan6=interface
network.wan6.device='@wan'
network.wan6.proto='dhcpv6'
network.wan20=device
network.wan20.name='wan.20'
network.wan20.type='8021q'
network.wan20.ifname='wan'
network.wan20.vid='20'
network.br_lan=device
network.br_lan.name='br-lan'
network.br_lan.type='bridge'
network.br_lan.ports='lan1' 'lan2'
`

func wanSectionsFrom(t *testing.T, show string) map[string]uciSection {
	t.Helper()
	return parseUCIShow(show, "network")
}

// opsFor reads the plan as "kind key value", which is how the assertions
// below can name an op instead of indexing into a slice.
func opsFor(ops []executor.Op) map[string]string {
	flat := map[string]string{}
	for _, op := range ops {
		if len(op.Args) == 0 {
			continue
		}
		value := ""
		if len(op.Args) > 1 {
			value = op.Args[1]
		}
		flat[op.Kind+" "+op.Args[0]] = value
	}
	return flat
}

func mustNot(t *testing.T, flat map[string]string, op, why string) {
	t.Helper()
	if v, ok := flat[op]; ok {
		t.Fatalf("%s: the plan has %q = %q", why, op, v)
	}
}

func must(t *testing.T, flat map[string]string, op, want, why string) {
	t.Helper()
	v, ok := flat[op]
	if !ok {
		t.Fatalf("%s: the plan has no %q (it has %v)", why, op, flat)
	}
	if want != "" && v != want {
		t.Fatalf("%s: %q = %q, want %q", why, op, v, want)
	}
}

// TestMovingAwayFromPPPoEDropsItsCredentials is the first half of #1330.
// setIf skipped empty values, so username and password survived the move to
// DHCP and kept applying.
func TestMovingAwayFromPPPoEDropsItsCredentials(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "dhcp", VlanID: "20", Device: "wan"}, sections))

	must(t, flat, "uci_set network.wan.proto", "dhcp", "the proto is the point of the apply")
	must(t, flat, "uci_delete network.wan.username", "", "a PPPoE username does not belong to a DHCP uplink")
	must(t, flat, "uci_delete network.wan.password", "", "neither does its password")
	mustNot(t, flat, "uci_set network.wan.username", "a deleted option must not be set as well")
	// Untouched: they are not this form's to manage.
	mustNot(t, flat, "uci_delete network.wan.metric", "metric belongs to whoever set it")
	mustNot(t, flat, "uci_delete network.wan.ipv6", "ipv6 belongs to whoever set it")
}

// An option the proto does read, left empty, is cleared - which is what
// "nothing can be deleted" meant for custom DNS and MTU.
func TestClearingAFieldClearsTheOption(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN+"network.wan.dns='9.9.9.9'\n")

	flat := opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", VlanID: "20", Device: "wan"}, sections))

	must(t, flat, "uci_delete network.wan.dns", "", "an emptied DNS field has to clear the option")
	must(t, flat, "uci_delete network.wan.mtu", "", "same for an emptied MTU")
	mustNot(t, flat, "uci_set network.wan.dns", "cleared and set at once")
}

// The password is never read back to the browser, so an empty field means
// "keep the stored one" rather than "clear it". Changing proto still drops
// it, which the test above covers.
func TestAnEmptyPasswordKeepsTheStoredOne(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", MTU: "1492", VlanID: "20", Device: "wan"}, sections))

	mustNot(t, flat, "uci_delete network.wan.password", "an empty password field is not a cleared password")
	mustNot(t, flat, "uci_set network.wan.password", "nothing was typed in it")
}

// `uci delete` of an option that is not there exits 1 (measured on 25.12.5,
// with and without -q). executor.Run swallows that one error, so this is not
// about breaking the apply: it is about not forking uci for nothing and not
// filling the audit log with options that were never set.
func TestOnlyWhatExistsIsDeleted(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "dhcp", VlanID: "20", Device: "wan"}, sections))

	for _, absent := range []string{"ipaddr", "netmask", "gateway", "dns", "vlanid"} {
		mustNot(t, flat, "uci_delete network.wan."+absent,
			"deleting an absent option fails the whole apply")
	}
}

// TestTheVLANIsWrittenWhereNetifdReadsIt is the second half of #1330: the
// panel wrote `option vlanid` on the interface section, which netifd does not
// read, so a tagged uplink configured from here was never tagged.
func TestTheVLANIsWrittenWhereNetifdReadsIt(t *testing.T) {
	plain := wanSectionsFrom(t, `network.wan=interface
network.wan.device='wan'
network.wan.proto='dhcp'
`)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "dhcp", Device: "wan", VlanID: "30"}, plain))

	mustNot(t, flat, "uci_set network.wan.vlanid", "netifd does not read a vlanid option")
	must(t, flat, "uci_set network.wan30", "device", "the VLAN is a device section")
	must(t, flat, "uci_set network.wan30.type", "8021q", "of type 8021q")
	must(t, flat, "uci_set network.wan30.ifname", "wan", "tagging the base device")
	must(t, flat, "uci_set network.wan30.vid", "30", "with the id")
	must(t, flat, "uci_set network.wan30.name", "wan.30", "named after both")
	must(t, flat, "uci_set network.wan.device", "wan.30", "and the interface points at it")
}

// A stale vlanid written by an older version is cleaned up on the next apply.
func TestAStaleVlanidOptionIsRemoved(t *testing.T) {
	sections := wanSectionsFrom(t, `network.wan=interface
network.wan.device='wan'
network.wan.proto='dhcp'
network.wan.vlanid='20'
`)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "dhcp", Device: "wan"}, sections))

	must(t, flat, "uci_delete network.wan.vlanid", "", "it was never read, and it is confusing to leave")
}

// Clearing the VLAN puts the interface back on the untagged device and takes
// the section with it.
func TestClearingTheVLANUntagsTheUplink(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", Device: "wan"}, sections))

	must(t, flat, "uci_set network.wan.device", "wan", "back to the untagged device")
	must(t, flat, "uci_delete network.wan20", "", "and the 8021q section is no longer used")
}

// Unless something else is using it: another interface, or a bridge carrying
// it as a port. Pulling it would take that one down.
func TestASharedTaggedDeviceSurvives(t *testing.T) {
	shared := wanSectionsFrom(t, taggedPPPoEWAN+`network.iptv=interface
network.iptv.device='wan.20'
network.iptv.proto='dhcp'
`)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", Device: "wan"}, shared))

	must(t, flat, "uci_set network.wan.device", "wan", "this uplink stops using it")
	mustNot(t, flat, "uci_delete network.wan20", "another interface still runs on it")

	bridged := wanSectionsFrom(t, strings.Replace(taggedPPPoEWAN,
		"network.br_lan.ports='lan1' 'lan2'", "network.br_lan.ports='lan1' 'wan.20'", 1))
	flat = opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", Device: "wan"}, bridged))
	mustNot(t, flat, "uci_delete network.wan20", "the bridge carries it as a port")
}

// Changing the id moves the uplink to the new device and retires the old
// section, instead of leaving two.
func TestChangingTheVLANRetiresTheOldSection(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "pppoe", Username: "u", Device: "wan", VlanID: "30"}, sections))

	must(t, flat, "uci_set network.wan30.vid", "30", "the new one is defined")
	must(t, flat, "uci_set network.wan.device", "wan.30", "and used")
	must(t, flat, "uci_delete network.wan20", "", "the old one is nobody's now")
}

// A device someone else already defines keeps its own section, rather than
// getting a second one for the same name.
func TestAnExistingDefinitionIsReused(t *testing.T) {
	sections := wanSectionsFrom(t, `network.wan=interface
network.wan.device='wan'
network.wan.proto='dhcp'
network.vlan_uplink=device
network.vlan_uplink.name='wan.20'
network.vlan_uplink.type='8021q'
network.vlan_uplink.ifname='wan'
network.vlan_uplink.vid='20'
`)

	flat := opsFor(wanOps("wan", WANConfig{Proto: "dhcp", Device: "wan", VlanID: "20"}, sections))

	must(t, flat, "uci_set network.vlan_uplink.vid", "20", "the section that already defines wan.20")
	mustNot(t, flat, "uci_set network.wan20", "a second section for the same device")
}

// Because clearing is possible now, the two configurations an empty field can
// produce that cannot work are refused instead of applied and rolled back.
func TestTheConfigurationsThatCannotWorkAreRefused(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	if err := validateWANConfig("wan", WANConfig{Proto: "static", Gateway: "10.0.0.1"}, sections); err == nil {
		t.Fatal("a static uplink with no address was accepted")
	}
	if err := validateWANConfig("wan", WANConfig{Proto: "static", IPAddr: "10.0.0.2", Netmask: "255.255.255.0"}, sections); err != nil {
		t.Fatalf("a complete static config was refused: %v", err)
	}
	for _, bad := range []string{"0", "4095", "twenty", "20 "} {
		if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", Device: "wan", VlanID: bad}, sections); err == nil {
			t.Fatalf("VLAN id %q was accepted", bad)
		}
	}
	if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", VlanID: "20"}, sections); err != nil {
		t.Fatalf("a VLAN on the device already configured was refused: %v", err)
	}
	if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", VlanID: "20"},
		wanSectionsFrom(t, "network.wan=interface\nnetwork.wan.proto='dhcp'\n")); err == nil {
		t.Fatal("a VLAN with no device to tag was accepted")
	}
}

// TestTheVLANIsReadFromTheDeviceSection closes the loop: a router carrying a
// tagged uplink used to show an empty VLAN field, because the panel read back
// the option it had written and netifd ignored.
func TestTheVLANIsReadFromTheDeviceSection(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		switch {
		case len(args) > 1 && args[0] == "show" && args[1] == "network":
			return []byte(taggedPPPoEWAN), nil
		case len(args) == 3 && args[0] == "-q" && args[1] == "get":
			key := strings.TrimPrefix(args[2], "network.wan.")
			for _, line := range strings.Split(taggedPPPoEWAN, "\n") {
				if value, ok := strings.CutPrefix(line, "network.wan."+key+"="); ok {
					return []byte(trimUCILiteral(value)), nil
				}
			}
			return nil, fmt.Errorf("uci: Entry not found")
		}
		return nil, fmt.Errorf("unexpected uci %v", args)
	})

	cfg := ReadWANConfig()
	if cfg.VlanID != "20" {
		t.Fatalf("vlan = %q, want 20: the uplink runs on wan.20", cfg.VlanID)
	}
	if cfg.Device != "wan" {
		t.Fatalf("device = %q, want wan: the form edits the base device plus a VLAN", cfg.Device)
	}
	if cfg.Proto != "pppoe" || cfg.Username != "600000000@isp" {
		t.Fatalf("the rest of the config did not survive: %+v", cfg)
	}
	if cfg.Password != "" {
		t.Fatal("the password is never read back to the browser")
	}
}

// A field that holds an address was written exactly as typed: the server
// checked that it was there, not that it was an address. One comma instead of
// a dot reached UCI, got committed and reloaded the network (#1403).
func TestAnAddressThatIsNotAnAddressIsRefused(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	static := func(cfg WANConfig) WANConfig {
		cfg.Proto = "static"
		if cfg.IPAddr == "" {
			cfg.IPAddr = "10.0.0.2"
		}
		if cfg.Netmask == "" {
			cfg.Netmask = "255.255.255.0"
		}
		return cfg
	}

	for _, bad := range []string{"192.168.1,1", "192.168.1", "192.168.1.300", "0.0.0.0",
		"224.0.0.1", "2001:db8::1", "10.0.0.2/24", " 10.0.0.2"} {
		if err := validateWANConfig("wan", static(WANConfig{IPAddr: bad}), sections); err == nil {
			t.Errorf("address %q was accepted", bad)
		}
	}
	for _, bad := range []string{"255.0.255.0", "255.255.255.256", "0.0.0.0", "veinticuatro", "/24"} {
		if err := validateWANConfig("wan", static(WANConfig{Netmask: bad}), sections); err == nil {
			t.Errorf("netmask %q was accepted", bad)
		}
	}
	if err := validateWANConfig("wan", static(WANConfig{Gateway: "10.0.0,1"}), sections); err == nil {
		t.Error("a gateway with a comma in it was accepted")
	}

	// And the shapes that are right stay right, including the two ends of
	// the mask range and a gateway left empty on purpose.
	for _, mask := range []string{"255.255.255.0", "255.255.255.252", "255.0.0.0", "255.255.255.255"} {
		if err := validateWANConfig("wan", static(WANConfig{Netmask: mask}), sections); err != nil {
			t.Errorf("netmask %q was refused: %v", mask, err)
		}
	}
	if err := validateWANConfig("wan", static(WANConfig{Gateway: "10.0.0.1"}), sections); err != nil {
		t.Errorf("a complete static config was refused: %v", err)
	}
}

// The DNS box and the MTU box belong to every proto, so a typo in them is
// written just the same on a DHCP uplink, where there is no address to check.
func TestTheDNSAndMTUBoxesAreCheckedOnEveryProto(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)

	// A comma between servers is the common way to write it and the one way
	// netifd does not read it: the option is written and quietly ignored.
	if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", DNS: "1.1.1.1,9.9.9.9"}, sections); err == nil {
		t.Error("a comma-separated DNS list was accepted")
	}
	for _, bad := range []string{"1.1.1.1 nueve", "ninguno", "1.1.1.1.1"} {
		if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", DNS: bad}, sections); err == nil {
			t.Errorf("DNS %q was accepted", bad)
		}
	}
	for _, ok := range []string{"", "1.1.1.1", "1.1.1.1 9.9.9.9", "2606:4700:4700::1111", "1.1.1.1 2606:4700:4700::1111"} {
		if err := validateWANConfig("wan", WANConfig{Proto: "dhcp", DNS: ok}, sections); err != nil {
			t.Errorf("DNS %q was refused: %v", ok, err)
		}
	}

	for _, bad := range []string{"mil quinientos", "1500 ", "0", "68", "9217", "-1"} {
		if err := validateWANConfig("wan", WANConfig{Proto: "pppoe", MTU: bad}, sections); err == nil {
			t.Errorf("MTU %q was accepted", bad)
		}
	}
	for _, ok := range []string{"", "576", "1492", "1500", "9000"} {
		if err := validateWANConfig("wan", WANConfig{Proto: "pppoe", MTU: ok}, sections); err != nil {
			t.Errorf("MTU %q was refused: %v", ok, err)
		}
	}
}

// stubUCIFrom answers both reads the WAN form makes off one fixture: `uci
// show network` for the committed sections, and `uci -q get network.wan.x`
// for the single options ReadWANConfig asks for. A stub that returns the
// whole fixture to every call makes ReadWANConfig read the dump as a proto,
// which fails for the wrong reason.
func stubUCIFrom(t *testing.T, show string) {
	t.Helper()
	sections := parseUCIShow(show, "network")
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] != "network" {
			key := args[len(args)-1]
			parts := strings.SplitN(key, ".", 3)
			if len(parts) == 3 {
				v := sections[parts[1]].Option(parts[2])
				if v == "" {
					// `uci get` of a missing option exits 1, and wanUCI reads
					// that as "not set" - returning an empty string instead
					// would be the same answer by luck.
					return nil, errUCIMissing
				}
				return []byte(v + "\n"), nil
			}
		}
		return []byte(show), nil
	})
}

var errUCIMissing = errors.New("uci: entry not found")

// A save that changes nothing writes nothing (#1409). The form posts every
// field it owns on every save, so an unchanged config is what a retry, a
// double submit or any client without the browser's guard sends - and the
// apply used to re-write each option to the value it already had and reload
// the network to arrive where it started.
func TestApplyWANConfigWritesNothingWhenNothingChanges(t *testing.T) {
	stubUCIFrom(t, taggedPPPoEWAN)
	ops := stubExec(t)
	// Exactly what the form loads: ReadWANConfig never reads the password
	// back, and the VLAN comes from the 8021q section with the device left on
	// the base port.
	cfg := ReadWANConfig()
	if cfg.Proto != "pppoe" || cfg.VlanID != "20" || cfg.Device != "wan" {
		t.Fatalf("ReadWANConfig = %+v, want the tagged PPPoE uplink", cfg)
	}
	if cfg.Password != "" {
		t.Fatal("the password came back to the caller")
	}
	_, changed, err := ApplyWANConfig(cfg)
	if err != nil {
		t.Fatalf("ApplyWANConfig: %v", err)
	}
	if changed {
		t.Fatal("reported a change on a config identical to the committed one")
	}
	if len(*ops) != 0 {
		t.Fatalf("wrote %d ops for no change: %+v", len(*ops), *ops)
	}
}

// And the guard is a guard, not a wall. What ApplyWANConfig decides on is
// len(diff.changes), so asserting that a real edit of the same round-trip
// config produces changes covers the risk of the guard swallowing one -
// without reaching executor.Snapshot, which forks uci for real and is not
// behind the uciExec seam.
func TestANoOpGuardStillSeesARealEdit(t *testing.T) {
	stubUCIFrom(t, taggedPPPoEWAN)
	sections := parseUCIShow(taggedPPPoEWAN, "network")
	cfg := ReadWANConfig()
	cfg.MTU = "1500"
	diff, err := wanOpsAsChanges(wanOps("wan", cfg, sections), sections)
	if err != nil {
		t.Fatalf("converter: %v", err)
	}
	if len(diff.changes) != 1 {
		t.Fatalf("changes = %d, want just the MTU: %+v", len(diff.changes), diff.changes)
	}
	if c := diff.changes[0]; c.Option != "mtu" || c.Current != "1492" || c.Staged != "1500" {
		t.Fatalf("change = %+v, want mtu 1492 -> 1500", c)
	}
}
