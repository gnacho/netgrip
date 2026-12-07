package ubus

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

// The ubus seam is behind almost every panel read: a wedged `ubus call` must
// cost the deadline, not the request (#1046).
func TestCallEnforcesDeadline(t *testing.T) {
	t.Setenv("NETGRIP_UBUS_NATIVE", "0") // force the CLI path
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ubus"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := execx.Probe
	execx.Probe = 200 * time.Millisecond
	t.Cleanup(func() { execx.Probe = old })

	start := time.Now()
	if _, err := Call("network.interface.lan", "status"); err == nil {
		t.Fatal("a hung ubus call must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Call took %s, the deadline did not cut the child", elapsed)
	}
}

func TestListObjectsKeepsStdout(t *testing.T) {
	t.Setenv("NETGRIP_UBUS_NATIVE", "0")
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'hostapd.wlan0\\nhostapd.wlan1\\nnetwork.interface.lan\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "ubus"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got, err := ListObjects("hostapd.")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"hostapd.wlan0", "hostapd.wlan1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListObjects = %v, want %v", got, want)
	}
}
