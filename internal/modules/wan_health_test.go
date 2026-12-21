package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// stubWANHealth points the uplink read at a script of answers and makes the
// wait instant, so a 45 s window costs nothing. Returns a counter of how many
// times the uplink was asked.
func stubWANHealth(t *testing.T, answers ...*ubus.WanStatus) *int {
	t.Helper()
	oldStatus, oldSleep := wanStatusFn, wanHealthSleep
	asked := 0
	wanStatusFn = func() (*ubus.WanStatus, error) {
		i := asked
		asked++
		if i >= len(answers) {
			i = len(answers) - 1
		}
		if len(answers) == 0 {
			return nil, fmt.Errorf("no answer scripted")
		}
		return answers[i], nil
	}
	wanHealthSleep = func(time.Duration) {}
	t.Cleanup(func() { wanStatusFn, wanHealthSleep = oldStatus, oldSleep })
	return &asked
}

// stubWANShow answers `uci show network` with the tagged PPPoE uplink the
// other WAN tests are written against.
func stubWANShow(t *testing.T) {
	t.Helper()
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) >= 2 && args[0] == "show" && args[1] == "network" {
			return []byte(taggedPPPoEWAN), nil
		}
		return nil, fmt.Errorf("unexpected uci %v", args)
	})
}

func wanUp() *ubus.WanStatus {
	return &ubus.WanStatus{Present: true, Up: true, IPv4: []string{"88.1.2.3"}}
}

// A PPPoE interface with the wrong password: netifd reports it up while pppd
// keeps retrying, and no address ever arrives. This is the exact shape the
// check exists for, so "up" alone must not count as a working uplink.
func wanUpWithoutAddress() *ubus.WanStatus {
	return &ubus.WanStatus{Present: true, Up: true, IPv4: []string{}}
}

func TestAnUplinkWithoutAnAddressIsNotUp(t *testing.T) {
	if WANIsUp(wanUpWithoutAddress()) {
		t.Fatal("up with no address was taken for a working uplink")
	}
	if WANIsUp(&ubus.WanStatus{Present: true, Up: false, IPv4: []string{"88.1.2.3"}}) {
		t.Fatal("an address on a down interface was taken for a working uplink")
	}
	if WANIsUp(&ubus.WanStatus{Present: false, Up: true, IPv4: []string{"88.1.2.3"}}) {
		t.Fatal("an absent interface was taken for a working uplink")
	}
	if WANIsUp(nil) {
		t.Fatal("no status at all was taken for a working uplink")
	}
	if !WANIsUp(wanUp()) {
		t.Fatal("a working uplink was not recognised")
	}
}

// PPPoE gets a longer window than DHCP: LCP, authentication and IPCP all have
// to finish, and calling a slow session dead is how a working change gets
// rolled back for no reason.
func TestPPPoEGetsTheLongerWindow(t *testing.T) {
	if wanHealthWindow("pppoe") <= wanHealthWindow("dhcp") {
		t.Fatalf("pppoe window %s is not longer than dhcp's %s",
			wanHealthWindow("pppoe"), wanHealthWindow("dhcp"))
	}
	if wanHealthWindow("static") != wanHealthWindow("dhcp") {
		t.Fatal("static and dhcp should share a window")
	}
}

// An uplink that is already up must cost no wait: changing the MTU or the DNS
// servers of a live session should answer as fast as it ever did.
func TestAnUplinkThatIsAlreadyUpIsNotWaitedFor(t *testing.T) {
	slept := 0
	oldSleep := wanHealthSleep
	wanHealthSleep = func(time.Duration) { slept++ }
	t.Cleanup(func() { wanHealthSleep = oldSleep })

	if !awaitWANUp(func() (*ubus.WanStatus, error) { return wanUp(), nil }, 45*time.Second, time.Second, wanHealthSleep) {
		t.Fatal("a live uplink was not accepted")
	}
	if slept != 0 {
		t.Fatalf("waited %d times for an uplink that was already up", slept)
	}
}

// The DHCP lease that takes a few seconds: the wait is the whole point, and
// giving up on the first probe is what rolled back healthy changes in #819.
func TestTheWaitGivesTheLeaseTimeToArrive(t *testing.T) {
	answers := []*ubus.WanStatus{wanUpWithoutAddress(), wanUpWithoutAddress(), wanUp()}
	i := 0
	status := func() (*ubus.WanStatus, error) {
		st := answers[min(i, len(answers)-1)]
		i++
		return st, nil
	}
	if !awaitWANUp(status, 20*time.Second, time.Second, func(time.Duration) {}) {
		t.Fatal("gave up on an uplink that came up on the third probe")
	}
}

// And the one that never comes up, inside its window: the answer has to be no,
// not a wait that runs forever.
func TestAnUplinkThatNeverComesUpFailsWithinTheWindow(t *testing.T) {
	slept := time.Duration(0)
	status := func() (*ubus.WanStatus, error) { return wanUpWithoutAddress(), nil }
	if awaitWANUp(status, 5*time.Second, time.Second, func(d time.Duration) { slept += d }) {
		t.Fatal("a dead uplink was accepted")
	}
	if slept > 5*time.Second {
		t.Fatalf("waited %s, longer than the 5s window", slept)
	}
}

// An unreachable ubus must not be read as a working uplink: that would accept
// every broken change made while netifd is restarting.
func TestAFailingStatusReadIsNotAnUplink(t *testing.T) {
	status := func() (*ubus.WanStatus, error) { return nil, fmt.Errorf("ubus call failed") }
	if awaitWANUp(status, 2*time.Second, time.Second, func(time.Duration) {}) {
		t.Fatal("a failing status read was taken for a working uplink")
	}
}

// stubRollbackable gives ApplyWANConfig a snapshot/restore pair it can use
// without a router, and reports whether the restore ran.
func stubRollbackable(t *testing.T) *bool {
	t.Helper()
	restored := false
	oldSnap, oldRestore := execSnapshot, execRestore
	execSnapshot = func(string) (string, error) { return "network.wan=interface\n", nil }
	execRestore = func(string, string) error { restored = true; return nil }
	t.Cleanup(func() { execSnapshot, execRestore = oldSnap, oldRestore })
	return &restored
}

// The whole point of #1330's third part: a change that leaves a working uplink
// without an address is rolled back, because the confirm window cannot see it
// (the operator is on the LAN and never loses the panel).
func TestAChangeThatKillsAWorkingUplinkIsRolledBack(t *testing.T) {
	stubWANShow(t)
	ops := stubExec(t)
	restored := stubRollbackable(t)
	// Up before the change, never up after it.
	stubWANHealth(t, wanUp(), wanUpWithoutAddress())

	_, rolledBack, err := ApplyWANConfig(WANConfig{Proto: "pppoe", Username: "u", Password: "wrong"}, false)
	if err == nil {
		t.Fatal("a dead uplink was reported as applied")
	}
	if !rolledBack {
		t.Fatalf("err %v did not report a rollback", err)
	}
	if !*restored {
		t.Fatal("the snapshot was never restored")
	}
	if !strings.Contains(err.Error(), "keep it anyway") {
		t.Fatalf("the error does not say how to apply it anyway: %v", err)
	}
	// The rollback has to reach the running stack, not just the file.
	if !hasOp(*ops, "initd network reload") {
		t.Fatalf("no network reload after the rollback: %+v", *ops)
	}
}

// The uplink that was already down is the router being set up: no cable in the
// WAN port, or an ISP account that has never worked. Rolling back there would
// undo the change meant to fix it.
func TestAnUplinkThatWasAlreadyDownIsNotJudged(t *testing.T) {
	stubWANShow(t)
	stubExec(t)
	restored := stubRollbackable(t)
	asked := stubWANHealth(t, wanUpWithoutAddress())

	_, rolledBack, err := ApplyWANConfig(WANConfig{Proto: "dhcp"}, false)
	if err != nil {
		t.Fatalf("apply on a down uplink: %v", err)
	}
	if rolledBack || *restored {
		t.Fatal("a change was rolled back for not fixing an uplink that was already down")
	}
	if *asked != 1 {
		t.Fatalf("the uplink was read %d times, want 1 (the before measurement only)", *asked)
	}
}

// "Keep it anyway" is the way out for the cases where the link is meant to be
// down: it must apply without waiting and without judging the result.
func TestKeepItAnywaySkipsTheCheck(t *testing.T) {
	stubWANShow(t)
	stubExec(t)
	restored := stubRollbackable(t)
	stubWANHealth(t, wanUp(), wanUpWithoutAddress())

	_, rolledBack, err := ApplyWANConfig(WANConfig{Proto: "pppoe", Username: "u", Password: "p"}, true)
	if err != nil {
		t.Fatalf("keepIfDown apply: %v", err)
	}
	if rolledBack || *restored {
		t.Fatal("keepIfDown still rolled the change back")
	}
}

// And the happy path: up before, up after, nothing undone.
func TestAWorkingChangeIsKept(t *testing.T) {
	stubWANShow(t)
	stubExec(t)
	restored := stubRollbackable(t)
	stubWANHealth(t, wanUp(), wanUp())

	_, rolledBack, err := ApplyWANConfig(WANConfig{Proto: "dhcp", MTU: "1500"}, false)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if rolledBack || *restored {
		t.Fatal("a change that kept the uplink alive was rolled back")
	}
}
