package modules

import (
	"fmt"
	"strconv"
	"strings"
)

// MinPasswordLength is the minimum accepted length for a new root password.
const MinPasswordLength = 8

// CheckNewPassword is the policy on the password being set, with nothing
// checked against rpcd: the caller asks first so a password that is going to
// be refused anyway does not spend an attempt of the guard that the current
// password is checked behind (#1754).
func CheckNewPassword(next string) error {
	if len(next) < MinPasswordLength {
		return fmt.Errorf("new password too short (min %d)", MinPasswordLength)
	}
	return nil
}

// SetRootPassword sets the password with `ubus call rpc-sys password_set`
// (the method the router uses). The caller has already checked the current
// one; this writes.
//
// Note: the rpcd HTTP endpoint denies password_set even for root sessions
// (verified on OpenWrt 25.12.5), while the CLI as root is allowed. The new
// password appears briefly in the exec arguments; on OpenWrt only root can
// read the process table, and the window is milliseconds. The alternative
// (writing /etc/shadow from Go) is riskier and was discarded.
func SetRootPassword(next string) error {
	if err := CheckNewPassword(next); err != nil {
		return err
	}
	out, err := deadlineCombined(deadlineAction, "ubus", "call", "rpc-sys", "password_set",
		fmt.Sprintf(`{"user":"root","password":%s}`, strconv.Quote(next)))
	if err != nil {
		return fmt.Errorf("password_set: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
