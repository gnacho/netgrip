package modules

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// Country blocking (#1105). banIP can drop traffic by country code when the
// `country` feed is enabled; the panel exposed the feed list but not the
// codes, so blocking a country meant editing UCI by hand.
//
// Codes are ISO 3166-1 alpha-2, upper case. Anything else is refused instead
// of being written to banIP and silently ignored there.
var reCountryCode = regexp.MustCompile(`^[A-Z]{2}$`)

// normalizeBanipCountries uppercases, trims, dedupes and sorts the codes, and
// reports the first one that is not a country code.
func normalizeBanipCountries(codes []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, code := range codes {
		code = strings.ToUpper(strings.TrimSpace(code))
		if code == "" {
			continue
		}
		if !reCountryCode.MatchString(code) {
			return nil, fmt.Errorf("invalid country code %q (two letters, e.g. RU)", code)
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	sort.Strings(out)
	return out, nil
}

// banipCountryOps rewrites the ban_country list and reloads banIP. The list is
// replaced wholesale: adding and removing individual entries leaves a stale
// option behind when the last code is removed.
func banipCountryOps(codes []string) []executor.Op {
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"banip.global.ban_country"}},
	}
	for _, code := range codes {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"banip.global.ban_country", code}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"banip"}},
		executor.Op{Kind: "initd", Args: []string{"banip", "reload"}},
	)
	return ops
}

// SetBanipCountries replaces the blocked country list and reloads banIP. The
// apply keeps the snapshot and rollback every other banIP write has.
func SetBanipCountries(codes []string) (*BanipProbe, bool, error) {
	if !banipInstalled() {
		return ProbeBanIP(), false, fmt.Errorf("banip is not installed")
	}
	normalized, err := normalizeBanipCountries(codes)
	if err != nil {
		return ProbeBanIP(), false, err
	}
	if err := executor.Apply(banipCountryOps(normalized), nil); err != nil {
		return ProbeBanIP(), true, err
	}
	return ProbeBanIP(), false, nil
}

// banipCountries reads the current list from the global UCI section.
func banipCountries() []string {
	out := []string{}
	for _, code := range banipGlobal()["ban_country"] {
		if normalized, err := normalizeBanipCountries([]string{code}); err == nil && len(normalized) > 0 {
			out = append(out, normalized[0])
		}
	}
	sort.Strings(out)
	return out
}
