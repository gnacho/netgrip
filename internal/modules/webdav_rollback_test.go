package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

const (
	davOldUCI = "webdav.main=service\nwebdav.main.enabled='1'\nwebdav.main.port='8081'\nwebdav.main.read_only='1'\nwebdav.main.user='casa'\n"
	davOldPw  = "casa:{SHA}old\n"
)

// davBench is a router with WebDAV: real files and uci, and a service that
// only stays up with the settings it accepts.
type davBench struct {
	enabled, running  bool
	failAt            string // the init action that fails, once
	dead              bool   // nothing brings the service up
	committed, staged func() string
	oldConf           string
}

func newDavBench(t *testing.T, configured bool) *davBench {
	t.Helper()
	b := &davBench{enabled: configured, running: configured}
	initial := ""
	if configured {
		initial = davOldUCI
	}
	b.committed, b.staged = fakeStorageUCI(t, "webdav", initial)
	dir := t.TempDir()
	oldConf, oldHt, oldUCI := webdavConfPath, webdavHtpasswdPath, webdavUCIPath
	oldRunning, oldEnabled, oldValid, oldSettle := webdavRunning, webdavEnabled, webdavPathValid, webdavSettle
	oldOps, oldRun := execOps, execRun
	t.Cleanup(func() {
		webdavConfPath, webdavHtpasswdPath, webdavUCIPath = oldConf, oldHt, oldUCI
		webdavRunning, webdavEnabled, webdavPathValid, webdavSettle = oldRunning, oldEnabled, oldValid, oldSettle
		execOps, execRun = oldOps, oldRun
	})
	webdavConfPath = filepath.Join(dir, "lighttpd.conf")
	webdavHtpasswdPath = filepath.Join(dir, "htpasswd")
	webdavUCIPath = filepath.Join(dir, "config")
	webdavSettle = 0
	webdavPathValid = func(string) bool { return true }
	webdavRunning = func() bool { return b.running }
	webdavEnabled = func() bool { return b.enabled }
	if configured {
		b.oldConf = webdavConfig(WebDAVRequest{Paths: []string{"/mnt/old"}, Port: 8081, User: "casa"})
		for path, body := range map[string]string{webdavConfPath: b.oldConf, webdavHtpasswdPath: davOldPw, webdavUCIPath: ""} {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	execRun = func(op executor.Op) error {
		if op.Kind == "uci_init" {
			return nil
		}
		if op.Kind != "initd" {
			return executor.Run(op)
		}
		if op.Args[1] == b.failAt {
			b.failAt = ""
			return errors.New("simulated failure")
		}
		switch op.Args[1] {
		case "enable":
			b.enabled = true
		case "disable":
			b.enabled = false
		case "stop":
			b.running = false
		case "restart":
			conf, _ := readFileOrEmpty(webdavConfPath)
			b.running = conf == b.oldConf && conf != "" && !b.dead
		}
		return nil
	}
	execOps = func(ops, _ []executor.Op) error {
		for _, op := range ops {
			if err := execRun(op); err != nil {
				return err
			}
		}
		return nil
	}
	return b
}

func davChange() WebDAVRequest {
	return WebDAVRequest{Paths: []string{"/mnt/new"}, Port: 9000, User: "otro", Password: "nueva1234"}
}

func (b *davBench) assertAsBefore(t *testing.T) {
	t.Helper()
	if got := b.committed(); got != davOldUCI || b.staged() != "" {
		t.Errorf("settings = %q (staged %q), want the previous ones", got, b.staged())
	}
	if conf, _ := readFileOrEmpty(webdavConfPath); conf != b.oldConf {
		t.Errorf("server config = %q, want the previous one", conf)
	}
	if pw, _ := readFileOrEmpty(webdavHtpasswdPath); pw != davOldPw {
		t.Errorf("password file = %q, want the previous one", pw)
	}
	if !b.enabled {
		t.Error("it no longer starts at boot")
	}
}

// The card reads the settings from UCI: they have to be the ones the server
// runs with, whatever the step that failed.
func TestWebDAVRollbackPutsEverythingBack(t *testing.T) {
	for _, failAt := range []string{"", "enable", "restart"} {
		t.Run("fails at "+failAt, func(t *testing.T) {
			b := newDavBench(t, true)
			b.failAt = failAt
			_, err := SetWebDAV(davChange())
			if err == nil || !strings.Contains(err.Error(), "previous settings restored") {
				t.Fatalf("err = %v, want it undone", err)
			}
			b.assertAsBefore(t)
			if !b.running {
				t.Error("the server was not started again")
			}
		})
	}
}

func TestWebDAVReportsAServerThatStaysDownAfterTheRestore(t *testing.T) {
	b := newDavBench(t, true)
	b.dead = true
	_, err := SetWebDAV(davChange())
	if err == nil || !strings.Contains(err.Error(), "did not start again") || strings.Contains(err.Error(), "settings restored") {
		t.Errorf("err = %v, want it to say the server is down", err)
	}
	b.assertAsBefore(t)
}

// A server the user had stopped is not started by a save that failed.
func TestWebDAVRollbackLeavesAStoppedServerStopped(t *testing.T) {
	b := newDavBench(t, true)
	b.running = false
	if _, err := SetWebDAV(davChange()); err == nil {
		t.Fatal("the save was expected to fail")
	}
	b.assertAsBefore(t)
	if b.running {
		t.Error("the server was started")
	}
}

// Nothing before the first save, nothing after one that fails.
func TestWebDAVFailedFirstSaveLeavesNothing(t *testing.T) {
	b := newDavBench(t, false)
	if _, err := SetWebDAV(davChange()); err == nil {
		t.Fatal("the save was expected to fail")
	}
	if got := b.committed(); strings.Contains(got, "webdav.main") {
		t.Errorf("settings left behind: %q", got)
	}
	for _, path := range []string{webdavConfPath, webdavHtpasswdPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s left behind (%v)", filepath.Base(path), err)
		}
	}
	if b.enabled || b.running {
		t.Errorf("enabled = %v, running = %v, want it off", b.enabled, b.running)
	}
}

// Without a copy of the settings there is nothing to go back to.
func TestWebDAVRefusesWhenItCannotReadTheSettings(t *testing.T) {
	b := newDavBench(t, true)
	failUCI(t, "export")
	if _, err := SetWebDAV(davChange()); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	b.assertAsBefore(t)
}

// The password is written first: failing on the next file must take it back.
func TestWebDAVFileFailureTakesThePasswordBack(t *testing.T) {
	b := newDavBench(t, false)
	if err := os.MkdirAll(filepath.Join(webdavConfPath, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := SetWebDAV(davChange()); err == nil {
		t.Fatal("the save was expected to fail")
	}
	if _, err := os.Stat(webdavHtpasswdPath); !os.IsNotExist(err) {
		t.Errorf("the new password was left behind (%v)", err)
	}
	if b.enabled || b.running {
		t.Error("the service was started")
	}
}
