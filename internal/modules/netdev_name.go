package modules

import "regexp"

// reNetdevName is the shape of a Linux interface name: at most 15 bytes
// (IFNAMSIZ - 1), no slash and no whitespace. The kernel also rejects "." and
// "..", checked in validNetdevName.
var reNetdevName = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)

// validNetdevName reports whether name can be a network interface. Port
// names from a request are joined into /sys/class/net/<name>/... paths, and
// before this check a "../" name read and wrote files outside that tree
// (#1484).
func validNetdevName(name string) bool {
	return name != "." && name != ".." && reNetdevName.MatchString(name)
}
