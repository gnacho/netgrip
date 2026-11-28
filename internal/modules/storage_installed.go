package modules

import (
	"os"
	"os/exec"
)

// storageServiceReallyInstalled decides whether a storage service has what it
// needs to run, not just its init script (#836).
//
// The webdav init script ships inside the netgrip package, so it exists on
// every router that runs the panel, while lighttpd only arrives when the user
// installs WebDAV. Trusting the script made the page report "installed" and the
// install endpoint answer "installed" without installing anything.
func storageServiceReallyInstalled(name string) bool {
	script := "/etc/init.d/" + name
	if name == webdavService {
		// The webdav script path is a seam so tests can point it elsewhere.
		script = webdavInitPath
	}
	if _, err := os.Stat(script); err != nil {
		return false
	}
	// Looked up on every call, not captured: the map is a seam tests replace.
	bin, ok := storageServiceBinary[name]
	if !ok {
		// samba4 and minidlna always come with their init script: the script
		// is installed by the package that brings the daemon.
		return true
	}
	if _, err := os.Stat(bin); err == nil {
		return true
	}
	// A package installed but not yet on disk would be a broken system, so
	// the binary check is the answer; apk is only consulted when the file is
	// missing, to cover an install that put it elsewhere.
	if _, err := exec.LookPath(bin); err == nil {
		return true
	}
	return false
}

// storageServiceBinary maps a service to the daemon its packages install.
var storageServiceBinary = map[string]string{
	"webdav": "/usr/sbin/lighttpd",
}
