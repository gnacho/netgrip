package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gonzalop/mq"
)

func TestMQTTNodeID(t *testing.T) {
	cases := []struct {
		name string
		cfg  MQTTConfig
		want string
	}{
		{"explicit", MQTTConfig{NodeID: "rt3"}, "rt3"},
		{"sanitizes", MQTTConfig{NodeID: "my router/#1"}, "my-router--1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mqttNodeID(tc.cfg); got != tc.want {
				t.Fatalf("mqttNodeID(%+v) = %q, want %q", tc.cfg, got, tc.want)
			}
		})
	}
	// Without a configured id it must fall back to a non-empty hostname.
	if got := mqttNodeID(MQTTConfig{}); got == "" {
		t.Fatal("mqttNodeID(empty) returned empty")
	}
}

func TestMQTTConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mqtt.env")
	in := MQTTConfig{
		Enabled:     true,
		Host:        "broker.example",
		Port:        8883,
		User:        "mnemonic",
		Pass:        "s3cret",
		NodeID:      "rt-lab",
		Interval:    120,
		TLS:         true,
		TLSInsecure: true,
	}
	if err := writeMQTTEnv(path, in); err != nil {
		t.Fatalf("writeMQTTEnv: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("env file mode = %o, want 600", perm)
	}
	out, err := ReadMQTTConfig(path)
	if err != nil {
		t.Fatalf("ReadMQTTConfig: %v", err)
	}
	if out != in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", out, in)
	}
}

func TestReadMQTTConfigDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mqtt.env")
	if err := os.WriteFile(path, []byte("MQTT_ENABLED=1\nMQTT_HOST=broker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadMQTTConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != mqttDefaultPort || cfg.Interval != mqttDefaultInterval {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if !cfg.Enabled || cfg.Host != "broker" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestReadMQTTConfigTLSDefaultsPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mqtt.env")
	body := "MQTT_ENABLED=1\nMQTT_HOST=broker\nMQTT_TLS=1\nMQTT_TLS_INSECURE=1\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadMQTTConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.TLS || !cfg.TLSInsecure {
		t.Fatalf("tls flags not read back: %+v", cfg)
	}
	if cfg.Port != mqttDefaultTLSPort {
		t.Fatalf("port = %d, want %d with TLS", cfg.Port, mqttDefaultTLSPort)
	}
}

func TestWriteMQTTEnvDropsTLSWhenOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mqtt.env")
	if err := writeMQTTEnv(path, MQTTConfig{Enabled: true, Host: "broker", Port: 8883, TLS: true, TLSInsecure: true}); err != nil {
		t.Fatal(err)
	}
	if err := writeMQTTEnv(path, MQTTConfig{Enabled: true, Host: "broker", Port: 1883}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "MQTT_TLS") {
		t.Fatalf("TLS keys left in the env file:\n%s", raw)
	}
	cfg, err := ReadMQTTConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TLS || cfg.TLSInsecure {
		t.Fatalf("tls flags survived a plain rewrite: %+v", cfg)
	}
}

func TestSetMQTTConfigAtTLSPort(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		cfg  MQTTConfig
		port int
	}{
		{"tls", MQTTConfig{Host: "broker", TLS: true, TLSInsecure: true}, mqttDefaultTLSPort},
		{"plain", MQTTConfig{Host: "broker", TLSInsecure: true}, mqttDefaultPort},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".env")
			if err := setMQTTConfigAt(path, tc.cfg); err != nil {
				t.Fatalf("setMQTTConfigAt: %v", err)
			}
			got, err := ReadMQTTConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if got.Port != tc.port {
				t.Fatalf("port = %d, want %d", got.Port, tc.port)
			}
			if tc.name == "plain" && got.TLSInsecure {
				t.Fatal("tls insecure must be cleared when TLS is off")
			}
		})
	}
}

func TestParseOnOff(t *testing.T) {
	for _, in := range []string{"ON", "1", "TRUE", "on"} {
		if on, err := parseOnOff(strings.ToUpper(in)); err != nil || !on {
			t.Fatalf("parseOnOff(%q) = (%v, %v), want (true, nil)", in, on, err)
		}
	}
	for _, in := range []string{"OFF", "0", "FALSE"} {
		if on, err := parseOnOff(in); err != nil || on {
			t.Fatalf("parseOnOff(%q) = (%v, %v), want (false, nil)", in, on, err)
		}
	}
	if _, err := parseOnOff("MAYBE"); err == nil {
		t.Fatal("parseOnOff(MAYBE) should fail")
	}
}

// mqttCommandCalls delivers one command message to the handler with the
// reboot and banIP seams replaced by recorders, and returns what it ran.
func mqttCommandCalls(t *testing.T, action, payload string, retained bool) []string {
	t.Helper()
	var calls []string
	oldReboot, oldBanip := mqttReboot, mqttBanipAction
	defer func() { mqttReboot, mqttBanipAction = oldReboot, oldBanip }()
	mqttReboot = func() error {
		calls = append(calls, "reboot")
		return nil
	}
	mqttBanipAction = func(a string) (*BanipProbe, bool, error) {
		calls = append(calls, "banip "+a)
		return nil, false, nil
	}
	// A zero client reports "not connected", so nothing is published.
	handleMQTTCommand(&mq.Client{}, "rt-lab", "v1.2.3", mq.Message{
		Topic:    "netgrip/rt-lab/command/" + action,
		Payload:  []byte(payload),
		Retained: retained,
	})
	return calls
}

// A retained reboot or banIP reload is replayed by the broker on every
// (re)subscribe: it must be dropped, while the live one still runs (#1590).
func TestMQTTRetainedMomentaryCommandsAreIgnored(t *testing.T) {
	cases := []struct {
		action, payload, want string
	}{
		{"reboot", "PRESS", "reboot"},
		// Was {"reboot", "", "reboot"}: an empty payload no longer reboots
		// anything (#1795). The case it was really covering - that the
		// handler normalises before deciding - is this one instead.
		{"reboot", " press\n", "reboot"},
		{"banip", "RELOAD", "banip reload"},
		{"banip", " reload\n", "banip reload"},
	}
	for _, tc := range cases {
		t.Run(tc.action+"/"+strings.TrimSpace(tc.payload), func(t *testing.T) {
			if got := mqttCommandCalls(t, tc.action, tc.payload, true); len(got) != 0 {
				t.Fatalf("retained %s %q ran %v, want nothing", tc.action, tc.payload, got)
			}
			got := mqttCommandCalls(t, tc.action, tc.payload, false)
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("live %s %q ran %v, want [%s]", tc.action, tc.payload, got, tc.want)
			}
		})
	}
}

// The switches are state: a retained ON or OFF keeps being applied exactly
// like a live one (#1590 only filters the momentary commands).
func TestMQTTRetainedSwitchStillApplies(t *testing.T) {
	var live, retained []string
	for _, payload := range []string{"ON", "OFF"} {
		live = append(live, mqttCommandCalls(t, "banip", payload, false)...)
		retained = append(retained, mqttCommandCalls(t, "banip", payload, true)...)
	}
	// Whatever the current state is, exactly one of ON and OFF changes it.
	if len(live) != 1 {
		t.Fatalf("live ON+OFF ran %v, want exactly one action", live)
	}
	if strings.Join(retained, ",") != strings.Join(live, ",") {
		t.Fatalf("retained switch ran %v, live ran %v: must match", retained, live)
	}
}

// mqttLiveLoops counts the connection loops (runMQTT goroutines) still alive.
func mqttLiveLoops() int {
	buf := make([]byte, 8<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "modules.runMQTT(")
}

// mqttWaitLoops polls the live loop count until done accepts it or 5s pass,
// and returns the last count. It has to poll: a goroutine that has not been
// scheduled yet does not show its runMQTT frame.
func mqttWaitLoops(done func(int) bool) int {
	n := mqttLiveLoops()
	for deadline := time.Now().Add(5 * time.Second); !done(n) && time.Now().Before(deadline); n = mqttLiveLoops() {
		time.Sleep(20 * time.Millisecond)
	}
	return n
}

// Two saves arriving together must not leave a connection loop that nothing
// can stop: it would share the client id with the next one and the broker
// would keep disconnecting one for the other (#1590).
func TestApplyMQTTConcurrentLeavesNoOrphanLoop(t *testing.T) {
	old := mqttEnvFile
	defer func() { mqttEnvFile = old }()
	mqttEnvFile = filepath.Join(t.TempDir(), "mqtt.env")
	// Port 1 refuses at once, so every loop sits in its retry backoff.
	if err := writeMQTTEnv(mqttEnvFile, MQTTConfig{Enabled: true, Host: "127.0.0.1", Port: 1, Interval: 30}); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 300; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				applyMQTT()
			}()
		}
		wg.Wait()
	}
	if mqttWaitLoops(func(n int) bool { return n > 0 }) == 0 {
		t.Fatal("no loop running before StopMQTT: the test would prove nothing")
	}
	StopMQTT()
	// A cancelled loop leaves its backoff at once; an orphan never does.
	if left := mqttWaitLoops(func(n int) bool { return n == 0 }); left > 0 {
		t.Fatalf("%d MQTT loops still alive after StopMQTT, want 0", left)
	}
}

func TestMQTTDiscoveryEntities(t *testing.T) {
	const node = "rt-lab"
	ents := mqttDiscoveryEntities(node, "v1.2.3", "TestModel")
	if len(ents) == 0 {
		t.Fatal("no discovery entities")
	}
	seen := map[string]bool{}
	seenObj := map[string]bool{}
	for _, e := range ents {
		uid, _ := e.config["unique_id"].(string)
		if uid == "" {
			t.Fatalf("%s/%s: missing unique_id", e.component, e.objectID)
		}
		if seen[uid] {
			t.Fatalf("duplicate unique_id %q", uid)
		}
		seen[uid] = true
		seenObj[e.objectID] = true
		if got, _ := e.config["availability_topic"].(string); got != availabilityTopic(node) {
			t.Fatalf("%s: availability_topic = %q", e.objectID, got)
		}
		if _, err := json.Marshal(e.config); err != nil {
			t.Fatalf("%s: config not marshallable: %v", e.objectID, err)
		}
	}
	// The phase-1 command surface must be present.
	for _, obj := range []string{"guest_wifi", "banip", "ipv6", "sqm", "banip_reload", "reboot"} {
		if !seenObj[obj] {
			t.Fatalf("missing discovery entity %q", obj)
		}
	}
	// Switches must carry their command topic.
	for _, e := range ents {
		if e.component == "switch" {
			if got, _ := e.config["command_topic"].(string); got != "netgrip/"+node+"/command/"+e.objectID {
				t.Fatalf("switch %s command_topic = %q", e.objectID, got)
			}
		}
	}
}

func TestBuildMQTTStateMarshals(t *testing.T) {
	st := buildMQTTState("rt-lab", "v1.2.3")
	if st.Node != "rt-lab" || st.Version != "v1.2.3" || st.Ts == 0 {
		t.Fatalf("unexpected state identity: %+v", st)
	}
	if _, err := json.Marshal(st); err != nil {
		t.Fatalf("state not marshallable: %v", err)
	}
}
