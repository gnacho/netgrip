package modules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/ubus"
)

// seenRig runs the monitor against a fake wireless listing, with email as the
// only channel and the seen list in a temp dir.
type seenRig struct {
	t       *testing.T
	backend *fakeClientsBackend
	m       *Monitor
	sent    []string
}

func newSeenRig(t *testing.T) *seenRig {
	t.Helper()
	dir := t.TempDir()
	oldSeen, oldNtfy := seenDevicesPath, ntfyConfigPath
	seenDevicesPath = filepath.Join(dir, "netgrip", "seen-devices.json")
	ntfyConfigPath = filepath.Join(dir, "ntfy.json")
	t.Cleanup(func() { seenDevicesPath, ntfyConfigPath = oldSeen, oldNtfy })
	t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))

	r := &seenRig{t: t, backend: &fakeClientsBackend{}, m: &Monitor{}}
	emailSend = func(_ EmailConfig, _, body string) error {
		r.sent = append(r.sent, body)
		return nil
	}
	t.Cleanup(func() { emailSend = SendEmail })
	r.alerts(true)

	ubus.SetBackendForTest(t, r.backend)
	fakePoETools(t, map[string]string{"ubus": "exit 4\n"})
	SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("no uci in test") })
	SetGatewaySSHForTest(t, func(string) (string, error) { return "", errors.New("no gateway in test") })
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:           filepath.Join(dir, "missing.leases"),
		ArpFile:             filepath.Join(dir, "missing.arp"),
		BridgeFdb:           func() map[string][]string { return nil },
		ProbeMode:           func() *ModeProbe { return &ModeProbe{Mode: "ap"} },
		ServiceEnabled:      func(string) bool { return false },
		CableBlocked:        func() map[string]bool { return nil },
		ParentalPath:        filepath.Join(dir, "parental.json"),
		ParentalAppliedPath: filepath.Join(dir, "parental-applied.json"),
		ClientMetaPath:      filepath.Join(dir, "meta.json"),
		QuotaConfigFile:     filepath.Join(dir, "quotas.json"),
		QuotaStateFile:      filepath.Join(dir, "quota-state.json"),
	})
	return r
}

func (r *seenRig) alerts(on bool) {
	r.t.Helper()
	cfg := EmailConfig{Enabled: on, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}
	if err := SaveEmailConfig(cfg); err != nil {
		r.t.Fatal(err)
	}
}

// tick runs one check with exactly these devices connected and returns the
// MACs it announced.
func (r *seenRig) tick(macs ...string) []string {
	r.t.Helper()
	iface := ubus.WirelessInterface{Ifname: "phy0-ap0"}
	for _, mac := range macs {
		iface.Clients = append(iface.Clients, ubus.WirelessClient{MAC: mac})
	}
	r.backend.radios = []ubus.WirelessRadio{{Name: "radio0", Band: "5g", Up: true,
		Interfaces: []ubus.WirelessInterface{iface}}}
	r.sent = nil
	r.m.check()
	announced := []string{}
	for _, body := range r.sent {
		if _, rest, ok := strings.Cut(body, "MAC: "); ok {
			announced = append(announced, strings.Fields(rest)[0])
		}
	}
	return announced
}

func (r *seenRig) restart() { r.m = &Monitor{} }

func (r *seenRig) want(step string, got []string, want ...string) {
	r.t.Helper()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		r.t.Errorf("%s: announced %v, want %v", step, got, want)
	}
}

func seenMAC(i int) string { return fmt.Sprintf("02:00:00:00:%02x:%02x", i>>8, i&0xff) }

const (
	seenA = "02:aa:00:00:00:01"
	seenB = "02:aa:00:00:00:02"
	seenC = "02:aa:00:00:00:03"
)

func TestReturningDeviceIsNotAnnouncedAsNew(t *testing.T) {
	r := newSeenRig(t)
	r.want("first run", r.tick(seenA, seenB))
	r.want("one leaves", r.tick(seenA))
	r.want("it comes back", r.tick(seenA, seenB))
	r.want("a new one joins", r.tick(seenA, seenB, seenC), seenC)
	r.want("everyone leaves", r.tick())
	r.want("the new one comes back", r.tick(seenC))
	r.want("another new one", r.tick(seenC, seenMAC(1)), seenMAC(1))
}

func TestSeenDevicesSurviveARestart(t *testing.T) {
	r := newSeenRig(t)
	r.tick(seenA, seenB)
	r.restart()
	// seenC joined while the panel was down: it is new and must be announced.
	r.want("after a restart", r.tick(seenB, seenC), seenC)
	r.restart()
	r.want("after another one", r.tick(seenA, seenB, seenC))
}

func TestSeenDevicesWriteOnlyForANewDevice(t *testing.T) {
	r := newSeenRig(t)
	r.tick()
	if _, err := os.Stat(seenDevicesPath); !os.IsNotExist(err) {
		t.Fatalf("an empty listing wrote the file (stat: %v)", err)
	}
	r.tick(seenA, seenB)
	before, err := os.Stat(seenDevicesPath)
	if err != nil {
		t.Fatal(err)
	}
	same := func(step string) bool {
		t.Helper()
		now, err := os.Stat(seenDevicesPath)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		// A write replaces the file, so it is a different one.
		return os.SameFile(before, now) && before.ModTime().Equal(now.ModTime())
	}
	r.tick(seenB)
	r.tick()
	r.tick(seenB, seenA)
	r.restart()
	r.tick(seenA)
	if !same("known devices") {
		t.Error("the file was written again without a new device")
	}
	r.tick(seenA, seenC)
	if same("new device") {
		t.Error("a new device was not saved")
	}
}

func TestSeenDevicesDropTheOldestFirst(t *testing.T) {
	r := newSeenRig(t)
	r.tick(seenA, seenB)
	// seenA stays connected, seenB leaves, and the list fills up.
	for i := 0; i < seenDevicesMax-1; i += 64 {
		macs := []string{seenA}
		for j := i; j < i+64 && j < seenDevicesMax-1; j++ {
			macs = append(macs, seenMAC(j))
		}
		r.tick(macs...)
	}
	if got := loadSeenDevices(); len(got) != seenDevicesMax {
		t.Fatalf("saved %d devices, want the limit, %d", len(got), seenDevicesMax)
	}
	if len(r.m.seen) != seenDevicesMax {
		t.Errorf("%d devices in memory, want the limit, %d", len(r.m.seen), seenDevicesMax)
	}
	r.want("the connected one is kept", r.tick(seenA))
	r.restart()
	r.want("also after a restart", r.tick(seenA))
	r.want("the oldest one was dropped", r.tick(seenA, seenB), seenB)
}

// More devices at once than the list holds must not be announced in a loop.
func TestSeenDevicesOverTheLimitAtOnce(t *testing.T) {
	r := newSeenRig(t)
	var macs []string
	for i := 0; i < seenDevicesMax+10; i++ {
		macs = append(macs, seenMAC(i))
	}
	r.want("first run", r.tick(macs...))
	r.want("same devices", r.tick(macs...))
	if got := loadSeenDevices(); len(got) != seenDevicesMax {
		t.Errorf("saved %d devices, want the limit, %d", len(got), seenDevicesMax)
	}
}

// A damaged file is a first run: learn who is there, announce the next one.
func TestSeenDevicesDamagedFile(t *testing.T) {
	for _, content := range []string{"", "{", "[]", `["nonsense"]`} {
		r := newSeenRig(t)
		if err := os.MkdirAll(filepath.Dir(seenDevicesPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(seenDevicesPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r.want(fmt.Sprintf("%q, first run", content), r.tick(seenA, seenB))
		r.want(fmt.Sprintf("%q, new device", content), r.tick(seenA, seenC), seenC)
	}
}

// Nothing is read while no channel is on, so turning alerts on again must not
// announce everything that joined in between.
func TestTurningAlertsOnLearnsWhoIsConnected(t *testing.T) {
	r := newSeenRig(t)
	r.tick(seenA)
	r.alerts(false)
	r.want("alerts off", r.tick(seenA, seenB))
	r.alerts(true)
	r.want("alerts on again", r.tick(seenA, seenB))
	r.want("a new one joins", r.tick(seenA, seenB, seenC), seenC)
	r.restart()
	r.want("after a restart", r.tick(seenA, seenB, seenC))

	// Nobody connected when alerts come back: the first one to join is new.
	r.alerts(false)
	r.tick()
	r.alerts(true)
	r.want("alerts on with nobody connected", r.tick())
	r.want("a new one joins an empty network", r.tick(seenMAC(1)), seenMAC(1))
}
