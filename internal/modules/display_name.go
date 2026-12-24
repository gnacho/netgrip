package modules

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gnacho/netgrip/internal/executor"
)

// The display name is a free-text label for this router (#1496): "Living room
// AP", "Desván". It lives in NetGrip's own config so the panel, every phone
// and the fleet read the same value from the device. The system hostname is
// left alone on purpose: it cannot carry spaces or accents, and changing it
// moves the router's DNS and mDNS names under everything that already uses
// them.
const displayNameUCI = "netgrip.main.display_name"

// DisplayNameMaxRunes bounds the label. It is a title on a phone card, not a
// description.
const DisplayNameMaxRunes = 48

var (
	ErrDisplayNameTooLong = errors.New("display name is longer than 48 characters")
	ErrDisplayNameInvalid = errors.New("display name contains characters that cannot be stored")
)

// NormalizeDisplayName trims the input and checks it can be stored. An empty
// result is valid and means "back to the hostname". Control characters are
// refused, and so are ; and `, which the executor refuses in any uci value.
func NormalizeDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !utf8.ValidString(name) {
		return "", ErrDisplayNameInvalid
	}
	if utf8.RuneCountInString(name) > DisplayNameMaxRunes {
		return "", ErrDisplayNameTooLong
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == ';' || r == '`' {
			return "", ErrDisplayNameInvalid
		}
	}
	return name, nil
}

// DisplayNameState is what GET /api/board adds to the board and what
// POST /api/system/display-name answers.
type DisplayNameState struct {
	DisplayName string `json:"display_name"`
	Custom      bool   `json:"display_name_custom"`
}

// CustomDisplayName returns the stored label, empty when none is set.
func CustomDisplayName() string {
	return uciGet(displayNameUCI)
}

// EffectiveDisplayName resolves what to show for this router: the stored
// label when there is one, the hostname otherwise. custom says which.
func EffectiveDisplayName(hostname string) (name string, custom bool) {
	if v := CustomDisplayName(); v != "" {
		return v, true
	}
	return hostname, false
}

// SetDisplayName stores a validated label, or removes it when empty.
func SetDisplayName(raw string) error {
	name, err := NormalizeDisplayName(raw)
	if err != nil {
		return err
	}
	if name == "" {
		if CustomDisplayName() == "" {
			return nil
		}
		return displayNameWrite([]executor.Op{{Kind: "uci_delete", Args: []string{displayNameUCI}}})
	}
	return displayNameWrite([]executor.Op{{Kind: "uci_set", Args: []string{displayNameUCI, name}}})
}

// displayNameWrite is applyNetgripConfig, replaceable in tests: the suite
// has no uci to commit to.
var displayNameWrite = applyNetgripConfig

// SetDisplayNameWriteForTest captures the ops SetDisplayName would apply.
func SetDisplayNameWriteForTest(t testT, fn func(ops []executor.Op) error) {
	t.Helper()
	old := displayNameWrite
	displayNameWrite = fn
	t.Cleanup(func() { displayNameWrite = old })
}
