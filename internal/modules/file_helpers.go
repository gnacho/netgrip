package modules

import (
	"os"
	"path/filepath"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Small helpers shared by the config-writing modules. They lived in the
// nftables per-device limiter until it was replaced by the tc one; they are
// used by many modules, so they stay here rather than moving with it.

// hasWan reports whether the router has an uplink at all (i.e. is the
// gateway). Resolved rather than assumed: the uplink is not always the
// interface named "wan", and on some routers that name belongs to an idle
// standby link.
func hasWan() bool {
	return ubus.ActiveWANL3Device() != ""
}

// writeFileAtomic writes data to path through a temp file in the same
// directory and renames it, so a reader never sees a half-written file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
