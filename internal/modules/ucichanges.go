package modules

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// UCI changes staged by another session (LuCI, a shell, another admin) and
// not committed yet. NetGrip commits the config it writes, so a pending
// option here belongs to someone else and would travel along the next commit
// of that same config without anybody noticing.
//
// There are two places to look, which is the whole of #1331. `uci changes`
// reads the CLI savedir, /tmp/.uci, and nothing else, while a web session
// stages into its own directory under /var/run/rpcd - so the banner used to
// name LuCI as a possible author of changes it could not have seen. Measured
// on OpenWrt 25.12.5: a change staged through an rpcd session lands in
// /var/run/rpcd/uci-<sid>/<config> as `network.lan.mtu='1400'`, the same text
// `uci changes` prints, and the CLI reports nothing at all.
//
// The probe is read only: listing is useful, reverting someone else's staged
// work is not ours to do from a status banner.

// UCIChange is one option with a pending change.
type UCIChange struct {
	Config  string `json:"config"`
	Section string `json:"section,omitempty"`
	Option  string `json:"option,omitempty"`
	// Action is the verb the pending change implies.
	Action string `json:"action" tsenum:"set|delete|add|remove"`
	// Staged is the value the other session wrote. Empty on delete.
	Staged string `json:"staged,omitempty"`
	// Current is the committed value the option holds right now. Empty when
	// the option does not exist yet or the lookup was skipped.
	Current string `json:"current,omitempty"`
	// Source says where the change is staged, because the two places behave
	// differently: a CLI delta travels along NetGrip's next commit of that
	// config, while a web session's one does not until that session applies
	// it.
	Source string `json:"source,omitempty" tsenum:"cli|session"`
	// SectionType is the UCI section type (e.g. "interface", "wifi-iface",
	// "redirect"), used to turn a raw key like network.lan.ipaddr into a
	// readable label ("Network interface: IP address") instead of the key
	// itself (#1224). Empty when the lookup was skipped or failed.
	SectionType string `json:"section_type,omitempty"`
	// Secret marks a change whose value is a credential. The change still
	// travels - that the Wi-Fi key is about to change is exactly what the
	// banner is for - but Staged and Current are left empty and the panel
	// says the value is hidden (#1397).
	Secret bool `json:"secret,omitempty"`
}

// secretOption says whether an option's value is a credential. Redacting one
// that is not costs a hidden value in a banner; printing one that is cannot be
// taken back, so the doubtful cases go here.
//
// The exclusions are the options that name or pair with a secret without being
// one: a public key is meant to be read, and a path is a path.
func secretOption(option string) bool {
	o := strings.ToLower(option)
	switch o {
	case "public_key", "pubkey", "key_path", "keyfile", "key_file", "secret_file":
		return false
	}
	for _, needle := range []string{"password", "passwd", "passphrase", "secret", "token", "psk", "key"} {
		if strings.Contains(o, needle) {
			return true
		}
	}
	return false
}

// redactSecrets empties the credentials before anything else looks at the
// list. It runs on the parsed changes, so fillCurrentValues never even asks
// uci for a value it would have to throw away: a value that is never read
// cannot be leaked by the next person to touch this file.
func redactSecrets(changes []UCIChange) {
	for i := range changes {
		c := &changes[i]
		if c.Option == "" || !secretOption(c.Option) {
			continue
		}
		c.Secret = true
		c.Staged = ""
		c.Current = ""
	}
}

// UCIChangesProbe is what GET /api/uci/changes returns.
type UCIChangesProbe struct {
	Changes []UCIChange `json:"changes"`
	// Configs lists the affected config files once each, for the banner text.
	Configs []string `json:"configs"`
	// Truncated is set when uci reported more changes than the probe returns.
	Truncated bool `json:"truncated,omitempty"`
	// ReadError explains a failed `uci changes`, so an empty list is not
	// confused with "nothing pending".
	ReadError string `json:"read_error,omitempty"`
}

// Budgets: the list is capped so a pathological session cannot flood the
// panel, and the value lookups are capped because each one forks uci.
const (
	uciChangesLimit       = 100
	uciChangesValueLookup = 30
)

// rpcdSavedirs is where web sessions stage their changes, one directory per
// session. A var so tests can point it at a temp dir.
var rpcdSavedirs = "/var/run/rpcd"

// ProbeUCIChanges parses `uci changes` and resolves the committed value of a
// bounded number of entries, so the panel can show before and after instead
// of a bare list.
func ProbeUCIChanges() UCIChangesProbe {
	out, err := uciExec("changes")
	if err != nil {
		// A failed `uci changes` says nothing about the sessions, so those
		// are still worth reporting rather than hiding behind the error.
		staged := sessionStagedChanges()
		redactSecrets(staged)
		fillCurrentValues(staged)
		fillSectionTypes(staged)
		sortUCIChanges(staged)
		if staged == nil {
			staged = []UCIChange{}
		}
		return UCIChangesProbe{
			Changes:   staged,
			Configs:   uciChangeConfigs(staged),
			ReadError: err.Error(),
		}
	}
	changes := parseUCIChanges(string(out))
	for i := range changes {
		changes[i].Source = "cli"
	}
	changes = append(changes, sessionStagedChanges()...)
	truncated := false
	if len(changes) > uciChangesLimit {
		changes = changes[:uciChangesLimit]
		truncated = true
	}
	redactSecrets(changes)
	fillCurrentValues(changes)
	fillSectionTypes(changes)
	sortUCIChanges(changes)
	return UCIChangesProbe{
		Changes:   changes,
		Configs:   uciChangeConfigs(changes),
		Truncated: truncated,
	}
}

// sessionStagedChanges reads what web sessions have staged and the CLI
// cannot see. Each session has a directory named after its id, holding one
// file per config, in the same format `uci changes` prints.
//
// A device without a web interface simply has no such directories, and that
// is not an error: the walk finds nothing and the banner is unchanged.
func sessionStagedChanges() []UCIChange {
	entries, err := os.ReadDir(rpcdSavedirs)
	if err != nil {
		return nil
	}
	var out []UCIChange
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "uci-") {
			continue
		}
		dir := filepath.Join(rpcdSavedirs, e.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				continue
			}
			for _, c := range parseUCIChanges(string(data)) {
				// The file is named after the config, and a delta line always
				// carries it too; the name wins when a line somehow does not.
				if c.Config == "" {
					c.Config = f.Name()
				}
				c.Source = "session"
				out = append(out, c)
				if len(out) > uciChangesLimit {
					return out
				}
			}
		}
	}
	return out
}

// parseUCIChanges reads the one-change-per-line output of `uci changes`.
// Accepted forms, all of them emitted by uci itself:
//
//	network.lan.ipaddr='192.168.1.10'
//	-network.lan.dns
//	network.lan.dns+='1.1.1.1'
//	dhcp.@host[0].name='portatil'
func parseUCIChanges(out string) []UCIChange {
	changes := []UCIChange{}
	for _, line := range strings.Split(out, "\n") {
		if c, ok := parseUCIChangeLine(line); ok {
			changes = append(changes, c)
		}
	}
	return changes
}

func parseUCIChangeLine(raw string) (UCIChange, bool) {
	line := strings.TrimSpace(raw)
	if line == "" || strings.HasPrefix(line, "uci:") {
		return UCIChange{}, false
	}
	c := UCIChange{Action: "set"}
	if strings.HasPrefix(line, "-") {
		c.Action = "delete"
		line = strings.TrimPrefix(line, "-")
	}
	if i := strings.Index(line, "="); i > 0 {
		c.Staged = trimUCILiteral(line[i+1:])
		line = line[:i]
		if strings.HasSuffix(line, "+") {
			c.Action = "add"
			line = strings.TrimSuffix(line, "+")
		} else if strings.HasSuffix(line, "-") {
			c.Action = "remove"
			line = strings.TrimSuffix(line, "-")
		}
	}
	config, section, option, ok := splitUCIKey(line)
	if !ok {
		return UCIChange{}, false
	}
	c.Config, c.Section, c.Option = config, section, option
	return c, true
}

// splitUCIKey breaks config.section.option, with the option optional. Both the
// `uci changes` reader and the plan builder go through here so a key means the
// same thing coming from either direction.
func splitUCIKey(key string) (config, section, option string, ok bool) {
	dot := strings.Index(key, ".")
	if dot <= 0 {
		return "", "", "", false
	}
	config = key[:dot]
	rest := key[dot+1:]
	if rest == "" {
		return "", "", "", false
	}
	// Anonymous sections reach this point as @type[index], dots only separate
	// the option, and section names never contain one.
	if sep := strings.LastIndex(rest, "."); sep > 0 {
		section, option = rest[:sep], rest[sep+1:]
	} else if sep == 0 {
		return "", "", "", false
	} else {
		section = rest
	}
	if section == "" {
		return "", "", "", false
	}
	return config, section, option, true
}

// WANPlan is what POST /api/wan/plan returns: the writes a save would make,
// and the services it would reload to make them count.
type WANPlan struct {
	Changes []UCIChange `json:"changes"`
	// Reloads are the services the apply would restart, which is the part a
	// list of option writes does not show and the part that drops the link.
	Reloads []string `json:"reloads"`
}

// planFromOps turns the ops a module would run into the vocabulary the
// pending-changes dialog already speaks, so a preview reads like the banner
// and not like a second invention of the same idea.
//
// A commit is not a change - it is what makes the writes above it count - and
// an op this does not recognise is dropped rather than guessed at: a preview
// that invents an entry is worse than one that is short, because the user
// checks it against what they typed.
func planFromOps(ops []executor.Op) WANPlan {
	plan := WANPlan{Changes: []UCIChange{}, Reloads: []string{}}
	seenReload := map[string]bool{}
	for _, op := range ops {
		if op.Kind == "initd" {
			if len(op.Args) > 0 && !seenReload[op.Args[0]] {
				seenReload[op.Args[0]] = true
				plan.Reloads = append(plan.Reloads, op.Args[0])
			}
			continue
		}
		action := map[string]string{
			"uci_set": "set", "uci_delete": "delete",
			"uci_add_list": "add", "uci_del_list": "remove",
		}[op.Kind]
		if action == "" || len(op.Args) == 0 {
			continue
		}
		config, section, option, ok := splitUCIKey(op.Args[0])
		if !ok {
			continue
		}
		c := UCIChange{Config: config, Section: section, Option: option, Action: action}
		if len(op.Args) > 1 {
			c.Staged = op.Args[1]
		}
		plan.Changes = append(plan.Changes, c)
	}
	redactSecrets(plan.Changes)
	fillCurrentValues(plan.Changes)
	fillSectionTypes(plan.Changes)
	sortUCIChanges(plan.Changes)
	return plan
}

// trimUCILiteral strips the single quotes uci prints around values and undoes
// the '\” escape it uses for an embedded quote.
func trimUCILiteral(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		v = v[1 : len(v)-1]
	}
	return strings.ReplaceAll(v, `'\''`, `'`)
}

// fillCurrentValues reads the committed value of the options that report a
// pending write or delete, so the panel shows what would change. Lists (add
// and remove) are skipped: `uci get` returns one element and would lie.
func fillCurrentValues(changes []UCIChange) {
	lookups := 0
	for i := range changes {
		if lookups >= uciChangesValueLookup {
			return
		}
		c := &changes[i]
		if c.Option == "" || c.Action == "add" || c.Action == "remove" || c.Secret {
			continue
		}
		lookups++
		out, err := uciExec("-q", "get", c.Config+"."+c.Section+"."+c.Option)
		if err != nil {
			continue
		}
		c.Current = strings.TrimRight(string(out), "\r\n")
	}
}

// fillSectionTypes resolves the UCI section type of each change, so the
// panel can turn "network.lan.ipaddr" into "Network interface: IP address"
// instead of the raw key.
//
// Two sources, no extra lookup needed for either: a brand new anonymous
// section reaches here as "@host[0]" (the type is already in the name), and
// a brand new named section is reported by `uci changes` as
// "config.section=type" (Option is empty, Staged holds the type). Only an
// existing named section with a changed option needs an actual `uci get`,
// and that result is cached per config.section so editing three options of
// the same wifi-iface costs one lookup, not three.
func fillSectionTypes(changes []UCIChange) {
	cache := map[string]string{}
	lookups := 0
	for i := range changes {
		c := &changes[i]
		if strings.HasPrefix(c.Section, "@") {
			if end := strings.Index(c.Section, "["); end > 1 {
				c.SectionType = c.Section[1:end]
			}
			continue
		}
		if c.Option == "" && c.Staged != "" {
			// New named section: "network.wwan2=interface".
			c.SectionType = c.Staged
			cache[c.Config+"."+c.Section] = c.Staged
			continue
		}
		key := c.Config + "." + c.Section
		if t, ok := cache[key]; ok {
			c.SectionType = t
			continue
		}
		if lookups >= uciChangesValueLookup {
			continue
		}
		lookups++
		// Cache the result even on failure: the point of caching by section
		// is to pay for one `uci get` per section, not one per changed
		// option in it, and a failed lookup is just as repeatable as a
		// successful one.
		t := ""
		if out, err := uciExec("-q", "get", key); err == nil {
			t = strings.TrimRight(string(out), "\r\n")
		}
		cache[key] = t
		c.SectionType = t
	}
}

func sortUCIChanges(changes []UCIChange) {
	sort.SliceStable(changes, func(i, j int) bool {
		a, b := changes[i], changes[j]
		if a.Config != b.Config {
			return a.Config < b.Config
		}
		if a.Section != b.Section {
			return a.Section < b.Section
		}
		return a.Option < b.Option
	})
}

func uciChangeConfigs(changes []UCIChange) []string {
	seen := map[string]bool{}
	configs := []string{}
	for _, c := range changes {
		if seen[c.Config] {
			continue
		}
		seen[c.Config] = true
		configs = append(configs, c.Config)
	}
	sort.Strings(configs)
	return configs
}
