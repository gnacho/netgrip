package modules

import (
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// ruleSrc returns the src option written by an op list, or "" if none.
func ruleSrc(ops []executor.Op) string {
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && strings.HasSuffix(op.Args[0], ".src") {
			return op.Args[1]
		}
	}
	return ""
}

// #1289: block and parental rules must match every source zone, or clients on
// the guest network (zone netgrip_guest) are never blocked.
func TestCableBlockRuleMatchesEveryZone(t *testing.T) {
	if got := ruleSrc(cableBlockSetOps("00:11:22:33:44:55")); got != "*" {
		t.Fatalf("block rule src = %q, want \"*\"", got)
	}
}

func TestParentalCableRuleMatchesEveryZone(t *testing.T) {
	if got := ruleSrc(parentalCableSetOps("00:11:22:33:44:55")); got != "*" {
		t.Fatalf("parental rule src = %q, want \"*\"", got)
	}
}
