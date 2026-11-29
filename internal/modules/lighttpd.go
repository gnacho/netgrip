package modules

import (
	"github.com/gnacho/netgrip/internal/executor"
)

// The lighttpd package ships its own init script, and installing it enables
// and starts it. It binds 0.0.0.0:80 with the stock config, whose document
// root is /www, so the router's web UI ends up served by lighttpd without the
// Lua handler and answers 403 (#884). The panel's WebDAV runs its own instance
// from /etc/netgrip/webdav/lighttpd.conf on its own port, so the packaged one
// serves nothing NetGrip needs: stop and disable it when it is the service
// sitting on the port uhttpd already listens on.
//
// The guard is deliberately narrow. A lighttpd the user installed and left in
// charge of the web UI (uhttpd disabled) is none of our business, and neither
// is one on another port.
func disableStockLighttpd() {
	stockOn := executor.ServiceEnabled("lighttpd") || executor.ServiceRunning("lighttpd")
	if !stockLighttpdTakesWebUI(stockOn, executor.ServiceEnabled("uhttpd"), uciGet("uhttpd.main.listen_http")) {
		return
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"lighttpd", "stop"}})
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"lighttpd", "disable"}})
	// uhttpd lost the 0.0.0.0 bind when lighttpd took it and kept only the
	// IPv6 one, so restarting it is what puts the web UI back on IPv4.
	if executor.ServiceEnabled("uhttpd") {
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}})
	}
}

// stockLighttpdTakesWebUI is the pure decision: the packaged lighttpd is on,
// uhttpd is on, and uhttpd owns port 80.
func stockLighttpdTakesWebUI(stockOn, uhttpdOn bool, listenHTTP string) bool {
	return stockOn && uhttpdOn && parseListenPort(listenHTTP) == 80
}
