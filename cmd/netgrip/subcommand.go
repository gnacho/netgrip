package main

import "fmt"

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
	case "version":
		// The no-dash spelling of -version. Same line, same exit code, so
		// whoever types it gets the answer instead of a running panel.
		fmt.Println(version)
		return 0, true
	}
	return 0, false
}
