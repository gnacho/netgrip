package modules

import (
	"sort"
	"strings"
)

// UCI changes staged by another session (LuCI, a shell, another admin) and
// not committed yet. NetGrip commits the config it writes, so a pending
// option here belongs to someone else and would travel along the next commit
// of that same config without anybody noticing.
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

// ProbeUCIChanges parses `uci changes` and resolves the committed value of a
// bounded number of entries, so the panel can show before and after instead
// of a bare list.
func ProbeUCIChanges() UCIChangesProbe {
	out, err := uciExec("changes")
	if err != nil {
		return UCIChangesProbe{
			Changes:   []UCIChange{},
			Configs:   []string{},
			ReadError: err.Error(),
		}
	}
	changes := parseUCIChanges(string(out))
	truncated := false
	if len(changes) > uciChangesLimit {
		changes = changes[:uciChangesLimit]
		truncated = true
	}
	fillCurrentValues(changes)
	sortUCIChanges(changes)
	return UCIChangesProbe{
		Changes:   changes,
		Configs:   uciChangeConfigs(changes),
		Truncated: truncated,
	}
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
	dot := strings.Index(line, ".")
	if dot <= 0 {
		return UCIChange{}, false
	}
	c.Config = line[:dot]
	rest := line[dot+1:]
	if rest == "" {
		return UCIChange{}, false
	}
	// Anonymous sections reach this point as @type[index], dots only separate
	// the option, and section names never contain one.
	if sep := strings.LastIndex(rest, "."); sep > 0 {
		c.Section = rest[:sep]
		c.Option = rest[sep+1:]
	} else if sep == 0 {
		return UCIChange{}, false
	} else {
		c.Section = rest
	}
	if c.Section == "" {
		return UCIChange{}, false
	}
	return c, true
}

// trimUCILiteral strips the single quotes uci prints around values and undoes
// the '\'' escape it uses for an embedded quote.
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
		if c.Option == "" || c.Action == "add" || c.Action == "remove" {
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
