package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A failed rule application must take the saved file back with it: a stored
// ACL whose rules never applied reads as enforced while nothing is.
func TestSetMACACLRevertsTheFileWhenTheRulesFail(t *testing.T) {
	dir := t.TempDir()
	oldPath := macAclPath
	macAclPath = filepath.Join(dir, "mac-acl.json")
	t.Cleanup(func() { macAclPath = oldPath })

	if err := saveMACACLs([]MACACLPort{{Port: "lan2", Mode: "deny", MACs: []string{"aa:bb:cc:dd:ee:ff"}}}); err != nil {
		t.Fatal(err)
	}

	oldApply := applyMACACLRulesFn
	applyMACACLRulesFn = func([]MACACLPort) error { return errors.New("nft: table busy") }
	t.Cleanup(func() { applyMACACLRulesFn = oldApply })

	err := SetMACACL(MACACLSetRequest{Port: "lan2", Mode: "allow", MACs: []string{"11:22:33:44:55:66"}})
	if err == nil {
		t.Fatal("a failed apply should be reported")
	}

	raw, readErr := os.ReadFile(macAclPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(raw), "aa:bb:cc:dd:ee:ff") || strings.Contains(string(raw), "11:22:33:44:55:66") {
		t.Fatalf("the previous ACL was not restored: %s", raw)
	}
}
