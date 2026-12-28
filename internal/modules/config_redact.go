package modules

import (
	"regexp"
	"strings"
)

// What a config diff and a drift report say about a secret: that it changed,
// never its value. The snapshots on disk keep the real text, because a restore
// needs it; the copy is made on the way out.

const (
	hiddenValue   = "(hidden)"
	hiddenChanged = "(hidden, changed)"
)

var (
	// "option name value" and "list name value", as `uci export` prints them.
	reUCIValueLine = regexp.MustCompile(`^(\s*(?:option|list)\s+(\S+)\s+)(\S.*)$`)
	reUCIHeadLine  = regexp.MustCompile(`^\s*(?:package|config)\s`)

	// Values that are a credential whatever the option is called.
	reHexSecret    = regexp.MustCompile(`^[0-9a-fA-F-]{32,}$`)
	reBase64Key    = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=$`)
	reTokenSecret  = regexp.MustCompile(`^[A-Za-z0-9+_=-][A-Za-z0-9+/_=-]{19,}$`)
	reURLUserinfo  = regexp.MustCompile(`://(?:[^/\s?#]*|[^/\s]*:\S*)@`)
	reHostUserinfo = regexp.MustCompile(`^[^:@/\s]+:\S+@`)
	reURLHost      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/\s?#']+`)
	reNamedValue   = regexp.MustCompile(`([A-Za-z0-9_-]+)=`)
)

// RedactConfigDiffs returns diffs with the secret values hidden. A value that
// is not the same on the other side says so in After.
func RedactConfigDiffs(diffs []ConfigDiff) []ConfigDiff {
	if diffs == nil {
		return nil
	}
	out := make([]ConfigDiff, len(diffs))
	for i, d := range diffs {
		before, after := uciStatements(d.Before), uciStatements(d.After)
		// Counted per section, so a section added or removed above does not
		// make the ones below look changed.
		left := map[uciStatement]int{}
		for _, st := range before {
			left[st]++
		}
		var b, a strings.Builder
		for _, st := range before {
			b.WriteString(redactUCIStatement(st.text, hiddenValue))
		}
		for _, st := range after {
			marker := hiddenChanged
			if left[st] > 0 {
				left[st]--
				marker = hiddenValue
			}
			a.WriteString(redactUCIStatement(st.text, marker))
		}
		out[i] = ConfigDiff{Config: d.Config, Before: b.String(), After: a.String()}
	}
	return out
}

// Redacted returns a copy of the probe with the secret values hidden.
func (p DriftProbe) Redacted() DriftProbe {
	p.Configs = redactDriftConfigs(p.Configs)
	return p
}

func redactDriftConfigs(configs []DriftConfig) []DriftConfig {
	out := make([]DriftConfig, len(configs))
	for i, c := range configs {
		lines := make([]DriftLine, len(c.Lines))
		for j, l := range c.Lines {
			marker := hiddenValue
			if l.Kind == "added" {
				marker = hiddenChanged
			}
			lines[j] = DriftLine{Kind: l.Kind, Text: redactUCIStatement(l.Text, marker), Section: l.Section}
		}
		out[i] = DriftConfig{Config: c.Config, Lines: lines, OrderChanged: c.OrderChanged}
	}
	return out
}

// uciStatement is one statement of an export with the section it belongs to.
// The text usually is one line, more when a quoted value spans several.
type uciStatement struct {
	section, text string
}

// uciStatements splits an export. Joining the texts gives it back.
func uciStatements(export string) []uciStatement {
	var out []uciStatement
	section, text, open := "", "", false
	add := func() {
		if reUCIHeadLine.MatchString(text) {
			section = strings.TrimSpace(text)
		}
		out = append(out, uciStatement{section, text})
		text = ""
	}
	for _, line := range strings.SplitAfter(export, "\n") {
		text += line
		if open = uciQuoteOpen(line, open); !open {
			add()
		}
	}
	if text != "" {
		add()
	}
	return out
}

// uciQuoteOpen says whether a single quote is still open after line. For an
// embedded quote uci closes the value, escapes the quote and opens it again,
// so a backslash only escapes outside.
func uciQuoteOpen(line string, open bool) bool {
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\'':
			open = !open
		case line[i] == '\\' && !open:
			i++
		}
	}
	return open
}

// redactUCIStatement hides the value of a statement when it is a secret.
//
// What cannot be read as a statement is hidden whole, and so is a value of
// several lines: the drift compares line by line, so the middle of a key can
// reach here with no option name next to it.
func redactUCIStatement(text, marker string) string {
	body := strings.TrimRight(text, "\r\n")
	end := text[len(body):]
	multiline := strings.Contains(body, "\n") || uciQuoteOpen(body, false)
	if strings.TrimSpace(body) == "" || !multiline && reUCIHeadLine.MatchString(body) {
		return text
	}
	first, _, _ := strings.Cut(body, "\n")
	m := reUCIValueLine.FindStringSubmatch(first)
	if m == nil {
		return marker + end
	}
	value := trimUCILiteral(m[3])
	if !multiline && !secretUCIValue(m[2], value) {
		return text
	}
	if host := reURLHost.FindString(value); host != "" && !multiline && !secretOption(m[2]) &&
		!looksSecret(host) && !reURLUserinfo.MatchString(value) {
		// Which provider it is can stay. All the rest goes, not only the part
		// that gave it away: a token may have a slash in it.
		marker = host + "/" + marker
	}
	return m[1] + "'" + marker + "'" + end
}

func secretUCIValue(option, value string) bool {
	switch strings.ToLower(value) {
	case "0", "1", "on", "off", "yes", "no", "true", "false":
		// PasswordAuth and the like: a switch, not a credential.
		return false
	}
	if secretOption(option) {
		return true
	}
	return !publicOption(option) && !labelOption(option) && looksSecret(value)
}

// labelOption names the options people fill in with a label. A long one looks
// like a random string ('Allow-ICMPv6-Forward' is in the default firewall),
// and it is what tells which rule or device a change is about.
func labelOption(option string) bool {
	switch strings.ToLower(option) {
	case "name", "ssid", "hostname", "description":
		return true
	}
	return false
}

// looksSecret recognises a credential by its shape, for the options whose
// name says nothing: a long hex or random string, a PEM block, a user and
// password inside an address, or a "token=..." parameter.
func looksSecret(value string) bool {
	if strings.Contains(value, "-----BEGIN") || reURLUserinfo.MatchString(value) || reHostUserinfo.MatchString(value) {
		return true
	}
	for _, m := range reNamedValue.FindAllStringSubmatch(value, -1) {
		if secretOption(m[1]) {
			return true
		}
	}
	const separators = " \t,;\""
	words := strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(separators, r) })
	if strings.Contains(value, "://") {
		// An address is a single word: look at its parts as well. Only there,
		// or the paths of files and devices would start to look like tokens.
		words = append(words, strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(separators+"/?&=#", r) })...)
	}
	for _, word := range words {
		if reHexSecret.MatchString(word) || reBase64Key.MatchString(word) {
			return true
		}
		if reTokenSecret.MatchString(word) && strings.ContainsAny(word, "0123456789") &&
			strings.ToLower(word) != word && strings.ToUpper(word) != word {
			return true
		}
	}
	return false
}

// SetSnapshotDirForTest points the snapshots at dir for a test and returns
// the restore function.
func SetSnapshotDirForTest(dir string) func() {
	old := snapshotDir
	snapshotDir = dir
	return func() { snapshotDir = old }
}
