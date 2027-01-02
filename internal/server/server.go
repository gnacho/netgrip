package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gnacho/netgrip/internal/apiview"
	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/mcp"
	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/ubus"
)

//go:embed all:dist
var distFS embed.FS

// The session cookie has one name per transport, and neither of them is the
// name it used to have.
//
// A browser will not let an insecure origin overwrite a cookie marked Secure
// ("leave secure cookies alone", RFC 6265bis 5.4). With a single name,
// turning HTTPS off left the old Secure cookie blocking the new one: the
// login got the password right, the server sent its cookie, the browser
// silently discarded it, and the panel came straight back to the login form
// with nothing anywhere saying why.
//
// Two names fix that going forward, but only if NEITHER is the old one. A
// name that has ever been set with Secure is unusable from HTTP for as long
// as that cookie lives, and no server can clear it - the same rule that
// blocks the overwrite blocks the deletion. So the plaintext cookie is
// renamed too, and legacySessionCookie is read but never written: a session
// that predates this survives, and is moved onto the right name on its next
// request.
const (
	// httpSessionCookie: served over plain HTTP. Named for its transport so
	// it cannot collide with a cookie some HTTPS origin set earlier.
	httpSessionCookie = "netgrip_http_session"

	// secureSessionCookie: served over TLS. The __Secure- prefix makes the
	// browser refuse it if it ever arrives without Secure or over HTTP.
	secureSessionCookie = "__Secure-netgrip_session"

	// legacySessionCookie: what both used to be called. Accepted on the way
	// in, never issued.
	legacySessionCookie = "netgrip_session"

	leasesPath = "/tmp/dhcp.leases"
)

type Server struct {
	// rpcd validates the router's password and is what the panel asks to
	// change it. It tries the ubus socket first, so a router without a web
	// server in front of rpcd can still log in (#813).
	rpcd    auth.Backend
	version string
	// servingCert: the path of the pair this process actually opened, empty
	// when it is not serving TLS. Configured and served need not agree -
	// the configured pair can be missing and the listener falls back to
	// another - and the card has to be able to say which is which.
	//
	// Written once, at construction: it used to have a setter called after
	// New, which left an exported writer for a field the handlers read with
	// nothing enforcing the order.
	servingCert string
	// secure: the panel is served over TLS, so the session cookie carries
	// the Secure flag. Passed in from startup rather than deduced from the
	// request: behind a proxy r.TLS is nil and the cookie would go out
	// without the flag exactly where it is needed most.
	secure bool
	// listenPort is the port this process serves the panel on. The init
	// script picks it from UCI at start, so it can differ from what UCI says
	// now; /api/access reports it as the running value (#912).
	listenPort int
	mux        *http.ServeMux
	mu         sync.Mutex
	revoked    map[string]bool
	// started feeds the MCP server_status uptime. Set once at construction.
	started time.Time
	// mcpTools is how many tools the MCP endpoint exposes, set once at
	// construction from the server it built (#807).
	mcpTools int
	// logins slows password guessing. The panel's login takes the
	// router's root password and had no rate limit at all.
	logins *loginThrottle
	// fleetClaims slows guessing of fleet claim codes (#1494), apart from
	// logins so a mistyped code does not delay the owner's next login.
	fleetClaims *loginThrottle
	// relayed throttles token guesses that arrive relayed by a fleet
	// manager (#1557), apart from the remote door's own.
	relayed *loginThrottle
	// confirmMu guards confirm, the single pending apply-rollback window
	// (connectivity-risky changes with a revert timer). See confirm.go.
	confirmMu sync.Mutex
	confirm   *confirmEntry
	// confirmKept is the id of the last window that was kept.
	confirmKept string
	// applyGate serialises the handlers that snapshot, write and arm: see
	// oneApplyAtATime in confirm.go.
	applyGate chan struct{}
	// terminalRecheck is how often an open terminal checks its login again.
	terminalRecheck time.Duration
	// terminalsClosing ends every open terminal once closed, and terminals
	// counts the ones that have not written their last audit row. See
	// terminal.go.
	terminalsClosing chan struct{}
	closeTerminals   sync.Once
	terminals        atomic.Int32
}

// New builds the panel. secure says it will be served over TLS, servingCert
// is the pair that was opened for it, and listenPort is the port it answers
// on (0 when there is no listener, as in tests).
func New(rpcdURL, version string, secure bool, servingCert string, listenPort int) *Server {
	s := &Server{
		rpcd:        auth.Backend{URL: rpcdURL},
		version:     version,
		servingCert: servingCert,
		logins:      newLoginThrottle(),
		fleetClaims: newLoginThrottle(),
		relayed:     newLoginThrottle(),
		secure:      secure,
		listenPort:  listenPort,
		mux:         http.NewServeMux(),
		revoked:     make(map[string]bool),
		started:     time.Now(),
		applyGate:   make(chan struct{}, 1),

		terminalRecheck:  terminalRecheckEvery,
		terminalsClosing: make(chan struct{}),
	}
	mcpServer := mcp.New(mcp.Deps{Version: version, Started: s.started})
	s.mcpTools = mcpServer.ToolCount()
	s.mux.Handle("/mcp", mcpServer.Handler())
	s.mux.HandleFunc("/", s.handleSPA)
	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("GET /api/me", s.requireAuth(s.handleMe))
	s.mux.HandleFunc("GET /api/whoami", s.requireAuth(s.handleWhoami))
	s.mux.HandleFunc("GET /api/audit", s.requireAuth(s.handleAudit))
	s.mux.HandleFunc("GET /api/email", s.requireAuth(s.handleEmailGet))
	s.mux.HandleFunc("POST /api/email", s.requireAuth(s.handleEmailSet))
	s.mux.HandleFunc("POST /api/email/test", s.requireAuth(s.handleEmailTest))
	s.mux.HandleFunc("GET /api/tokens", s.requireAuth(s.handleTokensList))
	s.mux.HandleFunc("POST /api/tokens", s.requireAuth(s.handleTokenAdd))
	s.mux.HandleFunc("DELETE /api/tokens/{name}", s.requireAuth(s.handleTokenDelete))
	s.mux.HandleFunc("POST /api/pair", s.requireAuth(s.handlePair))
	s.mux.HandleFunc("GET /api/external-access", s.requireAuth(s.handleExternalAccess))
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/board", s.requireAuth(s.handleBoard))
	s.mux.HandleFunc("GET /api/system", s.requireAuth(s.handleSystem))
	s.mux.HandleFunc("POST /api/system/display-name", s.requireAuth(s.handleDisplayNameSet))
	s.mux.HandleFunc("GET /api/version", s.requireAuth(s.handleVersion))
	s.mux.HandleFunc("GET /api/wan", s.requireAuth(s.handleWan))
	s.mux.HandleFunc("GET /api/wan/config", s.requireAuth(s.handleWanConfigGet))
	s.mux.HandleFunc("POST /api/wan/config", s.requireAuth(s.oneApplyAtATime(s.handleWanConfigPost)))
	// Deliberately outside oneApplyAtATime: the plan writes nothing, and
	// refusing to say what a form would do because an apply is in flight
	// helps nobody. POST because it answers about a body, not about state.
	s.mux.HandleFunc("POST /api/wan/config/plan", s.requireAuth(s.handleWanConfigPlan))
	s.mux.HandleFunc("POST /api/wan/public-ip", s.requireAuth(s.handleWanPublicIP))
	s.mux.HandleFunc("GET /api/wan/availability", s.requireAuth(s.handleWanAvailability))
	s.mux.HandleFunc("GET /api/multiwan", s.requireAuth(s.handleMultiWanGet))
	s.mux.HandleFunc("POST /api/multiwan", s.requireAuth(s.handleMultiWanSet))
	s.mux.HandleFunc("POST /api/multiwan/primary", s.requireAuth(s.handleMultiWanPrimary))
	s.mux.HandleFunc("GET /api/wireless", s.requireAuth(s.handleWireless))
	s.mux.HandleFunc("GET /api/leases", s.requireAuth(s.handleLeases))
	s.mux.HandleFunc("GET /api/ipv6", s.requireAuth(s.handleIPv6Get))
	s.mux.HandleFunc("POST /api/ipv6", s.requireAuth(s.handleIPv6Set))
	s.mux.HandleFunc("GET /api/ipv6/passthrough", s.requireAuth(s.handleIPv6PassthroughGet))
	// Web terminal (#1106): ttyd on loopback, proxied behind the panel's
	// session. Never bound to the LAN.
	// Travel repeater (#1101): travelmate, the OpenWrt uplink manager.
	s.mux.HandleFunc("GET /api/repeater", s.requireAuth(s.handleRepeaterGet))
	s.mux.HandleFunc("POST /api/repeater/uplink", s.requireAuth(s.handleRepeaterUplink))
	s.mux.HandleFunc("DELETE /api/repeater/uplink", s.requireAuth(s.handleRepeaterUplinkDelete))
	s.mux.HandleFunc("POST /api/repeater/uplink/enabled", s.requireAuth(s.handleRepeaterUplinkEnabled))
	s.mux.HandleFunc("POST /api/repeater/enabled", s.requireAuth(s.handleRepeaterEnabled))
	s.mux.HandleFunc("POST /api/repeater/scan", s.requireAuth(s.handleRepeaterScan))
	s.mux.HandleFunc("POST /api/repeater/setup", s.requireAuth(s.handleRepeaterSetup))
	// Outgoing VPN (#1512): the local networks through a WireGuard tunnel.
	s.mux.HandleFunc("GET /api/vpnout", s.requireAuth(s.handleVPNOutGet))
	s.mux.HandleFunc("POST /api/vpnout", s.requireAuth(s.handleVPNOutImport))
	s.mux.HandleFunc("DELETE /api/vpnout", s.requireAuth(s.handleVPNOutDelete))
	s.mux.HandleFunc("POST /api/vpnout/enabled", s.requireAuth(s.oneApplyAtATime(s.handleVPNOutEnabled)))
	s.mux.HandleFunc("POST /api/vpnout/networks", s.requireAuth(s.oneApplyAtATime(s.handleVPNOutNetworks)))
	s.mux.HandleFunc("POST /api/vpnout/open", s.requireAuth(s.handleVPNOutOpen))
	// Real certificates (#1104): state of the pair in use, import after
	// vetting, export of what is served.
	s.mux.HandleFunc("GET /api/tls", s.requireAuth(s.handleTLSGet))
	s.mux.HandleFunc("POST /api/tls/import", s.requireAuth(s.handleTLSImport))
	s.mux.HandleFunc("GET /api/tls/export", s.requireOwner(s.handleTLSExport))
	// ACME (#1104): configure OpenWrt's acme package and adopt what it issues.
	s.mux.HandleFunc("GET /api/acme", s.requireAuth(s.handleACMEGet))
	s.mux.HandleFunc("POST /api/acme/issue", s.requireAuth(s.handleACMEIssue))
	s.mux.HandleFunc("POST /api/acme/adopt", s.requireAuth(s.handleACMEAdopt))
	s.mux.HandleFunc("POST /api/acme/renew", s.requireAuth(s.handleACMERenew))
	// WAN over USB (#1102): phone tethering and USB Ethernet as a DHCP WAN.
	// Thermal and fan state (#1138): read-only sysfs view.
	s.mux.HandleFunc("GET /api/thermal", s.requireAuth(s.handleThermalGet))
	// Fan control (#1138): mode and curve, written to the hwmon PWM.
	s.mux.HandleFunc("GET /api/fan", s.requireAuth(s.handleFanGet))
	s.mux.HandleFunc("POST /api/fan", s.requireAuth(s.handleFanSet))
	s.mux.HandleFunc("GET /api/wan/usb", s.requireAuth(s.handleWwanGet))
	s.mux.HandleFunc("POST /api/wan/usb", s.requireAuth(s.handleWwanCreate))
	s.mux.HandleFunc("DELETE /api/wan/usb", s.requireAuth(s.handleWwanDelete))
	s.mux.HandleFunc("POST /api/wan/modem", s.requireAuth(s.handleModemCreate))
	s.mux.HandleFunc("GET /api/terminal", s.requireAuth(s.handleTerminalGet))
	s.mux.HandleFunc("POST /api/terminal", s.requireAuth(s.handleTerminalSet))
	s.mux.HandleFunc("/terminal/", s.requireOwner(s.handleTerminalProxy))
	s.mux.HandleFunc("POST /api/ipv6/passthrough", s.requireAuth(s.handleIPv6PassthroughSet))
	s.mux.HandleFunc("POST /api/password", s.requireAuth(s.handlePasswordSet))
	s.mux.HandleFunc("GET /api/update", s.requireAuth(s.handleUpdateCheck))
	s.mux.HandleFunc("GET /api/update/status", s.requireAuth(s.handleUpdateStatus))
	s.mux.HandleFunc("POST /api/update", s.requireAuth(s.handleUpdateStart))
	s.mux.HandleFunc("GET /api/update/schedule", s.requireAuth(s.handleSysUpdateSchedule))
	s.mux.HandleFunc("PUT /api/update/schedule", s.requireAuth(s.handleSysUpdateSchedulePut))
	s.mux.HandleFunc("GET /api/wireguard", s.requireAuth(s.handleWGGet))
	s.mux.HandleFunc("POST /api/wireguard", s.requireAuth(s.oneApplyAtATime(s.handleWGSet)))
	s.mux.HandleFunc("POST /api/wireguard/endpoint", s.requireAuth(s.handleWGEndpointSet))
	s.mux.HandleFunc("POST /api/wireguard/peers", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerAdd)))
	s.mux.HandleFunc("POST /api/wireguard/peers/qr", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerQR)))
	s.mux.HandleFunc("POST /api/wireguard/peers/delete", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerDelete)))
	s.mux.HandleFunc("POST /api/wireguard/peers/rename", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerRename)))
	s.mux.HandleFunc("POST /api/wireguard/peers/routing", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerRouting)))
	s.mux.HandleFunc("POST /api/wireguard/peers/config", s.requireAuth(s.handleWGPeerConfig))
	s.mux.HandleFunc("POST /api/wireguard/peers/rotate", s.requireAuth(s.oneApplyAtATime(s.handleWGPeerRotate)))
	s.mux.HandleFunc("GET /api/ddns", s.requireAuth(s.handleDDNSGet))
	s.mux.HandleFunc("POST /api/ddns", s.requireAuth(s.handleDDNSSet))
	s.mux.HandleFunc("PUT /api/ddns", s.requireAuth(s.handleDDNSUpdate))
	s.mux.HandleFunc("DELETE /api/ddns", s.requireAuth(s.handleDDNSDelete))
	s.mux.HandleFunc("POST /api/ddns/force", s.requireAuth(s.handleDDNSForce))
	s.mux.HandleFunc("GET /api/banip", s.requireAuth(s.handleBanipGet))
	s.mux.HandleFunc("POST /api/banip/action", s.requireAuth(s.handleBanipAction))
	s.mux.HandleFunc("POST /api/banip/feeds", s.requireAuth(s.handleBanipFeeds))
	s.mux.HandleFunc("POST /api/banip/countries", s.requireAuth(s.handleBanipCountries))
	s.mux.HandleFunc("POST /api/banip/install", s.requireAuth(s.handleBanipInstall))
	s.mux.HandleFunc("POST /api/banip/uninstall", s.requireAuth(s.handleBanipUninstall))
	s.mux.HandleFunc("GET /api/banip/status", s.requireAuth(s.handleBanipStatus))
	s.mux.HandleFunc("POST /api/banip/dismiss-ram-warning", s.requireAuth(s.handleBanipDismissRamWarning))
	s.mux.HandleFunc("GET /api/banip/search", s.requireAuth(s.handleBanipSearch))
	s.mux.HandleFunc("GET /api/banip/allowlist", s.requireAuth(s.handleBanipListGet))
	s.mux.HandleFunc("POST /api/banip/allowlist", s.requireAuth(s.handleBanipListAdd))
	s.mux.HandleFunc("DELETE /api/banip/allowlist", s.requireAuth(s.handleBanipListDelete))
	s.mux.HandleFunc("GET /api/banip/blocklist", s.requireAuth(s.handleBanipListGet))
	s.mux.HandleFunc("POST /api/banip/blocklist", s.requireAuth(s.handleBanipListAdd))
	s.mux.HandleFunc("DELETE /api/banip/blocklist", s.requireAuth(s.handleBanipListDelete))
	s.mux.HandleFunc("GET /api/upnp", s.requireAuth(s.handleUpnpGet))
	s.mux.HandleFunc("GET /api/upnp/status", s.requireAuth(s.handleUpnpStatus))
	s.mux.HandleFunc("POST /api/upnp/action", s.requireAuth(s.handleUpnpAction))
	s.mux.HandleFunc("POST /api/upnp/install", s.requireAuth(s.handleUpnpInstall))
	s.mux.HandleFunc("POST /api/upnp/uninstall", s.requireAuth(s.handleUpnpUninstall))
	s.mux.HandleFunc("POST /api/upnp/rule", s.requireAuth(s.handleUpnpRuleAdd))
	s.mux.HandleFunc("DELETE /api/upnp/rule", s.requireAuth(s.handleUpnpRuleDelete))
	s.mux.HandleFunc("GET /api/sqm", s.requireAuth(s.handleSQMGet))
	s.mux.HandleFunc("POST /api/sqm", s.requireAuth(s.oneApplyAtATime(s.handleSQMSet)))
	s.mux.HandleFunc("POST /api/sqm/test", s.requireAuth(s.handleBufferbloatTest))
	s.mux.HandleFunc("GET /api/sqm/history", s.requireAuth(s.handleBufferbloatHistory))
	s.mux.HandleFunc("GET /api/openvpn", s.requireAuth(s.handleOVPNGet))
	s.mux.HandleFunc("POST /api/openvpn", s.requireAuth(s.handleOVPNSet))
	s.mux.HandleFunc("POST /api/openvpn/clients", s.requireAuth(s.handleOVPNClientAdd))
	s.mux.HandleFunc("POST /api/openvpn/clients/delete", s.requireAuth(s.handleOVPNClientDelete))
	s.mux.HandleFunc("POST /api/openvpn/host", s.requireAuth(s.handleOVPNHostSet))
	s.mux.HandleFunc("GET /api/packages", s.requireAuth(s.handlePackagesGet))
	s.mux.HandleFunc("GET /api/packages/optional", s.requireAuth(s.handleOptionalPackagesGet))
	s.mux.HandleFunc("POST /api/packages/upgrade", s.requireAuth(s.handlePackageUpgrade))
	s.mux.HandleFunc("POST /api/packages/remove", s.requireAuth(s.handlePackagesRemove))
	s.mux.HandleFunc("GET /api/packages/all", s.requireAuth(s.handlePackagesAll))
	s.mux.HandleFunc("POST /api/packages/all/install", s.requireAuth(s.handlePackagesAllInstall))
	s.mux.HandleFunc("POST /api/packages/all/remove", s.requireAuth(s.handlePackagesAllRemove))
	s.mux.HandleFunc("GET /api/iotwifi", s.requireAuth(s.handleIoTGet))
	s.mux.HandleFunc("POST /api/iotwifi", s.requireAuth(s.handleIoTSet))
	s.mux.HandleFunc("GET /api/portforward", s.requireAuth(s.handleFwdGet))
	s.mux.HandleFunc("POST /api/portforward", s.requireAuth(s.handleFwdAdd))
	s.mux.HandleFunc("POST /api/portforward/update", s.requireAuth(s.handleFwdUpdate))
	s.mux.HandleFunc("POST /api/portforward/delete", s.requireAuth(s.handleFwdDelete))
	s.mux.HandleFunc("GET /api/tailscale", s.requireAuth(s.handleTSGet))
	s.mux.HandleFunc("POST /api/tailscale", s.requireAuth(s.handleTSSet))
	s.mux.HandleFunc("POST /api/tailscale/server", s.requireAuth(s.oneApplyAtATime(s.handleTSServer)))
	s.mux.HandleFunc("GET /api/guestwifi", s.requireAuth(s.handleGuestGet))
	s.mux.HandleFunc("POST /api/guestwifi", s.requireAuth(s.handleGuestSet))
	s.mux.HandleFunc("GET /api/mesh", s.requireAuth(s.handleMeshGet))
	s.mux.HandleFunc("POST /api/mesh", s.requireAuth(s.handleMeshSet))
	s.mux.HandleFunc("GET /api/captiveportal", s.requireAuth(s.handleCaptivePortalGet))
	s.mux.HandleFunc("POST /api/captiveportal", s.requireAuth(s.handleCaptivePortalSet))
	s.mux.HandleFunc("POST /api/captiveportal/image", s.requireAuth(s.handleCaptivePortalImage))
	s.mux.HandleFunc("GET /api/snmp", s.requireOwner(s.handleSNMPGet))
	s.mux.HandleFunc("POST /api/snmp", s.requireAuth(s.handleSNMPSet))
	s.mux.HandleFunc("GET /api/mode", s.requireAuth(s.handleMode))
	s.mux.HandleFunc("POST /api/mode", s.requireAuth(s.oneApplyAtATime(s.handleModeSet)))
	// Same change, answered at once: a mode swap restarts the network, and a
	// held POST dies with it (#819). Additive, discovered via async_apply.
	// Not wrapped in oneApplyAtATime: the answer goes out before the work is
	// done, so the job takes the gate itself (#1597).
	s.mux.HandleFunc("POST /api/mode/apply", s.requireAuth(s.handleModeApplySet))
	s.mux.HandleFunc("GET /api/mode/apply", s.requireAuth(s.handleModeApplyGet))
	s.mux.HandleFunc("GET /api/access", s.requireAuth(s.handleAccessGet))
	s.mux.HandleFunc("POST /api/access", s.requireAuth(s.oneApplyAtATime(s.handleAccessSet)))
	s.mux.HandleFunc("GET /api/remote-tunnel", s.requireAuth(s.handleRemoteTunnelGet))
	s.mux.HandleFunc("POST /api/remote-tunnel", s.requireAuth(s.handleRemoteTunnelSet))
	s.mux.HandleFunc("DELETE /api/remote-tunnel", s.requireAuth(s.handleRemoteTunnelDelete))
	s.mux.HandleFunc("POST /api/remote-tunnel/install", s.requireOwner(s.handleRemoteTunnelInstall))
	s.mux.HandleFunc("GET /api/remoteaccess", s.requireAuth(s.handleRemoteGet))
	s.mux.HandleFunc("POST /api/remoteaccess", s.requireAuth(s.oneApplyAtATime(s.handleRemoteSet)))
	s.mux.HandleFunc("GET /api/offload", s.requireAuth(s.handleOffloadGet))
	s.mux.HandleFunc("POST /api/offload", s.requireAuth(s.handleOffloadSet))
	s.mux.HandleFunc("GET /api/mdns", s.requireAuth(s.handleMDNSGet))
	s.mux.HandleFunc("POST /api/mdns", s.requireAuth(s.handleMDNSSet))
	s.mux.HandleFunc("GET /api/wifi", s.requireAuth(s.handleWifiGet))
	// Processes and startup (#1084): read from /proc and /etc/rc.d.
	s.mux.HandleFunc("GET /api/processes", s.requireAuth(s.handleProcessesGet))
	// Services the panel does not manage (#1041).
	s.mux.HandleFunc("GET /api/unmanaged-services", s.requireAuth(s.handleUnmanagedServicesGet))
	// Kernel CVE watch (#1042): the running kernel against the fixed versions.
	s.mux.HandleFunc("GET /api/kernel-cve", s.requireAuth(s.handleKernelCVEGet))
	s.mux.HandleFunc("GET /api/release-support", s.requireAuth(s.handleReleaseSupportGet))
	s.mux.HandleFunc("GET /api/startup", s.requireAuth(s.handleStartupGet))
	s.mux.HandleFunc("POST /api/startup", s.requireAuth(s.handleStartupSet))
	s.mux.HandleFunc("GET /api/cron", s.requireAuth(s.handleCronGet))
	s.mux.HandleFunc("POST /api/cron", s.requireAuth(s.handleCronAdd))
	s.mux.HandleFunc("POST /api/cron/delete", s.requireAuth(s.handleCronDelete))
	// apk trust (#1083): the keys apk accepts and the world's pins.
	s.mux.HandleFunc("GET /api/apk/trust", s.requireAuth(s.handleApkTrustGet))
	s.mux.HandleFunc("POST /api/apk/pin", s.requireAuth(s.handleApkPinSet))
	s.mux.HandleFunc("GET /api/wifi/key", s.requireOwner(s.handleWifiKey))
	s.mux.HandleFunc("POST /api/wifi", s.requireAuth(s.oneApplyAtATime(s.handleWifiSet)))
	// Does this WiFi edit cut the link of the browser asking? (#1226) Read
	// only, and it answers from the live association of the request's own IP.
	s.mux.HandleFunc("POST /api/wifi/assess", s.requireAuth(s.handleWifiAssess))
	s.mux.HandleFunc("POST /api/wifi/radio", s.requireAuth(s.oneApplyAtATime(s.handleWifiRadioSet)))
	s.mux.HandleFunc("GET /api/wifischedule", s.requireAuth(s.handleWifiScheduleGet))
	s.mux.HandleFunc("POST /api/wifischedule", s.requireAuth(s.handleWifiScheduleSet))
	s.mux.HandleFunc("GET /api/wifichan", s.requireAuth(s.handleWifiChanGet))
	s.mux.HandleFunc("GET /api/wifi/radar", s.requireAuth(s.handleWifiRadarGet))
	s.mux.HandleFunc("POST /api/wifichan", s.requireAuth(s.handleWifiChanSet))
	s.mux.HandleFunc("GET /api/lan", s.requireAuth(s.handleLANGet))
	s.mux.HandleFunc("POST /api/lan", s.requireAuth(s.oneApplyAtATime(s.handleLANSet)))
	// Risk of the change, before applying it (#1158): what the confirmation
	// dialog needs to say in concrete terms.
	s.mux.HandleFunc("POST /api/lan/assess", s.requireAuth(s.handleLANAssess))
	s.mux.HandleFunc("POST /api/mode/assess", s.requireAuth(s.handleModeAssess))
	s.mux.HandleFunc("POST /api/lan/dhcp", s.requireAuth(s.handleDHCPSet))
	s.mux.HandleFunc("POST /api/lan/reservation", s.requireAuth(s.handleReservationSet))
	s.mux.HandleFunc("POST /api/lan/reservation/update", s.requireAuth(s.handleReservationUpdate))
	s.mux.HandleFunc("POST /api/lan/reservations/clear", s.requireAuth(s.handleReservationsClear))
	s.mux.HandleFunc("GET /api/dns", s.requireAuth(s.handleDNSGet))
	s.mux.HandleFunc("GET /api/time", s.requireAuth(s.handleTimeGet))
	s.mux.HandleFunc("POST /api/time", s.requireAuth(s.handleTimeSet))
	s.mux.HandleFunc("POST /api/dns", s.requireAuth(s.handleDNSSet))
	s.mux.HandleFunc("POST /api/dns/adguard/action", s.requireAuth(s.handleAdGuardAction))
	s.mux.HandleFunc("GET /api/dns/adguard/credentials", s.requireOwner(s.handleAdGuardCredentials))
	s.mux.HandleFunc("POST /api/dns/adguard/protection", s.requireAuth(s.handleAdGuardProtection))
	s.mux.HandleFunc("GET /api/dns/adguard/fallback", s.requireAuth(s.handleAdGuardFallbackGet))
	s.mux.HandleFunc("GET /api/dns/adguard/jail", s.requireAuth(s.handleAdGuardJailGet))
	s.mux.HandleFunc("POST /api/dns/adguard/forwarders", s.requireAuth(s.handleAdGuardForwarders))
	s.mux.HandleFunc("POST /api/dns/adguard/clients", s.requireAuth(s.oneApplyAtATime(s.handleAdGuardClients)))
	s.mux.HandleFunc("POST /api/dns/doh/action", s.requireAuth(s.handleAdGuardDoH))
	s.mux.HandleFunc("POST /api/dns/hosts", s.requireAuth(s.handleDNSHostsSet))
	s.mux.HandleFunc("GET /api/netdev", s.requireAuth(s.handleNetDev))
	s.mux.HandleFunc("GET /api/ethports", s.requireAuth(s.handleEthPorts))
	s.mux.HandleFunc("GET /api/topology", s.requireAuth(s.handleTopologyGet))
	s.mux.HandleFunc("GET /api/usteer", s.requireAuth(s.handleUsteer))
	s.mux.HandleFunc("GET /api/usteer/profile", s.requireAuth(s.handleUsteerProfile))
	s.mux.HandleFunc("POST /api/usteer/config", s.requireAuth(s.oneApplyAtATime(s.handleUsteerSetConfig)))
	s.mux.HandleFunc("POST /api/usteer/start", s.requireAuth(s.handleUsteerStart))
	s.mux.HandleFunc("GET /api/clients", s.requireAuth(s.handleClients))
	s.mux.HandleFunc("GET /api/l2clients", s.requireAuth(s.handleL2Clients))
	s.mux.HandleFunc("GET /api/clients/blocked", s.requireAuth(s.handleClientsBlocked))
	s.mux.HandleFunc("GET /api/clients/restrictions", s.requireAuth(s.handleClientRestrictions))
	s.mux.HandleFunc("GET /api/clients/meta", s.requireAuth(s.handleClientMeta))
	s.mux.HandleFunc("POST /api/clients/meta", s.requireAuth(s.handleSetClientMeta))
	s.mux.HandleFunc("POST /api/clients/reserve", s.requireAuth(s.handleClientReserve))
	s.mux.HandleFunc("POST /api/clients/block", s.requireAuth(s.handleClientBlock))
	s.mux.HandleFunc("POST /api/clients/kick", s.requireAuth(s.handleClientKick))
	s.mux.HandleFunc("GET /api/parental", s.requireAuth(s.handleParentalGet))
	s.mux.HandleFunc("POST /api/parental", s.requireAuth(s.handleParentalSet))
	s.mux.HandleFunc("DELETE /api/parental", s.requireAuth(s.handleParentalDelete))
	s.mux.HandleFunc("GET /api/restrictions", s.requireAuth(s.handleRestrictionsGet))
	s.mux.HandleFunc("POST /api/restrictions/resume", s.requireAuth(s.handleRestrictionsResume))
	s.mux.HandleFunc("GET /api/config/snapshots", s.requireAuth(s.handleSnapshotsList))
	// Per-change history with undo (#1223): what the panel changed, and the
	// state to put back. Undo goes through the same confirm window.
	s.mux.HandleFunc("GET /api/changes", s.requireAuth(s.handleChangesList))
	s.mux.HandleFunc("POST /api/changes/undo", s.requireAuth(s.oneApplyAtATime(s.handleChangeUndo)))
	s.mux.HandleFunc("POST /api/config/snapshot", s.requireAuth(s.handleSnapshotCreate))
	s.mux.HandleFunc("DELETE /api/config/snapshot", s.requireAuth(s.handleSnapshotDelete))
	s.mux.HandleFunc("GET /api/config/diff", s.requireAuth(s.handleSnapshotDiff))
	s.mux.HandleFunc("POST /api/config/rollback", s.requireAuth(s.handleSnapshotRollback))
	s.mux.HandleFunc("GET /api/config/snapshot/export", s.requireOwner(s.handleSnapshotExport))
	s.mux.HandleFunc("GET /api/config/confirm", s.requireAuth(s.handleConfirmStatus))
	s.mux.HandleFunc("POST /api/config/confirm", s.requireAuth(s.handleConfirmKeep))
	s.mux.HandleFunc("POST /api/config/confirm/rollback", s.requireAuth(s.handleConfirmRevert))
	// Pending UCI changes left by another session, surfaced before NetGrip
	// commits the same config and sweeps them along.
	s.mux.HandleFunc("GET /api/uci/changes", s.requireAuth(s.handleUCIChanges))
	s.mux.HandleFunc("POST /api/ports/bounce", s.requireAuth(s.handlePortBounce))
	s.mux.HandleFunc("POST /api/ports/block", s.requireAuth(s.handlePortBlock))
	s.mux.HandleFunc("GET /api/ports/roles", s.requireAuth(s.handlePortRolesGet))
	s.mux.HandleFunc("POST /api/ports/role", s.requireAuth(s.oneApplyAtATime(s.handlePortRoleSet)))
	s.mux.HandleFunc("POST /api/ports/mac", s.requireAuth(s.oneApplyAtATime(s.handlePortMACSet)))
	s.mux.HandleFunc("GET /api/vlans", s.requireAuth(s.handleVLANsGet))
	s.mux.HandleFunc("POST /api/vlans", s.requireAuth(s.oneApplyAtATime(s.handleVLANsSet)))
	s.mux.HandleFunc("DELETE /api/vlans", s.requireAuth(s.oneApplyAtATime(s.handleVLANsDelete)))
	s.mux.HandleFunc("GET /api/vlans/networks", s.requireAuth(s.handleVLANNetworksGet))
	s.mux.HandleFunc("GET /api/vlans/capabilities", s.requireAuth(s.handleVLANCapabilitiesGet))
	// What this router can do (#1157): one cached probe for every optional
	// dependency, so a control can be disabled with the reason.
	s.mux.HandleFunc("GET /api/capabilities", s.requireAuth(s.handleCapabilitiesGet))
	s.mux.HandleFunc("GET /api/vlans/trunk-suggestion", s.requireAuth(s.handleVLANTrunkSuggestion))
	s.mux.HandleFunc("POST /api/vlans/network", s.requireAuth(s.oneApplyAtATime(s.handleVLANNetworkSet)))
	s.mux.HandleFunc("DELETE /api/vlans/network", s.requireAuth(s.oneApplyAtATime(s.handleVLANNetworkDelete)))
	s.mux.HandleFunc("GET /api/vlans/snmp", s.requireAuth(s.handleVLANSNMPGet))
	s.mux.HandleFunc("POST /api/vlans/snmp", s.requireAuth(s.handleVLANSNMPSet))
	// Q-BRIDGE writes for a third-party switch (#956): confirm the switch
	// accepts SETs, then change membership of one existing VLAN.
	s.mux.HandleFunc("POST /api/vlans/snmp/confirm", s.requireAuth(s.handleVLANSNMPConfirm))
	s.mux.HandleFunc("POST /api/vlans/snmp/membership", s.requireAuth(s.handleVLANSNMPMembership))
	s.mux.HandleFunc("POST /api/vlans/snmp/plan", s.requireAuth(s.handleVLANSNMPPlan))
	s.mux.HandleFunc("GET /api/stp", s.requireAuth(s.handleSTPGet))
	s.mux.HandleFunc("POST /api/stp/bridge", s.requireAuth(s.handleSTPBridgeSet))
	s.mux.HandleFunc("POST /api/stp/port", s.requireAuth(s.handleSTPPortSet))
	s.mux.HandleFunc("GET /api/physports", s.requireAuth(s.handlePhysPortsGet))
	s.mux.HandleFunc("POST /api/physports/port", s.requireAuth(s.handlePhysPortSet))
	s.mux.HandleFunc("GET /api/lag", s.requireAuth(s.handleLAGGet))
	s.mux.HandleFunc("POST /api/lag", s.requireAuth(s.handleLAGSet))
	s.mux.HandleFunc("DELETE /api/lag", s.requireAuth(s.handleLAGDelete))
	s.mux.HandleFunc("GET /api/https", s.requireAuth(s.handleHTTPSGet))
	s.mux.HandleFunc("POST /api/https", s.requireAuth(s.handleHTTPSSet))
	s.mux.HandleFunc("POST /api/wol", s.requireAuth(s.handleWoL))
	s.mux.HandleFunc("GET /api/cpu", s.requireAuth(s.handleCPUGet))
	s.mux.HandleFunc("GET /api/nlbwmon", s.requireAuth(s.handleNlbwmonGet))
	s.mux.HandleFunc("GET /api/nlbwmon/top", s.requireAuth(s.handleNlbwmonTopGet))
	s.mux.HandleFunc("POST /api/nlbwmon", s.requireAuth(s.handleNlbwmonSet))
	s.mux.HandleFunc("GET /api/firewall", s.requireAuth(s.handleFirewallGet))
	s.mux.HandleFunc("GET /api/firewall/dmz", s.requireAuth(s.handleDMZGet))
	s.mux.HandleFunc("POST /api/firewall/dmz", s.requireAuth(s.handleDMZSet))
	s.mux.HandleFunc("POST /api/firewall", s.requireAuth(s.oneApplyAtATime(s.handleFirewallAddRule)))
	s.mux.HandleFunc("DELETE /api/firewall", s.requireAuth(s.oneApplyAtATime(s.handleFirewallDelRule)))
	s.mux.HandleFunc("POST /api/firewall/update", s.requireAuth(s.oneApplyAtATime(s.handleFirewallUpdateRule)))
	s.mux.HandleFunc("GET /api/switch", s.requireAuth(s.handleSwitchGet))
	s.mux.HandleFunc("POST /api/switch", s.requireAuth(s.handleSwitchSet))
	s.mux.HandleFunc("GET /api/port-stats", s.requireAuth(s.handlePortStatsGet))
	s.mux.HandleFunc("GET /api/switch/modes", s.requireAuth(s.handleSwitchModesGet))
	s.mux.HandleFunc("POST /api/switch/modes", s.requireAuth(s.oneApplyAtATime(s.handleSwitchModesApply)))
	s.mux.HandleFunc("GET /api/poe", s.requireAuth(s.handlePoEGet))
	s.mux.HandleFunc("POST /api/poe/schedule", s.requireAuth(s.handlePoESchedule))
	s.mux.HandleFunc("GET /api/poe/watchdog", s.requireAuth(s.handlePoEWatchdogGet))
	s.mux.HandleFunc("POST /api/poe/watchdog", s.requireAuth(s.handlePoEWatchdogSet))
	s.mux.HandleFunc("GET /api/port-templates", s.requireAuth(s.handlePortTemplatesGet))
	s.mux.HandleFunc("POST /api/port-templates", s.requireAuth(s.handlePortTemplatesSave))
	s.mux.HandleFunc("DELETE /api/port-templates", s.requireAuth(s.handlePortTemplatesDelete))
	s.mux.HandleFunc("POST /api/port-templates/apply", s.requireAuth(s.oneApplyAtATime(s.handlePortTemplatesApply)))
	s.mux.HandleFunc("GET /api/roles", s.requireAuth(s.handleRolesGet))
	s.mux.HandleFunc("POST /api/roles", s.requireAuth(s.oneApplyAtATime(s.handleRolesApply)))
	s.mux.HandleFunc("GET /api/dpi", s.requireAuth(s.handleDPIGet))
	s.mux.HandleFunc("GET /api/dpi/apps", s.requireAuth(s.handleDPIAppsGet))
	s.mux.HandleFunc("GET /api/dpi/timeline", s.requireAuth(s.handleDPITimelineGet))
	s.mux.HandleFunc("GET /api/dpi/domains", s.requireAuth(s.handleDPIDomainsGet))
	s.mux.HandleFunc("GET /api/netifyd", s.requireAuth(s.handleNetifydGet))
	s.mux.HandleFunc("POST /api/netifyd", s.requireAuth(s.handleNetifydSet))
	s.mux.HandleFunc("GET /api/history", s.requireAuth(s.handleHistoryGet))
	s.mux.HandleFunc("GET /api/igmp", s.requireAuth(s.handleIGMPGet))
	s.mux.HandleFunc("POST /api/igmp", s.requireAuth(s.handleIGMPSet))
	s.mux.HandleFunc("GET /api/loops", s.requireAuth(s.handleLoops))
	s.mux.HandleFunc("GET /api/selfupdate", s.requireAuth(s.handleSelfUpdateCheck))
	s.mux.HandleFunc("GET /api/announcement", s.requireAuth(s.handleAnnouncement))
	s.mux.HandleFunc("GET /api/selfupdate/status", s.requireAuth(s.handleSelfUpdateStatus))
	s.mux.HandleFunc("POST /api/selfupdate", s.requireAuth(s.handleSelfUpdateApply))
	s.mux.HandleFunc("GET /api/selfupdate/schedule", s.requireAuth(s.handleSelfUpdateSchedule))
	s.mux.HandleFunc("PUT /api/selfupdate/schedule", s.requireAuth(s.handleSelfUpdateSchedulePut))
	s.mux.HandleFunc("GET /api/wizard", s.requireAuth(s.handleWizardGet))
	s.mux.HandleFunc("GET /api/wizard/setup", s.requireAuth(s.handleWizardSetupGet))
	s.mux.HandleFunc("POST /api/wizard/setup", s.requireAuth(s.handleWizardSetupPost))
	s.mux.HandleFunc("POST /api/wizard/packages", s.requireAuth(s.handleWizardPackages))
	s.mux.HandleFunc("GET /api/wizard/job", s.requireAuth(s.handleInstallJobGet))
	s.mux.HandleFunc("POST /api/wizard/complete", s.requireAuth(s.handleWizardComplete))
	s.mux.HandleFunc("POST /api/wizard/reset", s.requireAuth(s.handleWizardReset))
	s.mux.HandleFunc("GET /api/drift", s.requireAuth(s.handleDriftGet))
	// Owner only: alerts carry client names and MACs to the subscribed device.
	s.mux.HandleFunc("GET /api/push", s.requireOwner(s.handlePushKey))
	s.mux.HandleFunc("POST /api/push/subscribe", s.requireOwner(s.handlePushSubscribe))
	s.mux.HandleFunc("POST /api/push/unsubscribe", s.requireOwner(s.handlePushUnsubscribe))
	s.mux.HandleFunc("POST /api/push/test", s.requireOwner(s.handlePushTest))
	s.mux.HandleFunc("GET /api/telegram", s.requireAuth(s.handleTelegramGet))
	s.mux.HandleFunc("POST /api/telegram", s.requireAuth(s.handleTelegramSet))
	s.mux.HandleFunc("POST /api/telegram/test", s.requireAuth(s.handleTelegramTest))
	s.mux.HandleFunc("GET /api/ntfy", s.requireAuth(s.handleNtfyGet))
	s.mux.HandleFunc("POST /api/ntfy", s.requireAuth(s.handleNtfySet))
	s.mux.HandleFunc("POST /api/ntfy/test", s.requireAuth(s.handleNtfyTest))
	s.mux.HandleFunc("GET /api/fleet", s.requireAuth(s.handleFleetGet))
	s.mux.HandleFunc("POST /api/fleet/pair", s.requireFleetPair(s.handleFleetPair))
	s.mux.HandleFunc("POST /api/fleet/claim", s.requireOwner(s.handleFleetClaim))
	s.mux.HandleFunc("POST /api/fleet/claim/confirm", s.requireOwner(s.handleFleetClaimConfirm))
	s.mux.HandleFunc("POST /api/fleet/claim/complete", s.handleFleetClaimComplete)
	s.mux.HandleFunc("POST /api/fleet/handover", s.requireFleetGateway(s.handleFleetHandover))
	s.mux.HandleFunc("POST /api/fleet/takeover", s.requireOwner(s.handleFleetTakeover))
	s.mux.HandleFunc("POST /api/fleet/leave", s.requireOwner(s.handleFleetLeave))
	s.mux.HandleFunc("POST /api/fleet", s.requireFleetGateway(s.handleFleetAdd))
	s.mux.HandleFunc("DELETE /api/fleet", s.requireFleetGateway(s.handleFleetDelete))
	s.mux.HandleFunc("POST /api/fleet/address", s.requireFleetGateway(s.handleFleetAddressSet))
	s.mux.HandleFunc("POST /api/fleet/certificate", s.requireOwner(s.handleFleetCertificateAccept))
	s.mux.HandleFunc("POST /api/fleet/check", s.requireAuth(s.handleFleetCheck))
	s.mux.HandleFunc("POST /api/fleet/check-all", s.requireAuth(s.handleFleetCheckAll))
	s.mux.HandleFunc("POST /api/fleet/update", s.requireFleetGateway(s.handleFleetUpdate))
	s.mux.HandleFunc("POST /api/fleet/reboot", s.requireFleetGateway(s.handleFleetReboot))
	s.mux.HandleFunc("POST /api/fleet/sqm", s.requireFleetGateway(s.handleFleetSQM))
	s.mux.HandleFunc("POST /api/fleet/wifi", s.requireFleetGateway(s.handleFleetWifi))
	s.mux.HandleFunc("GET /api/fleet/monitor", s.requireAuth(s.handleFleetMonitor))
	s.mux.HandleFunc("GET /api/fleet/discovery-config", s.requireAuth(s.handleFleetDiscoveryConfigGet))
	s.mux.HandleFunc("POST /api/fleet/discovery-config", s.requireAuth(s.handleFleetDiscoveryConfigSet))
	s.mux.HandleFunc("GET /api/fleet/discovered", s.requireAuth(s.handleFleetDiscovered))
	s.mux.HandleFunc("POST /api/fleet/adopt", s.requireFleetGateway(s.handleFleetAdopt))
	s.mux.HandleFunc("GET /api/fleet/usteer/preflight", s.requireAuth(s.handleFleetUsteerPreflight))
	s.mux.HandleFunc("POST /api/fleet/usteer", s.requireFleetGateway(s.handleFleetUsteerApply))
	s.mux.HandleFunc("GET /api/fleet/topology", s.requireAuth(s.handleFleetTopologyGet))
	s.mux.HandleFunc("POST /api/fleet/read-token", s.requireOwner(s.handleFleetReadToken))
	s.mux.HandleFunc("POST /api/fleet/roster", s.requireOwner(s.handleFleetRosterSet))
	s.mux.HandleFunc("GET /api/fleet/wifi-drift", s.requireAuth(s.handleFleetWifiDrift))
	s.mux.HandleFunc("GET /api/fleet/drift", s.requireAuth(s.handleFleetDrift))
	// Fleet relay (#1557): the manager forwards to a member, and the member
	// treats what arrives that way as coming from outside.
	// Any token of the manager opens the relay, a viewer one too: the manager
	// writes nothing itself, and the node's own token decides what may be
	// done there (the app keeps a viewer token of the manager).
	s.mux.HandleFunc(relayPrefix, s.authGuard(s.handleFleetRelay, true))
	s.mux.HandleFunc(relayedPrefix+"/", s.handleRelayed)
	s.mux.HandleFunc("POST /api/fleet/drift/baseline", s.requireFleetGateway(s.handleFleetDriftBaseline))
	s.mux.HandleFunc("POST /api/cable-test", s.requireAuth(s.handleCableTestRun))
	s.mux.HandleFunc("GET /api/diagnostics/selftest", s.requireAuth(s.handleDiagnosticsSelfTest))
	s.mux.HandleFunc("GET /api/logs", s.requireAuth(s.handleDeviceLogs))
	s.mux.HandleFunc("GET /api/leds", s.requireAuth(s.handleLEDs))
	s.mux.HandleFunc("GET /api/leds/edit", s.requireAuth(s.handleLEDEditGet))
	s.mux.HandleFunc("POST /api/leds/edit", s.requireAuth(s.handleLEDEditSet))
	s.mux.HandleFunc("POST /api/leds/add", s.requireAuth(s.handleLEDAdd))
	s.mux.HandleFunc("POST /api/leds/delete", s.requireAuth(s.handleLEDDelete))
	s.mux.HandleFunc("POST /api/diagnostics", s.requireAuth(s.handleDiagnosticsRun))
	s.mux.HandleFunc("GET /api/speedtest", s.requireAuth(s.handleSpeedTestStatus))
	s.mux.HandleFunc("POST /api/speedtest", s.requireAuth(s.handleSpeedTestStart))
	s.mux.HandleFunc("PUT /api/speedtest/config", s.requireAuth(s.handleSpeedTestConfig))
	s.mux.HandleFunc("GET /api/storm", s.requireAuth(s.handleStormGet))
	s.mux.HandleFunc("POST /api/storm", s.requireAuth(s.handleStormSet))
	s.mux.HandleFunc("GET /api/mirror", s.requireAuth(s.handleMirrorGet))
	s.mux.HandleFunc("GET /api/management-port", s.requireAuth(s.handleManagementPortGet))
	s.mux.HandleFunc("POST /api/mirror", s.requireAuth(s.handleMirrorSet))
	s.mux.HandleFunc("GET /api/ratelimit", s.requireAuth(s.handleRateGet))
	s.mux.HandleFunc("POST /api/ratelimit", s.requireAuth(s.handleRateSet))
	s.mux.HandleFunc("GET /api/client-limits", s.requireAuth(s.handleClientLimitsGet))
	s.mux.HandleFunc("POST /api/client-limits", s.requireAuth(s.handleClientLimitsSet))
	// Installing what shaping needs changes the firmware: owner only, and a
	// separate route so the limits form never installs anything by surprise.
	s.mux.HandleFunc("POST /api/client-limits/install", s.requireOwner(s.handleClientLimitsInstall))
	s.mux.HandleFunc("GET /api/port-isolation", s.requireAuth(s.handlePortIsolationGet))
	s.mux.HandleFunc("POST /api/port-isolation", s.requireAuth(s.handlePortIsolationSet))
	s.mux.HandleFunc("GET /api/port-security", s.requireAuth(s.handlePortSecurityGet))
	s.mux.HandleFunc("POST /api/port-security/learning", s.requireAuth(s.handlePortSecurityLearningSet))
	s.mux.HandleFunc("POST /api/port-security/fdb", s.requireAuth(s.handlePortSecurityFdbSet))
	s.mux.HandleFunc("GET /api/storage", s.requireAuth(s.handleStorageGet))
	s.mux.HandleFunc("POST /api/storage", s.requireAuth(s.handleStorageSet))
	s.mux.HandleFunc("POST /api/storage/install", s.requireAuth(s.handleStorageInstall))
	s.mux.HandleFunc("POST /api/storage/mount", s.requireAuth(s.handleStorageMount))
	s.mux.HandleFunc("POST /api/storage/unmount", s.requireAuth(s.handleStorageUnmount))
	s.mux.HandleFunc("POST /api/storage/paths", s.requireAuth(s.handleStoragePaths))
	s.mux.HandleFunc("POST /api/storage/webdav", s.requireAuth(s.handleWebDAVSet))
	s.mux.HandleFunc("POST /api/storage/webdav/password", s.requireAuth(s.handleWebDAVPassword))
	s.mux.HandleFunc("GET /api/disk", s.requireAuth(s.handleDiskGet))
	s.mux.HandleFunc("POST /api/disk/clean", s.requireAuth(s.handleDiskClean))
	s.mux.HandleFunc("GET /api/mac-acl", s.requireAuth(s.handleMACACLGet))
	s.mux.HandleFunc("POST /api/mac-acl", s.requireAuth(s.handleMACACLSet))
	s.mux.HandleFunc("GET /api/netpulse", s.requireAuth(s.handleNetPulseGet))
	s.mux.HandleFunc("POST /api/netpulse", s.requireAuth(s.handleNetPulseSet))
	s.mux.HandleFunc("GET /api/mqtt", s.requireAuth(s.handleMQTTGet))
	s.mux.HandleFunc("PUT /api/mqtt", s.requireAuth(s.handleMQTTSet))
	s.mux.HandleFunc("GET /api/mcp", s.requireOwner(s.handleMCPGet))
	s.mux.HandleFunc("PUT /api/mcp", s.requireAuth(s.handleMCPSet))
	s.mux.HandleFunc("POST /api/mcp/token", s.requireAuth(s.handleMCPNewToken))
	s.mux.HandleFunc("POST /api/mqtt/test", s.requireAuth(s.handleMQTTTest))
	s.mux.HandleFunc("POST /api/reboot", s.requireAuth(s.handleReboot))
	s.mux.HandleFunc("GET /api/quotas", s.requireAuth(s.handleQuotaGet))
	s.mux.HandleFunc("POST /api/quotas", s.requireAuth(s.handleQuotaSet))
	s.mux.HandleFunc("DELETE /api/quotas", s.requireAuth(s.handleQuotaDelete))
	s.mux.HandleFunc("GET /api/push-config", s.requireOwner(s.handlePushConfigGet))
	s.mux.HandleFunc("POST /api/push-config", s.requireAuth(s.handlePushConfigSet))
	s.mux.HandleFunc("POST /api/push-config/push", s.requireAuth(s.handlePushSnapshot))
	s.mux.HandleFunc("GET /api/lanservices", s.requireAuth(s.handleLanServicesGet))
	s.mux.HandleFunc("POST /api/lanservices", s.requireAuth(s.handleLanServicesPost))
	s.mux.HandleFunc("POST /api/lanservices/discover", s.requireAuth(s.handleLanServicesDiscover))
	s.mux.HandleFunc("DELETE /api/lanservices", s.requireAuth(s.handleLanServicesDelete))
	s.mux.HandleFunc("POST /api/executor/apply", s.handleExecutorApply)
	s.mux.HandleFunc("GET /api/executor/token", s.requireOwner(s.handleExecutorToken))
	s.mux.HandleFunc("POST /api/netpulse/agent/restart", s.handleAgentRestart)
	s.mux.HandleFunc("POST /api/netpulse/discovery", s.requireOwner(s.handleNetPulseDiscoverySet))
	s.mux.HandleFunc("POST /api/netpulse/discovery/confirm", s.requireOwner(s.handleNetPulseConfirm))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	frameHeaders(w.Header())
	s.mux.ServeHTTP(w, r)
}

// handleSPA serves the embedded frontend with SPA fallback to index.html.
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	dist, err := fs.Sub(distFS, "dist")
	if err != nil {
		http.Error(w, "frontend not embedded", http.StatusInternalServerError)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path != "" {
		if f, err := dist.Open(path); err == nil {
			f.Close()
			// Built assets carry a content hash in their name, so a change
			// produces a different URL: they can be cached forever.
			if strings.HasPrefix(path, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			// Go's builtin MIME table does not know .webmanifest and the
			// router has no /etc/mime.types, so without this the browser
			// gets it as text and ignores the manifest.
			if strings.HasSuffix(path, ".webmanifest") {
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			http.FileServer(http.FS(dist)).ServeHTTP(w, r)
			return
		}
		if serveCompressedAsset(w, r, dist, path) {
			return
		}
	}
	data, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		http.Error(w, "frontend not embedded", http.StatusInternalServerError)
		return
	}
	// index.html must never be cached: it is what names the hashed bundle.
	// Served without this, a browser reuses the old copy after an upgrade
	// and keeps loading the previous frontend against the new backend —
	// which looks like a bug in whatever changed, not like a stale page.
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", pagePolicy(data))
	w.Write(data)
}

func serveCompressedAsset(w http.ResponseWriter, r *http.Request, files fs.FS, name string) bool {
	compressed, err := fs.ReadFile(files, name+".gz")
	if err != nil {
		return false
	}
	if contentType := mime.TypeByExtension(path.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed)
		return true
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		http.Error(w, "invalid embedded asset", http.StatusInternalServerError)
		return true
	}
	defer reader.Close()
	_, _ = io.Copy(w, reader)
	return true
}

func acceptsGzip(header string) bool {
	for _, value := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(value), ";")
		if strings.EqualFold(strings.TrimSpace(parts[0]), "gzip") {
			for _, parameter := range parts[1:] {
				if strings.TrimSpace(parameter) == "q=0" {
					return false
				}
			}
			return true
		}
	}
	return false
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// writeLoginThrottled answers a login that has to wait before trying again.
func writeLoginThrottled(w http.ResponseWriter, wait time.Duration) {
	seconds := int(wait.Seconds()) + 1
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests,
		fmt.Sprintf("too many attempts, try again in %d seconds", seconds))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// Login is outside requireAuth, so it needs the guard of its own. A page
	// on another port of the router cannot read the answer, but it can make
	// the browser send the POST, and a login that succeeds installs a
	// session cookie: the victim then browses the panel as whoever the page
	// chose, which is the inverse of the usual theft (#1334). It also stops
	// a foreign page from burning the per-address attempt budget.
	if crossSiteBrowserWrite(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	addr := clientAddr(r)
	if wait := s.logins.retryAfter(addr); wait > 0 {
		writeLoginThrottled(w, wait)
		return
	}
	var req loginRequest
	// Bounded like the remote door's login: the body is decoded before the
	// password is checked, so without a limit anyone who reaches the port
	// decides how much memory the panel spends on it. Decoded before the
	// guard below, so a request that is still arriving does not hold the
	// others of its address.
	malformed := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
	if req.Username == "" {
		req.Username = "root"
	}
	check := s.logins.check(r.Context(), addr, func() (bool, error) {
		// A body that did not parse spends an attempt: it reached this far
		// and the panel is not going to tell anyone apart by it.
		//
		// Root is the only account of the panel (ADR-002), and any other
		// name is refused like a wrong password.
		if malformed != nil || req.Username != "root" {
			return false, nil
		}
		return s.rpcd.ValidatePassword(req.Username, req.Password)
	})
	if !check.Ran {
		writeLoginThrottled(w, check.Wait)
		return
	}
	if check.Err != nil {
		log.Printf("login: rpcd validation error: %v", check.Err)
		writeError(w, http.StatusBadGateway, "rpcd unreachable")
		return
	}
	if !check.OK {
		if malformed != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		// Logged because this is the router's root password: a panel that
		// accepts it should say when it was offered and refused. It is
		// also the only way to tell a rejected attempt from one that never
		// arrived, which is a real question when a browser is holding a
		// cookie it will not replace.
		if check.Wait > 0 {
			log.Printf("login: refused for %q from %s, throttled for %s", req.Username, addr, check.Wait)
		} else {
			log.Printf("login: refused for %q from %s", req.Username, addr)
		}
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	ttl := time.Duration(modules.PanelSessionTTLMinutes()) * time.Minute
	token, err := auth.NewSessionToken(ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session token")
		return
	}
	s.logins.succeeded(addr)
	cookie := s.sessionCookieFor(token, int(ttl.Seconds()))
	http.SetCookie(w, cookie)
	log.Printf("login: accepted for %q from %s, session cookie %q (secure=%v)",
		req.Username, addr, cookie.Name, cookie.Secure)
	w.WriteHeader(http.StatusNoContent)
}

// clientAddr is the peer address without the port, for the log.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// sessionCookie reads the session cookie under the name that belongs to the
// current transport, and accepts the other as a fallback: between a change of
// scheme and the next login, either may arrive.
//
// The second return value says the fallback name was the one that matched,
// which is what lets a session carry across the switch without also letting a
// token issued in clear keep its old, weaker cookie forever.
func (s *Server) sessionCookie(r *http.Request) (*http.Cookie, bool, error) {
	if c, err := r.Cookie(s.sessionCookieName()); err == nil {
		return c, false, nil
	}
	// Any other name we have ever issued. Whichever answers, the session is
	// real and is moved onto the current name by the caller.
	for _, name := range s.otherSessionCookieNames() {
		if c, err := r.Cookie(name); err == nil {
			return c, true, nil
		}
	}
	// Never (nil, nil): the caller reads c.Value straight after checking
	// the error, so a nil error with no cookie would panic the handler.
	return nil, false, http.ErrNoCookie
}

// sessionCookieName is the name that belongs to the current transport.
func (s *Server) sessionCookieName() string {
	if s.secure {
		return secureSessionCookie
	}
	return httpSessionCookie
}

// otherSessionCookieNames are the names a session may still arrive under.
func (s *Server) otherSessionCookieNames() []string {
	if s.secure {
		return []string{httpSessionCookie, legacySessionCookie}
	}
	// Not secureSessionCookie: a browser never sends a __Secure- cookie
	// over plain HTTP, so asking for it would only ever find nothing.
	return []string{legacySessionCookie}
}

// reissueUnderCurrentName moves a session to the cookie name this transport
// should be using, and expires the one it arrived under.
//
// Over TLS that matters: the __Secure- prefix buys nothing while the plain
// name stays an accepted alias, so a token issued over plain HTTP - one that
// may have been read off the LAN - would otherwise keep working, unprotected,
// for the rest of its life.
func (s *Server) reissueUnderCurrentName(w http.ResponseWriter, token string) {
	ttl := time.Duration(modules.PanelSessionTTLMinutes()) * time.Minute
	http.SetCookie(w, s.sessionCookieFor(token, int(ttl.Seconds())))
	for _, name := range s.otherSessionCookieNames() {
		// Best effort: a Secure cookie cannot be expired from a plaintext
		// origin, which is the whole reason the names changed. The one
		// that can be cleared is, and the session is on the right name
		// either way.
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
}

// sessionCookieFor builds the session cookie. Secure follows the transport
// the panel was started with: behind a proxy r.TLS is nil, and deducing it
// from the request would drop the flag exactly where it is needed most.

func (s *Server) sessionCookieFor(token string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     s.sessionCookieName(),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Also outside requireAuth, and it acts on the cookie the browser
	// attaches: without the guard, any page on the same site could log the
	// operator out mid-change (#1334).
	if crossSiteBrowserWrite(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	// Only a session the panel issued: anything else never authenticates,
	// so there is nothing to revoke, and this map is never pruned.
	if c, _, err := s.sessionCookie(r); err == nil && auth.ValidSessionToken(c.Value) {
		s.mu.Lock()
		s.revoked[c.Value] = true
		s.mu.Unlock()
	}
	// The same attributes it was issued with: a browser replaces a cookie
	// only when the name, path and flags match, so clearing it with any
	// others would leave the session alive in the browser.
	http.SetCookie(w, s.sessionCookieFor("", -1))
	// And every other name it might have arrived under. Revocation alone
	// is not enough: s.revoked lives in memory and does not survive the
	// restart this feature causes, so a cookie left behind would
	// authenticate again afterwards.
	for _, name := range s.otherSessionCookieNames() {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, MaxAge: -1,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// authenticate resolves who is calling. The panel's session cookie is the
// owner of the router. A Bearer token is a per-device credential with its
// own role (#947), independent of the password: revoking one phone does not
// touch the rest.
func (s *Server) authenticate(r *http.Request) (role auth.Role, subject, reissue string, ok bool) {
	if c, legacyName, err := s.sessionCookie(r); err == nil &&
		auth.ValidSessionToken(c.Value) && !s.isRevoked(c.Value) {
		if legacyName {
			return auth.RoleOwner, "owner", c.Value, true
		}
		return auth.RoleOwner, "owner", "", true
	}
	header := r.Header.Get("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		plain := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		if t, found := auth.LookupToken(plain); found {
			return t.Role, t.Name, "", true
		}
	}
	return "", "", "", false
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.authGuard(next, false)
}

// authGuard is requireAuth. viewerMayWrite lets a viewer token past the
// read-only rule; only requireFleetPair sets it, and its handler then limits
// the viewer to what it may do there.
func (s *Server) authGuard(next http.HandlerFunc, viewerMayWrite bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		// Before authenticating: a cross-site write must not even learn
		// whether the ambient cookie was valid.
		if crossSiteBrowserWrite(r) {
			writeError(rec, http.StatusForbidden, "cross-site request refused")
			s.auditWrite(r, "cross-site", rec.status)
			return
		}
		role, subject, reissue, ok := s.authenticate(r)
		// Every mutating request leaves a trace, including the ones refused:
		// an attempted write with a viewer token is exactly what the audit is
		// for (#964).
		if !ok {
			writeError(rec, http.StatusUnauthorized, "login required")
			s.auditWrite(r, "anonymous", rec.status)
			return
		}
		if reissue != "" {
			s.reissueUnderCurrentName(rec, reissue)
		}
		// An authenticated request that arrived on the address a pending
		// change moved the panel to answers the only question that window
		// asks, so it keeps the change (#1328). Here rather than in each
		// handler: whichever request the browser makes first after logging
		// in on the new address will do.
		s.keepIfReached(r)
		// A viewer token is read only for every route, present and future:
		// the check lives here, not in each handler, so a new POST cannot
		// forget it.
		if role == auth.RoleViewer && !viewerMayWrite && r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(rec, http.StatusForbidden, "viewer token: read only")
			s.auditWrite(r, subject, rec.status)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), authRoleKey{}, role))
		if subject != "owner" {
			r = r.WithContext(context.WithValue(r.Context(), tokenSubjectKey{}, subject))
		}
		next(rec, r)
		s.auditWrite(r, subject, rec.status)
		// A guest network switched on here comes with its own way out. With
		// the outgoing VPN on, nothing done from the panel may open one.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.HasPrefix(r.URL.Path, "/api/vpnout") {
			modules.KeepVPNOutClosed()
		}
	}
}

// requireOwner guards the reads that hand out credentials: the executor
// token, the NetPulse push token, the MCP token and full config exports.
// A viewer token is "read only", but reading any of these is enough to
// write: the executor token alone accepts uci_set, package installs and
// service restarts on POST /api/executor/apply. So these GETs are owner only.
func (s *Server) requireOwner(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if requestRole(r) != auth.RoleOwner {
			writeError(w, http.StatusForbidden, "owner only")
			return
		}
		// What gives out credentials does so at home only.
		if isRemote(r) {
			writeError(w, http.StatusForbidden, "not available from outside: connect at home to do this")
			return
		}
		next(w, r)
	})
}

// statusRecorder keeps the status code so the audit can record what the
// client actually got, not what the handler intended.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer: the terminal
// proxy has to hijack the connection to upgrade it to a WebSocket.
func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// auditWrite records one mutating request. Reads are not recorded: they would
// bury the writes, and the question is "who changed what".
func (s *Server) auditWrite(r *http.Request, subject string, status int) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	modules.RecordAudit(modules.AuditEntry{
		Time:    time.Now().Unix(),
		Subject: subject,
		Method:  r.Method,
		Path:    r.URL.Path,
		Status:  status,
		IP:      clientAddr(r),
	})
}

func (s *Server) handleEmailGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeEmailConfig())
}

func (s *Server) handleEmailSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.EmailConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.ValidateEmailConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := modules.SaveEmailConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, modules.ProbeEmailConfig())
}

// sendTestEmail is modules.SendEmail, replaceable in tests so the handler's
// subject and body can be asserted without an SMTP server.
var sendTestEmail = modules.SendEmail

// emailTestMessages is the test email in each panel language. The request
// names the language and never the text itself: nothing from the body reaches
// the message (#1680).
func emailTestMessage(lang string) (subject, body string) {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "es":
		return "NetGrip: prueba de avisos", "Si lees esto, los avisos por email funcionan."
	case "de":
		return "NetGrip: Testbenachrichtigung", "Wenn du das liest, funktionieren die E-Mail-Benachrichtigungen."
	case "fr":
		return "NetGrip : alerte de test", "Si vous lisez ceci, les alertes par e-mail fonctionnent."
	case "id":
		return "NetGrip: peringatan uji", "Jika Anda membaca ini, peringatan email berfungsi."
	case "it":
		return "NetGrip: avviso di prova", "Se stai leggendo questo, gli avvisi email funzionano."
	case "pt":
		return "NetGrip: alerta de teste", "Se você está lendo isto, os alertas por e-mail funcionam."
	case "tr":
		return "NetGrip: test uyarısı", "Bunu okuyorsanız e-posta uyarıları çalışıyor."
	case "vi":
		return "NetGrip: cảnh báo thử nghiệm", "Nếu bạn đang đọc dòng này, cảnh báo email đang hoạt động."
	case "ru":
		return "NetGrip: тестовое оповещение", "Если вы это читаете, оповещения по почте работают."
	case "zh":
		return "NetGrip：测试通知", "如果你看到这封邮件，说明邮件提醒功能正常。"
	case "ja":
		return "NetGrip: テスト通知", "このメールが読めるなら、メール通知は動作しています。"
	case "ko":
		return "NetGrip: 테스트 알림", "이 메일을 읽을 수 있다면 이메일 알림이 정상 동작합니다."
	case "hi":
		return "NetGrip: परीक्षण चेतावनी", "अगर आप यह पढ़ रहे हैं, तो ईमेल अलर्ट काम कर रहे हैं।"
	case "bn":
		return "NetGrip: পরীক্ষামূলক সতর্কতা", "আপনি এটি পড়ছেন মানে ইমেল সতর্কতা কাজ করছে।"
	}
	return "NetGrip: test alert", "If you are reading this, email alerts are working."
}

// handleEmailTest sends one message with the stored config: the password is
// write-only, so testing what is saved is the only honest test. The message
// follows the panel language instead of being fixed Spanish (#1680).
func (s *Server) handleEmailTest(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		Lang string `json:"lang"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&msg)
	subject, body := emailTestMessage(msg.Lang)
	cfg := modules.LoadEmailConfig()
	if err := modules.ValidateEmailConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := sendTestEmail(cfg, subject, body); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	role, _, _, ok := s.authenticate(r)
	if !ok || role != auth.RoleOwner {
		writeError(w, http.StatusForbidden, "owner only")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	writeJSON(w, map[string]any{"entries": modules.ListAudit(limit)})
}

// tokenSubjectKey carries the token name of the caller through the request.
type tokenSubjectKey struct{}

// authRoleKey carries the role requireAuth resolved for the request.
type authRoleKey struct{}

// requestRole returns the role of the caller, empty outside requireAuth.
func requestRole(r *http.Request) auth.Role {
	role, _ := r.Context().Value(authRoleKey{}).(auth.Role)
	return role
}

// tokenSubject returns the name of the token that made the request, empty
// when it was the panel session.
func tokenSubject(r *http.Request) string {
	name, _ := r.Context().Value(tokenSubjectKey{}).(string)
	return name
}

func (s *Server) isRevoked(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revoked[token]
}

func (s *Server) handleBoard(w http.ResponseWriter, _ *http.Request) {
	raw, err := ubus.DefaultBackend.SystemBoard()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(withDisplayName(raw))
}

// withDisplayName adds the router's display name (#1496) to the board as
// ubus returned it. A board that is not a JSON object passes through
// untouched: the label is an addition, never a reason to fail the read.
func withDisplayName(raw json.RawMessage) json.RawMessage {
	var board map[string]json.RawMessage
	if err := json.Unmarshal(raw, &board); err != nil || board == nil {
		return raw
	}
	var hostname string
	_ = json.Unmarshal(board["hostname"], &hostname)
	name, custom := modules.EffectiveDisplayName(hostname)
	board["display_name"], _ = json.Marshal(name)
	board["display_name_custom"], _ = json.Marshal(custom)
	out, err := json.Marshal(board)
	if err != nil {
		return raw
	}
	return out
}

type displayNameRequest struct {
	DisplayName string `json:"display_name"`
}

// handleDisplayNameSet stores the router's display name, or resets it to the
// hostname when empty. Viewer tokens never get here: requireAuth refuses
// their writes, and audits this one like every other.
func (s *Server) handleDisplayNameSet(w http.ResponseWriter, r *http.Request) {
	var req displayNameRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetDisplayName(req.DisplayName); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, modules.ErrDisplayNameTooLong) || errors.Is(err, modules.ErrDisplayNameInvalid) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	var hostname string
	if raw, err := ubus.DefaultBackend.SystemBoard(); err == nil {
		var board struct {
			Hostname string `json:"hostname"`
		}
		_ = json.Unmarshal(raw, &board)
		hostname = board.Hostname
	}
	name, custom := modules.EffectiveDisplayName(hostname)
	writeJSON(w, modules.DisplayNameState{DisplayName: name, Custom: custom})
}

// handleVersion answers the version of the process serving the request. An
// open tab watches it so a binary replaced behind its back (self-update
// scheduler, another device) reloads the page instead of painting stale
// state (#891). /api/me answers void and /api/system reads ubus, so neither
// carries it.
func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"version": s.version})
}

func (s *Server) handleSystem(w http.ResponseWriter, _ *http.Request) {
	info, err := ubus.DefaultBackend.SystemInfo()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, info)
}

func (s *Server) handleWan(w http.ResponseWriter, _ *http.Request) {
	status, err := ubus.DefaultBackend.WanStatus()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, status)
}

func (s *Server) handleWanConfigGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ReadWANConfig())
}

// handleWanAvailability is the 31-day up/down record of each uplink (#1932).
func (s *Server) handleWanAvailability(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.WanAvailabilityNow())
}

// handleWanPublicIP asks an outside service what address this router comes
// from. A POST, not a GET: it leaves the network, and that should not
// happen on a refresh.
func (s *Server) handleWanPublicIP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Force bool `json:"force"`
	}
	if r.ContentLength > 0 {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	res, err := modules.CheckPublicIPFresh(req.Force)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, res)
}

type multiWanPrimaryRequest struct {
	Iface string `json:"iface"`
}

// handleMultiWanSet applies a mode. The module answers with the new state
// and whether it had to roll back, like every other write.
func (s *Server) handleMultiWanSet(w http.ResponseWriter, r *http.Request) {
	var req modules.MultiWanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.ApplyMultiWAN(req)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleMultiWanPrimary(w http.ResponseWriter, r *http.Request) {
	var req multiWanPrimaryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetMultiWANPrimary(req.Iface)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleMultiWanGet lists the internet uplinks and, when mwan3 is
// installed, what it is doing with them. Read-only.
func (s *Server) handleMultiWanGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeMultiWAN())
}

// handleWanConfigPlan answers what a save of this form would write, as the
// option-level diff of the ops the apply would run (#1351).
//
// A rejected config is a 400 with the same message the apply would give,
// which is the other half of the point: the validation that used to fire
// after the button now fires before it.
func (s *Server) handleWanConfigPlan(w http.ResponseWriter, r *http.Request) {
	var req modules.WANConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	plan, err := modules.PlanWANConfig(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, plan)
}

func (s *Server) handleWanConfigPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.WANConfig
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "network")
	if !ok {
		return
	}
	// Read the link BEFORE touching it: an uplink that was already down
	// cannot be judged by staying down (#1330).
	iface := req.Iface
	before := modules.ProbeWANLink()
	applied, changed, err := modules.ApplyWANConfig(req.WANConfig)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Nothing written means nothing to confirm (#1409): a window asking the
	// operator to keep a change that never happened counts down over a link
	// that never dropped, and ends by restoring a snapshot of the state it is
	// already in.
	if req.Confirm && changed {
		// A change that can be judged by the link gets the longer window and
		// a watcher that keeps it as soon as traffic passes; anything else
		// keeps the plain manual window.
		watch := wanHealthWatchable(before)
		timeout := confirmTimeout
		if watch {
			// The proto sets the pace, with a floor that leaves the operator
			// time to read the dialog and press Keep.
			timeout = max(wanConfirmTimeout, modules.WANHealthWindow(req.Proto))
		}
		id, expires := s.armConfirmSnapshots(snapshots, []string{"network"}, timeout)
		if watch {
			go s.watchWANHealth(id, iface, expires)
		}
		// Keep the WANConfig shape and attach the confirm on top, so a
		// non-confirming client sees exactly what it saw before.
		b, _ := json.Marshal(applied)
		out := map[string]any{}
		_ = json.Unmarshal(b, &out)
		// "watched" tells the panel why this window is minutes long and that
		// it may close by itself: without it the countdown looks like a
		// stall, and the operator presses Keep on a link nobody checked yet.
		out["confirm"] = map[string]any{"id": id, "expires": expires.Unix(), "watched": watch}
		writeJSON(w, out)
		return
	}
	writeJSON(w, applied)
}

func (s *Server) handleWireless(w http.ResponseWriter, _ *http.Request) {
	radios, err := modules.CachedRead("wireless", probeCacheTTL, modules.WirelessRadios)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, radios)
}

func (s *Server) handleLeases(w http.ResponseWriter, _ *http.Request) {
	leases, err := ubus.ReadLeases(leasesPath)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, leases)
}

func (s *Server) handleIPv6Get(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("ipv6", probeCacheTTL, func() (*modules.IPv6Probe, error) {
		return modules.ProbeIPv6(), nil
	})
	writeJSON(w, probe)
}

type ipv6SetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleRepeaterGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeRepeater())
}

func (s *Server) handleRepeaterUplink(w http.ResponseWriter, r *http.Request) {
	var req modules.RepeaterNetwork
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetRepeaterUplink(req)
	writeModuleResult(w, probe, rolledBack, err)
}

type repeaterEnabledRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleRepeaterSetup(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.RunRepeaterSetup()
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleRepeaterScan(w http.ResponseWriter, _ *http.Request) {
	scan, err := modules.ScanRepeater()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"scan": scan})
}

func (s *Server) handleRepeaterUplinkDelete(w http.ResponseWriter, r *http.Request) {
	section := r.URL.Query().Get("section")
	if section == "" {
		writeError(w, http.StatusBadRequest, "section is required")
		return
	}
	probe, err := modules.DeleteRepeaterUplink(section)
	writeModuleResult(w, probe, false, err)
}

type repeaterUplinkEnabledRequest struct {
	Section string `json:"section"`
	Enabled bool   `json:"enabled"`
}

func (s *Server) handleRepeaterUplinkEnabled(w http.ResponseWriter, r *http.Request) {
	var req repeaterUplinkEnabledRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetRepeaterUplinkEnabled(req.Section, req.Enabled)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleRepeaterEnabled(w http.ResponseWriter, r *http.Request) {
	var req repeaterEnabledRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetRepeaterEnabled(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleVPNOutGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeVPNOut())
}

func (s *Server) handleVPNOutImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config string `json:"config"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.ImportVPNOut(req.Config)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleVPNOutDelete(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.DeleteVPNOut()
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleVPNOutEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if s.changePending(w) {
		return
	}
	probe, rolledBack, err := modules.SetVPNOutEnabled(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

// changePending refuses to touch the VPN while another change waits to be
// kept. Undoing that one would bring back the network and the firewall of
// before the VPN, and leave half of it.
func (s *Server) changePending(w http.ResponseWriter) bool {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.confirm == nil {
		return false
	}
	writeError(w, http.StatusConflict, "another change is waiting for you to keep it or undo it")
	return true
}

func (s *Server) handleVPNOutNetworks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Direct []string `json:"direct"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if s.changePending(w) {
		return
	}
	probe, rolledBack, err := modules.SetVPNOutDirect(req.Direct)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleVPNOutOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Open bool `json:"open"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.OpenVPNOut(req.Open)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleFanGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeFan())
}

type fanSetRequest struct {
	Mode  string           `json:"mode"`
	Curve modules.FanCurve `json:"curve"`
}

func (s *Server) handleFanSet(w http.ResponseWriter, r *http.Request) {
	var req fanSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetFan(req.Mode, req.Curve)
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, "fan-mode "+req.Mode, http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

func (s *Server) handleThermalGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeThermal())
}

func (s *Server) handleWwanGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeWwan())
}

type wwanCreateRequest struct {
	Iface string `json:"iface"`
}

func (s *Server) handleWwanCreate(w http.ResponseWriter, r *http.Request) {
	var req wwanCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.CreateWwan(req.Iface)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleModemCreate(w http.ResponseWriter, r *http.Request) {
	var req modules.ModemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.CreateModem(req)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleWwanDelete(w http.ResponseWriter, r *http.Request) {
	section := r.URL.Query().Get("section")
	if section == "" {
		writeError(w, http.StatusBadRequest, "section is required")
		return
	}
	probe, err := modules.DeleteWwan(section)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleACMEGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeACME())
}

func (s *Server) handleACMEIssue(w http.ResponseWriter, r *http.Request) {
	var req modules.AcmeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.StartPanelCertificate(req)
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, "acme-issue "+req.Domain, http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

type acmeAdoptRequest struct {
	Domain string `json:"domain"`
}

func (s *Server) handleACMERenew(w http.ResponseWriter, r *http.Request) {
	probe, err := modules.RenewACME()
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, "acme-renew", http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

func (s *Server) handleACMEAdopt(w http.ResponseWriter, r *http.Request) {
	var req acmeAdoptRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.AdoptACME(req.Domain)
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, "acme-adopt "+req.Domain, http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

func (s *Server) handleTLSGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeTLSCerts())
}

type tlsImportRequest struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

func (s *Server) handleTLSImport(w http.ResponseWriter, r *http.Request) {
	// A certificate chain plus a key is a few kilobytes; anything much
	// bigger is a paste accident or an attempt to make the router hold it.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req tlsImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	info, err := modules.ImportTLSCertificate(req.Cert, req.Key)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": err.Error(), "state": info})
		return
	}
	s.auditWrite(r, "certificate-import", http.StatusOK)
	writeJSON(w, map[string]any{"status": "applied", "state": info})
}

func (s *Server) handleTLSExport(w http.ResponseWriter, _ *http.Request) {
	certPEM, keyPEM, err := modules.ExportTLSCertificate()
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, map[string]string{"cert": certPEM, "key": keyPEM})
}

func (s *Server) handleTerminalGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeTerminal())
}

type terminalSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleTerminalSet(w http.ResponseWriter, r *http.Request) {
	var req terminalSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetTerminal(req.Enabled)
	// Same shape as every other mutation: an attempt that fails is a 500.
	// Returning 200 with a "failed" body made the automatic audit row say
	// 200 for a shell that never opened.
	writeModuleResult(w, probe, false, err)
}

// handleTerminalProxy forwards /terminal/ to the ttyd listening on a unix
// socket. WebSocket upgrades pass through because the request is handled by
// httputil.ReverseProxy untouched.
//
// No credentials are injected and none exist: ttyd used to be given random
// ones on the command line, where anything on the router could read them out
// of /proc/<pid>/cmdline. The socket lives in a directory only root can
// enter, which keeps out precisely the processes a password was meant to
// keep out (#1333).
// A var so a test can point the proxy at a socket of its own.
var terminalProxyTargetFn = modules.TerminalProxyTarget

func (s *Server) handleTerminalProxy(w http.ResponseWriter, r *http.Request) {
	sock := terminalProxyTargetFn()
	if sock == "" {
		writeError(w, http.StatusNotFound, "terminal is not running")
		return
	}
	// The host is a placeholder: the dialler ignores it and connects to the
	// socket, but net/http still needs a syntactically valid URL.
	target := &url.URL{Scheme: "http", Host: "ttyd.invalid"}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = &http.Transport{
		// A transport per request is never closed, so a kept-alive
		// connection to ttyd would stay idle until garbage collected. The
		// socket is local and a shell session is interactive: there is
		// nothing to gain from pooling it (#1681).
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Host = target.Host
	}
	// The page and its assets are plain requests. A terminal is what gets
	// upgraded, and from there the proxy only copies bytes until ctx ends.
	ctx, hangUp := context.WithCancel(r.Context())
	defer hangUp()
	closed := func() {}
	defer func() { closed() }()
	proxy.ModifyResponse = func(res *http.Response) error {
		if res.StatusCode == http.StatusSwitchingProtocols {
			closed = s.openTerminal(ctx, r, hangUp)
		}
		return nil
	}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

func (s *Server) handleIPv6PassthroughGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeIPv6Passthrough())
}

type ipv6PassthroughRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleIPv6PassthroughSet(w http.ResponseWriter, r *http.Request) {
	var req ipv6PassthroughRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetIPv6Passthrough(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleIPv6Set(w http.ResponseWriter, r *http.Request) {
	var req ipv6SetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetIPv6(req.Enabled)
	result := map[string]any{
		"state":       probe,
		"rolled_back": rolledBack,
	}
	if err != nil {
		result["error"] = err.Error()
		if rolledBack {
			result["status"] = "rolled_back"
		} else {
			result["status"] = "failed"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(result)
		return
	}
	result["status"] = "applied"
	writeJSON(w, result)
}

type passwordSetRequest struct {
	Current string `json:"current"`
	Next    string `json:"next"`
}

func (s *Server) handlePasswordSet(w http.ResponseWriter, r *http.Request) {
	var req passwordSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	// The new password first: one that is going to be refused anyway must not
	// spend an attempt of the address.
	if err := modules.CheckNewPassword(req.Next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The current password goes through the same guard as the login, because
	// it is the same password. This form had none: an owner token, which is
	// revocable, could read the root password out of it at the speed rpcd
	// answers, which is not (#1754).
	addr := clientAddr(r)
	check := s.logins.check(r.Context(), addr, func() (bool, error) {
		return s.rpcd.ValidatePassword("root", req.Current)
	})
	if !check.Ran {
		writeLoginThrottled(w, check.Wait)
		return
	}
	if check.Err != nil {
		log.Printf("password: rpcd validation error: %v", check.Err)
		writeError(w, http.StatusBadGateway, "rpcd unreachable")
		return
	}
	if !check.OK {
		// Logged like a refused login: it is the same password, and until
		// now a run of wrong guesses here left no trace at all.
		if check.Wait > 0 {
			log.Printf("password: current password refused from %s, throttled for %s", addr, check.Wait)
		} else {
			log.Printf("password: current password refused from %s", addr)
		}
		writeError(w, http.StatusBadRequest, "current password is wrong")
		return
	}
	if err := modules.SetRootPassword(req.Next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The password changed: every existing panel session must die, including
	// the caller's. The user logs in again with the new password.
	auth.BumpEpoch()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.CheckUpdate())
}

// handleUpdateStatus answers without running owut: the panel polls this
// while a firmware upgrade is building on the ASU server (minutes), and the
// full check must stay out of the way while owut owns its temp files.
func (s *Server) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeUpgrade())
}

type updateStartRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleUpdateStart(w http.ResponseWriter, r *http.Request) {
	var req updateStartRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	if modules.ProbeUpgrade().UpgradeStarted {
		writeError(w, http.StatusConflict, modules.ErrUpgradeRunning.Error())
		return
	}
	check := modules.CheckUpdate()
	if !check.OwutPresent {
		writeError(w, http.StatusBadGateway, "owut is not installed on this router")
		return
	}
	if !check.SafeToProceed && !check.SafeWithReinstall {
		writeError(w, http.StatusConflict, "owut reports it is not safe to proceed")
		return
	}
	if err := modules.StartUpgrade(check.SafeWithReinstall && !check.SafeToProceed, check.VersionFrom, check.VersionTo, check.IgnoredDefaults, false); err != nil {
		if errors.Is(err, modules.ErrUpgradeRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"started": true, "reboot_pending": true})
}

func (s *Server) handleWGGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeWG())
}

type wgEndpointRequest struct {
	Endpoint string `json:"endpoint"`
}

func (s *Server) handleWGEndpointSet(w http.ResponseWriter, r *http.Request) {
	var req wgEndpointRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetWGEndpoint(req.Endpoint)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

type wgSetRequest struct {
	Action string `json:"action"` // enable | disable
}

func (s *Server) handleWGSet(w http.ResponseWriter, r *http.Request) {
	var req wgSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var probe *modules.WGProbe
	var rolledBack bool
	var err error
	switch req.Action {
	case "enable":
		probe, rolledBack, err = modules.SetWG(true)
	case "disable":
		probe, rolledBack, err = modules.SetWG(false)
	default:
		writeError(w, http.StatusBadRequest, "action must be enable or disable")
		return
	}
	writeModuleResult(w, probe, rolledBack, err)
}

type wgPeerAddRequest struct {
	Name       string   `json:"name"`
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
	Admin      bool     `json:"admin"`
	// Routing: "full", "lan" or "split". Empty keeps the old behaviour.
	Routing string `json:"routing,omitempty"`
}

func (s *Server) handleWGPeerAdd(w http.ResponseWriter, r *http.Request) {
	var req wgPeerAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.AddWGPeerRouted(req.Name, req.PublicKey, req.AllowedIPs, req.Admin, req.Routing)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleWGPeerRouting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicKey string   `json:"public_key"`
		Routing   string   `json:"routing"`
		Networks  []string `json:"networks,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetWGPeerRouting(req.PublicKey, req.Routing, req.Networks)
	writeModuleResult(w, probe, rolledBack, err)
}

type wgPeerQRRequest struct {
	Name     string `json:"name"`
	Admin    bool   `json:"admin"`
	Endpoint string `json:"endpoint"`
	Routing  string `json:"routing,omitempty"`
	// Networks are the split-mode networks. Without them this endpoint could
	// not create a split peer at all: the mode is refused when the list is
	// empty, so "specific networks" was unusable from the QR path (#1357).
	Networks []string `json:"networks,omitempty"`
}

func (s *Server) handleWGPeerQR(w http.ResponseWriter, r *http.Request) {
	var req wgPeerQRRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	config, probe, err := modules.AddWGPeerGeneratedRouted(req.Name, req.Admin, req.Endpoint, req.Routing, req.Networks...)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"config": config, "state": probe})
}

type wgPeerDeleteRequest struct {
	PublicKey string `json:"public_key"`
}

func (s *Server) handleWGPeerDelete(w http.ResponseWriter, r *http.Request) {
	var req wgPeerDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.RemoveWGPeer(req.PublicKey)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleWGPeerRename (#756): cambia la etiqueta de un peer.
func (s *Server) handleWGPeerRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicKey string `json:"public_key"`
		Name      string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.RenameWGPeer(req.PublicKey, req.Name)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleWGPeerConfig (#756): devuelve el perfil del cliente para volver a
// pintar su QR. Si la clave privada no se guardó, responde 409 con code.
func (s *Server) handleWGPeerConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg, err := modules.WGPeerConfig(req.PublicKey)
	if errors.Is(err, modules.ErrNoStoredKey) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":  "no_stored_key",
			"error": "this peer has no stored private key",
		})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"config": cfg})
}

// handleWGPeerRotate (#756): nuevo par de claves para el peer y devuelve el
// perfil. El dispositivo anterior deja de conectar hasta importar el nuevo.
func (s *Server) handleWGPeerRotate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg, probe, err := modules.RotateWGPeer(req.PublicKey)
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	writeJSON(w, map[string]any{"config": cfg, "state": probe})
}

func (s *Server) handleDDNSGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeDDNS())
}

func (s *Server) handleDDNSSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.DDNSConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetDDNS(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

type ddnsDeleteRequest struct {
	Section string `json:"section"`
	Domain  string `json:"domain"`
}

type ddnsUpdateRequest struct {
	Section string `json:"section"`
	modules.DDNSConfig
}

func (s *Server) handleDDNSUpdate(w http.ResponseWriter, r *http.Request) {
	var req ddnsUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Section == "" {
		writeError(w, http.StatusBadRequest, "section required")
		return
	}
	probe, rolledBack, err := modules.UpdateDDNS(req.Section, req.DDNSConfig)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleDDNSDelete(w http.ResponseWriter, r *http.Request) {
	var req ddnsDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var probe *modules.DDNSProbe
	var rolledBack bool
	var err error
	if req.Section != "" {
		probe, rolledBack, err = modules.DeleteDDNSSection(req.Section)
	} else {
		probe, rolledBack, err = modules.DeleteDDNS(req.Domain)
	}
	writeModuleResult(w, probe, rolledBack, err)
}

type ddnsForceRequest struct {
	Section string `json:"section"`
}

func (s *Server) handleDDNSForce(w http.ResponseWriter, r *http.Request) {
	var req ddnsForceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.ForceDDNSUpdate(req.Section)
	writeModuleResult(w, probe, false, err)
}

func (s *Server) handleBanipGet(w http.ResponseWriter, _ *http.Request) {
	// Cached (TTL 3s): the probe forks several commands and the UI loads
	// it on page open; mutations invalidate the cache.
	writeJSON(w, modules.ProbeBanIPCached())
}

type banipActionRequest struct {
	Action string `json:"action"`
}

func (s *Server) handleBanipAction(w http.ResponseWriter, r *http.Request) {
	var req banipActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.BanipAction(req.Action)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleBanipFeeds(w http.ResponseWriter, r *http.Request) {
	var cfg modules.BanipFeedsConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetBanipFeeds(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

type banipCountriesRequest struct {
	Countries []string `json:"countries"`
}

func (s *Server) handleBanipCountries(w http.ResponseWriter, r *http.Request) {
	var req banipCountriesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetBanipCountries(req.Countries)
	writeModuleResult(w, probe, rolledBack, err)
}

type banipInstallRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleBanipInstall(w http.ResponseWriter, r *http.Request) {
	var req banipInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.InstallBanip(req.Confirm)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleBanipUninstall(w http.ResponseWriter, r *http.Request) {
	var req banipInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.UninstallBanip(req.Confirm)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleBanipStatus(w http.ResponseWriter, _ *http.Request) {
	// Cached (TTL 2s, shared invalidation with the full probe): the status
	// feeds the Services card and the progressive page paint.
	writeJSON(w, modules.ProbeBanipStatusCached())
}

// handleBanipDismissRamWarning persists the dismiss of the current low-RAM
// warning and answers with the updated probe, so the UI can drop the banner
// without a reload.
func (s *Server) handleBanipDismissRamWarning(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.BanipDismissRamWarning()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleBanipSearch(w http.ResponseWriter, r *http.Request) {
	res, err := modules.SearchBanipIP(r.URL.Query().Get("ip"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, res)
}

// banipListRequest targets one local list. The list name is taken from the
// URL path (allowlist|blocklist), never from the request body.
type banipListRequest struct {
	Entry string `json:"entry"`
}

func banipListName(r *http.Request) string {
	if strings.HasSuffix(r.URL.Path, "/allowlist") {
		return "allowlist"
	}
	return "blocklist"
}

func (s *Server) handleBanipListGet(w http.ResponseWriter, r *http.Request) {
	entries, err := modules.BanipListEntries(banipListName(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"entries": entries})
}

func (s *Server) handleBanipListAdd(w http.ResponseWriter, r *http.Request) {
	var req banipListRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetBanipListEntry(banipListName(r), req.Entry, false)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleBanipListDelete(w http.ResponseWriter, r *http.Request) {
	var req banipListRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetBanipListEntry(banipListName(r), req.Entry, true)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleUpnpGet(w http.ResponseWriter, _ *http.Request) {
	// No cache: the probe is two cheap forks (uci show + lease file read).
	writeJSON(w, modules.ProbeUpnp())
}

func (s *Server) handleUpnpStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeUpnpStatus())
}

type upnpActionRequest struct {
	Action string `json:"action"`
}

func (s *Server) handleUpnpAction(w http.ResponseWriter, r *http.Request) {
	var req upnpActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.UpnpAction(req.Action)
	writeModuleResult(w, probe, rolledBack, err)
}

type upnpInstallRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleUpnpInstall(w http.ResponseWriter, r *http.Request) {
	var req upnpInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.InstallUpnp(req.Confirm)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleUpnpUninstall(w http.ResponseWriter, r *http.Request) {
	var req upnpInstallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.UninstallUpnp(req.Confirm)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

type upnpRuleRequest struct {
	modules.UpnpRuleConfig
	Section string `json:"section"`
}

func (s *Server) handleUpnpRuleAdd(w http.ResponseWriter, r *http.Request) {
	var req upnpRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetUpnpRule(true, req.UpnpRuleConfig, "")
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleUpnpRuleDelete(w http.ResponseWriter, r *http.Request) {
	var req upnpRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetUpnpRule(false, modules.UpnpRuleConfig{}, req.Section)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleSQMGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSQM())
}

func (s *Server) handleSQMSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.SQMConfig
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "sqm")
	if !ok {
		return
	}
	// Enabling SQM for the first time creates /etc/config/sqm. A revert has
	// to put back an empty package instead of leaving the section behind.
	if _, exists := snapshots["sqm"]; !exists && req.SQMConfig.Enabled {
		snapshots["sqm"] = "package sqm\n"
	}
	probe, rolledBack, err := modules.SetSQM(req.SQMConfig)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"sqm"})
}

func (s *Server) handleBufferbloatTest(w http.ResponseWriter, _ *http.Request) {
	result, err := modules.RunBufferbloatTest()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleBufferbloatHistory(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"entries": modules.GetBufferbloatHistory()})
}

func (s *Server) handleOVPNGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("openvpn", probeCacheTTL, func() (*modules.OVPNProbe, error) {
		return modules.ProbeOVPN(), nil
	})
	writeJSON(w, probe)
}

type ovpnSetRequest struct {
	Action string `json:"action"` // enable | disable
}

func (s *Server) handleOVPNSet(w http.ResponseWriter, r *http.Request) {
	var req ovpnSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var probe *modules.OVPNProbe
	var rolledBack bool
	var err error
	switch req.Action {
	case "enable":
		probe, rolledBack, err = modules.SetOVPN(true)
	case "disable":
		probe, rolledBack, err = modules.SetOVPN(false)
	default:
		writeError(w, http.StatusBadRequest, "action must be enable or disable")
		return
	}
	writeModuleResult(w, probe, rolledBack, err)
}

type ovpnClientAddRequest struct {
	Name   string `json:"name"`
	Remote string `json:"remote"`
}

func (s *Server) handleOVPNClientAdd(w http.ResponseWriter, r *http.Request) {
	var req ovpnClientAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	config, probe, err := modules.AddOVPNClient(req.Name, req.Remote)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"config": config, "state": probe})
}

type ovpnClientDeleteRequest struct {
	Name string `json:"name"`
}

type ovpnHostRequest struct {
	Host string `json:"host"`
}

func (s *Server) handleOVPNClientDelete(w http.ResponseWriter, r *http.Request) {
	var req ovpnClientDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.RemoveOVPNClient(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"state": probe})
}

func (s *Server) handleOVPNHostSet(w http.ResponseWriter, r *http.Request) {
	var req ovpnHostRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetVPNPublicHost(req.Host); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, modules.ProbeOVPN())
}

func (s *Server) handlePackagesAll(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, modules.SearchPackages(r.URL.Query().Get("q")))
}

// writePackageError answers 409 when another package operation has the turn,
// and 400 to anything else.
func writePackageError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, modules.ErrPackagesBusy) {
		status = http.StatusConflict
	}
	writeError(w, status, err.Error())
}

func (s *Server) handlePackagesAllInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.InstallPackageAny(body.Name); err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, modules.SearchPackages(body.Name))
}

func (s *Server) handlePackagesAllRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.RemovePackageAny(body.Name); err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, modules.SearchPackages(body.Name))
}

func (s *Server) handlePackagesGet(w http.ResponseWriter, _ *http.Request) {
	pkgs, err := modules.ListUpgradable()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"upgradable": pkgs})
}

type packageUpgradeRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleOptionalPackagesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"packages": modules.ListOptionalPackages()})
}

type wizardPackagesRequest struct {
	IDs []string `json:"ids"`
}

func (s *Server) handleWizardSetupGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"manager": modules.DetectPkgManager(),
		"groups":  modules.ProbeSetupPackages(),
	})
}

type wizardSetupRequest struct {
	Mode   string   `json:"mode"`
	Groups []string `json:"groups"`
}

func (s *Server) handleWizardSetupPost(w http.ResponseWriter, r *http.Request) {
	var req wizardSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.PackagesBusy(); err != nil {
		writePackageError(w, err)
		return
	}
	mode := modules.SetupMode(req.Mode)
	if err := modules.WizardSetupChoice(mode); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pkgs := modules.SetupPackagesForMode(mode, req.Groups)
	job, err := modules.StartInstallPackages(pkgs)
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleWizardPackages(w http.ResponseWriter, r *http.Request) {
	var req wizardPackagesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.PackagesBusy(); err != nil {
		writePackageError(w, err)
		return
	}
	pkgs, err := modules.ResolveOptionalPackageIDs(req.IDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := modules.StartInstallPackages(pkgs)
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleInstallJobGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"job": modules.JobStatus()})
}

type packagesRemoveRequest struct {
	IDs []string `json:"ids"`
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) handlePackagesRemove(w http.ResponseWriter, r *http.Request) {
	var req packagesRemoveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	removed, err := modules.RemoveOptionalPackages(req.IDs)
	if errors.Is(err, modules.ErrPackagesBusy) {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{
		"status":   "ok",
		"removed":  removed,
		"packages": modules.ListOptionalPackages(),
		"error":    errString(err),
	})
}

func (s *Server) handlePackageUpgrade(w http.ResponseWriter, r *http.Request) {
	var req packageUpgradeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	pkgs, err := modules.UpgradePackage(req.Name)
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"upgradable": pkgs})
}

func (s *Server) handleIoTGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("iotwifi", probeCacheTTL, func() (*modules.IoTProbe, error) {
		return modules.ProbeIoT(), nil
	})
	writeJSON(w, probe)
}

func (s *Server) handleIoTSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.IoTConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetIoT(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleFwdGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("portforward", probeCacheTTL, func() (*modules.FwdProbe, error) {
		return modules.ProbeFwd(), nil
	})
	writeJSON(w, probe)
}

type fwdAddRequest struct {
	SrcDport string `json:"src_dport"`
	DestIP   string `json:"dest_ip"`
	DestPort string `json:"dest_port"`
	Proto    string `json:"proto"`
}

func (s *Server) handleFwdAdd(w http.ResponseWriter, r *http.Request) {
	var req fwdAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.AddFwdRule(req.SrcDport, req.DestIP, req.DestPort, req.Proto)
	writeFwdResult(w, probe, rolledBack, err)
}

type fwdUpdateRequest struct {
	Section string `json:"section"`
	// Name empty means "keep the automatic name" (NetGrip's rules) or "leave
	// the current one" (rules created elsewhere).
	Name     string `json:"name"`
	SrcDport string `json:"src_dport"`
	DestIP   string `json:"dest_ip"`
	DestPort string `json:"dest_port"`
	Proto    string `json:"proto"`
}

func (s *Server) handleFwdUpdate(w http.ResponseWriter, r *http.Request) {
	var req fwdUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.UpdateFwdRule(req.Section, req.Name, req.SrcDport, req.DestIP, req.DestPort, req.Proto)
	writeFwdResult(w, probe, rolledBack, err)
}

type fwdDeleteRequest struct {
	Section string `json:"section"`
}

func (s *Server) handleFwdDelete(w http.ResponseWriter, r *http.Request) {
	var req fwdDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.RemoveFwdRule(req.Section)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleTSGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("tailscale", probeCacheTTL, func() (*modules.TSProbe, error) {
		return modules.ProbeTailscale(), nil
	})
	writeJSON(w, probe)
}

type tsSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleTSSet(w http.ResponseWriter, r *http.Request) {
	var req tsSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetTailscale(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleTSServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LoginServer string `json:"login_server"`
		AuthKey     string `json:"auth_key"`
		LANAccess   bool   `json:"lan_access"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetTailscaleServer(req.LoginServer, req.AuthKey, req.LANAccess)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleGuestGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("guestwifi", probeCacheTTL, func() (*modules.GuestProbe, error) {
		return modules.ProbeGuest(), nil
	})
	writeJSON(w, probe)
}

func (s *Server) handleGuestSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.GuestConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetGuest(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleMeshGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("mesh", probeCacheTTL, func() (*modules.MeshProbe, error) {
		return modules.ProbeMesh(), nil
	})
	writeJSON(w, probe)
}

func (s *Server) handleMeshSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.MeshNodeConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetMesh(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleCaptivePortalGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeCaptivePortal())
}

func (s *Server) handleCaptivePortalSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.CaptivePortalConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetCaptivePortal(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleCaptivePortalImage(w http.ResponseWriter, r *http.Request) {
	var img modules.CaptivePortalImage
	if err := json.NewDecoder(r.Body).Decode(&img); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetCaptivePortalImage(img)
	writeModuleResult(w, probe, false, err)
}

type snmpSetRequest struct {
	Enabled     bool   `json:"enabled"`
	Location    string `json:"location"`
	Contact     string `json:"contact"`
	Listen      string `json:"listen"`
	CommunityRO string `json:"community_ro"`
	CommunityRW string `json:"community_rw"`
}

func (s *Server) handleSNMPGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSNMP())
}

func (s *Server) handleSNMPSet(w http.ResponseWriter, r *http.Request) {
	var req snmpSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetSNMP(modules.SNMPRequest(req))
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleMode(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("mode", probeCacheTTL, func() (*modules.ModeProbe, error) {
		return modules.ProbeMode(), nil
	})
	// async_apply advertises POST /api/mode/apply, so a client can stop
	// holding a connection across the network restart. Older clients ignore
	// the field and keep using POST /api/mode (#819).
	writeJSON(w, struct {
		*modules.ModeProbe
		AsyncApply bool `json:"async_apply"`
	}{probe, true})
}

// setModeFn and setRemoteAccessFn are the module calls, replaceable in
// tests: the real ones shell out to uci/netifd.
var (
	setModeFn         = modules.SetMode
	setRemoteAccessFn = modules.SetRemoteAccess
)

type modeSetRequest struct {
	Target  string `json:"target"`
	Confirm bool   `json:"confirm"`
}

func (s *Server) handleModeSet(w http.ResponseWriter, r *http.Request) {
	var req modeSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	// The change restarts the network, which takes the management session
	// with it, and in AP mode the LAN then waits for a DHCP lease. The client
	// gives up on a dead connection long before that finishes, which is how
	// the panel used to report `Failed to fetch` for a change that was in
	// fact applied and then rolled back by a healthcheck that had no time to
	// wait (#819). Announce the wait so a proxy or the browser does not cut
	// the request early, and answer with the real reason if it fails.
	w.Header().Set("X-NetGrip-Slow-Apply", "mode")
	// A mode change moves the WAN in or out of br-lan; in AP the LAN waits
	// for a DHCP lease. The synchronous healthcheck inside SetMode catches a
	// network that does not come back, but not "I am answering on an address
	// you cannot reach any more", which is what the confirm window is for
	// (#819).
	snapshots, ok := s.snapshotOrFail(w, "network", "dhcp", "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := setModeFn(req.Target)
	s.finishRiskyApply(w, probe, rolledBack, err, true, snapshots, []string{"network"})
}

func (s *Server) handleAccessGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeAccessServing(s.listenPort, s.secure))
}

type accessSetRequest struct {
	// Exactly one of the following targets is applied per request.
	Target      string            `json:"target"` // web | ssh | panel_session | panel
	Web         modules.WebAccess `json:"web"`
	SSH         modules.SSHAccess `json:"ssh"`
	SessionTtlM int               `json:"session_ttl_minutes"`
	// PanelPort moves the panel itself. The answer is sent before the
	// restart, because the process serving it is the one going away.
	PanelPort int `json:"panel_port,omitempty"`
	// PanelID names the pending panel change to keep or revert (panel_keep /
	// panel_revert). An id that does not match the pending record is refused,
	// so an old tab cannot confirm a newer change.
	PanelID string `json:"panel_id,omitempty"`
	// Confirm opens the keep/revert window: a new uhttpd or dropbear port
	// moves the door the user came in through, so the change is reverted
	// unless they say they can still reach it (#912).
	Confirm bool `json:"confirm,omitempty"`
	// Secure is the one switch that secures NetGrip on 443 and LuCI on 4443
	// in the same save (#1012). The panel side uses the pending window; the
	// LuCI side travels in the same record so a revert restores both.
	Secure *bool `json:"secure,omitempty"`
}

func (s *Server) handleAccessSet(w http.ResponseWriter, r *http.Request) {
	var req accessSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	switch req.Target {
	case "web":
		snap, ok := s.snapshotOrFail(w, "uhttpd")
		if !ok {
			return
		}
		probe, rolledBack, err := modules.SetWebAccess(req.Web)
		s.finishRiskyApply(w, modules.WithServing(probe, s.listenPort, s.secure),
			rolledBack, err, req.Confirm, snap, []string{"uhttpd"})
	case "ssh":
		snap, ok := s.snapshotOrFail(w, "dropbear")
		if !ok {
			return
		}
		probe, rolledBack, err := modules.SetSSHAccess(req.SSH)
		s.finishRiskyApply(w, modules.WithServing(probe, s.listenPort, s.secure),
			rolledBack, err, req.Confirm, snap, []string{"dropbear"})
	case "panel":
		if req.PanelPort <= 0 || req.PanelPort > 65535 {
			writeError(w, http.StatusBadRequest, "panel_port must be between 1 and 65535")
			return
		}
		prev := modules.CurrentPanelState()
		if req.PanelPort == prev.Port {
			writeJSON(w, map[string]any{"status": "unchanged", "restarting": false, "port": req.PanelPort})
			return
		}
		// Port 443 is the TLS port: plaintext there is the exact state the
		// field incident produced, so refuse it instead of silently coercing.
		if req.PanelPort == 443 && !prev.HTTPS {
			writeError(w, http.StatusBadRequest, "port 443 requires HTTPS")
			return
		}
		if err := modules.SetPanelPort(req.PanelPort); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := modules.ArmPanelPending(prev, modules.PanelState{
			Port: req.PanelPort, HTTPS: prev.HTTPS, Cert: prev.Cert, Key: prev.Key,
		}); err != nil {
			// No window means no failback: do not let the change land
			// without it.
			_ = modules.RestorePanelState(prev)
			writeError(w, http.StatusInternalServerError, "could not arm the confirmation window: "+err.Error())
			return
		}
		// Answer first: the sleep is what lets it reach the browser before
		// this process is replaced (#912 pattern, same as the HTTPS switch).
		writeJSON(w, map[string]any{"status": "applied", "restarting": true, "port": req.PanelPort})
		go func() {
			time.Sleep(700 * time.Millisecond)
			if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"netgrip", "restart"}}); err != nil {
				log.Printf("panel port: restart failed, the panel stays on the old port: %v", err)
			}
		}()
	case "panel_keep":
		// Confirmed from the new address, by id: the watchdog finds no marker.
		if err := modules.KeepPanelChange(req.PanelID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, map[string]any{"status": "kept", "panel": modules.ProbeAccessServing(s.listenPort, s.secure).Panel})
	case "panel_revert":
		// Taken back from the new address, by id: same restore the watchdog runs.
		if err := modules.RevertPanelChange(req.PanelID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, map[string]any{"status": "reverted", "restarting": true})
	case "secure":
		s.handleSecureAccess(w, req.Secure)
	case "panel_session":
		if req.SessionTtlM <= 0 {
			writeError(w, http.StatusBadRequest, "session_ttl_minutes must be > 0")
			return
		}
		if err := modules.SetPanelSessionTTL(req.SessionTtlM); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, map[string]any{"status": "applied", "panel": modules.ProbeAccessServing(s.listenPort, s.secure).Panel})
	default:
		writeError(w, http.StatusBadRequest, "target must be secure, web, ssh, panel, panel_keep, panel_revert or panel_session")
	}
}

func (s *Server) handleRemoteGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeRemoteAccess())
}

type remoteSetRequest struct {
	PingWAN     *bool `json:"ping_wan"`
	RemoteHTTPS *bool `json:"remote_https"`
	RemoteSSH   *bool `json:"remote_ssh"`
}

func (s *Server) handleRemoteSet(w http.ResponseWriter, r *http.Request) {
	var req remoteSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	// Turning remote access on can change the firewall in a way that closes
	// the very path the operator is using. SetRemoteAccess already checks the
	// rules it just wrote; the window adds the question it cannot answer: can
	// you still get in?
	snapshots, ok := s.snapshotOrFail(w, "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := setRemoteAccessFn(req.PingWAN, req.RemoteHTTPS, req.RemoteSSH)
	s.finishRiskyApply(w, probe, rolledBack, err, true, snapshots, []string{"firewall"})
}

func (s *Server) handleOffloadGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeOffload())
}

type offloadSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleOffloadSet(w http.ResponseWriter, r *http.Request) {
	var req offloadSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetOffload(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleMDNSGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("mdns", probeCacheTTL, func() (*modules.MDNSProbe, error) {
		return modules.ProbeMDNS(), nil
	})
	writeJSON(w, probe)
}

type mdnsSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleMDNSSet(w http.ResponseWriter, r *http.Request) {
	var req mdnsSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetMDNS(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleWifiGet(w http.ResponseWriter, _ *http.Request) {
	ui, err := modules.ProbeWifiUI()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"interfaces": ui})
}

func (s *Server) handleWifiKey(w http.ResponseWriter, r *http.Request) {
	section := r.URL.Query().Get("section")
	if section == "" {
		writeError(w, http.StatusBadRequest, "section is required")
		return
	}
	writeJSON(w, map[string]any{"key": modules.WifiKey(section)})
}

func (s *Server) handleWifiSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.WifiEdit
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "wireless")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.SetWifi(req.WifiEdit)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"wireless"})
}

// handleWifiAssess answers whether the edit about to be saved drops the link
// of the browser that is asking (#1226). The client address comes from the
// connection, never from the body: a spoofed IP would turn a real warning
// into silence.
func (s *Server) handleWifiAssess(w http.ResponseWriter, r *http.Request) {
	var req modules.WifiImpactRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.ClientIP = clientIPFromRequest(r)
	writeJSON(w, modules.ProbeWifiImpact(req))
}

// clientIPFromRequest is the address the request came from, also behind the
// reverse proxy. X-Forwarded-For is only trusted for the first hop because a
// client can prepend anything to it.
func clientIPFromRequest(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		first, _, _ := strings.Cut(v, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) handleWifiRadioSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.RadioEdit
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "wireless")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.SetWifiRadio(req.RadioEdit)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"wireless"})
}

func (s *Server) handleWifiScheduleGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"schedules": modules.ProbeWifiSchedule()})
}

func (s *Server) handleWifiScheduleSet(w http.ResponseWriter, r *http.Request) {
	var sched modules.WifiSchedule
	if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetWifiSchedule(sched)
	if err != nil && !rolledBack {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	writeModuleResult(w, map[string]any{"schedules": probe}, rolledBack, err)
}

// handleApkTrustGet lists the trusted keys and the world file (#1083).
func (s *Server) handleApkTrustGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeApkTrust())
}

type apkPinRequest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (s *Server) handleApkPinSet(w http.ResponseWriter, r *http.Request) {
	var req apkPinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetApkPin(req.Name, req.Version)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleKernelCVEGet reports the known CVEs the running kernel is exposed to
// (#1042) and, when it is exposed, which OpenWrt release closes them (#1432).
// The release lookup reads the network at most once a day and only for an
// exposed kernel; a clear answer never leaves the router.
func (s *Server) handleKernelCVEGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, modules.ProbeKernelCVEWithFix(r.Context()))
}

// handleReleaseSupportGet answers whether the running OpenWrt series is still
// maintained upstream (#1181). It reads the network once a day at most.
func (s *Server) handleReleaseSupportGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, modules.ProbeReleaseSupport(r.Context()))
}

// handleUnmanagedServicesGet lists the services that start at boot and are
// not one of the ones a panel card drives (#1041).
func (s *Server) handleUnmanagedServicesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeUnmanagedServices())
}

func (s *Server) handleProcessesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeProcesses(200))
}

func (s *Server) handleStartupGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeStartup())
}

type startupSetRequest struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type cronAddRequest struct {
	Schedule    string `json:"schedule"`
	Command     string `json:"command"`
	Description string `json:"description,omitempty"`
}

func (s *Server) handleCronGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeCron())
}

func (s *Server) handleCronAdd(w http.ResponseWriter, r *http.Request) {
	var req cronAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.AddCronTask(req.Schedule, req.Command, req.Description)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleCronDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.RemoveCronTask(req.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleStartupSet(w http.ResponseWriter, r *http.Request) {
	var req startupSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetStartupEnabled(req.Name, req.Enabled)
	if err != nil && !rolledBack {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleWifiChanGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeWifiChanReport())
}

// handleWifiRadarGet reports the DFS detections the drivers logged (#1052).
func (s *Server) handleWifiRadarGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.RadarEventsForPanel())
}

type wifiChanSetRequest struct {
	Radio   string `json:"radio"`
	Channel int    `json:"channel"`
	Width   int    `json:"width"`
}

func (s *Server) handleWifiChanSet(w http.ResponseWriter, r *http.Request) {
	var req wifiChanSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	radio, rolledBack, err := modules.ApplyWifiChan(req.Radio, req.Channel, req.Width)
	if err != nil && !rolledBack {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	writeModuleResult(w, radio, rolledBack, err)
}

func (s *Server) handleLANGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeLAN())
}

type lanSetRequest struct {
	IpAddr      *string `json:"ipaddr,omitempty"`
	Netmask     *string `json:"netmask,omitempty"`
	ApIsolation *bool   `json:"ap_isolation,omitempty"`
	Confirm     bool    `json:"confirm,omitempty"`
	// Dhcp travels with the address so that both are applied, and undone,
	// together (#1715). Without it the request leaves dhcp alone.
	Dhcp *modules.DHCPConfig `json:"dhcp,omitempty"`
}

func (s *Server) handleLANSet(w http.ResponseWriter, r *http.Request) {
	var req lanSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg := struct {
		IpAddr      *string `json:"ipaddr,omitempty"`
		Netmask     *string `json:"netmask,omitempty"`
		ApIsolation *bool   `json:"ap_isolation,omitempty"`

		Dhcp *modules.DHCPConfig `json:"dhcp,omitempty"`
	}{req.IpAddr, req.Netmask, req.ApIsolation, req.Dhcp}
	// A LAN change (notably the panel's own IP) can cut the admin's session,
	// so when confirm is requested we snapshot before applying and, on
	// success, arm a revert timer that auto-restores unless the UI confirms.
	configs, reloads := []string{"network", "wireless"}, []string{"network"}
	if req.Dhcp != nil || modules.LANMoveChangesDHCP(req.IpAddr) {
		configs = append(configs, "dhcp")
		// Undoing it later from the history snapshots what it reloads.
		reloads = append(reloads, "dhcp")
	}
	snapshots, ok := s.snapshotOrFail(w, configs...)
	if !ok {
		return
	}
	probe, rolledBack, err := modules.SetLAN(cfg)
	// Moving the panel's own address is the one risky change the operator
	// cannot confirm from the page they are on: the session cookie is bound
	// to the host the browser used, so they have to reach the new address and
	// log in again. It gets the longer window, and arriving there keeps it
	// (#1328).
	if reachAt := movedAddress(req.IpAddr, r); reachAt != "" {
		s.finishRiskyApplyReachable(w, probe, rolledBack, err, req.Confirm, snapshots,
			reloads, reachAt, addressConfirmTimeout)
		return
	}
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, reloads)
}

// movedAddress is the address the panel just moved to, or "" when this change
// did not move it. The address comes out of the request's own Host, so a
// change applied from somewhere else (a second address, a token) is judged
// the same way: it only counts as a move if the panel is no longer where the
// caller found it.
func movedAddress(ipaddr *string, r *http.Request) string {
	if ipaddr == nil {
		return ""
	}
	// The field takes a bare address or one with a prefix length.
	addr, _, _ := strings.Cut(strings.TrimSpace(*ipaddr), "/")
	if addr == "" || net.ParseIP(addr) == nil {
		return ""
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if strings.EqualFold(host, addr) {
		return "" // applied from the address it is being set to: nothing moved
	}
	return addr
}

func (s *Server) handleDHCPSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.DHCPConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetDHCP(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

type reservationSetRequest struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	Name     string `json:"name,omitempty"`
	Reserved bool   `json:"reserved"`
}

type reservationUpdateRequest struct {
	OldMAC string `json:"old_mac"`
	MAC    string `json:"mac"`
	IP     string `json:"ip"`
	Name   string `json:"name"`
}

func (s *Server) handleReservationUpdate(w http.ResponseWriter, r *http.Request) {
	var req reservationUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.UpdateReservation(req.OldMAC, req.MAC, req.IP, req.Name)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleReservationSet(w http.ResponseWriter, r *http.Request) {
	var req reservationSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetReservation(req.MAC, req.IP, req.Name, req.Reserved)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleReservationsClear(w http.ResponseWriter, _ *http.Request) {
	probe, rolledBack, err := modules.ClearReservations()
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleDNSGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeDNS())
}

func (s *Server) handleTimeGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("time", probeCacheTTL, func() (*modules.TimeProbe, error) {
		return modules.ProbeTime(), nil
	})
	writeJSON(w, probe)
}

// handleTimeSet applies the zone and/or the NTP server (#822). Both writes
// are allowlisted uci ops and the clock stack is reloaded, so it is not
// connectivity-risky and needs no confirm window.
func (s *Server) handleTimeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Zone      *string `json:"zone,omitempty"`
		NTPServer *string `json:"ntp_server,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Zone == nil && req.NTPServer == nil {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	var probe *modules.TimeProbe
	var err error
	if req.Zone != nil {
		probe, err = modules.SetTimeZone(*req.Zone)
		if err != nil {
			writeModuleResult(w, probe, false, err)
			return
		}
	}
	if req.NTPServer != nil {
		probe, err = modules.SetNTPServer(*req.NTPServer)
	}
	writeModuleResult(w, probe, false, err)
}

type dnsSetRequest struct {
	RebindProtect *bool `json:"rebind_protection,omitempty"`
	OverrideDNS   *bool `json:"override_dns,omitempty"`
	DnsVpn        *bool `json:"dns_vpn,omitempty"`
	ForceDNS      *bool `json:"force_dns,omitempty"`
}

func (s *Server) handleAdGuardAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	// Credential rotation (#424) returns the fresh credentials instead of
	// the DNS probe the service actions answer with.
	if req.Action == "regenerate-password" {
		cred, err := modules.RegenerateAdGuardPassword()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, cred)
		return
	}
	probe, rolledBack, err := modules.AdGuardAction(req.Action)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleAdGuardCredentials answers the on-demand credential view: the only
// response that carries the AdGuard password, and only when NetGrip manages
// it (#424).
func (s *Server) handleAdGuardCredentials(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.AdGuardCredentialsNow())
}

// handleAdGuardFallbackGet reports the DNS guard: whether dnsmasq is
// answering from its own upstreams because AdGuard Home stopped answering
// (#1085).
// handleAdGuardJailGet reports how the package confines AdGuard Home (#1085).
func (s *Server) handleAdGuardJailGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeAdGuardJail())
}

func (s *Server) handleAdGuardFallbackGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.AdGuardFallbackStatusNow())
}

func (s *Server) handleAdGuardProtection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enable  bool `json:"enable"`
		Confirm bool `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation required")
		return
	}
	probe, rolledBack, err := modules.AdGuardProtection(req.Enable)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleAdGuardForwarders drops the dnsmasq forwarders that bypass AdGuard
// (#673). It rewrites the dnsmasq server list, so it asks for the same
// confirmation as the handoff itself.
func (s *Server) handleAdGuardForwarders(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation required")
		return
	}
	probe, rolledBack, err := modules.AdGuardDropForwarders()
	writeModuleResult(w, probe, rolledBack, err)
}

// handleAdGuardClients redirects LAN DNS straight to AdGuard (#671). It
// touches the firewall of a live router, so it shares the confirm window and
// the snapshot of every other connectivity-risky write.
func (s *Server) handleAdGuardClients(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.AdGuardClientRequests(req.Enabled)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"firewall"})
}

func (s *Server) handleAdGuardDoH(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action    string   `json:"action"`
		Upstreams []string `json:"upstreams"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.AdGuardDoH(req.Action, req.Upstreams)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleDNSSet(w http.ResponseWriter, r *http.Request) {
	var req dnsSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetDNS(req.RebindProtect, req.OverrideDNS, req.DnsVpn, req.ForceDNS)
	writeModuleResult(w, probe, rolledBack, err)
}

type dnsHostsSetRequest struct {
	IP       string `json:"ip"`
	Hostname string `json:"hostname"`
	Remove   bool   `json:"remove"`
}

func (s *Server) handleDNSHostsSet(w http.ResponseWriter, r *http.Request) {
	var req dnsHostsSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetHosts(req.IP, req.Hostname, req.Remove)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleNetDev(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"counters": modules.NetDevCounters(), "ts": time.Now().UnixMilli()})
}

func (s *Server) handleEthPorts(w http.ResponseWriter, _ *http.Request) {
	ports, _ := modules.CachedRead("ethports", probeCacheTTL, func() ([]modules.EthPort, error) {
		return modules.EthPorts(), nil
	})
	writeJSON(w, map[string]any{"ports": ports})
}

func (s *Server) handleUsteer(w http.ResponseWriter, _ *http.Request) {
	aps, err := modules.CachedRead("usteer", probeCacheTTL, func() ([]modules.UsteerAP, error) {
		return modules.UsteerNetwork()
	})
	if err != nil {
		// usteer isn't installed on most routers; that's not a gateway
		// failure, just an empty mesh view.
		writeJSON(w, map[string]any{"aps": []modules.UsteerAP{}})
		return
	}
	writeJSON(w, map[string]any{"aps": aps})
}

func (s *Server) handleUsteerProfile(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeUsteerProfile())
}

func (s *Server) handleTopologyGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeTopology())
}

func (s *Server) handleFleetTopologyGet(w http.ResponseWriter, _ *http.Request) {
	report, err := modules.FleetTopology()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, report)
}

// handleFleetUsteerPreflight compares the steering setup of every fleet node
// before anything is written. Read only: it logs into the peers and reads
// their profiles.
func (s *Server) handleUsteerStart(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.StartUsteer()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleUsteerSetConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.UsteerSettings
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "usteer")
	if !ok {
		return
	}
	profile, _, err := modules.SetUsteerConfig(req.UsteerSettings)
	s.finishRiskyApply(w, profile, false, err, req.Confirm, snapshots, []string{"usteer"})
}

// fleetUsteerWindow is the confirm window of this node while the rest of the
// fleet settles, the same net the members have. It ends in the change journal,
// like any other apply.
func (s *Server) fleetUsteerWindow(snapshot string) (keep func() bool, revert func()) {
	snapshots, reloads := map[string]string{"usteer": snapshot}, []string{"usteer"}
	id, _ := s.armConfirmSnapshots(snapshots, reloads, fleetConfirmTimeout)
	keep = func() bool {
		if !s.keepConfirm(id) && !s.wasKept(id) {
			return false
		}
		modules.RecordChange(snapshots, reloads)
		return true
	}
	return keep, func() { s.revertConfirm(id) }
}

func (s *Server) handleFleetUsteerApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nodes    []string               `json:"nodes"`
		Settings modules.UsteerSettings `json:"settings"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if modules.FleetUsteerTouchesLocal(req.Nodes) {
		if !s.takeApplyGate(w, r) {
			return
		}
		defer s.releaseApplyGate()
		// The window below closes by itself when every node is done, and one
		// that joins another keeps both changes. The other is the user's to
		// confirm.
		if _, _, pending := s.confirmStatus(); pending {
			writeError(w, http.StatusConflict, "another change on this router is waiting for you to keep or undo it")
			return
		}
	}
	report, err := modules.ApplyFleetUsteer(req.Nodes, req.Settings, s.fleetUsteerWindow)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, report)
}

func (s *Server) handleFleetUsteerPreflight(w http.ResponseWriter, _ *http.Request) {
	report, err := modules.UsteerFleetPreflight()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, report)
}

func (s *Server) handleClients(w http.ResponseWriter, r *http.Request) {
	requesterIP, _, _ := strings.Cut(r.RemoteAddr, ":")
	// Keyed by requesterIP: the Self flag depends on who asks. ts is
	// computed inside the cache so it stays consistent with the cached
	// byte counters; writes invalidate via invalidateClients (#356).
	payload, _ := modules.CachedRead("clients|"+requesterIP, probeCacheTTL, func() (map[string]any, error) {
		return map[string]any{"clients": modules.ListClients(requesterIP), "bands": modules.AvailableBands(), "ts": time.Now().UnixMilli()}, nil
	})
	writeJSON(w, payload)
}

// l2ClientsCacheTTL is longer than probeCacheTTL because the page polls every
// 5 s and on a switch each read walks the chip's address table: 1.25 s of
// kernel time on a 52-port RTL9311.
const l2ClientsCacheTTL = 15 * time.Second

func (s *Server) handleL2Clients(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("l2clients", l2ClientsCacheTTL, func() (*modules.L2Probe, error) {
		return modules.ProbeL2Clients(), nil
	})
	writeJSON(w, probe)
}

func (s *Server) handleClientsBlocked(w http.ResponseWriter, _ *http.Request) {
	payload, _ := modules.CachedRead("clients.blocked", probeCacheTTL, func() (map[string]any, error) {
		return map[string]any{"blocked": modules.BlockedClients(), "ts": time.Now().UnixMilli()}, nil
	})
	writeJSON(w, payload)
}

// handleClientRestrictions answers what restricts one client now, or at the
// router local time in ?at= (#1685). Not cached: it is asked by hand, for one
// client and one moment.
func (s *Server) handleClientRestrictions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := modules.ProbeClientRestrictions(q.Get("mac"), q.Get("at"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleClientMeta(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.GetClientMeta())
}

type setClientMetaRequest struct {
	MAC        string `json:"mac"`
	Name       string `json:"name"`
	DeviceType string `json:"device_type"`
}

func (s *Server) handleSetClientMeta(w http.ResponseWriter, r *http.Request) {
	var req setClientMetaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := modules.SetClientMeta(req.MAC, req.Name, req.DeviceType)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, res)
}

type clientReserveRequest struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	Reserved bool   `json:"reserved"`
}

func (s *Server) handleClientReserve(w http.ResponseWriter, r *http.Request) {
	var req clientReserveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	_, rolledBack, err := modules.SetClientReservation(req.MAC, req.IP, req.Reserved)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"rolled_back": rolledBack, "status": "applied"})
}

type clientBlockRequest struct {
	MAC     string `json:"mac"`
	Type    string `json:"type"`
	Band    string `json:"band,omitempty"`
	Blocked bool   `json:"blocked"`
}

func (s *Server) handleClientKick(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MAC   string `json:"mac"`
		Iface string `json:"iface,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MAC == "" {
		writeError(w, http.StatusBadRequest, "mac required")
		return
	}
	if err := modules.KickClient(req.MAC, req.Iface); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "kicked"})
}

func (s *Server) handleClientBlock(w http.ResponseWriter, r *http.Request) {
	var req clientBlockRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	_, rolledBack, err := modules.SetClientBlocked(req.MAC, req.Type, req.Band, req.Blocked)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"rolled_back": rolledBack, "status": "applied"})
}

func (s *Server) handleParentalGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeParental())
}

func (s *Server) handleParentalSet(w http.ResponseWriter, r *http.Request) {
	var req modules.ParentalRule
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := modules.SetParentalRule(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleParentalDelete(w http.ResponseWriter, r *http.Request) {
	res, err := modules.RemoveParentalRule(r.URL.Query().Get("mac"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleRestrictionsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeRestrictions())
}

// handleRestrictionsResume undoes `netgrip unlock` (#1684). What could not be
// put back travels in the items, with the rest already applied.
func (s *Server) handleRestrictionsResume(w http.ResponseWriter, _ *http.Request) {
	items := modules.ResumeRestrictions()
	state := modules.ProbeRestrictions()
	state.Items = items
	writeJSON(w, state)
}

// writeModuleResult is the shared response shape for write modules:
// the new probe, whether a rollback happened, and the error if any.
// writeFwdResult answers a forward write: a conflict before anything is
// written is a 409 with its stable problem code, so the web translates it
// instead of showing a 500. Any other error keeps the module result envelope.
func writeFwdResult(w http.ResponseWriter, probe any, rolledBack bool, err error) {
	var conflict *modules.FwdConflictError
	if errors.As(err, &conflict) {
		writeProblem(w, http.StatusConflict, conflict.Error(), conflict.Problem)
		return
	}
	writeModuleResult(w, probe, rolledBack, err)
}

func writeModuleResult(w http.ResponseWriter, probe any, rolledBack bool, err error) {
	state, marshalErr := json.Marshal(probe)
	if marshalErr != nil {
		// The envelope still has to be valid JSON: report the probe that
		// could not be encoded instead of writing a truncated body.
		state = json.RawMessage("null")
		err = fmt.Errorf("encode probe: %w", marshalErr)
	}
	result := apiview.ModuleResult{RolledBack: rolledBack, State: state}
	switch {
	case err == nil:
		result.Status = "applied"
	case rolledBack:
		result.Status = "rolled_back"
	default:
		result.Status = "failed"
	}
	if err != nil {
		result.Error = err.Error()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(result)
		return
	}
	writeJSON(w, result)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Server) handleSnapshotsList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"snapshots": modules.ListSnapshots()})
}

// handleChangesList returns the per-change journal (#1223).
func (s *Server) handleChangesList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ListChanges())
}

// handleChangeUndo puts back the config an earlier change overwrote. The
// state being restored came from the device itself, and the apply goes
// through the same confirm window as any other risky change, with the state
// it is replacing as the revert target: pressing undo is as recoverable as
// pressing save was.
func (s *Server) handleChangeUndo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "change id required")
		return
	}
	before, reloads, err := modules.PrepareUndo(req.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Snapshot what is on the device now: that is what this undo would be
	// reverting to if the user cannot confirm.
	current, ok := s.snapshotOrFail(w, reloads...)
	if !ok {
		return
	}
	if len(current) == 0 {
		writeError(w, http.StatusInternalServerError, "could not snapshot the current config")
		return
	}

	if err := revertSnapshots(before, reloads); err != nil {
		// Put back what was there before touching anything further: a partial
		// restore is worse than no restore.
		if rbErr := revertSnapshots(current, reloads); rbErr != nil {
			writeError(w, http.StatusInternalServerError, err.Error()+"; reverting also failed: "+rbErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	modules.MarkUndone(req.ID)
	s.auditWrite(r, "change-undo", http.StatusOK)
	id, expires := s.armConfirmSnapshots(current, reloads, confirmTimeout)
	writeJSON(w, map[string]any{
		"status":  "applied",
		"configs": reloads,
		"confirm": map[string]any{"id": id, "expires": expires.Unix()},
	})
}

func (s *Server) handleSnapshotCreate(w http.ResponseWriter, _ *http.Request) {
	snap, err := modules.CreateSnapshot()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, snap)
}

func (s *Server) handleSnapshotDelete(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id query param required")
		return
	}
	if err := modules.DeleteSnapshot(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSnapshotDiff(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	if from == "" || to == "" {
		writeError(w, http.StatusBadRequest, "from and to query params required")
		return
	}
	diffs, err := modules.DiffSnapshots(from, to)
	if errors.Is(err, modules.ErrSnapshotNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"diffs": modules.RedactConfigDiffs(diffs)})
}

type rollbackRequest struct {
	ID string `json:"id"`
}

func (s *Server) handleSnapshotRollback(w http.ResponseWriter, r *http.Request) {
	var req rollbackRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "snapshot id required")
		return
	}
	if err := modules.RollbackSnapshot(req.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleSnapshotExport(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id query param required")
		return
	}
	data, err := modules.ExportSnapshot(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename=\"netgrip-snapshot-"+id+".tar.gz\"")
	w.Write(data)
}

type bounceRequest struct {
	Iface string `json:"iface"`
}

func (s *Server) handlePortBounce(w http.ResponseWriter, r *http.Request) {
	var req bounceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Iface == "" {
		writeError(w, http.StatusBadRequest, "iface required")
		return
	}
	result, err := modules.BounceLink(req.Iface)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, result)
}

type blockRequest struct {
	Iface   string `json:"iface"`
	Blocked bool   `json:"blocked"`
}

func (s *Server) handlePortBlock(w http.ResponseWriter, r *http.Request) {
	var req blockRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Iface == "" {
		writeError(w, http.StatusBadRequest, "iface required")
		return
	}
	result, err := modules.BlockPort(req.Iface, req.Blocked)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleIGMPGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeIGMP())
}

type igmpSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleIGMPSet(w http.ResponseWriter, r *http.Request) {
	var req igmpSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetIGMP(req.Enabled)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleLoops(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.DetectLoops())
}

// probeCacheTTL is the read cache lifetime for the Overview probes.
// Short enough that live state (rates, tunnel status) stays fresh, long
// enough that the parallel burst of the page load forks each probe once
// instead of once per card (#356).
const probeCacheTTL = 2 * time.Second

// selfUpdateCheckTTL caches the GitHub release check: it is the only
// probe with network latency (hundreds of ms to api.github.com) and the
// Overview polls it like any other card (#356). ?refresh=1 bypasses the
// cache for a manual check. The scheduler and the apply path call
// CheckSelfUpdate directly, so they always check fresh.
const selfUpdateCheckTTL = 5 * time.Minute

func (s *Server) handleSelfUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		modules.InvalidateKey("selfupdate.check")
	}
	check, _ := modules.CachedRead("selfupdate.check", selfUpdateCheckTTL, func() (*modules.SelfUpdateCheck, error) {
		return modules.CheckSelfUpdate(s.version), nil
	})
	writeJSON(w, check)
}

// handleAnnouncement expone el aviso vigente (announcements.json del repo,
// refrescado por modules.StartAnnouncements). Sin aviso: {active:false}.
func (s *Server) handleAnnouncement(w http.ResponseWriter, _ *http.Request) {
	a := modules.GetActiveAnnouncement()
	if a == nil {
		writeJSON(w, map[string]any{"active": false})
		return
	}
	writeJSON(w, map[string]any{"active": true, "announcement": a})
}

func (s *Server) handleSelfUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.GetSelfUpdateStatus())
}

type selfUpdateApplyRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleSelfUpdateApply(w http.ResponseWriter, r *http.Request) {
	var req selfUpdateApplyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	if err := modules.StartSelfUpdate(s.version); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	// The version is about to change; never serve the pre-update check again.
	modules.InvalidateKey("selfupdate.check")
	writeJSON(w, map[string]string{"status": "started"})
}

func (s *Server) handleSelfUpdateSchedule(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.SelfUpdateScheduleStatus{
		Config: modules.ReadSelfUpdateConfig(),
		State:  modules.SelfUpdateScheduleStateOf(),
		Status: modules.GetSelfUpdateStatus(),
	})
}

type selfUpdateScheduleRequest struct {
	Enabled     *bool `json:"enabled"`
	IntervalH   *int  `json:"intervalHours"`
	WindowStart *int  `json:"windowStart"`
	WindowEnd   *int  `json:"windowEnd"`
}

func (s *Server) handleSelfUpdateSchedulePut(w http.ResponseWriter, r *http.Request) {
	var req selfUpdateScheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	cfg := modules.ReadSelfUpdateConfig()
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.IntervalH != nil {
		cfg.IntervalH = *req.IntervalH
	}
	if req.WindowStart != nil {
		cfg.WindowStart = *req.WindowStart
	}
	if req.WindowEnd != nil {
		cfg.WindowEnd = *req.WindowEnd
	}
	cfg, err := modules.WriteSelfUpdateConfig(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, cfg)
}

func (s *Server) handleSysUpdateSchedule(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.SysUpdateScheduleOf())
}

type sysUpdateScheduleRequest struct {
	Enabled     *bool `json:"enabled"`
	IntervalH   *int  `json:"intervalHours"`
	WindowStart *int  `json:"windowStart"`
	WindowEnd   *int  `json:"windowEnd"`
}

func (s *Server) handleSysUpdateSchedulePut(w http.ResponseWriter, r *http.Request) {
	var req sysUpdateScheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	cfg := modules.ReadSysUpdateConfig()
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.IntervalH != nil {
		cfg.IntervalH = *req.IntervalH
	}
	if req.WindowStart != nil {
		cfg.WindowStart = *req.WindowStart
	}
	if req.WindowEnd != nil {
		cfg.WindowEnd = *req.WindowEnd
	}
	if _, err := modules.WriteSysUpdateConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, modules.SysUpdateScheduleOf())
}

func (s *Server) handleWizardGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeWizard())
}

func (s *Server) handleWizardComplete(w http.ResponseWriter, _ *http.Request) {
	if err := modules.CompleteWizard(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	modules.CreateSnapshot()
	writeJSON(w, map[string]string{"status": "completed"})
}

func (s *Server) handleWizardReset(w http.ResponseWriter, _ *http.Request) {
	if err := modules.ResetWizard(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, modules.ProbeWizard())
}

func (s *Server) handleDriftGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("drift", probeCacheTTL, func() (*modules.DriftProbe, error) {
		probe := modules.ProbeDrift().Redacted()
		return &probe, nil
	})
	writeJSON(w, probe)
}

func (s *Server) handleVLANsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeVLANs())
}

func (s *Server) handleVLANsSet(w http.ResponseWriter, r *http.Request) {
	var edit modules.VLANEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetVLAN(edit, clientIPFromRequest(r))
	writeModuleResult(w, probe, rolledBack, err)
}

type vlanDeleteRequest struct {
	VID int `json:"vid"`
}

func (s *Server) handleVLANsDelete(w http.ResponseWriter, r *http.Request) {
	var req vlanDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.DeleteVLAN(req.VID)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleVLANNetworksGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeVLANNetworks())
}

// assessContext fills the browser side of a risk assessment from the request
// when the client did not send it: the Host header and the scheme, also
// behind the reverse proxy.
func assessContext(r *http.Request) (host, scheme, port string) {
	host = r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if v := r.Header.Get("X-Forwarded-Proto"); v != "" && scheme == "" {
		scheme, _, _ = strings.Cut(v, ",")
		scheme = strings.TrimSpace(scheme)
	}
	if scheme == "" {
		scheme = "http"
	}
	if _, p, err := net.SplitHostPort(host); err == nil {
		port = p
	}
	return host, scheme, port
}

func (s *Server) handleLANAssess(w http.ResponseWriter, r *http.Request) {
	var req modules.LANRiskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	host, scheme, port := assessContext(r)
	if req.BrowserHost == "" {
		req.BrowserHost = host
	}
	if req.Scheme == "" {
		req.Scheme = scheme
	}
	if req.Port == "" {
		req.Port = port
	}
	writeJSON(w, modules.AssessLANRisk(req))
}

func (s *Server) handleModeAssess(w http.ResponseWriter, r *http.Request) {
	var req modules.ModeRiskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.To == "router" && req.LanIP == "" {
		ip, mask, ok := modules.SavedLANAddress()
		if ok {
			req.LanIP, req.LanMask = ip, mask
		}
	}
	_, scheme, port := assessContext(r)
	if req.Scheme == "" {
		req.Scheme = scheme
	}
	if req.Port == "" {
		req.Port = port
	}
	writeJSON(w, modules.AssessModeRisk(req))
}

func (s *Server) handleCapabilitiesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeCapabilities())
}

func (s *Server) handleVLANCapabilitiesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.VLANCapabilitiesForThisNode())
}

// handleVLANSNMPGet reads a third-party switch over SNMP, read only (#956).
func (s *Server) handleVLANSNMPGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSNMPVLANs())
}

func (s *Server) handleVLANSNMPConfirm(w http.ResponseWriter, r *http.Request) {
	probe, err := modules.ConfirmSNMPWrites()
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, "snmp-write-confirm", http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

type snmpMembershipRequest struct {
	VID      int      `json:"vid"`
	Untagged []string `json:"untagged"`
	Tagged   []string `json:"tagged"`
}

func (s *Server) handleVLANSNMPPlan(w http.ResponseWriter, r *http.Request) {
	var req snmpMembershipRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	plan, err := modules.PlanSNMPMembership(req.VID, req.Untagged, req.Tagged)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"status": "ok", "plan": plan})
}

func (s *Server) handleVLANSNMPMembership(w http.ResponseWriter, r *http.Request) {
	var req snmpMembershipRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetSNMPVLANMembership(req.VID, req.Untagged, req.Tagged)
	if err != nil {
		writeModuleResult(w, probe, false, err)
		return
	}
	s.auditWrite(r, fmt.Sprintf("snmp-vlan-%d", req.VID), http.StatusOK)
	writeModuleResult(w, probe, false, nil)
}

func (s *Server) handleVLANSNMPSet(w http.ResponseWriter, r *http.Request) {
	var req modules.SNMPSwitchConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SaveSNMPSwitchConfig(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, modules.ProbeSNMPVLANs())
}

func (s *Server) handleVLANTrunkSuggestion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.SuggestTrunkPort())
}

func (s *Server) handleVLANNetworkSet(w http.ResponseWriter, r *http.Request) {
	var n modules.VLANNetwork
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SaveVLANNetwork(n, clientIPFromRequest(r))
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleVLANNetworkDelete(w http.ResponseWriter, r *http.Request) {
	var req vlanDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.DeleteVLANNetwork(req.VID)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleSTPGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSTP())
}

// Los setters STP validan antes de escribir; lo que llega aqui es un error
// de validacion o del kernel, y en ambos casos el mensaje limpio sale como
// 400: es un fallo del trabajo pedido, no del panel.
func (s *Server) handleSTPBridgeSet(w http.ResponseWriter, r *http.Request) {
	var edit modules.STPBridgeEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetSTPBridge(edit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleSTPPortSet(w http.ResponseWriter, r *http.Request) {
	var edit modules.STPPortEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetSTPPort(edit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handlePhysPortsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePhysPorts())
}

func (s *Server) handlePhysPortSet(w http.ResponseWriter, r *http.Request) {
	var edit modules.PhysPortEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetPhysPort(edit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

// ---- Port roles and MACs (#662) ----

type portRoleRequest struct {
	Port    string `json:"port"`
	Role    string `json:"role,omitempty"`
	MAC     string `json:"mac,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

func (s *Server) handlePortRolesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePortRoles())
}

// handlePortRoleSet moves a port between LAN and WAN. Removing a port from
// the bridge can cut the management path, so it goes through the same
// apply/confirm/revert window as the LAN form.
func (s *Server) handlePortRoleSet(w http.ResponseWriter, r *http.Request) {
	var req portRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Port == "" {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "network")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.SetPortRole(req.Port, req.Role)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"network"})
}

func (s *Server) handlePortMACSet(w http.ResponseWriter, r *http.Request) {
	var req portRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Port == "" {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "network")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.SetPortMAC(req.Port, req.MAC)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"network"})
}

func (s *Server) handleLAGGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeLAGs())
}

func (s *Server) handleLAGSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.LAGConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetLAG(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

type lagDeleteRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleLAGDelete(w http.ResponseWriter, r *http.Request) {
	var req lagDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.DeleteLAG(req.Name)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleHistoryGet(w http.ResponseWriter, r *http.Request) {
	// Windows beyond a day come from a coarser ring folded from the same
	// samples (#1283). The step travels with the answer so the client knows
	// the resolution it got instead of guessing. Without a window this is
	// exactly the payload it always was.
	window := r.URL.Query().Get("window")
	got := modules.GetHistoryWindow(window)
	writeJSON(w, map[string]any{
		"window":       got.Name,
		"step_seconds": got.StepSeconds,
		"entries":      got.Entries,
	})
}

func (s *Server) handleHTTPSGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"has_cert": modules.HasSelfSignedCert(),
		// cert: which pair is configured, and whether the router's is even
		// available to choose.
		"cert":        modules.CertSource(),
		"router_cert": modules.HasRouterCert(),
		// enabled is what the configuration says; serving is how this
		// process was started. Between a change and the restart that
		// applies it the two differ, and the UI has to be able to say so.
		"enabled": modules.HTTPSEnabled(),
		"serving": s.secure,
		// serving_cert is the pair this process actually opened, and
		// serving_source names it. Configured and served differ whenever a
		// configured pair was missing and the panel fell back.
		"serving_cert":   s.servingCert,
		"serving_source": servingSource(s.servingCert),
	})
}

type httpsRequest struct {
	Enabled *bool `json:"enabled"`
	// Cert: "panel" (the panel's own pair, with the router's addresses in
	// the SAN) or "router" (uhttpd's, the same one the router web UI serves). Empty
	// keeps whatever was already configured.
	Cert string `json:"cert"`
	// Port moves the panel to the standard port for the new scheme in the
	// same restart (80 for HTTP, 443 for HTTPS). Nobody wants TLS on 8090.
	Port int `json:"port,omitempty"`
}

// handleHTTPSSet turns the panel's own TLS on or off. It takes effect on the
// restart it schedules: the listener cannot change scheme underneath the
// request that asked for it. Every door-moving save (scheme, certificate or
// port) arms the pending window, so a change that turns out not to serve
// reverts on its own.
func (s *Server) handleHTTPSSet(w http.ResponseWriter, r *http.Request) {
	var req httpsRequest
	// An empty body means enable, which is what POST /api/https did before
	// it could also turn TLS off.
	_ = json.NewDecoder(r.Body).Decode(&req)
	enable := req.Enabled == nil || *req.Enabled

	prev := modules.CurrentPanelState()
	currentPort := prev.Port
	portOwed := req.Port > 0 && req.Port != currentPort
	newPort := currentPort
	if portOwed {
		newPort = req.Port
	}

	// Refuse plaintext on the TLS port: that is the incident this window is
	// here to prevent. Turning HTTPS off while the result stays on 443 needs
	// the port moved in the same request, or another port.
	if !enable && newPort == 443 {
		writeError(w, http.StatusBadRequest,
			"port 443 requires HTTPS; move the port in the same request or choose another port")
		return
	}

	// Nothing to do is not a reason to restart the panel (and must not arm a
	// window nobody asked for). The running state has to agree as well as the
	// configuration: between a change and the restart that applies it the two
	// differ, and that gap is exactly when the restart is still owed.
	if s.secure == enable && modules.HTTPSEnabled() == enable && !portOwed &&
		(!enable || req.Cert == "" || req.Cert == modules.CertSource()) {
		writeJSON(w, map[string]any{"status": "unchanged", "https": enable, "restarting": false})
		return
	}

	newState := modules.PanelState{Port: newPort, HTTPS: enable}

	if !enable {
		// Disabling keeps the certificate on disk, so the paths stay the same:
		// turning TLS on again need not regenerate the pair.
		newState.Cert = prev.Cert
		newState.Key = prev.Key
		if err := modules.DisableHTTPS(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if portOwed {
			if err := modules.SetPanelPort(newPort); err != nil {
				_ = modules.RestoreHTTPSConfig(prev.HTTPS, prev.Cert, prev.Key)
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		s.armAndRespondHTTPS(w, prev, newState, enable)
		return
	}

	source := req.Cert
	switch source {
	case "":
		source = modules.CertSource()
	case modules.CertSourcePanel, modules.CertSourceRouter, modules.CertSourceCustom:
	default:
		// Anything else used to mean "panel", so a typo silently generated
		// and installed a new pair.
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("unknown certificate source %q; expected %q, %q or %q",
				source, modules.CertSourcePanel, modules.CertSourceRouter, modules.CertSourceCustom))
		return
	}

	if err := modules.EnableHTTPS(source); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Refuse to restart into a configuration that cannot serve. Without
	// this, a pair that does not load takes the panel down on restart and
	// the only way back is the command line - from a button whose whole
	// point is not needing one.
	//
	// The check is OpenCertificate, the very call the next process will
	// make, and not a stricter one: a preflight that refuses what startup
	// would have accepted reports an impossibility that is not there.
	certFile, keyFile := modules.HTTPSCertPaths()
	if _, used, err := OpenCertificate(certFile, keyFile); err != nil {
		if rerr := modules.RestoreHTTPSConfig(prev.HTTPS, prev.Cert, prev.Key); rerr != nil {
			log.Printf("https: restoring the previous configuration failed: %v", rerr)
		}
		writeError(w, http.StatusInternalServerError,
			fmt.Sprintf("no usable certificate for %s, configuration left as it was: %v", certFile, err))
		return
	} else if used != certFile {
		log.Printf("https: %s could not be opened, the panel will serve %s", certFile, used)
	}
	newState.Cert = certFile
	newState.Key = keyFile
	// Scheme and port in one restart, and one revert record that puts both
	// back: TLS on the old port would answer HTTP with "Client sent an HTTP
	// request to an HTTPS server", which is the state to avoid.
	if portOwed {
		if err := modules.SetPanelPort(newPort); err != nil {
			if rerr := modules.RestoreHTTPSConfig(prev.HTTPS, prev.Cert, prev.Key); rerr != nil {
				log.Printf("https: restoring the previous configuration failed: %v", rerr)
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.armAndRespondHTTPS(w, prev, newState, enable)
}

// armAndRespondHTTPS arms the pending window for the door-moving save and then
// answers and restarts the panel. The sleep is what lets the answer reach the
// browser: the process serving it is the one going away.
func (s *Server) armAndRespondHTTPS(w http.ResponseWriter, prev, next modules.PanelState, https bool) {
	if _, err := modules.ArmPanelPending(prev, next); err != nil {
		// The change was written but cannot be watched. Put the previous
		// state back before answering: without the window there is no
		// failback, and that is the whole point of the change.
		if rerr := modules.RestorePanelState(prev); rerr != nil {
			log.Printf("https: restoring the previous state failed: %v", rerr)
		}
		writeError(w, http.StatusInternalServerError, "could not arm the confirmation window: "+err.Error())
		return
	}
	s.respondHTTPSChange(w, https)
}

// respondHTTPSChange answers, then restarts the panel so the new scheme
// takes effect. The sleep is what lets the answer reach the browser: the
// process serving it is the one going away.
func (s *Server) respondHTTPSChange(w http.ResponseWriter, https bool) {
	status := "disabled"
	if https {
		status = "enabled"
	}
	// The transport is changing, so every session issued under the old one
	// dies with it. This matters in the plaintext-to-TLS direction: those
	// tokens crossed the LAN in clear and may have been read off it, and
	// without this they would be carried over and promoted into the Secure
	// cookie - protected in transit from then on, but belonging to whoever
	// captured them. Everyone logs in again on the new scheme, which is
	// what the change of address asks of them anyway.
	if https != s.secure {
		auth.BumpEpoch()
	}
	writeJSON(w, map[string]any{"status": status, "https": https, "restarting": true})
	go func() {
		time.Sleep(700 * time.Millisecond)
		// Logged, not discarded. This is the one step nothing else can
		// report on: the process that would notice the failure is the one
		// being replaced, and the browser has already been answered. A
		// missing init script left no trace anywhere at all.
		if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"netgrip", "restart"}}); err != nil {
			log.Printf("https: restart failed, the panel is still on the old scheme: %v", err)
		}
	}()
}

type wolRequest struct {
	MAC string `json:"mac"`
}

func (s *Server) handleWoL(w http.ResponseWriter, r *http.Request) {
	var req wolRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MAC == "" {
		writeError(w, http.StatusBadRequest, "mac required")
		return
	}
	if err := modules.WakeOnLAN(req.MAC); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "sent"})
}

// handleCPUGet: per-core load, clock, temperature and the packet-drop
// counters. Cheap enough to poll: only /proc and /sys reads.
func (s *Server) handleCPUGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeCPU())
}

func (s *Server) handleNlbwmonGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeNlbwmon())
}

// handleNlbwmonTopGet: who used the most, by device and by protocol.
//
// The only per-device accounting a gateway has. The wireless counters in
// Client cover just the stations associated to this router, so on a gateway
// whose clients sit behind a switch they are always empty; nlbwmon sees
// every flow. Empty lists when it is not installed — the UI then falls back
// to what it showed before.
func (s *Server) handleNlbwmonTopGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"devices": modules.NlbwmonTopDevices(8),
		"apps":    modules.NlbwmonTopApps(8),
	})
}

func (s *Server) handleNlbwmonSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.NlbwmonConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetNlbwmon(cfg)
	writeModuleResult(w, probe, rolledBack, err)
}

// handleDMZGet returns the DMZ state (#828).
func (s *Server) handleDMZGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("dmz", probeCacheTTL, func() (*modules.DMZProbe, error) {
		return modules.ProbeDMZ(), nil
	})
	writeJSON(w, probe)
}

// handleDMZSet points the DMZ at one host ("" removes it). It changes what the
// internet can reach, so the request must say confirm:true explicitly.
func (s *Server) handleDMZSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host    string `json:"host"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	probe, err := modules.SetDMZ(req.Host)
	if err != nil {
		writeModuleResult(w, probe, true, err)
		return
	}
	writeJSON(w, map[string]any{"status": "applied", "state": probe})
}

func (s *Server) handleFirewallGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeFirewall())
}

func (s *Server) handleFirewallAddRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		modules.FirewallRuleAdd
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.AddFirewallRule(req.FirewallRuleAdd)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"firewall"})
}

func (s *Server) handleFirewallUpdateRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Section string `json:"section"`
		modules.FirewallRuleAdd
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Section == "" {
		writeError(w, http.StatusBadRequest, "section required")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.UpdateFirewallRule(req.Section, req.FirewallRuleAdd)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"firewall"})
}

type fwDeleteRequest struct {
	Section string `json:"section"`
	Confirm bool   `json:"confirm,omitempty"`
}

func (s *Server) handleFirewallDelRule(w http.ResponseWriter, r *http.Request) {
	var req fwDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Section == "" {
		writeError(w, http.StatusBadRequest, "section required")
		return
	}
	snapshots, ok := s.snapshotOrFail(w, "firewall")
	if !ok {
		return
	}
	probe, rolledBack, err := modules.DeleteFirewallRule(req.Section)
	s.finishRiskyApply(w, probe, rolledBack, err, req.Confirm, snapshots, []string{"firewall"})
}

func (s *Server) handleSwitchGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSwitchPorts())
}

func (s *Server) handleSwitchSet(w http.ResponseWriter, r *http.Request) {
	var edit modules.SwitchPortEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetSwitchPort(edit)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handlePortStatsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePortStats())
}

func (s *Server) handleSwitchModesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"modes": modules.ListSwitchModes()})
}

type switchModeApplyRequest struct {
	ID         string `json:"id"`
	UplinkPort string `json:"uplink_port"`
	Confirm    bool   `json:"confirm"`
}

func (s *Server) handleSwitchModesApply(w http.ResponseWriter, r *http.Request) {
	var req switchModeApplyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "mode id required")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required (confirm=true)")
		return
	}
	if err := modules.ApplySwitchMode(req.ID, req.UplinkPort, clientIPFromRequest(r)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handlePoEGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePoE())
}

func (s *Server) handlePoESchedule(w http.ResponseWriter, r *http.Request) {
	var sched modules.PoESchedule
	if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetPoESchedule(sched)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"status": "applied", "state": probe})
}

func (s *Server) handlePoEWatchdogGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"watchdogs": modules.ProbePoEWatchdogs()})
}

func (s *Server) handlePoEWatchdogSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.PoEWatchdogConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	states, err := modules.SetPoEWatchdog(cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"status": "applied", "watchdogs": states})
}

func (s *Server) handlePortTemplatesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"templates": modules.ListPortTemplates()})
}

func (s *Server) handlePortTemplatesSave(w http.ResponseWriter, r *http.Request) {
	var tpl modules.PortTemplateSave
	if err := json.NewDecoder(r.Body).Decode(&tpl); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SavePortTemplate(tpl); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "saved"})
}

type portTemplateDeleteRequest struct {
	Name string `json:"name"`
}

func (s *Server) handlePortTemplatesDelete(w http.ResponseWriter, r *http.Request) {
	var req portTemplateDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "name required")
		return
	}
	if err := modules.DeletePortTemplate(req.Name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handlePortTemplatesApply(w http.ResponseWriter, r *http.Request) {
	var req modules.PortTemplateApply
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.ApplyPortTemplate(req, clientIPFromRequest(r)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleRolesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"roles": modules.ListRoleProfiles()})
}

func (s *Server) handleRolesApply(w http.ResponseWriter, r *http.Request) {
	var req modules.RoleApply
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.ApplyRoleProfile(req, clientIPFromRequest(r)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleDPIGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeDPI())
}
func (s *Server) handleDPIAppsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"apps": modules.NetifydApps()})
}

func (s *Server) handleDPIDomainsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"domains": modules.NetifydDomains()})
}
func (s *Server) handleSpeedTestStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeSpeedTest())
}

// handleSpeedTestStart launches the measurement in the background. 409 is the
// honest answer both when one is already in flight (two would share the line
// and both numbers would be wrong) and when the device has no WAN to measure.
func (s *Server) handleSpeedTestStart(w http.ResponseWriter, _ *http.Request) {
	if err := modules.StartSpeedTestNow(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, modules.ProbeSpeedTest())
}

type speedTestConfigRequest struct {
	Enabled       *bool    `json:"enabled"`
	IntervalHours *int     `json:"interval_hours"`
	Provider      *string  `json:"provider"`
	ISP           *string  `json:"isp"`
	DownMbps      *float64 `json:"down_mbps"`
	UpMbps        *float64 `json:"up_mbps"`
}

// handleSpeedTestConfig saves the declared line and the schedule. A refused
// value (unknown provider, impossible speed) is a 400 with the reason, never a
// silent clamp that would make the card show something else than what it saved.
func (s *Server) handleSpeedTestConfig(w http.ResponseWriter, r *http.Request) {
	var req speedTestConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg := modules.ReadSpeedTestConfig()
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.IntervalHours != nil {
		cfg.IntervalH = *req.IntervalHours
	}
	if req.Provider != nil {
		cfg.Provider = *req.Provider
	}
	if req.ISP != nil {
		cfg.ISP = *req.ISP
	}
	if req.DownMbps != nil {
		cfg.DownMbps = *req.DownMbps
	}
	if req.UpMbps != nil {
		cfg.UpMbps = *req.UpMbps
	}
	if _, err := modules.WriteSpeedTestConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, modules.ProbeSpeedTest())
}

func (s *Server) handleDPITimelineGet(w http.ResponseWriter, _ *http.Request) {
	tl := modules.NetifydTimeline()
	// Una grafica vacia con datos en la tabla era indistinguible de "no hay
	// nada": dejamos en el registro lo que se esta sirviendo (#632).
	points := 0
	for i, b := range tl.Buckets {
		if i == 0 {
			points = len(b.Apps)
		}
	}
	log.Printf("dpi timeline: buckets=%d apps_in_first=%d top=%d total_bytes=%d",
		len(tl.Buckets), points, len(tl.Top), tl.Totals.Total)
	writeJSON(w, tl)
}

func (s *Server) handleNetifydGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeNetifyd())
}

type netifydSetRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleNetifydSet(w http.ResponseWriter, r *http.Request) {
	var req netifydSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetNetifyd(req.Enabled)
	writeModuleResult(w, probe, rolledBack, err)
}

// requireFleetGateway guards the fleet operations that change membership or
// act on other nodes (#1303): only the gateway owns them. Every node still
// reads peers through its own API.
func (s *Server) requireFleetGateway(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !modules.FleetWritesAllowed() {
			writeError(w, http.StatusForbidden, "fleet changes are managed by the fleet manager")
			return
		}
		next(w, r)
	})
}

// requireFleetPair is requireFleetGateway for POST /api/fleet/pair, the only
// route where a viewer token gets past the read-only rule. handleFleetPair
// refuses any role but viewer for it.
func (s *Server) requireFleetPair(next http.HandlerFunc) http.HandlerFunc {
	return s.authGuard(func(w http.ResponseWriter, r *http.Request) {
		if !modules.FleetWritesAllowed() {
			writeError(w, http.StatusForbidden, "fleet changes are managed by the fleet manager")
			return
		}
		next(w, r)
	}, true)
}

// syncFleetRosterAsync pushes the membership to every member after a change.
// Failures are logged: the change itself already succeeded on this node.
// Tests replace it, because it outlives the request.
var syncFleetRosterAsync = func() {
	go func() {
		if err := modules.SyncFleetRoster(); err != nil {
			log.Printf("fleet roster sync: %v", err)
		}
	}()
}

func (s *Server) handleFleetGet(w http.ResponseWriter, _ *http.Request) {
	overview, err := modules.GetFleetOverview()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, overview)
}

// handleFleetReadToken mints a fresh fleet-read viewer token on this node.
// The gateway calls it with its stored password; members never see passwords.
func (s *Server) handleFleetWifiDrift(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.FleetWifiDriftReport())
}

// handleFleetDrift reports network, dhcp and firewall drift on every node
// (#1408).
func (s *Server) handleFleetDrift(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeFleetDrift())
}

// handleFleetDriftBaseline asks one member to take a new snapshot baseline.
func (s *Server) handleFleetDriftBaseline(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.ID) == "" {
		writeError(w, http.StatusBadRequest, "id required")
		return
	}
	node, err := modules.AcceptFleetDriftBaseline(body.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, node)
}

func (s *Server) handleFleetReadToken(w http.ResponseWriter, _ *http.Request) {
	token, err := modules.MintFleetReadToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"token": token})
}

// handleFleetRosterSet stores the read-only membership pushed by the gateway.
func (s *Server) handleFleetRosterSet(w http.ResponseWriter, r *http.Request) {
	var roster modules.FleetRoster
	if err := json.NewDecoder(r.Body).Decode(&roster); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	applied, err := modules.ApplyFleetRoster(roster)
	if err != nil {
		var other *modules.FleetManagedByError
		if errors.As(err, &other) {
			// The pusher learns who manages now (#1494) and stops.
			s.auditWrite(r, "fleet-roster refused, managed by "+other.ID, http.StatusForbidden)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": err.Error(), "managed_by": other.ID, "manager_name": other.Name,
			})
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if applied.TookOver {
		// The owner credentials of this node are its consent: say so.
		s.auditWrite(r, fmt.Sprintf("fleet-takeover by %s (was %s)", roster.ManagedBy, applied.PreviousManager), http.StatusOK)
		log.Printf("fleet: now managed by %s (was %q), owner-authenticated takeover", roster.ManagedBy, applied.PreviousManager)
	}
	writeJSON(w, map[string]any{"status": "synced"})
}

// handleFleetPair mints one device token per fleet node, using the fleet
// password the manager already stores for each peer. The phone calls this
// after importing the fleet so every router works without a password.
//
// The one write a viewer token may make (#1494): a phone that reads with a
// viewer token picks up new fleet members without unlocking its owner token.
// A viewer gets viewer tokens and nothing else; an empty role means viewer
// for it, owner for the owner as before.
func (s *Server) handleFleetPair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs     []string `json:"ids"`
		Name    string   `json:"name"`
		Role    string   `json:"role"`
		Replace bool     `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if requestRole(r) != auth.RoleOwner {
		switch strings.TrimSpace(req.Role) {
		case "", string(auth.RoleViewer):
			req.Role = string(auth.RoleViewer)
		default:
			writeError(w, http.StatusForbidden, "viewer token: may only pair viewer tokens")
			return
		}
	}
	results, err := modules.PairFleetNodes(req.IDs, req.Name, req.Role, req.Replace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"nodes": results})
}

func (s *Server) handleFleetAdd(w http.ResponseWriter, r *http.Request) {
	var node modules.FleetNode
	if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if node.ID == "" || node.Name == "" || node.Address == "" {
		writeError(w, http.StatusBadRequest, "id, name and address required")
		return
	}
	if err := modules.AddFleetNode(node); err != nil {
		writeError(w, fleetChangeStatus(err), err.Error())
		return
	}
	syncFleetRosterAsync()
	writeJSON(w, map[string]string{"status": "added"})
}

// fleetChangeStatus tells a change that has to wait from one that failed.
func fleetChangeStatus(err error) int {
	if errors.Is(err, modules.ErrFleetHandoverBusy) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func (s *Server) handleFleetDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.RemoveFleetNode(req.ID); err != nil {
		writeError(w, fleetChangeStatus(err), err.Error())
		return
	}
	syncFleetRosterAsync()
	writeJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleFleetAddressSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Address  string `json:"address"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Password != "" {
		s.handleFleetAuthorize(w, r, req.ID, req.Address, req.Password)
		return
	}
	if req.ID == "" || req.Address == "" {
		writeError(w, http.StatusBadRequest, "id and address required")
		return
	}
	if err := modules.UpdateFleetNodeAddress(req.ID, req.Address); err != nil {
		writeError(w, fleetChangeStatus(err), err.Error())
		return
	}
	syncFleetRosterAsync()
	writeJSON(w, map[string]string{"status": "updated"})
}

// handleFleetCertificateAccept takes the new certificate of a member after an
// owner saw its fingerprint (#1737). Only on the panel at home.
func (s *Server) handleFleetCertificateAccept(w http.ResponseWriter, r *http.Request) {
	if !modules.FleetWritesAllowed() {
		writeError(w, http.StatusForbidden, "fleet changes are managed by the fleet manager")
		return
	}
	var req struct {
		ID          string `json:"id"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	switch err := modules.AcceptFleetCertificate(req.ID, req.Fingerprint); {
	case errors.Is(err, modules.ErrFleetFingerprint):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, modules.ErrFleetNodeNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, fleetChangeStatus(err), err.Error())
	default:
		s.auditWrite(r, "fleet-certificate "+req.ID, http.StatusOK)
		syncFleetRosterAsync()
		writeJSON(w, map[string]string{"status": "accepted"})
	}
}

func (s *Server) handleFleetCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	status, err := modules.CheckFleetNode(req.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, status)
}

func (s *Server) handleFleetCheckAll(w http.ResponseWriter, _ *http.Request) {
	nodes, err := modules.CheckAllFleet()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"nodes": nodes})
}

func (s *Server) handleFleetUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.UpdateFleetNode(req.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "updating"})
}

// handleFleetReboot reboots the requested nodes (or all) one at a time and
// answers with a row per node: no single green tick over a batch.
func (s *Server) handleFleetReboot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	rows, err := modules.RebootFleetNodes(req.IDs, req.All)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"results": rows})
}

// handleFleetSQM applies one SQM configuration across the requested nodes.
// First slice of the fleet settings templates (#965).
func (s *Server) handleFleetSQM(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []string          `json:"ids"`
		All    bool              `json:"all"`
		Config modules.SQMConfig `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	rows, err := modules.ApplyFleetSQM(req.IDs, req.All, req.Config)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"results": rows})
}

// handleFleetWifi standardises one SSID across the fleet: only the interfaces
// already broadcasting it are touched (#969).
func (s *Server) handleFleetWifi(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []string                `json:"ids"`
		All    bool                    `json:"all"`
		Config modules.FleetWifiConfig `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	rows, err := modules.ApplyFleetWifi(req.IDs, req.All, req.Config)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"results": rows})
}

func (s *Server) handleFleetMonitor(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.FleetMonitorSnapshot())
}

func (s *Server) handleFleetDiscovered(w http.ResponseWriter, _ *http.Request) {
	peers, err := modules.ListDiscoveredFleetPeers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"peers": peers})
}

func (s *Server) handleFleetAdopt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Address  string `json:"address"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.AdoptFleetPeer(req.ID, req.Name, req.Address, req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	syncFleetRosterAsync()
	writeJSON(w, map[string]string{"status": "adopted"})
}

func (s *Server) handleFleetDiscoveryConfigGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]bool{"enabled": modules.FleetDiscoveryEnabled()})
}

func (s *Server) handleFleetDiscoveryConfigSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetFleetDiscoveryEnabled(req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"enabled": req.Enabled})
}

func (s *Server) handleCableTestRun(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeCableTest())
}

func (s *Server) handleStormGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeStormControl())
}

func (s *Server) handleStormSet(w http.ResponseWriter, r *http.Request) {
	var req modules.StormSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetStormControl(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleMirrorGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeMirror())
}

// handleManagementPortGet sirve solo la boca de gestion deducida, barato
// frente al probe de espejo completo: el badge del chasis lo pide de forma
// perezosa tras el primer pintado (#543).
func (s *Server) handleManagementPortGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeManagementPort())
}

func (s *Server) handleMirrorSet(w http.ResponseWriter, r *http.Request) {
	var req modules.MirrorSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetMirror(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleRateGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeRateLimit())
}

// handleClientLimitsInstall starts the async install of the shaping support
// (tc + the qdisc modules) and returns the job the UI polls.
func (s *Server) handleClientLimitsInstall(w http.ResponseWriter, _ *http.Request) {
	job, err := modules.StartShapingInstall()
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleClientLimitsGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeClientLimits())
}

func (s *Server) handleClientLimitsSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Limits []modules.ClientLimitsEntry `json:"limits"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.ApplyClientLimitsPublic(body.Limits)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleRateSet(w http.ResponseWriter, r *http.Request) {
	var req modules.RateSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetRateLimit(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleStorageGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("storage", probeCacheTTL, func() (modules.StorageProbe, error) {
		return modules.ProbeStorage(), nil
	})
	writeJSON(w, probe)
}

// handleDiskGet (#1169): qué llena el overlay y cuánto ocupa cada consumidor.
func (s *Server) handleDiskGet(w http.ResponseWriter, _ *http.Request) {
	probe, _ := modules.CachedRead("disk", probeCacheTTL, func() (modules.DiskSpaceProbe, error) {
		return modules.ProbeDiskSpace(), nil
	})
	writeJSON(w, probe)
}

// handleDiskClean (#1169): runs the safe cleanup for one consumer.
func (s *Server) handleDiskClean(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "id required")
		return
	}
	if err := modules.CleanDiskConsumer(req.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	modules.InvalidateKey("disk")
	writeJSON(w, modules.ProbeDiskSpace())
}

func (s *Server) handleStorageSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetStorageService(req.Name, req.Action); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

// handleStorageMount (#739): monta un disco detectado y deja la entrada de
// fstab. El executor guarda snapshot, así que un fallo no deja basura.
func (s *Server) handleStorageMount(w http.ResponseWriter, r *http.Request) {
	var req modules.StorageMountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.MountStorage(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

// handleStoragePaths (#720): carpetas que comparte minidlna.
func (s *Server) handleStoragePaths(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string   `json:"service"`
		Paths   []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetStoragePaths(req.Service, req.Paths)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleStorageUnmount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.UnmountStorage(req.Target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

// handleStorageInstall (#720): instala el paquete de samba4 o minidlna y
// devuelve el job de instalación, que el front sigue con /api/wizard/job.
// handleWebDAVSet configures the WebDAV service (#826): folders, port,
// credentials and read-only. The module validates and rolls back on failure.
func (s *Server) handleWebDAVSet(w http.ResponseWriter, r *http.Request) {
	var req modules.WebDAVRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetWebDAV(req)
	if err != nil {
		writeModuleResult(w, probe, true, err)
		return
	}
	writeJSON(w, map[string]any{"status": "applied", "state": probe})
}

// handleWebDAVPassword hands out a generated password for the card to show
// once. It does not touch the router: the save endpoint writes it.
func (s *Server) handleWebDAVPassword(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"password": modules.NewWebDAVPassword()})
}

func (s *Server) handleStorageInstall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.PackagesBusy(); err != nil {
		writePackageError(w, err)
		return
	}
	pkgs, err := modules.StorageServicePackages(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(pkgs) == 0 {
		writeJSON(w, map[string]any{"status": "installed"})
		return
	}
	job, err := modules.StartInstallPackages(pkgs)
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}

func (s *Server) handleMACACLGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeMACACL())
}

func (s *Server) handlePortIsolationGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePortIsolation())
}

func (s *Server) handlePortIsolationSet(w http.ResponseWriter, r *http.Request) {
	var req modules.PortIsolationSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetPortIsolation(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handlePortSecurityGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbePortSecurity())
}

func (s *Server) handlePortSecurityLearningSet(w http.ResponseWriter, r *http.Request) {
	var req modules.PortSecurityLearningRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetPortLearning(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handlePortSecurityFdbSet(w http.ResponseWriter, r *http.Request) {
	var req modules.PortSecurityFdbRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetPortStaticMAC(req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

func (s *Server) handleMACACLSet(w http.ResponseWriter, r *http.Request) {
	var req modules.MACACLSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.ClientIP = clientIPFromRequest(r)
	if err := modules.SetMACACL(req); err != nil {
		writeError(w, macACLStatus(err), err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "applied"})
}

// macACLStatus tells a list that cannot be saved from one the panel has to
// ask about, which it then sends again with accept_lockout.
func macACLStatus(err error) int {
	var input *modules.MACACLInputError
	var lockout *modules.MACACLLockoutError
	switch {
	case errors.As(err, &input):
		return http.StatusBadRequest
	case errors.As(err, &lockout):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// netPulseState is the shared GET/POST response shape. The agent token is
// NEVER included (write-only from the UI).
func netPulseState() map[string]any {
	info := modules.NetPulseInfoNow()
	var lastPush any
	if !info.Status.LastPush.IsZero() {
		lastPush = info.Status.LastPush.UTC().Format(time.RFC3339)
	}
	var standaloneReplacedAt any
	if !info.StandaloneReplacedAt.IsZero() {
		standaloneReplacedAt = info.StandaloneReplacedAt.UTC().Format(time.RFC3339)
	}
	var lastDiscovery any
	if !info.Discovery.LastDiscovery.IsZero() {
		lastDiscovery = info.Discovery.LastDiscovery.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"enabled":    info.Enabled,
		"configured": info.Configured,
		"server":     info.Server,
		"slug":       info.Slug,
		"interval":   info.Interval,
		"phase":      info.Phase,
		"discovery": map[string]any{
			"foundServer":     info.Discovery.FoundServer,
			"lastDiscoveryAt": lastDiscovery,
			"lastEnrollNote":  info.Discovery.LastEnrollNote,
			"enabled":         info.DiscoveryEnabled,
			"offeredServer":   info.OfferedServer,
			"offerEnrollable": info.OfferEnrollable,
		},
		"standaloneReplacedAt": standaloneReplacedAt,
		"status": map[string]any{
			"running":   info.Status.Running,
			"pushOk":    info.Status.PushOk,
			"lastPush":  lastPush,
			"lastError": info.Status.LastError,
		},
	}
}

func (s *Server) handleNetPulseGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, netPulseState())
}

type netPulseSetRequest struct {
	Server    string `json:"server"`
	Slug      string `json:"slug"`
	Token     string `json:"token"`
	Enabled   bool   `json:"enabled"`
	ServerFP  string `json:"serverFp"`
	Interval  string `json:"interval"`
	WanTarget string `json:"wanTarget"`
	GwTarget  string `json:"gwTarget"`
}

func (s *Server) handleNetPulseSet(w http.ResponseWriter, r *http.Request) {
	var req netPulseSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	// Validate target fields whenever they are provided (or when enabling).
	if req.Server != "" || req.Slug != "" || req.Enabled {
		if err := modules.ValidateNetPulseTarget(req.Server, req.Slug); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	// Token is optional on update: keep the stored one when empty, but a
	// first enable needs one to actually push.
	if req.Token == "" && req.Enabled {
		if old, err := modules.ReadNetPulseConfig("/etc/netgrip/netpulse.env"); err != nil || old.Token == "" {
			writeError(w, http.StatusBadRequest, "token required")
			return
		}
	}
	old, _ := modules.ReadNetPulseConfig("/etc/netgrip/netpulse.env")
	cfg := modules.MergeNetPulseConfig(old, modules.NetPulseConfig{
		Server:    req.Server,
		Slug:      req.Slug,
		Token:     req.Token,
		ServerFP:  req.ServerFP,
		Interval:  req.Interval,
		WanTarget: req.WanTarget,
		GwTarget:  req.GwTarget,
		Enabled:   req.Enabled,
	})
	if err := modules.SetNetPulseConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, netPulseState())
}

// handleNetPulseDiscoverySet turns the search for NetPulse servers on or off.
func (s *Server) handleNetPulseDiscoverySet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetNetPulseDiscovery(*req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, netPulseState())
}

// handleNetPulseConfirm enrolls the router in the server that was found on
// the network. The body carries the address the owner was shown.
func (s *Server) handleNetPulseConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Server string `json:"server"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Server == "" {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	err := modules.ConfirmNetPulseServer(req.Server)
	switch {
	case errors.Is(err, modules.ErrNetPulseNotOffered), errors.Is(err, modules.ErrNetPulseEnrolling):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, netPulseState())
	}
}

func (s *Server) handleMQTTGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.MQTTInfoNow())
}

type mqttSetRequest struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Pass        string `json:"pass"`
	NodeID      string `json:"nodeId"`
	Interval    int    `json:"interval"`
	TLS         bool   `json:"tls"`
	TLSInsecure bool   `json:"tlsInsecure"`
}

func (s *Server) handleMQTTSet(w http.ResponseWriter, r *http.Request) {
	var req mqttSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg := modules.MQTTConfig{
		Enabled:     req.Enabled,
		Host:        req.Host,
		Port:        req.Port,
		User:        req.User,
		Pass:        req.Pass,
		NodeID:      req.NodeID,
		Interval:    req.Interval,
		TLS:         req.TLS,
		TLSInsecure: req.TLSInsecure,
	}
	if err := modules.SetMQTTConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, modules.MQTTInfoNow())
}

// handleMQTTTest prueba los valores del formulario contra el broker sin
// guardarlos (#409).
func (s *Server) handleMQTTTest(w http.ResponseWriter, r *http.Request) {
	var req mqttSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg := modules.MQTTConfig{
		Host: req.Host, Port: req.Port, User: req.User, Pass: req.Pass,
		TLS: req.TLS, TLSInsecure: req.TLSInsecure,
	}
	if err := modules.MQTTTestConnection(cfg); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleReboot(w http.ResponseWriter, _ *http.Request) {
	if err := modules.RebootRouter(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"started": true})
}

func (s *Server) handleQuotaGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeQuota())
}

func (s *Server) handleQuotaSet(w http.ResponseWriter, r *http.Request) {
	var req modules.Quota
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetQuota(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleQuotaDelete(w http.ResponseWriter, r *http.Request) {
	mac := r.URL.Query().Get("mac")
	if mac == "" {
		writeError(w, http.StatusBadRequest, "mac required")
		return
	}
	probe, err := modules.RemoveQuota(mac)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleExecutorToken(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"token": modules.GetExecutorToken()})
}

func (s *Server) handleExecutorApply(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || !modules.ValidateExecutorToken(strings.TrimPrefix(auth, "Bearer ")) {
		// The rejection is the entry worth having: a token that stopped
		// matching means either the orchestrator is out of date or somebody
		// is knocking, and until now neither left a trace (#1329).
		s.auditWrite(r, "executor-apply (rejected token)", http.StatusUnauthorized)
		writeError(w, http.StatusUnauthorized, "invalid or missing executor token")
		return
	}
	var req modules.ExecutorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.auditWrite(r, "executor-apply", http.StatusBadRequest)
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	resp := modules.ExecuteOps(req)
	// The one write path that left no trace at all: a remote batch changed
	// the configuration and the audit log showed nothing, so "who changed
	// this" had no answer for exactly the changes nobody in the house made
	// by hand (#1329). Logged either way; a refused batch is the interesting
	// one when a token goes astray.
	status := http.StatusOK
	if !resp.Ok {
		status = http.StatusConflict
	}
	s.auditWrite(r, fmt.Sprintf("executor-apply (%d ops)", len(req.Ops)), status)
	writeJSON(w, resp)
}

func (s *Server) handlePushConfigGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.GetPushConfig())
}

// handleAgentRestart restarts the embedded NetPulse agent. Accepts either a
// local session (UI) or the executor Bearer token, so the NetPulse server can
// trigger it remotely.
func (s *Server) handleAgentRestart(w http.ResponseWriter, r *http.Request) {
	if crossSiteBrowserWrite(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	authorized := false
	// Through the same helper as every other handler: reading one
	// hardcoded name meant this endpoint stopped recognising a UI session
	// the moment the cookie's name followed the transport.
	if c, _, err := s.sessionCookie(r); err == nil && auth.ValidSessionToken(c.Value) && !s.isRevoked(c.Value) {
		authorized = true
	}
	if !authorized {
		authH := r.Header.Get("Authorization")
		if strings.HasPrefix(authH, "Bearer ") && modules.ValidateExecutorToken(strings.TrimPrefix(authH, "Bearer ")) {
			authorized = true
		}
	}
	if !authorized {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	if err := modules.RestartNetPulseAgent(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePushConfigSet(w http.ResponseWriter, r *http.Request) {
	var cfg modules.PushConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.SetPushConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "saved"})
}

func (s *Server) handlePushSnapshot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.PushLatestSnapshot())
}

func (s *Server) handleLanServicesGet(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.ListLanServices()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleLanServicesPost(w http.ResponseWriter, r *http.Request) {
	var svc modules.LanService
	if err := json.NewDecoder(r.Body).Decode(&svc); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.UpsertLanService(svc)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleLanServicesDiscover(w http.ResponseWriter, _ *http.Request) {
	result, err := modules.DiscoverLanServices()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleLanServicesDelete(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id query param required")
		return
	}
	if err := modules.DeleteLanService(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// servingSource names the pair actually on the wire, which is not always the
// configured one: the listener falls back when the configured pair cannot be
// opened, and the card has to say so rather than repeat the configuration.
func servingSource(path string) string {
	routerCert, _ := routerPair()
	panelCert, _ := panelPair()
	switch path {
	case "":
		return ""
	case panelCert:
		return modules.CertSourcePanel
	case routerCert:
		return modules.CertSourceRouter
	default:
		return modules.CertSourceCustom
	}
}

// handleDeviceLogs returns the system ring buffer, parsed and filtered. It is
// the log side of the device parity work (#642): the app can show what the
// router logged without shelling out to logread.
func (s *Server) handleDeviceLogs(w http.ResponseWriter, r *http.Request) {
	lines := 200
	if v := r.URL.Query().Get("lines"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			lines = n
		}
	}
	q := r.URL.Query()
	writeJSON(w, modules.ProbeDeviceLogsKind(q.Get("kind"), lines, q.Get("filter"), q.Get("level")))
}

// handleLEDs lists the LEDs the router knows about. Read-only: writing the
// sysfs default drops the trigger these LEDs carry (netdev on the port LEDs)
// and the indication with it.
func (s *Server) handleLEDs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeLEDs())
}

func (s *Server) handleLEDEditGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeLEDEdit())
}

func (s *Server) handleLEDEditSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Patches []modules.LEDPatch `json:"patches"`
		Off     *bool              `json:"off,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, rolledBack, err := modules.SetLEDs(body.Patches, body.Off)
	writeModuleResult(w, probe, rolledBack, err)
}

func (s *Server) handleLEDAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Sysfs   string `json:"sysfs"`
		Trigger string `json:"trigger"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.AddLED(body.Name, body.Sysfs, body.Trigger)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleLEDDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Section string `json:"section"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.DeleteLED(body.Section)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}
