package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gnacho/netgrip/internal/modules"
)

// subcommand claims the first argument when it names a one-shot command.
// A flag, or no argument at all, leaves it to the panel,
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
	case "poe":
		return poeCommand(args[1:]), true
	case "unlock":
		return restrictionsCommand("unlock", args[1:]), true
	case "resume":
		return restrictionsCommand("resume", args[1:]), true
	case "verify-release":
		return verifyReleaseCommand(args[1:]), true
	case "version":
		// The no-dash spelling of -version. Same line, same exit code, so
		// whoever types it gets the answer instead of a running panel.
		fmt.Println(version)
		return 0, true
	case "help":
		usage(os.Stdout)
		return 0, true
	}
	if !strings.HasPrefix(args[0], "-") {
		return unknownArgument(args[0]), true
	}
	return 0, false
}

// unknownArgument refuses a word that is neither a subcommand nor a flag.
// Going on would start a second panel next to the running one (#1521).
func unknownArgument(arg string) int {
	fmt.Fprintf(os.Stderr, "netgrip: unknown command %q\n\n", arg)
	usage(os.Stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage: netgrip [flags]           start the panel
       netgrip <command> [args]

commands:
  doctor          check what this router supports and what is missing
  token           manage API tokens
  pair            show a pairing link for the mobile app
  poe             turn the PoE power of a port on or off
  unlock          suspend every client restriction NetGrip applies
  resume          put back the restrictions unlock suspended
  verify-release  check a downloaded release against its signature
  version         print the version
  help            print this text

netgrip -h lists the flags.
`)
}

// Swapped by tests.
var (
	suspendRestrictions = modules.SuspendRestrictions
	resumeRestrictions  = modules.ResumeRestrictions
)

// restrictionsCommand is unlock and resume (#1684). It works with the panel
// running or stopped, lists what happened to each restriction, and exits with
// 1 when any of them failed.
func restrictionsCommand(name string, args []string) int {
	if len(args) != 0 {
		fmt.Fprintf(os.Stderr, "usage: netgrip %s\n", name)
		return 2
	}
	run := suspendRestrictions
	if name == "resume" {
		run = resumeRestrictions
	}
	items := run()
	for _, i := range items {
		line := fmt.Sprintf("%-8s  %-12s  %s", i.Status, i.Kind, i.Target)
		if i.Detail != "" {
			line += ": " + i.Detail
		}
		fmt.Println(line)
	}
	if modules.RestrictionsFailed(items) {
		fmt.Fprintf(os.Stderr, "netgrip %s: some items failed, run it again to retry them\n", name)
		return 1
	}
	if name == "resume" {
		fmt.Println("Client restrictions are back in force.")
	} else {
		fmt.Println("Client restrictions are suspended, also after a reboot. Run `netgrip resume` to put them back.")
	}
	return 0
}

// poeCommand switches one PoE port. The schedule runs it from cron, so it
// works on every kind of PoE switch the panel knows.
func poeCommand(args []string) int {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		fmt.Fprintln(os.Stderr, "usage: netgrip poe <port> on|off")
		return 2
	}
	if err := modules.SetPoEPort(args[0], args[1] == "on"); err != nil {
		fmt.Fprintf(os.Stderr, "netgrip poe: %v\n", err)
		return 1
	}
	return 0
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
