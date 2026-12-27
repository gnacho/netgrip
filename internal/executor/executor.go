package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

// Op is a single allowlisted operation. Nothing outside these kinds can run.
type Op struct {
	Kind string   `json:"kind"`
	Args []string `json:"args"`
}

// UnmarshalJSON accepts `args` both as the positional []string (internal form)
// and as the object NetPulse sends ({config,section,option,value,...}); the
// object form is converted into the internal key/value args per kind (#235).
func (o *Op) UnmarshalJSON(b []byte) error {
	var raw struct {
		Kind string          `json:"kind"`
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	o.Kind = raw.Kind
	args, err := decodeOpArgs(raw.Kind, raw.Args)
	if err != nil {
		return err
	}
	o.Args = args
	return nil
}

// decodeOpArgs turns the raw `args` JSON into the internal []string form.
func decodeOpArgs(kind string, raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	// Positional form: keep as-is.
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	// Object form: convert {config,section,option,value} / {service,action}
	// into the internal positional args.
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("args must be an array or object")
	}
	get := func(k string) string {
		if v, ok := m[k]; ok {
			var s string
			if err := json.Unmarshal(v, &s); err == nil {
				return s
			}
			return strings.TrimSpace(string(v))
		}
		return ""
	}
	switch kind {
	case "uci_set", "uci_add_list", "uci_del_list":
		key, err := uciKeyFromObject(m)
		if err != nil {
			return nil, err
		}
		return []string{key, get("value")}, nil
	case "uci_delete":
		key, err := uciKeyFromObject(m)
		if err != nil {
			return nil, err
		}
		return []string{key}, nil
	case "uci_commit":
		return []string{get("config")}, nil
	case "service":
		name := get("service")
		if name == "" {
			name = get("name")
		}
		return []string{name, get("action")}, nil
	case "install", "apk_install":
		if p := get("package"); p != "" {
			return []string{p}, nil
		}
		return []string{get("name")}, nil
	case "mqtt.configure":
		// Orden fijo: enabled host port user pass nodeId interval (#409).
		// TLS (#1764) appends tls and tlsInsecure only when the sender
		// includes them: an older NetPulse keeps sending the original seven
		// keys and still decodes into the same positional args.
		args := []string{get("enabled"), get("host"), get("port"), get("user"), get("pass"), get("nodeId"), get("interval")}
		if tls := get("tls"); tls != "" {
			args = append(args, tls, get("tlsInsecure"))
		}
		return args, nil
	default:
		// Generic: collect the object values in a stable key order.
		keys := []string{"config", "section", "option", "value", "service", "action"}
		var out []string
		for _, k := range keys {
			if v := get(k); v != "" {
				out = append(out, v)
			}
		}
		return out, nil
	}
}

// uciKeyFromObject builds config.section.option out of the object form.
//
// A part that is present but is not a string is an error rather than a blank:
// dropping it silently moves every part after it one place up, so a sender
// with a numeric section turned {network, 2, mtu} into "network.mtu", which
// Validate accepts and uci reads as a SECTION named mtu - a different write
// altogether, made quietly on behalf of a malformed request (#1334).
func uciKeyFromObject(m map[string]json.RawMessage) (string, error) {
	part := func(k string) (string, error) {
		v, ok := m[k]
		if !ok {
			return "", nil
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "", fmt.Errorf("%s must be a string, got %s", k, v)
		}
		return s, nil
	}
	key, err := part("config")
	if err != nil {
		return "", err
	}
	for _, k := range []string{"section", "option"} {
		s, err := part(k)
		if err != nil {
			return "", err
		}
		if s != "" {
			key += "." + s
		}
	}
	return key, nil
}

var (
	// UCI keys look like config.section.option. Sections may be named
	// ("ddns.netgrip") or indexed ("network.@device[0]", the form printed
	// by `uci show` for anonymous sections and accepted by the CLI).
	reUCIKey    = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.(@[a-zA-Z0-9_-]+\[\d+\]|[a-zA-Z0-9_@:-]+))+$`)
	reUCIConfig = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	reService   = regexp.MustCompile(`^[a-z0-9_-]+$`)
	rePkg       = regexp.MustCompile(`^[a-z0-9][a-z0-9+_.-]*$`)
	reBadChars  = regexp.MustCompile("[;\n\r`]")

	// reWifiText are the options whose text follows the 802.11 rules: any
	// printable character is valid in a passphrase or a network name, and for
	// an uplink somebody else chose it. Only a line break is refused there.
	// travelmate holds the name of the network the repeater connects to, so it
	// is the same name as the wireless one and was refused where the station
	// was accepted (#1738).
	reWifiText = regexp.MustCompile(`^(wireless\.[^.]+\.(key|ssid)|travelmate\.[^.]+\.ssid)$`)
	// reWifiTextList is the same text held as a list: usteer keeps the names
	// of the networks it steers in ssid_list, written one uci_add_list at a
	// time. No option of wireless is a list, which is why the exception
	// started with uci_set alone.
	reWifiTextList = regexp.MustCompile(`^usteer\.[^.]+\.ssid_list$`)
	reLineBreak    = regexp.MustCompile(`[\n\r]`)
)

var initdActions = map[string]bool{
	"enable": true, "disable": true, "start": true,
	"stop": true, "restart": true, "reload": true,
}

// Validate checks an op against the allowlist before it can run.
func Validate(op Op) error {
	switch op.Kind {
	case "uci_set":
		// Args: <config.section.option> <value>
		bad := reBadChars
		if len(op.Args) == 2 && reWifiText.MatchString(op.Args[0]) {
			bad = reLineBreak
		}
		return validateUCIValue(op, bad)
	case "uci_add_list", "uci_del_list":
		// Args: <config.section.option> <value>
		bad := reBadChars
		if len(op.Args) == 2 && reWifiTextList.MatchString(op.Args[0]) {
			bad = reLineBreak
		}
		return validateUCIValue(op, bad)
	case "uci_delete":
		if len(op.Args) != 1 || !reUCIKey.MatchString(op.Args[0]) {
			return fmt.Errorf("invalid uci_delete args: %v", op.Args)
		}
	case "uci_commit", "uci_revert":
		// uci_revert drops the staged (uncommitted) deltas of one config in
		// the CLI savedir, so a batch that failed halfway cannot leave its
		// earlier sets waiting for the next unrelated commit.
		if len(op.Args) != 1 || !reUCIConfig.MatchString(op.Args[0]) {
			return fmt.Errorf("invalid %s args: %v", op.Kind, op.Args)
		}
	case "uci_init":
		// Args: <config>. Creates an empty /etc/config/<config> so a named
		// section can be declared on a fresh router, where `uci set
		// <config>.<section>=<type>` fails with "Entry not found" (#840).
		// Never overwrites an existing file.
		if len(op.Args) != 1 || !reUCIConfig.MatchString(op.Args[0]) {
			return fmt.Errorf("invalid uci_init args: %v", op.Args)
		}
	case "pkg_add", "apk_upgrade":
		// Args: package names; apk on 25.12+, opkg on older releases.
		// NOTE: `apk add <pkg>` does NOT upgrade an installed package in
		// apk v3 (it keeps the installed version, verified on 25.12.5);
		// upgrades need `apk upgrade <pkg>`.
		if len(op.Args) == 0 {
			return fmt.Errorf("%s needs at least one package", op.Kind)
		}
		for _, pkg := range op.Args {
			if !rePkg.MatchString(pkg) {
				return fmt.Errorf("invalid package name: %q", pkg)
			}
		}
	case "pkg_del":
		// Args: package names to uninstall (apk del / opkg remove).
		if len(op.Args) == 0 {
			return fmt.Errorf("pkg_del needs at least one package")
		}
		for _, pkg := range op.Args {
			if !rePkg.MatchString(pkg) {
				return fmt.Errorf("invalid package name: %q", pkg)
			}
		}
	case "wifi_reload", "wifi_reconf":
		// Args: optional radio name (empty = all radios).
		if len(op.Args) > 1 || (len(op.Args) == 1 && !reService.MatchString(op.Args[0])) {
			return fmt.Errorf("invalid %s args: %v", op.Kind, op.Args)
		}
	case "wifi_bounce":
		// Args: radio name. Full down+up: a reload cannot resurrect a
		// hostapd that died (e.g. an unsupported channel), a bounce can.
		if len(op.Args) != 1 || !reService.MatchString(op.Args[0]) {
			return fmt.Errorf("invalid wifi_bounce args: %v", op.Args)
		}
	case "ifup", "ifdown":
		if len(op.Args) != 1 || !reService.MatchString(op.Args[0]) {
			return fmt.Errorf("invalid %s args: %v", op.Kind, op.Args)
		}
	case "ip_link":
		// Args: <iface> <up|down>
		if len(op.Args) != 2 || !reService.MatchString(op.Args[0]) || (op.Args[1] != "up" && op.Args[1] != "down") {
			return fmt.Errorf("invalid ip_link args: %v", op.Args)
		}
	case "initd":
		if len(op.Args) != 2 || !reService.MatchString(op.Args[0]) || !initdActions[op.Args[1]] {
			return fmt.Errorf("invalid initd args: %v", op.Args)
		}
	default:
		return fmt.Errorf("op kind not allowlisted: %q", op.Kind)
	}
	return nil
}

// validateUCIValue checks an op made of a key and a value. The value may be a
// password, so no error repeats it.
func validateUCIValue(op Op, bad *regexp.Regexp) error {
	if len(op.Args) != 2 {
		return fmt.Errorf("%s needs a key and a value, got %d args", op.Kind, len(op.Args))
	}
	if !reUCIKey.MatchString(op.Args[0]) {
		return fmt.Errorf("invalid %s key: %q", op.Kind, op.Args[0])
	}
	if bad.MatchString(op.Args[1]) {
		return fmt.Errorf("invalid %s value for %s: it has a character that is not allowed", op.Kind, op.Args[0])
	}
	return nil
}

// Run executes a validated op.
func Run(op Op) error {
	if err := Validate(op); err != nil {
		return err
	}
	// Every command runs under a deadline (#1046): a wedged uci, apk or init
	// script must not hold the request that triggered it, and must not keep
	// the process busy after its timeout kills it.
	ctx, cancel := context.WithTimeout(context.Background(), commandDeadline(op.Kind))
	defer cancel()
	var cmd *exec.Cmd
	switch op.Kind {
	case "uci_set":
		cmd = command(ctx, "uci", "set", op.Args[0]+"="+op.Args[1])
	case "uci_add_list":
		cmd = command(ctx, "uci", "add_list", op.Args[0]+"="+op.Args[1])
	case "uci_del_list":
		cmd = command(ctx, "uci", "del_list", op.Args[0]+"="+op.Args[1])
	case "uci_delete":
		cmd = command(ctx, "uci", "delete", op.Args[0])
	case "uci_commit":
		cmd = command(ctx, "uci", "commit", op.Args[0])
	case "uci_revert":
		cmd = command(ctx, "uci", "revert", op.Args[0])
	case "uci_init":
		path := filepath.Join(uciConfigDir, op.Args[0])
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if err := os.MkdirAll(uciConfigDir, 0o755); err != nil {
			return fmt.Errorf("uci_init %s: %w", op.Args[0], err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			return fmt.Errorf("uci_init %s: %w", op.Args[0], err)
		}
		return nil
	case "pkg_add":
		if _, err := exec.LookPath("apk"); err == nil {
			cmd = command(ctx, "apk", append([]string{"add"}, op.Args...)...)
		} else {
			// opkg needs the feed indexes in /var/opkg-lists; a freshly
			// flashed router has none and `opkg install` fails with
			// "Unknown package". Self-heal: refresh once when missing.
			if opkgListsMissingDir(opkgListsDir) {
				if out, err := command(ctx, "opkg", "update").CombinedOutput(); err != nil {
					return fmt.Errorf("pkg_add [opkg update]: %w (%s)", err, strings.TrimSpace(string(out)))
				}
			}
			cmd = command(ctx, "opkg", append([]string{"install"}, op.Args...)...)
		}
	case "pkg_del":
		if _, err := exec.LookPath("apk"); err == nil {
			cmd = command(ctx, "apk", append([]string{"del"}, op.Args...)...)
		} else {
			cmd = command(ctx, "opkg", append([]string{"remove"}, op.Args...)...)
		}
	case "apk_upgrade":
		cmd = command(ctx, "apk", append([]string{"upgrade"}, op.Args...)...)
	case "wifi_reload":
		cmd = command(ctx, "wifi", append([]string{"reload"}, op.Args...)...)
	case "wifi_reconf":
		cmd = command(ctx, "wifi", append([]string{"reconf"}, op.Args...)...)
	case "wifi_bounce":
		if out, err := command(ctx, "wifi", "down", op.Args[0]).CombinedOutput(); err != nil {
			return fmt.Errorf("wifi down %s: %w (%s)", op.Args[0], err, strings.TrimSpace(string(out)))
		}
		// Give netifd a moment to actually tear the radio down: an
		// immediate 'wifi up' after 'wifi down' races the teardown and
		// leaves the radio dark (verified on 25.12, #452). The wait honours
		// the op deadline like every other step of the op.
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return fmt.Errorf("wifi_bounce %s: %w", op.Args[0], ctx.Err())
		}
		cmd = command(ctx, "wifi", "up", op.Args[0])
	case "ifup", "ifdown":
		cmd = command(ctx, op.Kind, op.Args[0])
	case "ip_link":
		cmd = command(ctx, "ip", "link", "set", op.Args[0], op.Args[1])
	case "initd":
		cmd = command(ctx, filepath.Join(initdDir, op.Args[0]), op.Args[1])
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		// `uci delete` is not idempotent: deleting an option or section that
		// is already absent exits 1 with "Entry not found". Absence already
		// satisfies a delete, so treat it as success. Otherwise an idempotent
		// batch (e.g. clearing the unset `hidden` of a Wi-Fi interface) aborts
		// at that op and rolls back the whole edit.
		if op.Kind == "uci_delete" && uciEntryNotFound(out) {
			return nil
		}
		args := op.Args
		switch op.Kind {
		case "uci_set", "uci_add_list", "uci_del_list":
			args = args[:1] // the value may be a password
		}
		return fmt.Errorf("%s %v: %w (%s)", op.Kind, args, err, strings.TrimSpace(string(out)))
	}
	if op.Kind == "initd" && op.Args[0] == "firewall" {
		if reason := rejectedRuleset(out); reason != "" {
			return fmt.Errorf("initd %v: the firewall rules did not load: %s", op.Args, reason)
		}
	}
	return nil
}

// initdDir is where the init scripts live.
var initdDir = "/etc/init.d"

// reNftError is the first line of an nft error, which names where it is:
// "/dev/stdin:33:2-6: Error: syntax error, unexpected chain".
var reNftError = regexp.MustCompile(`(?m)^\S+:\d+:\d+(?:-\d+)?: Error: .*$`)

// rejectedRuleset returns what nft said when it refused the rules of fw4, or
// "". `fw4 reload` exits 0 in that case: its status is that of the step after
// the load. nft loads all or nothing, so the previous rules are still there
// and the change was not applied (#1677).
func rejectedRuleset(out []byte) string {
	return string(reNftError.Find(out))
}

// Command deadlines (#1046). Package operations talk to the network and write
// flash, so they get minutes; wireless and interface changes restart daemons,
// so they get a minute or two; uci and ip are local and fast. A map so tests
// can shorten a deadline without waiting.
var kindDeadlines = map[string]time.Duration{
	"pkg_add":     5 * time.Minute,
	"pkg_del":     5 * time.Minute,
	"apk_upgrade": 10 * time.Minute,
	"wifi_reload": 90 * time.Second,
	"wifi_reconf": 90 * time.Second,
	"wifi_bounce": 90 * time.Second,
	"ifup":        60 * time.Second,
	"ifdown":      60 * time.Second,
	"initd":       60 * time.Second,
}

const defaultCommandTimeout = 15 * time.Second

func commandDeadline(kind string) time.Duration {
	if d, ok := kindDeadlines[kind]; ok {
		return d
	}
	return defaultCommandTimeout
}

// command builds a command bound to ctx. WaitDelay makes Wait return even when
// a child left a pipe open, which is what keeps a killed script from parking
// the goroutine forever.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// uciEntryNotFound reports whether uci printed its "Entry not found" error,
// which it emits when the target of a delete does not exist.
func uciEntryNotFound(out []byte) bool {
	return strings.Contains(string(out), "Entry not found")
}

// opkgListsDir is where opkg caches the feed indexes.
const opkgListsDir = "/var/opkg-lists"

// opkgListsMissingDir reports whether dir holds no feed indexes, meaning
// `opkg install` would fail with "Unknown package" until `opkg update` runs.
// A missing dir counts as missing lists.
func opkgListsMissingDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) == 0
}

// Apply runs ops in order; on failure it runs rollbackOps (best effort,
// reverse order) and reports the original error.
//
// The whole batch is validated before the first op runs: an invalid op in
// the middle used to be detected only when reached, after the earlier
// uci sets were already staged.
//
// On failure, the staged deltas of every config the batch wrote are
// reverted before the rollback ops run. Without that, a set that ran
// before the failing op stayed in the uci savedir and travelled along
// with the next commit of that config — including the commit inside
// Restore, which turned "rollback" into "apply half of the change".
func Apply(ops []Op, rollbackOps []Op) error {
	for i, op := range ops {
		if err := Validate(op); err != nil {
			return fmt.Errorf("op %d (%s) rejected, nothing applied: %w", i, op.Kind, err)
		}
	}
	defer markApplying(stagedConfigs(ops))()
	for i, op := range ops {
		if err := Run(op); err != nil {
			revertErr := RevertStaged(stagedConfigs(ops[:i+1])...)
			var rbErrs []error
			for j := len(rollbackOps) - 1; j >= 0; j-- {
				if rbErr := Run(rollbackOps[j]); rbErr != nil {
					rbErrs = append(rbErrs, rbErr)
				}
			}
			out := fmt.Errorf("op %d (%s) failed, rollback attempted: %w", i, op.Kind, err)
			if revertErr != nil || len(rbErrs) > 0 {
				// Keep the original error first (errors.Is still finds it)
				// and say that the rollback itself was incomplete.
				return errors.Join(out, fmt.Errorf("rollback incomplete: %w", errors.Join(append([]error{revertErr}, rbErrs...)...)))
			}
			return out
		}
	}
	return nil
}

// applyMarkerDir holds one file per batch in progress. It is in RAM, like the
// uci staging area, so a reboot clears both. A var so tests can move it.
var applyMarkerDir = "/tmp"

const applyMarkerPrefix = "netgrip-apply-"

// markApplying records that a batch is staging changes in these configs, and
// returns the function that clears the record.
func markApplying(configs []string) func() {
	if len(configs) == 0 {
		return func() {}
	}
	f, err := os.CreateTemp(applyMarkerDir, applyMarkerPrefix)
	if err != nil {
		return func() {}
	}
	_, _ = f.WriteString(strings.Join(configs, " "))
	_ = f.Close()
	return func() { _ = os.Remove(f.Name()) }
}

// DropInterrupted discards what a batch left staged when the process died in
// the middle of it, and returns the configs it touched. The next commit of
// one of them, for any reason, would write half a change: with VLANs that is
// enough to take the LAN down (#956). Call it once at startup.
func DropInterrupted() []string {
	markers, _ := filepath.Glob(filepath.Join(applyMarkerDir, applyMarkerPrefix+"*"))
	var dropped []string
	for _, m := range markers {
		data, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		for _, c := range strings.Fields(string(data)) {
			if !slices.Contains(dropped, c) && RevertStaged(c) == nil {
				dropped = append(dropped, c)
			}
		}
		_ = os.Remove(m)
	}
	return dropped
}

// stagedConfigs lists, once each and in order, the configs that the uci ops
// of a batch write to.
func stagedConfigs(ops []Op) []string {
	seen := map[string]bool{}
	var out []string
	for _, op := range ops {
		switch op.Kind {
		case "uci_set", "uci_add_list", "uci_del_list", "uci_delete":
		default:
			continue
		}
		if len(op.Args) == 0 {
			continue
		}
		config, _, _ := strings.Cut(op.Args[0], ".")
		if config != "" && !seen[config] {
			seen[config] = true
			out = append(out, config)
		}
	}
	return out
}

// RevertStaged drops the uncommitted deltas of the given configs. Reverting
// a config with nothing staged is a no-op for uci, so this is safe to call
// after a commit already went through.
func RevertStaged(configs ...string) error {
	var errs []error
	for _, c := range configs {
		if err := Run(Op{Kind: "uci_revert", Args: []string{c}}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Snapshot exports a UCI config for later restore.
func Snapshot(config string) (string, error) {
	if !reUCIConfig.MatchString(config) {
		return "", fmt.Errorf("invalid config name: %q", config)
	}
	out, err := execx.Output(execx.Probe, "uci", "export", config)
	if err != nil {
		return "", fmt.Errorf("uci export %s: %w", config, err)
	}
	return string(out), nil
}

// ErrStagedNotDropped marks a Restore that did put the config back but could
// not drop its staged changes first, so a caller that reports each config can
// tell it from a config that was not restored.
var ErrStagedNotDropped = errors.New("staged changes could not be dropped first")

// Restore imports a previously exported UCI config and commits it.
// Note: `uci import <config>` reads from stdin and REPLACES the package
// (merge only happens with the -m flag). The -f global option means
// "use <file> as input", NOT "full package": `uci import -f network`
// is invalid and made restores silently fail (verified on 25.12.5).
//
// Staged deltas are reverted first. `uci import` replaces the package but
// does not clear the savedir; the plain `uci commit` below merges whatever
// is still staged for this config on top of the restored file. A rollback
// after a batch that failed halfway would then re-apply the half that ran.
// A revert failure is reported but does not stop the restore: putting the
// committed file back is still the better outcome. That error wraps
// ErrStagedNotDropped, the only one Restore returns after restoring.
func Restore(config, content string) error {
	if !reUCIConfig.MatchString(config) {
		return fmt.Errorf("invalid config name: %q", config)
	}
	revertErr := RevertStaged(config)
	if out, err := execx.Stdin(execx.Action, content, "uci", "import", config); err != nil {
		return fmt.Errorf("uci import %s: %w (%s)", config, err, strings.TrimSpace(string(out)))
	}
	if err := Run(Op{Kind: "uci_commit", Args: []string{config}}); err != nil {
		return err
	}
	if revertErr != nil {
		return fmt.Errorf("restore %s applied, but %w: %w", config, ErrStagedNotDropped, revertErr)
	}
	return nil
}

// uciConfigDir is where UCI keeps its packages; a var so tests can point it
// elsewhere instead of writing to /etc/config.
var uciConfigDir = "/etc/config"

// rcdDir holds the boot symlinks; a var so tests can point it elsewhere.
var rcdDir = "/etc/rc.d"

var reBootLink = regexp.MustCompile(`^S\d+(.+)$`)

// ServiceEnabled reports whether an init.d service is enabled.
//
// Asking the init script costs about 160 ms, because `enabled` sources
// OpenWrt's whole init framework before answering — and all it does then is
// test for the service's boot symlink. Reading the directory instead gives
// the same answer for nothing, which matters because this sits on polled
// paths: two of these calls were most of the cost of listing the clients,
// every three seconds.
//
// Falls back to the init script when there is no such directory, so this
// still answers correctly off OpenWrt.
func ServiceEnabled(name string) bool {
	if !reService.MatchString(name) {
		return false
	}
	entries, err := os.ReadDir(rcdDir)
	if err != nil {
		_, err := execx.Combined(execx.Probe, "/etc/init.d/"+name, "enabled")
		return err == nil
	}
	for _, e := range entries {
		if m := reBootLink.FindStringSubmatch(e.Name()); m != nil && m[1] == name {
			return true
		}
	}
	return false
}

// ServiceRunning reports whether an init.d service is running.
func ServiceRunning(name string) bool {
	if !reService.MatchString(name) {
		return false
	}
	_, err := execx.Combined(execx.Probe, "/etc/init.d/"+name, "running")
	return err == nil
}
