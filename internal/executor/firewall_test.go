package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What fw4 prints on 25.12 when nft refuses its rules. It exits 0 (#1677).
const fw4Rejected = `[!] Section guest specifies unreachable path '/usr/lib/x.sh', ignoring section
In file included from /dev/stdin:26:2-33:
/etc/nftables.d/zz.nft:1:1-4: Error: syntax error, unexpected string
not a rule
^^^^
`

func TestFirewallReloadReportsRejectedRules(t *testing.T) {
	old := initdDir
	initdDir = t.TempDir()
	t.Cleanup(func() { initdDir = old })
	script := func(service, output string) {
		body := "#!/bin/sh\ncat >&2 <<'EOF'\n" + output + "EOF\nexit 0\n"
		if err := os.WriteFile(filepath.Join(initdDir, service), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	reload := func(service string) error {
		return Run(Op{Kind: "initd", Args: []string{service, "reload"}})
	}

	script("firewall", fw4Rejected)
	if err := reload("firewall"); err == nil || !strings.Contains(err.Error(), "zz.nft:1:1-4: Error: syntax error") {
		t.Errorf("rejected rules: %v", err)
	}
	// A warning about a section is not a rejection.
	script("firewall", "[!] Section guest option 'src' specifies invalid value 'Error: x'\n")
	if err := reload("firewall"); err != nil {
		t.Errorf("rules that loaded: %v", err)
	}
	script("network", fw4Rejected)
	if err := reload("network"); err != nil {
		t.Errorf("another service: %v", err)
	}
}
