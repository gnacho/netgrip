package modules

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	limitMAC  = "aa:bb:cc:dd:ee:21"
	limitMAC2 = "aa:bb:cc:dd:ee:22"
)

// limitsTick stores limits, writes the leases and runs one tick. It returns
// what ends up stored and the tc changes.
func limitsTick(t *testing.T, limits []clientLimit, leases ...string) ([]clientLimit, string) {
	t.Helper()
	e := newSuspendEnv(t)
	dir := t.TempDir()
	setForTest(t, &leasesFilePath, filepath.Join(dir, "dhcp.leases"))
	if leases != nil {
		writeToolFile(t, dir, "dhcp.leases", strings.Join(leases, " device *\n")+" device *\n")
	}
	if err := saveClientLimits(limits); err != nil {
		t.Fatal(err)
	}
	e.clearLogs()
	clientLimitsTick()
	changes := strings.Join(e.changes(), "\n")
	e.clearLogs()
	clientLimitsTick()
	if again := e.changes(); len(again) != 0 {
		t.Errorf("a second tick changed tc again: %q", again)
	}
	return loadClientLimits(), changes
}

func TestClientLimitsFollowTheLease(t *testing.T) {
	const a, b, c = "192.168.1.50", "192.168.1.60", "192.168.1.70"
	one := []clientLimit{{MAC: limitMAC, IP: a, Down: 50, Up: 10}}
	for _, tc := range []struct {
		name   string
		limits []clientLimit
		leases []string
		want   []clientLimit
		has    []string // in the tc changes; none means tc is left alone
	}{
		{"another address", one, []string{lease(2000, limitMAC, c)},
			[]clientLimit{{MAC: limitMAC, IP: c, Down: 50, Up: 10}},
			[]string{"match ip dst " + c + "/32", "match ip src " + c + "/32"}},
		{"another address and the old one taken", one, []string{lease(2000, limitMAC, c), lease(2000, heirMAC, a)},
			[]clientLimit{{MAC: limitMAC, IP: c, Down: 50, Up: 10}}, []string{"match ip dst " + c + "/32"}},
		{"swapped", []clientLimit{{MAC: limitMAC, IP: a, Down: 50}, {MAC: limitMAC2, IP: b, Down: 5}},
			[]string{lease(2000, limitMAC, b), lease(2000, limitMAC2, a)},
			[]clientLimit{{MAC: limitMAC2, IP: a, Down: 5}, {MAC: limitMAC, IP: b, Down: 50}},
			[]string{"match ip dst " + a + "/32", "match ip dst " + b + "/32"}},
		{"away and the address taken", one, []string{lease(2000, heirMAC, a)},
			[]clientLimit{{MAC: limitMAC, Down: 50, Up: 10}}, []string{"qdisc del dev br-lan"}},
		{"back after losing it", []clientLimit{{MAC: limitMAC, Down: 50}}, []string{lease(2000, limitMAC, c)},
			[]clientLimit{{MAC: limitMAC, IP: c, Down: 50}}, []string{"match ip dst " + c + "/32"}},
		{"same address", one, []string{lease(2000, strings.ToUpper(limitMAC), a)}, one, nil},
		{"no lease of its own", one, []string{lease(2000, heirMAC, c)}, one, nil},
		{"no lease file", one, nil, one, nil},
		{"a limit without MAC stays on its address", []clientLimit{{IP: a, Down: 50}}, []string{lease(2000, heirMAC, a)},
			[]clientLimit{{IP: a, Down: 50}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, changes := limitsTick(t, tc.limits, tc.leases...)
			if !slices.Equal(got, tc.want) {
				t.Errorf("stored %+v, want %+v", got, tc.want)
			}
			if tc.has == nil && changes != "" {
				t.Errorf("tc changed without need:\n%s", changes)
			}
			for _, h := range tc.has {
				if !strings.Contains(changes, h) {
					t.Errorf("missing %q in:\n%s", h, changes)
				}
			}
			if slices.ContainsFunc(got, func(l clientLimit) bool { return l.IP == a }) == false && strings.Contains(changes, a+"/32") {
				t.Errorf("the old address is still limited:\n%s", changes)
			}
		})
	}
}

// A page opened before the change sends the old address back.
func TestApplyClientLimitsUsesTheCurrentAddress(t *testing.T) {
	newSuspendEnv(t)
	dir := t.TempDir()
	setForTest(t, &leasesFilePath, filepath.Join(dir, "dhcp.leases"))
	writeToolFile(t, dir, "dhcp.leases", lease(2000, limitMAC, "192.168.1.70")+" device *\n")
	if _, _, err := ApplyClientLimits([]clientLimit{{MAC: limitMAC, IP: "192.168.1.50", Down: 50}}); err != nil {
		t.Fatal(err)
	}
	if got := loadClientLimits(); len(got) != 1 || got[0].IP != "192.168.1.70" {
		t.Errorf("stored %+v, want the leased address", got)
	}
}
