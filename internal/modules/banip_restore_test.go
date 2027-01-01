package modules

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// A change banIP could not load is not in the list afterwards, and the list is
// as it was.
func TestBanipListGoesBackWhenTheReloadFails(t *testing.T) {
	const before = "# mine\n192.0.2.1\n"
	for name, tc := range map[string]struct {
		before string
		exists bool
		entry  string
		remove bool
	}{
		"add":               {before, true, "192.0.2.9", false},
		"remove":            {before, true, "192.0.2.1", true},
		"add to a new list": {"", false, "192.0.2.9", false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "banip.blocklist")
			setForTest(t, &banipBlocklistPath, path)
			if tc.exists {
				if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			reload := errors.New("reload failed")
			setForTest(t, &execRun, func(executor.Op) error { return reload })

			_, rolledBack, err := SetBanipListEntry("blocklist", tc.entry, tc.remove)
			if !errors.Is(err, reload) || !rolledBack {
				t.Errorf("rolledBack = %v, err = %v", rolledBack, err)
			}

			got, err := os.ReadFile(path)
			if tc.exists != (err == nil) || string(got) != tc.before {
				t.Errorf("list = %q, %v", got, err)
			}
		})
	}
}
