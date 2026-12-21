package modules

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// The uplink of a router carrying a tagged WAN, as `uci show network`
// prints it. Taken from a device in use, which is where #1330 was measured:
// the VLAN is a device section, the interface only points at the device it
// defines, and there is no `option vlanid` anywhere.
const taggedPPPoEWAN = `network.wan=interface
network.wan.device='wan.20'
network.wan.proto='pppoe'
network.wan.username='912283066@digi'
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
	if cfg.Proto != "pppoe" || cfg.Username != "912283066@digi" {
		t.Fatalf("the rest of the config did not survive: %+v", cfg)
	}
	if cfg.Password != "" {
		t.Fatal("the password is never read back to the browser")
	}
}

// wanPlanHarness answers `uci show network` with the tagged PPPoE uplink and
// resolves committed values from the same text, so what the plan reports as
// "current" is the config the ops were built against and not a second source.
func wanPlanHarness(t *testing.T, show string) *[]executor.Op {
	t.Helper()
	sections := parseUCIShow(show, "network")
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		switch {
		case len(args) == 2 && args[0] == "show" && args[1] == "network":
			return []byte(show), nil
		case len(args) == 3 && args[0] == "-q" && args[1] == "get":
			config, section, option, ok := splitUCIKey(args[2])
			if !ok || config != "network" {
				return nil, fmt.Errorf("uci: Entry not found")
			}
			if option == "" {
				// `uci -q get network.wan` answers the section type, which
				// is what turns a raw key into a readable label.
				if t := sections[section].Type; t != "" {
					return []byte(t + "\n"), nil
				}
				return nil, fmt.Errorf("uci: Entry not found")
			}
			if v := sections[section].Option(option); v != "" {
				return []byte(v + "\n"), nil
			}
			return nil, fmt.Errorf("uci: Entry not found")
		}
		return nil, fmt.Errorf("unexpected uci call: %s", strings.Join(args, " "))
	})
	var ran []executor.Op
	old := execOps
	execOps = func(ops []executor.Op, _ []executor.Op) error {
		ran = append(ran, ops...)
		return nil
	}
	t.Cleanup(func() { execOps = old })
	return &ran
}

// The preview is only worth reading if it is the same answer the save gives.
// Both build their ops through wanPlan, and this crosses the two halves that
// could still drift: the builder emits ops, the converter turns them into the
// dialog's vocabulary, and an op kind the converter does not know is dropped
// in silence. Every write has to come out the other side, and no more.
func TestThePlanIsExactlyWhatTheSaveWouldWrite(t *testing.T) {
	ran := wanPlanHarness(t, taggedPPPoEWAN)
	cfg := WANConfig{Proto: "static", IPAddr: "10.0.0.2", Netmask: "255.255.255.0",
		Gateway: "10.0.0.1", MTU: "1500", VlanID: "20", Device: "wan"}

	plan, err := PlanWANConfig(cfg)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(*ran) != 0 {
		t.Fatalf("the preview wrote something: %+v", *ran)
	}

	// The ops the save would run, from the same builder the save calls.
	_, ops, err := wanPlan(cfg)
	if err != nil {
		t.Fatalf("wanPlan: %v", err)
	}
	planned := map[string]bool{}
	for _, c := range plan.Changes {
		key := c.Config + "." + c.Section
		if c.Option != "" {
			key += "." + c.Option
		}
		planned[c.Action+" "+key] = true
	}
	verb := map[string]string{"uci_set": "set", "uci_delete": "delete",
		"uci_add_list": "add", "uci_del_list": "remove"}
	writes := 0
	for _, op := range ops {
		v, isWrite := verb[op.Kind]
		if !isWrite {
			continue
		}
		writes++
		if !planned[v+" "+op.Args[0]] {
			t.Errorf("the save writes %s %s and the preview did not say so", v, op.Args[0])
		}
	}
	if writes != len(plan.Changes) {
		t.Errorf("the save makes %d writes and the preview lists %d: %+v", writes, len(plan.Changes), plan.Changes)
	}
	// The reload is the part a list of option writes does not show, and the
	// part that drops the link.
	if len(plan.Reloads) != 1 || plan.Reloads[0] != "network" {
		t.Errorf("reloads = %v, want [network]", plan.Reloads)
	}
}

// Apply and preview are two doors into wanPlan, so a form the save would
// refuse has to be refused here too, with the same words. Otherwise the
// preview becomes a promise the save does not keep.
func TestThePreviewRefusesWhatTheSaveRefuses(t *testing.T) {
	wanPlanHarness(t, taggedPPPoEWAN)
	for _, cfg := range []WANConfig{
		{Proto: "static", IPAddr: "10.0.0.2"},
		{Proto: "carrier-pigeon"},
		{Proto: "dhcp", VlanID: "9999", Device: "wan"},
	} {
		_, _, planErr := wanPlan(cfg)
		if planErr == nil {
			t.Errorf("%+v was planned", cfg)
			continue
		}
		_, apiErr := PlanWANConfig(cfg)
		if apiErr == nil || apiErr.Error() != planErr.Error() {
			t.Errorf("%+v: preview says %v, the save would say %v", cfg, apiErr, planErr)
		}
	}
}

// A plan carries the password the user just typed, which is the one value
// that must not come back out (#1397).
func TestThePlanDoesNotEchoTheTypedPassword(t *testing.T) {
	// The stored password gets a name of its own: "secret" is also the name
	// of the field that marks a redacted entry, so looking for it in the
	// body would find the mark and not the leak.
	wanPlanHarness(t, strings.Replace(taggedPPPoEWAN, "password='secret'", "password='la-guardada'", 1))

	plan, err := PlanWANConfig(WANConfig{Proto: "pppoe", Username: "912283066@digi",
		Password: "la-que-acabo-de-escribir", VlanID: "20", Device: "wan"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, credential := range []string{"la-que-acabo-de-escribir", "la-guardada"} {
		if strings.Contains(string(body), credential) {
			t.Errorf("%q travels back to the browser:\n%s", credential, body)
		}
	}
	var password, username UCIChange
	for _, c := range plan.Changes {
		switch c.Option {
		case "password":
			password = c
		case "username":
			username = c
		}
	}
	if !password.Secret || password.Action != "set" {
		t.Errorf("password = %+v, want a secret set", password)
	}
	// What is not a credential keeps its before and after: the user name is
	// on the form in plain sight and is how you tell which account this is.
	if username.Staged != "912283066@digi" || username.Current != "912283066@digi" {
		t.Errorf("username = %+v, want the pair in clear", username)
	}
}

// An emptied field clears the option, and a preview that only showed writes
// would show nothing at all for it - which is the case #1351 names.
func TestThePlanMarksWhatWouldBeCleared(t *testing.T) {
	wanPlanHarness(t, taggedPPPoEWAN+"network.wan.dns='9.9.9.9'\n")

	plan, err := PlanWANConfig(WANConfig{Proto: "pppoe", Username: "u", VlanID: "20", Device: "wan"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	var dns, mtu UCIChange
	for _, c := range plan.Changes {
		switch c.Option {
		case "dns":
			dns = c
		case "mtu":
			mtu = c
		}
	}
	if dns.Action != "delete" || dns.Current != "9.9.9.9" {
		t.Errorf("dns = %+v, want a delete that says what is there now", dns)
	}
	if mtu.Action != "delete" || mtu.Current != "1492" {
		t.Errorf("mtu = %+v, want a delete that says what is there now", mtu)
	}
	// The section type is what turns network.wan.dns into a readable label.
	if dns.SectionType != "interface" {
		t.Errorf("dns.section_type = %q, want interface", dns.SectionType)
	}
}

// A form that cannot be applied has no plan to show, and says so with the
// same refusal the save would give rather than an empty list.
func TestAnImpossibleFormHasNoPlan(t *testing.T) {
	ran := wanPlanHarness(t, taggedPPPoEWAN)

	plan, err := PlanWANConfig(WANConfig{Proto: "static", IPAddr: "10.0.0.2"})
	if err == nil {
		t.Fatalf("a static uplink with no netmask was planned: %+v", plan)
	}
	if len(plan.Changes) != 0 || len(plan.Reloads) != 0 {
		t.Errorf("plan = %+v, want it empty next to the error", plan)
	}
	if len(*ran) != 0 {
		t.Fatalf("the refused preview wrote something: %+v", *ran)
	}
}
