package ci

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The landing ships two local @font-face files and nothing else: a family it
// does not load falls back to whatever the visitor has installed, so the same
// label renders differently on every computer. Three buttons named Inter,
// which the page never declared (#1817).
var (
	reCSSComment    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reCSSFontFace   = regexp.MustCompile(`(?s)@font-face\s*\{[^}]*\}`)
	reCSSFontFamily = regexp.MustCompile(`font-family\s*:\s*([^;}]+)`)
	reCSSFont       = regexp.MustCompile(`(?:^|[;{\s])font\s*:\s*([^;}]+)`)
	reQuotedFamily  = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
)

var genericCSSFamilies = map[string]bool{
	"system-ui": true, "-apple-system": true, "sans-serif": true, "serif": true,
	"monospace": true, "ui-monospace": true, "cursive": true, "fantasy": true,
	"inherit": true, "initial": true, "unset": true, "revert": true,
}

// cssFamilies returns the first family of each comma-separated part of a font
// value. In a `font:` shorthand the size and weight come before it, so the
// family is the quoted string when there is one and the last word otherwise.
func cssFamilies(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if m := reQuotedFamily.FindStringSubmatch(part); m != nil {
			out = append(out, m[1]+m[2])
			continue
		}
		fields := strings.Fields(part)
		if len(fields) > 0 {
			out = append(out, strings.Trim(fields[len(fields)-1], `"'`))
		}
	}
	return out
}

func TestLandingStylesOnlyUseDeclaredFonts(t *testing.T) {
	raw, err := os.ReadFile("../landing/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	css := reCSSComment.ReplaceAllString(string(raw), "")

	declared := map[string]bool{}
	for _, block := range reCSSFontFace.FindAllString(css, -1) {
		if m := reCSSFontFamily.FindStringSubmatch(block); m != nil {
			declared[strings.Trim(strings.TrimSpace(m[1]), `"'`)] = true
		}
	}
	if len(declared) == 0 {
		t.Fatal("no @font-face family found: the test cannot see the declared fonts")
	}

	check := func(what, value string) {
		for _, family := range cssFamilies(value) {
			if family == "" || genericCSSFamilies[family] || declared[family] {
				continue
			}
			t.Errorf("%s names %q, which no @font-face declares (declared: %v)", what, family, declared)
		}
	}
	for _, m := range reCSSFontFamily.FindAllStringSubmatch(css, -1) {
		check("font-family", m[1])
	}
	for _, m := range reCSSFont.FindAllStringSubmatch(css, -1) {
		check("font shorthand", m[1])
	}
}
