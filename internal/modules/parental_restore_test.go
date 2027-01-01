package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A parental WiFi block that fails tells whether the previous config is back
// and whether the radios took it.
func TestParentalWifiBlockReportsAFailedUndo(t *testing.T) {
	for name, tc := range map[string]struct {
		failing   string
		reloadErr error
		want      string
	}{
		"undone":             {"set\\ *", nil, ""},
		"config not back":    {"set\\ *|import\\ *", nil, "rollback incomplete: wireless"},
		"radios not updated": {"set\\ *", errors.New("no answer"), "the service was not reloaded: no answer"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\ncase \"$*\" in\n" +
				"show*) printf '%s\\n' wireless.wifi0=wifi-iface \"wireless.wifi0.mode='ap'\";;\n" +
				tc.failing + ") echo 'uci: I/O error' >&2; exit 1;;\nesac\n"
			if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			failReloads(t, tc.reloadErr)

			err := applyParentalWifi("02:00:00:00:00:01", true)
			if err == nil {
				t.Fatal("the block failed and no error was returned")
			}
			said := strings.Contains(err.Error(), "rollback incomplete") || strings.Contains(err.Error(), "not reloaded")
			if !strings.Contains(err.Error(), tc.want) || said != (tc.want != "") {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
