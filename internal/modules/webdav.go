package modules

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// WebDAV (#826): comparte las carpetas del disco por HTTP con usuario y
// contraseña, para iOS, gestores de archivos de móvil y equipos remotos.
//
// El motor es lighttpd con su módulo webdav. Se descartó rclone tras medirlo:
// el paquete ocupa 26 MB (lleva dentro todos los backends de nube), frente a
// los 263 KB de lighttpd más sus módulos. En un flash de 128 MB la diferencia
// es la mitad del espacio libre, para una función que solo sirve una carpeta.
const (
	webdavService     = "webdav"
	webdavDir         = "/etc/netgrip/webdav"
	webdavConf        = webdavDir + "/lighttpd.conf"
	webdavHtpasswd    = webdavDir + "/htpasswd"
	webdavDefaultPort = 8081
)

// webdavPackages is what the panel installs for WebDAV. All five are in the
// 25.12 feed (verified against aarch64_cortex-a53). A module named in the
// generated config but missing from this list makes lighttpd refuse to start
// (#842: mod_accesslog), so webdavModules maps every module to its package
// and a test keeps both in step.
// webdavModules lists the lighttpd modules the generated config loads and the
// package that provides each. Only these four: mod_dirlisting and
// mod_accesslog are shipped separately and are not needed here.
var webdavModules = map[string]string{
	"mod_auth":       "lighttpd-mod-auth",
	"mod_authn_file": "lighttpd-mod-authn_file",
	"mod_webdav":     "lighttpd-mod-webdav",
}

var webdavPackages = []string{
	"lighttpd",
	"lighttpd-mod-webdav",
	"lighttpd-mod-auth",
	"lighttpd-mod-authn_file",
}

// WebDAVProbe is the state of the WebDAV service.
type WebDAVProbe struct {
	Applicable bool     `json:"applicable"`
	Installed  bool     `json:"installed"`
	Available  bool     `json:"available"`
	Running    bool     `json:"running"`
	Enabled    bool     `json:"enabled"`
	User       string   `json:"user"`
	Port       int      `json:"port"`
	ReadOnly   bool     `json:"read_only"`
	Paths      []string `json:"paths"`
	// UrlHint is what the card shows so the user knows where to point the
	// client: http://<lan-ip>:<port>/
	URL string `json:"url"`
}

// Paths are vars so tests can point them elsewhere.
var (
	webdavConfPath     = webdavConf
	webdavHtpasswdPath = webdavHtpasswd
	webdavInitPath     = "/etc/init.d/" + webdavService
	webdavUCIPath      = "/etc/config/webdav"
	webdavRunDir       = "/var/run"
)

var (
	reWebDAVUser = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)
	reHtpasswd   = regexp.MustCompile(`^([A-Za-z0-9._-]+):(\$apr1\$[^\s:]+|\$2[aby]\$[^\s:]+|\{[A-Za-z0-9]+\}[^\s:]+)$`)
)

// ProbeWebDAV reads the service state. It never installs anything.
func ProbeWebDAV() *WebDAVProbe {
	p := &WebDAVProbe{
		Applicable: true,
		Paths:      []string{},
		Port:       webdavDefaultPort,
	}
	// El init script no prueba nada: viaja con el panel (#836). Lo que
	// decide es tener lighttpd.
	p.Installed = storageServiceReallyInstalled(webdavService)
	p.Available = p.Installed || storageOnePackageAvailable("lighttpd-mod-webdav")
	if p.Installed {
		p.Running = executor.ServiceRunning(webdavService)
		// The init script reads its own UCI switch, like minidlna: an
		// enabled symlink with the switch off is "on and dead" (#747).
		p.Enabled = executor.ServiceEnabled(webdavService) && uciGet("webdav.main.enabled") == "1"
		p.Port = webdavPort()
		p.ReadOnly = uciGet("webdav.main.read_only") == "1"
		p.User = uciGet("webdav.main.user")
		p.Paths = webdavFolders()
	}
	lan := uciGet("network.lan.ipaddr")
	if lan == "" {
		lan = "<router>"
	}
	p.URL = fmt.Sprintf("http://%s:%d/", lan, p.Port)
	return p
}

// webdavPort reads the port from the init script arguments, falling back to
// the default. The panel writes it in UCI and the init script renders it.
func webdavPort() int {
	if v := uciGet("webdav.main.port"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 && n < 65536 {
			return n
		}
	}
	return webdavDefaultPort
}

// webdavFolders lists the folders served: lighttpd aliases only what the
// config declares, so this reads the generated config rather than UCI.
func webdavFolders() []string {
	data, err := os.ReadFile(webdavConfPath)
	if err != nil {
		return []string{}
	}
	out := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `alias.url += ( "/`) {
			continue
		}
		// alias.url += ( "/share/" => "/mnt/usb" )
		parts := strings.Split(line, `=>`)
		if len(parts) != 2 {
			continue
		}
		path := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[1]), ")"))
		path = strings.Trim(path, `"`)
		out = append(out, path)
	}
	if len(out) == 0 {
		// A single share is the document root and has no alias line: without
		// this the card came back with no folder after a reload (measured on
		// a router while verifying #884).
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "server.document-root = ") {
				continue
			}
			path := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "server.document-root = ")), `"`)
			if path != "" {
				out = append(out, path)
			}
			break
		}
	}
	return out
}

// SetWebDAV applies the service configuration: folders, port, credentials and
// the read-only switch. Returns the new probe and whether the service was
// (re)started.
func SetWebDAV(req WebDAVRequest) (*WebDAVProbe, error) {
	if len(req.Paths) == 0 {
		return ProbeWebDAV(), fmt.Errorf("pick at least one folder")
	}
	for _, p := range req.Paths {
		if !webdavPathValid(p) {
			return ProbeWebDAV(), fmt.Errorf("invalid folder %q", p)
		}
	}
	if req.Port == 0 {
		req.Port = webdavDefaultPort
	}
	if req.Port < 1024 || req.Port > 65535 {
		return ProbeWebDAV(), fmt.Errorf("the port must be between 1024 and 65535")
	}
	if req.User != "" && !reWebDAVUser.MatchString(req.User) {
		return ProbeWebDAV(), fmt.Errorf("%q is not a valid user name", req.User)
	}
	if req.User != "" && req.Password == "" && !htpasswdHasUser(req.User) {
		return ProbeWebDAV(), fmt.Errorf("set a password for %q", req.User)
	}
	if req.Password != "" && len(req.Password) < 8 {
		return ProbeWebDAV(), fmt.Errorf("the password needs at least 8 characters")
	}

	// A stock lighttpd left enabled (an install from before this guard, or a
	// manual enable) keeps port 80 and the router's web UI broken: fix it
	// before our own instance restarts.
	disableStockLighttpd()

	undo, err := webdavUndo()
	if err != nil {
		return ProbeWebDAV(), fmt.Errorf("nothing was changed: %w", err)
	}
	_, hadHtpass := readFileOrEmpty(webdavHtpasswdPath)

	if err := os.MkdirAll(filepath.Dir(webdavConfPath), 0o700); err != nil {
		return ProbeWebDAV(), err
	}
	if req.User != "" && req.Password != "" {
		hash, err := htpasswdHash(req.User, req.Password)
		if err != nil {
			return ProbeWebDAV(), err
		}
		if err := os.WriteFile(webdavHtpasswdPath, []byte(hash+"\n"), 0o600); err != nil {
			return ProbeWebDAV(), undone(err, undo())
		}
	} else if !hadHtpass {
		return ProbeWebDAV(), fmt.Errorf("WebDAV needs a user and a password")
	}
	if err := os.WriteFile(webdavConfPath, []byte(webdavConfig(req)), 0o600); err != nil {
		return ProbeWebDAV(), undone(err, undo())
	}

	ops := []executor.Op{
		// Creating the config first: `uci set webdav.main=service` on a
		// router without /etc/config/webdav fails with "Entry not found".
		{Kind: "uci_init", Args: []string{"webdav"}},
		{Kind: "uci_set", Args: []string{"webdav.main", "service"}},
		{Kind: "uci_set", Args: []string{"webdav.main.enabled", "1"}},
		{Kind: "uci_set", Args: []string{"webdav.main.port", fmt.Sprintf("%d", req.Port)}},
		{Kind: "uci_set", Args: []string{"webdav.main.read_only", bool01(req.ReadOnly)}},
	}
	if req.User != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"webdav.main.user", req.User}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"webdav"}},
		// Enabling the init script is what makes the share come back after a
		// reboot: restart alone starts it until the next boot.
		executor.Op{Kind: "initd", Args: []string{webdavService, "enable"}},
		executor.Op{Kind: "initd", Args: []string{webdavService, "restart"}},
	)
	if err := execOps(ops, nil); err != nil {
		return ProbeWebDAV(), undone(err, undo())
	}
	InvalidateKey("storage")

	// The service must answer on its port: lighttpd starts, loads mod_webdav
	// and dies without it, which leaves the card saying "running" while the
	// port is closed. The check is a seam for the same reason as execOps.
	time.Sleep(webdavSettle)
	if !webdavRunning() {
		return ProbeWebDAV(), undone(fmt.Errorf("the WebDAV server did not stay up with those settings"), undo())
	}
	return ProbeWebDAV(), nil
}

// webdavSettle is how long the server gets to come up after a restart, and
// webdavEnabled whether it starts at boot; vars for the tests.
var (
	webdavSettle  = 1500 * time.Millisecond
	webdavEnabled = func() bool { return executor.ServiceEnabled(webdavService) }
)

// webdavUndo notes the settings, the files and the service as they are now,
// and returns what puts all of them back.
func webdavUndo() (func() error, error) {
	// An empty package is what the router has before the first save.
	uci := "package webdav\n"
	if _, err := os.Stat(webdavUCIPath); err == nil {
		if uci, err = executor.Snapshot("webdav"); err != nil {
			return nil, err
		}
	}
	conf, hadConf := readFileOrEmpty(webdavConfPath)
	htpass, hadHtpass := readFileOrEmpty(webdavHtpasswdPath)
	enabled, running := webdavEnabled(), webdavRunning()
	return func() error {
		restoreFile(webdavConfPath, conf, hadConf)
		restoreFile(webdavHtpasswdPath, htpass, hadHtpass)
		err := errors.Join(executor.Restore("webdav", uci), restoreService(webdavService, enabled, running))
		InvalidateKey("storage")
		if err != nil || !running {
			return err
		}
		time.Sleep(webdavSettle)
		if !webdavRunning() {
			return fmt.Errorf("%s did not start again", webdavService)
		}
		return nil
	}, nil
}

// restoreService puts a service back the way it was: whether it starts at
// boot, and running on the config that was just restored, or stopped.
func restoreService(name string, enabled, running bool) error {
	boot, action := "disable", "stop"
	if enabled {
		boot = "enable"
	}
	if running {
		action = "restart"
	}
	return errors.Join(
		execRun(executor.Op{Kind: "initd", Args: []string{name, boot}}),
		execRun(executor.Op{Kind: "initd", Args: []string{name, action}}),
	)
}

// undone tells the user what happened to a change that failed with err and was
// taken back with the result undoErr.
func undone(err, undoErr error) error {
	if undoErr != nil {
		return fmt.Errorf("%w; rollback incomplete: %w", err, undoErr)
	}
	return fmt.Errorf("%w; previous settings restored", err)
}

func bool01(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func readFileOrEmpty(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func restoreFile(path, content string, existed bool) {
	if existed {
		_ = os.WriteFile(path, []byte(content), 0o600)
		return
	}
	_ = os.Remove(path)
}

// htpasswdHasUser reports whether the htpasswd file already carries the user,
// so a password change is not required to keep it.
func htpasswdHasUser(user string) bool {
	data, err := os.ReadFile(webdavHtpasswdPath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, user+":") {
			return true
		}
	}
	return false
}

// htpasswdHash builds a username:hash line for lighttpd (#838).
//
// The hash is computed here, not with `openssl passwd`: the router has no
// openssl (openssl-util would add 841 KiB plus libopenssl3's 4,8 MB to a
// feature that costs 263 KiB), and its mod_authn_file accepts {SHA}, the
// base64 of the SHA-1 digest. Verified on lighttpd 1.4.85 with mod_webdav:
// {SHA} authenticates, $1$ (MD5-crypt) does not.
func htpasswdHash(user, password string) (string, error) {
	sum := sha1.Sum([]byte(password))
	hash := "{SHA}" + base64.StdEncoding.EncodeToString(sum[:])
	line := user + ":" + hash
	if !reHtpasswd.MatchString(line) {
		return "", fmt.Errorf("cannot build the password entry for %q", user)
	}
	return line, nil
}

// webdavConfig renders the lighttpd config.
//
// WebDAV is served from a document root, not from a path prefix: with
// alias.url the root answers 403 and nothing is reachable (#844, measured on
// lighttpd 1.4.85). One folder is the root, several become one $HTTP block
// each keyed on their own name, which is how the client sees them
// (/<folder>/...). The panel replaces the whole file, so a hand edit is not
// silently lost, it is overwritten on the next save.
func webdavConfig(req WebDAVRequest) string {
	readOnly := ""
	if req.ReadOnly {
		// The module refuses a write when the directory is marked read-only.
		readOnly = "webdav.is-readonly = \"enable\"\n"
	}

	var body string
	switch len(req.Paths) {
	case 1:
		body = fmt.Sprintf(`server.document-root = %q
webdav.activate = "enable"
%s`, req.Paths[0], readOnly)
	default:
		// One location per folder. The document root is the first one so a
		// bare "/" keeps answering, and the rest are matched by name.
		body = fmt.Sprintf("server.document-root = %q\n", req.Paths[0])
		for _, p := range req.Paths {
			alias := "/" + filepath.Base(p)
			body += fmt.Sprintf(`
$HTTP["url"] =~ "^%s(/|$)" {
    server.document-root = %q
    webdav.activate = "enable"
    %s
}
`, alias, p, readOnly)
		}
	}

	return fmt.Sprintf(`# Generado por NetGrip (#826). No editar a mano: se sobrescribe.
server.port = %d
server.bind = "0.0.0.0"
server.modules += ( "mod_auth", "mod_authn_file", "mod_webdav" )

auth.backend = "htpasswd"
auth.backend.htpasswd.userfile = %q
auth.require = ( "/" => (
    "method" => "basic",
    "realm" => "NetGrip WebDAV",
    "require" => "valid-user"
) )

%s
index-file.names = ()
`, req.Port, webdavHtpasswdPath, body)
}

// webdavRunning reports whether the daemon is alive. A seam so tests do not
// need a running lighttpd.
var webdavRunning = func() bool { return executor.ServiceRunning(webdavService) }

// webdavPathValid checks one share folder: inside /mnt and an existing
// directory. A seam so the flow can be tested off a router.
var webdavPathValid = func(p string) bool {
	if !reStoragePath.MatchString(p) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// WebDAVRequest is what the card sends to configure the service.
type WebDAVRequest struct {
	Paths    []string `json:"paths"`
	Port     int      `json:"port"`
	User     string   `json:"user"`
	Password string   `json:"password,omitempty"`
	ReadOnly bool     `json:"read_only"`
}

// WebDAVPackages returns the packages the panel installs for WebDAV.
func WebDAVPackages() []string { return webdavPackages }

// NewWebDAVPassword returns a random password the user can copy; used when
// the card has to generate one.
func NewWebDAVPassword() string {
	buf := make([]byte, 9)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
