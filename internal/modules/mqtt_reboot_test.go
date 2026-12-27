package modules

import (
	"strings"
	"testing"
)

// stubReboot replaces the reboot seam for the tests that call
// mqttRebootCommand directly, so an accepted payload records the call instead
// of rebooting the machine running the tests.
func stubReboot(t *testing.T) *bool {
	t.Helper()
	old := mqttReboot
	t.Cleanup(func() { mqttReboot = old })
	called := false
	mqttReboot = func() error {
		called = true
		return nil
	}
	return &called
}

// The reboot topic used to run on any payload at all, so two accidents rebooted
// a router: publishing junk on it, and clearing a retained command, which in
// MQTT means publishing an empty message (#1795). The clearing case is the one
// that mattered - the README documents that exact mosquitto_pub line - and the
// empty message arrives as a live command, because the broker only sets the
// retained flag when it replays to a subscription that is new.
func TestMQTTRebootOnlyOnPress(t *testing.T) {
	runs := []string{"PRESS", "press", "  press\t", "PRESS\n"}
	for _, payload := range runs {
		t.Run("runs/"+strings.TrimSpace(payload), func(t *testing.T) {
			if got := mqttCommandCalls(t, "reboot", payload, false); len(got) != 1 || got[0] != "reboot" {
				t.Fatalf("payload %q ran %v, want [reboot]", payload, got)
			}
		})
	}

	refuses := []struct{ name, payload string }{
		{"empty, which is how a retained command is cleared", ""},
		{"blank", "   \n"},
		{"the switch payload", "ON"},
		{"a plausible synonym", "RESTART"},
		{"PRESS with something after it", "PRESS NOW"},
		{"json, as an automation might send", `{"press": true}`},
	}
	for _, tc := range refuses {
		t.Run("refuses/"+tc.name, func(t *testing.T) {
			if got := mqttCommandCalls(t, "reboot", tc.payload, false); len(got) != 0 {
				t.Fatalf("payload %q ran %v, want nothing: that is a router rebooted by accident", tc.payload, got)
			}
			called := stubReboot(t)
			// And it is reported rather than swallowed: the returned error is
			// what handleMQTTCommand hands to publishResult, the same line
			// every other command's errors go through.
			err := mqttRebootCommand(strings.ToUpper(strings.TrimSpace(tc.payload)))
			if err == nil {
				t.Fatalf("payload %q refused silently, with no error for the result topic", tc.payload)
			}
			if !strings.Contains(err.Error(), "PRESS") {
				t.Fatalf("error %q does not say what the topic expects", err)
			}
			if *called {
				t.Fatalf("payload %q returned an error and rebooted anyway", tc.payload)
			}
		})
	}
}

// The Home Assistant button and the router have to agree, and they are declared
// in two different files: requiring a payload the discovery config does not send
// would break the button that is the main way this topic is used. So the test
// takes the payload out of the discovery entity instead of repeating it.
func TestMQTTRebootAcceptsWhatTheHAButtonSends(t *testing.T) {
	var press string
	for _, e := range mqttDiscoveryEntities("rt-lab", "v1.2.3", "TestModel") {
		if e.component == "button" && e.objectID == "reboot" {
			press, _ = e.config["payload_press"].(string)
		}
	}
	if press == "" {
		t.Fatal("no reboot button in the discovery entities, or it has no payload_press")
	}
	called := stubReboot(t)
	if err := mqttRebootCommand(strings.ToUpper(strings.TrimSpace(press))); err != nil {
		t.Fatalf("the router refuses %q, which is what its own HA button publishes: %v", press, err)
	}
	if !*called {
		t.Fatalf("payload %q was accepted without rebooting", press)
	}
}
