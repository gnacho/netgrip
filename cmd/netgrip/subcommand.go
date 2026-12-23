package main

import (
	"fmt"
	"os"

	"github.com/gnacho/netgrip/internal/modules"
)

// subcommand claims the first argument when it names a one-shot command.
// Anything else (a flag, or no argument at all) leaves it to the panel,
// which is the default and what a bare `netgrip` means.
//
// It returns handled so the decision is testable. The bug this replaces was
// exactly a missing case: `netgrip version` fell through to flag parsing,
// kept "version" as a positional argument, and started a second panel with
// its own collectors and self-update scheduler (#1281).
func subcommand(args []string) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "token":
		return tokenCommand(args[1:]), true
	case "pair":
		return pairCommand(args[1:]), true
	case "doctor":
		return doctorCommand(args[1:]), true
	case "verify-release":
		return verifyReleaseCommand(args[1:]), true
	case "version":
		// The no-dash spelling of -version. Same line, same exit code, so
		// whoever types it gets the answer instead of a running panel.
		fmt.Println(version)
		return 0, true
	}
	return 0, false
}

// verifyReleaseCommand checks a release asset against its signed digest
// (<file>.sha256 and <file>.sha256.sig, next to it) with the release key
// embedded in this binary. Exit 0 means genuine; anything else means do not
// install it. The heal script calls it before reinstalling a package (#1478).
func verifyReleaseCommand(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: netgrip verify-release <file>")
		return 2
	}
	if err := modules.VerifyReleaseFile(args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "verify-release: %v\n", err)
		return 1
	}
	fmt.Println("verify-release: OK")
	return 0
}
