package modules

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// webdavFixture points the module at a temp dir and stubs the op runner.
func webdavFixture(t *testing.T) (*[]executor.Op, string) {
	t.Helper()
	dir := t.TempDir()
	oldConf, oldHt, oldInit := webdavConfPath, webdavHtpasswdPath, webdavInitPath
	webdavConfPath = filepath.Join(dir, "lighttpd.conf")
	webdavHtpasswdPath = filepath.Join(dir, "htpasswd")
	webdavInitPath = filepath.Join(dir, "init.d-webdav")
	t.Cleanup(func() { webdavConfPath, webdavHtpasswdPath, webdavInitPath = oldConf, oldHt, oldInit })

	ops := stubExec(t)
	// A zone folder to share, so the path validation passes.
	share := filepath.Join(dir, "usb")
	if err := os.MkdirAll(share, 0o755); err != nil {
		t.Fatal(err)
	}
	// The share must live under /mnt for reStoragePath; create a fake
	// structure there is not possible without root, so the regexp seam is
	// exercised through the explicit rejection test instead.
	return ops, share
}

func TestWebDAVConfigRendersAliasesAndAuth(t *testing.T) {
	req := WebDAVRequest{
		Paths:    []string{"/mnt/sda1", "/mnt/sda2/media"},
		Port:     8081,
		User:     "casa",
		ReadOnly: true,
	}
	old := webdavHtpasswdPath
	webdavHtpasswdPath = "/etc/netgrip/webdav/htpasswd"
	t.Cleanup(func() { webdavHtpasswdPath = old })
	conf := webdavConfig(req)

	if !strings.Contains(conf, `server.port = 8081`) {
		t.Errorf("port missing:\n%s", conf)
	}
	// #844: with several folders each one is a location with its own root,
	// keyed on its name, because alias.url does not work with mod_webdav.
	if !strings.Contains(conf, `$HTTP["url"] =~ "^/sda1(/|$)"`) {
		t.Errorf("folder location missing:\n%s", conf)
	}
	if !strings.Contains(conf, `server.document-root = "/mnt/sda1"`) {
		t.Errorf("first folder must be the root:\n%s", conf)
	}
	if strings.Contains(conf, "alias.url") {
		t.Errorf("alias.url does not serve WebDAV:\n%s", conf)
	}
	if !strings.Contains(conf, "auth.backend.htpasswd.userfile") {
		t.Errorf("auth file missing:\n%s", conf)
	}
	if !strings.Contains(conf, `webdav.is-readonly = "enable"`) {
		t.Errorf("read-only switch missing:\n%s", conf)
	}
	if !strings.Contains(conf, "mod_webdav") {
		t.Errorf("webdav module missing:\n%s", conf)
	}
}

func TestWebDAVConfigWritable(t *testing.T) {
	conf := webdavConfig(WebDAVRequest{Paths: []string{"/mnt/sda1"}, Port: 9000})
	if strings.Contains(conf, "is-readonly") {
		t.Errorf("writable config must not carry the read-only block:\n%s", conf)
	}
}

func TestWebDAVRejectsBadInput(t *testing.T) {
	ops, share := webdavFixture(t)
	cases := []WebDAVRequest{
		{Paths: nil, Port: 8081},                          // sin carpetas
		{Paths: []string{"/etc"}, Port: 8081},             // fuera de /mnt
		{Paths: []string{"/mnt/../etc"}, Port: 8081},      // traversía
		{Paths: []string{share}, Port: 80},                // puerto reservado
		{Paths: []string{share}, Port: 70000},             // fuera de rango
		{Paths: []string{share}, Port: 8081, User: "a;b"}, // usuario inválido
	}
	for i, req := range cases {
		if _, err := SetWebDAV(req); err == nil {
			t.Errorf("case %d should be rejected: %+v", i, req)
		}
	}
	if len(*ops) != 0 {
		t.Fatalf("rejected requests must not touch the router, got %v", *ops)
	}
}

func TestWebDAVPasswordRules(t *testing.T) {
	// A short password is refused before anything is written.
	_, share := webdavFixture(t)
	if _, err := SetWebDAV(WebDAVRequest{Paths: []string{share}, Port: 8081, User: "casa", Password: "corta"}); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestHtpasswdParsing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "htpasswd")
	if err := os.WriteFile(path, []byte("casa:$apr1$abc$def\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := webdavHtpasswdPath
	webdavHtpasswdPath = path
	t.Cleanup(func() { webdavHtpasswdPath = old })

	if !htpasswdHasUser("casa") {
		t.Error("existing user not found")
	}
	if htpasswdHasUser("otro") {
		t.Error("unknown user reported as present")
	}
	if !reHtpasswd.MatchString("casa:$apr1$abc$def") {
		t.Error("apr1 line should be accepted")
	}
	if reHtpasswd.MatchString("casa:passwordclaro") {
		t.Error("plain-text password must be rejected")
	}
}

func TestWebDAVFoldersParseConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lighttpd.conf")
	body := "server.port = 8081\nalias.url += ( \"/sda1/\" => \"/mnt/sda1\" )\nalias.url += ( \"/media/\" => \"/mnt/sda2/media\" )\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := webdavConfPath
	webdavConfPath = path
	t.Cleanup(func() { webdavConfPath = old })

	got := webdavFolders()
	want := []string{"/mnt/sda1", "/mnt/sda2/media"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("folders = %v, want %v", got, want)
	}
}

// With one share the generated config is a document root and carries no alias
// line, so reading only aliases came back empty and the card forgot the folder
// after a reload (measured on a router while verifying #884).
func TestWebDAVFoldersParseSingleDocumentRoot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lighttpd.conf")
	body := "server.port = 8081\nserver.document-root = \"/mnt/usb\"\nwebdav.activate = \"enable\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := webdavConfPath
	webdavConfPath = path
	t.Cleanup(func() { webdavConfPath = old })

	got := webdavFolders()
	if strings.Join(got, ",") != "/mnt/usb" {
		t.Fatalf("folders = %v, want [/mnt/usb]", got)
	}
}

func TestWebDAVFoldersEmptyWhenNoConfig(t *testing.T) {
	old := webdavConfPath
	webdavConfPath = filepath.Join(t.TempDir(), "missing.conf")
	t.Cleanup(func() { webdavConfPath = old })
	if got := webdavFolders(); got == nil || len(got) != 0 {
		t.Fatalf("folders = %v, want an empty slice", got)
	}
}

// #836: the init script ships with the panel, so it cannot mean "installed".
func TestWebDAVInstalledNeedsLighttpd(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "webdav")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldInit, oldBin := webdavInitPath, storageServiceBinary["webdav"]
	webdavInitPath = script
	// A binary that does not exist stands in for a router without lighttpd.
	storageServiceBinary["webdav"] = filepath.Join(dir, "no-such-lighttpd")
	t.Cleanup(func() { webdavInitPath, storageServiceBinary["webdav"] = oldInit, oldBin })

	if storageServiceReallyInstalled("webdav") {
		t.Fatal("an init script alone must not count as installed")
	}
	// With the binary in place it does.
	bin := filepath.Join(dir, "lighttpd")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	storageServiceBinary["webdav"] = bin
	if !storageServiceReallyInstalled("webdav") {
		t.Fatal("binary present must count as installed")
	}
}

// #838: the hash is computed here, because the router has no openssl.
func TestHtpasswdHashIsSHA(t *testing.T) {
	line, err := htpasswdHash("casa", "prueba1234")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	// SHA-1 base64 of "prueba1234", the value lighttpd accepted on the AX9000.
	if line != "casa:{SHA}AbY1YNsN1hUv/q0M809gpHQM37I=" {
		t.Fatalf("line = %q", line)
	}
	if !reHtpasswd.MatchString(line) {
		t.Fatal("the generated line must parse as an htpasswd entry")
	}
	// The same password twice gives the same line: {SHA} has no salt, which
	// is why the file stays 0600.
	again, _ := htpasswdHash("casa", "prueba1234")
	if again != line {
		t.Fatal("hash should be deterministic")
	}
}

// #840: a fresh router has no /etc/config/webdav, so the config is created
// before the section is declared.
func TestWebDAVConfiguresFreshRouter(t *testing.T) {
	ops := stubExec(t)
	dir := t.TempDir()
	oldConf, oldHt, oldInit := webdavConfPath, webdavHtpasswdPath, webdavInitPath
	webdavConfPath = filepath.Join(dir, "lighttpd.conf")
	webdavHtpasswdPath = filepath.Join(dir, "htpasswd")
	webdavInitPath = filepath.Join(dir, "webdav")
	t.Cleanup(func() { webdavConfPath, webdavHtpasswdPath, webdavInitPath = oldConf, oldHt, oldInit })
	oldValid := webdavPathValid
	webdavPathValid = func(string) bool { return true }
	oldRun := webdavRunning
	webdavRunning = func() bool { return true }
	t.Cleanup(func() { webdavPathValid = oldValid; webdavRunning = oldRun })
	share := "/mnt/netgrip-webdav-test"
	if err := os.WriteFile(filepath.Join(dir, "webdav"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := SetWebDAV(WebDAVRequest{Paths: []string{share}, Port: 8081, User: "casa", Password: "prueba1234", ReadOnly: true}); err != nil {
		t.Fatalf("SetWebDAV: %v", err)
	}
	joined := ""
	for _, op := range *ops {
		joined += op.Kind + " " + strings.Join(op.Args, " ") + "\n"
	}
	if !strings.Contains(joined, "uci_init webdav") {
		t.Errorf("the config must be created first:\n%s", joined)
	}
	// And the init op must come before the section, or uci fails.
	if strings.Index(joined, "uci_init webdav") > strings.Index(joined, "uci_set webdav.main service") {
		t.Errorf("uci_init must precede the section:\n%s", joined)
	}
	if !strings.Contains(joined, "uci_set webdav.main.enabled 1") {
		t.Errorf("enabled missing:\n%s", joined)
	}
	// Measured on a router: the save started the service but never enabled
	// its init script, so it did not come back after a reboot, and the user
	// was never written to UCI, so the card showed the field empty.
	if !strings.Contains(joined, "initd webdav enable") {
		t.Errorf("the init script must be enabled at boot:\n%s", joined)
	}
	if !strings.Contains(joined, "uci_set webdav.main.user casa") {
		t.Errorf("the user must be kept in UCI:\n%s", joined)
	}
	if strings.Index(joined, "initd webdav enable") > strings.Index(joined, "initd webdav restart") {
		t.Errorf("enable must precede restart:\n%s", joined)
	}
}

// #842: every module the generated config loads must be in the package list,
// or lighttpd refuses to start on a router where it is missing.
func TestWebDAVConfigOnlyLoadsInstalledModules(t *testing.T) {
	conf := webdavConfig(WebDAVRequest{Paths: []string{"/mnt/usb"}, Port: 8081})
	var line string
	for _, l := range strings.Split(conf, "\n") {
		if strings.HasPrefix(l, "server.modules") {
			line = l
			break
		}
	}
	if line == "" {
		t.Fatal("no server.modules line")
	}
	mods := regexp.MustCompile(`"([a-z_]+)"`).FindAllStringSubmatch(line, -1)
	if len(mods) == 0 {
		t.Fatalf("no modules in %q", line)
	}
	for _, m := range mods {
		pkg, ok := webdavModules[m[1]]
		if !ok {
			t.Errorf("module %q has no package mapped", m[1])
			continue
		}
		if !slices.Contains(webdavPackages, pkg) {
			t.Errorf("module %q needs %q, which the panel does not install", m[1], pkg)
		}
	}
	// And mod_accesslog is the one that broke it: it must not come back.
	if strings.Contains(conf, "mod_accesslog") || strings.Contains(conf, "accesslog.filename") {
		t.Error("mod_accesslog is not installed on the router and cannot be loaded")
	}
}

// Every module in the map must be one the config actually loads.
func TestWebDAVModulesMapMatchesConfig(t *testing.T) {
	conf := webdavConfig(WebDAVRequest{Paths: []string{"/mnt/usb"}, Port: 8081})
	for mod := range webdavModules {
		if !strings.Contains(conf, `"`+mod+`"`) {
			t.Errorf("%q is mapped but the config does not load it", mod)
		}
	}
}

// #844: a single folder is the document root, which is the form measured
// working on lighttpd 1.4.85 (GET 200, PROPFIND 207).
func TestWebDAVSingleFolderIsTheRoot(t *testing.T) {
	conf := webdavConfig(WebDAVRequest{Paths: []string{"/mnt/sda1"}, Port: 8081, ReadOnly: true})
	if !strings.Contains(conf, `server.document-root = "/mnt/sda1"`) {
		t.Errorf("root missing:\n%s", conf)
	}
	if !strings.Contains(conf, `webdav.activate = "enable"`) {
		t.Errorf("webdav not active:\n%s", conf)
	}
	if !strings.Contains(conf, "webdav.is-readonly") {
		t.Errorf("read-only switch lost:\n%s", conf)
	}
	if strings.Contains(conf, "$HTTP[") {
		t.Errorf("a single folder needs no location block:\n%s", conf)
	}
}
