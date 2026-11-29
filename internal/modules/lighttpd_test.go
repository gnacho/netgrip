package modules

import "testing"

// Installing lighttpd enables its stock init script, which binds 0.0.0.0:80
// with the LuCI document root and leaves the router's web UI answering 403
// (#884). The panel's WebDAV runs its own instance on its own port, so the
// packaged one is disabled only when it is the service on uhttpd's port.
func TestStockLighttpdTakesWebUI(t *testing.T) {
	const both = "0.0.0.0:80 [::]:80"
	cases := []struct {
		name     string
		stockOn  bool
		uhttpdOn bool
		listen   string
		want     bool
	}{
		{name: "takes port 80", stockOn: true, uhttpdOn: true, listen: both, want: true},
		{name: "stock stopped", stockOn: false, uhttpdOn: true, listen: both, want: false},
		{name: "uhttpd off", stockOn: true, uhttpdOn: false, listen: both, want: false},
		{name: "uhttpd on another port", stockOn: true, uhttpdOn: true, listen: "0.0.0.0:8080 [::]:8080", want: false},
		{name: "no uhttpd listen", stockOn: true, uhttpdOn: true, listen: "", want: false},
		{name: "ipv6 only", stockOn: true, uhttpdOn: true, listen: "[::]:80", want: true},
	}
	for _, c := range cases {
		if got := stockLighttpdTakesWebUI(c.stockOn, c.uhttpdOn, c.listen); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// The guard has to run at install time, not only when the card is saved: the
// stock service breaks the web UI as soon as the package lands.
func TestLighttpdInstallHook(t *testing.T) {
	if installHooks["lighttpd"] == nil {
		t.Fatal("installing lighttpd must run the guard that frees port 80")
	}
}
