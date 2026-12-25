package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// tokenCommand manages the per-device tokens (#947):
//
//	netgrip token list [--json]
//	netgrip token add <name> [--role viewer|owner]
//	netgrip token del <name>
func tokenCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: netgrip token list|add|del [name] [--role viewer|owner] [--json]")
		return 2
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("token list", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "print JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		list, err := auth.ListTokens()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if *asJSON {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"tokens": list})
			return 0
		}
		if len(list) == 0 {
			fmt.Println("no tokens")
			return 0
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tROLE\tCREATED")
		for _, t := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", t.Name, t.Role, time.Unix(t.Created, 0).Format("2006-01-02 15:04"))
		}
		_ = tw.Flush()
		return 0
	case "add":
		fs := flag.NewFlagSet("token add", flag.ContinueOnError)
		role := fs.String("role", string(auth.RoleViewer), "owner or viewer")
		// flag.Parse stops at the first positional argument, so the documented
		// "token add phone --role owner" would silently create a viewer token.
		if err := fs.Parse(flagsFirst(args[1:])); err != nil {
			return 2
		}
		name := fs.Arg(0)
		if name == "" {
			fmt.Fprintln(os.Stderr, "usage: netgrip token add <name> [--role viewer|owner]")
			return 2
		}
		plain, err := auth.AddToken(name, auth.Role(*role))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		// The only time the plaintext exists. It cannot be read back.
		fmt.Printf("%s  %s\n", name, plain)
		fmt.Fprintln(os.Stderr, "store it now: it is not saved anywhere and cannot be shown again")
		return 0
	case "del", "delete", "rm":
		fs := flag.NewFlagSet("token del", flag.ContinueOnError)
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		name := fs.Arg(0)
		if name == "" {
			fmt.Fprintln(os.Stderr, "usage: netgrip token del <name>")
			return 2
		}
		if err := auth.DeleteToken(name); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Printf("%s: removed\n", name)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown token command %q\n", args[0])
		return 2
	}
}

// flagsFirst moves the -role flag before the positional name. flag.Parse
// stops at the first argument that is not a flag, so without this an
// "add <name> --role owner" invocation leaves role at its default.
func flagsFirst(args []string) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-role" || a == "--role":
			flags = append(flags, a)
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		case strings.HasPrefix(a, "-"):
			flags = append(flags, a)
		default:
			positional = append(positional, a)
		}
	}
	return append(flags, positional...)
}

// pairCommand mints a token and prints the link the phone scans or pastes.
// The link is a secret, so it goes to stdout and nothing else.
func pairCommand(args []string) int {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	name := fs.String("name", "phone", "device name")
	role := fs.String("role", string(auth.RoleViewer), "owner or viewer")
	base := fs.String("url", "", "panel URL the phone will use, e.g. http://192.168.1.1:8090")
	external := fs.String("external", "", "URL the phone will use away from the LAN (default: detected)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*base) == "" {
		fmt.Fprintln(os.Stderr, "usage: netgrip pair --url http://192.168.1.1:8090 [--external https://router.example.com] [--name phone] [--role viewer|owner]")
		return 2
	}
	plain, err := auth.AddToken(*name, auth.Role(*role))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	panel := modules.CurrentPanelState()
	externalURL := strings.TrimSpace(*external)
	if externalURL == "" {
		externalURL = modules.ProbeExternalAccess(panel.Port, panel.HTTPS).URL
	}
	fingerprint := ""
	if panel.HTTPS {
		fingerprint = modules.ProbeTLSCerts().Active.Fingerprint
	}
	fmt.Println(auth.PairLinkWith(strings.TrimSpace(*base), externalURL, plain, hostname(), fingerprint))
	fmt.Fprintln(os.Stderr, "the link is a secret and is shown once: scan it or paste it into the app now")
	return 0
}

func hostname() string {
	if data, err := os.ReadFile("/proc/sys/kernel/hostname"); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" {
			return name
		}
	}
	return "NetGrip"
}
