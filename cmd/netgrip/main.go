package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/logx"
	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/server"
)

var version = "dev"

// serveHTTPRedirect sends every plain HTTP request on the standard port to
// the panel's HTTPS address, dropping the port when it is the standard one.
func serveHTTPRedirect(httpsPort int) {
	srv := &http.Server{
		Addr: ":80",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			if httpsPort != 443 {
				host = fmt.Sprintf("%s:%d", host, httpsPort)
			}
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("https: no redirect on :80 (%v); open https://<router>/ directly", err)
	}
}

// newPanelServer builds the server the panel itself answers on. A connection
// costs the router something before anybody has logged in, so half-sent
// headers and idle keep-alives are closed, with the limits the remote door
// uses. ReadTimeout and WriteTimeout stay unset on purpose: package installs,
// fleet operations and the terminal's WebSocket legitimately run long.
func newPanelServer(addr string, panel http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           panel,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       time.Minute,
	}
}

func main() {
	// Severity first, before anything that can log. An unset slog.Default
	// writes through the log package to stderr, so every informational line
	// from a library reached procd as daemon.err (#1424). Subcommands log
	// too, which is why this goes above them and not after flag parsing.
	logx.SetDefault()
	// Maintenance subcommands run before any flag parsing: they are not the
	// panel and must not start collectors or bind a port (#947, #949, #1281).
	if code, handled := subcommand(os.Args[1:]); handled {
		os.Exit(code)
	}
	listen := flag.String("listen", "0.0.0.0", "listen address")
	showVersion := flag.Bool("version", false, "print version and exit")
	restoreFdb := flag.Bool("restore-fdb", false, "re-apply the static FDB entries from fdb.conf and exit (called by netgrip-restore-rules at boot)")
	restoreClientLimits := flag.Bool("restore-client-limits", false, "re-apply the per-client tc limits and exit (called by netgrip-restore-rules at boot)")
	restoreMACACL := flag.Bool("restore-mac-acl", false, "re-apply the per-port MAC lists and exit (called by netgrip-restore-rules at boot)")
	port := flag.Int("port", 8090, "listen port")
	rpcdURL := flag.String("rpcd-url", auth.DefaultRPCdURL, "rpcd JSON-RPC endpoint used for login validation")
	useTLS := flag.Bool("https", false, "serve the panel over HTTPS on the listen port")
	tlsCert := flag.String("https-cert", "", "certificate to serve with -https (default: the panel's own, else uhttpd's)")
	tlsKey := flag.String("https-key", "", "private key to serve with -https (default: the panel's own, else uhttpd's)")
	flag.Usage = func() {
		usage(flag.CommandLine.Output())
		fmt.Fprint(flag.CommandLine.Output(), "\nflags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		os.Exit(unknownArgument(flag.Arg(0)))
	}
	if *showVersion {
		fmt.Println(version)
		return
	}
	// Modo restore (arranque): re-aplica la FDB estatica y sale. Vive aqui
	// y no en el script netgrip-restore-rules porque los targets no traen
	// la herramienta `bridge` y el re-aplicado es netlink puro (#449).
	if *restoreFdb {
		if err := modules.RestoreStaticFdb(); err != nil {
			log.Printf("netgrip: restore-fdb: %v", err)
			os.Exit(1)
		}
		log.Printf("netgrip: restore-fdb: static FDB entries applied")
		return
	}
	// Modo restore de los límites por equipo (tc): los vuelve a poner y sale.
	// Es la segunda vía del arranque, además del init() del paquete.
	if *restoreClientLimits {
		modules.ApplyClientLimitsAtBoot()
		log.Printf("netgrip: restore-client-limits: per-client limits applied")
		return
	}

	if *restoreMACACL {
		if err := modules.RestoreMACACL(); err != nil {
			log.Printf("netgrip: restore-mac-acl: %v", err)
			os.Exit(1)
		}
		log.Printf("netgrip: restore-mac-acl: per-port MAC lists applied")
		return
	}

	// Before anything here can commit: a change that was cut halfway must not
	// ride along with the next one.
	if dropped := executor.DropInterrupted(); len(dropped) > 0 {
		log.Printf("discarded an unfinished change left in: %s", strings.Join(dropped, ", "))
	}

	// Converge the init script on every start, not only on self-update:
	// a device updated only by manually copying binaries kept the
	// pre-HTTPS init forever and its UCI https toggle stayed a no-op
	// (#544). No-op off-router (guarded by /etc/openwrt_release).
	modules.SyncInitScriptAtBoot(version)

	// Same for the helper scripts the package ships (the apk registry heal
	// and the rule restorer): self-update never replaces them, so a fix in
	// one of them could not reach a router that only self-updates (#577).
	modules.SyncHelperScriptsAtBoot(version)

	// The persisted per-device limits and traffic quotas, re-applied.
	//
	// Both used to be package init() calls, which run before main's first
	// statement. That put them ahead of the severity split for the log, so
	// anything they had to say reached syslog as daemon.err, and ahead of
	// the subcommand guard, so `netgrip version` and `netgrip doctor`
	// rebuilt an nftables table and re-applied tc rules on their way to
	// printing a line (#1433, the same class of bug as #1281).
	//
	// The boot hook calls `netgrip -restore-client-limits` separately and
	// that path returns above, so the restore route is unchanged.
	modules.ApplyClientLimitsAtBoot()
	modules.ApplyQuotaAtBoot()
	modules.SyncMACACL()
	// After `netgrip unlock` neither of those applies anything, and whatever
	// an older boot script brought back is lifted here (#1684).
	modules.EnforceSuspension()
	modules.CloseVPNOutAtBoot()
	// A panel killed outright leaves its ttyd running, and this start is the
	// first chance anyone has to end it (#1762).
	modules.ReapOrphanTerminalAtBoot()

	// A client at home can use the same WireGuard profile as outside (#1514).
	go modules.SyncWGInside()

	// Fan control (#1138): a saved mode is re-applied and the curve loop
	// starts. Automatic mode touches nothing.
	modules.LoadFanConfig()
	modules.ApplyPersistedFan()
	modules.StartFanController()

	// A pending panel change across a reboot is kept, not reverted: somebody
	// is coming back to a router that just rebooted, which is the explicit
	// confirmation the window was waiting for. Log one line and clear the
	// marker so it does not silently vanish in /tmp while the new state stays.
	modules.ResolvePanelPendingOnBoot()

	// Collect config snapshots left by older builds. The cap only kicks in
	// when snapshots are created, so without this a device that already has
	// ten of them keeps every one until the next create.
	modules.PruneSnapshots()
	// The deploy procedure leaves a gzipped copy of the previous binary in
	// /root on every update; nothing else bounds them (#977). A deploy always
	// restarts the panel, so this is the one place that sees every one of them.
	modules.PruneSelfUpdateBackups()
	// One config copy per version, A/B: a deploy can copy a binary, replace
	// it and restart without touching the configuration, and the snapshot is
	// the only thing that cannot be fetched again (#998).
	modules.EnsureConfigSnapshotForVersion(version)

	// One snapshot a day, so a router that is never reconfigured still has a
	// fresh copy to compare and restore. PruneSnapshots keeps the last three.
	modules.StartSnapshotScheduler()

	// The flag always has a value (its default), so only treat it as an
	// explicit override when it differs from the default endpoint.
	explicit := ""
	if *rpcdURL != auth.DefaultRPCdURL {
		explicit = *rpcdURL
	}
	resolvedRPCd := auth.DetectRPCdEndpoint(explicit)
	if resolvedRPCd == "" {
		// Normal on a router with no web server in front of rpcd: login
		// goes over the ubus socket, and this HTTP endpoint is the
		// fallback (#813).
		log.Printf("no rpcd HTTP endpoint answered; login uses the ubus socket, %s stays as the fallback", *rpcdURL)
		resolvedRPCd = *rpcdURL
	}

	addr := fmt.Sprintf("%s:%d", *listen, *port)
	// Before the modules: they subscribe to the same signals.
	stopping, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	modules.StartHistoryCollector()
	modules.StartMonitor()
	// A manager that was away learns at once if its fleet moved on (#1494).
	modules.StartFleetRosterBootSync(45 * time.Second)
	// Also an ex-init(): see ApplyQuotaAtBoot above.
	modules.StartNetifydClientIfRunning()
	modules.StartNetPulseAgent(version)
	modules.StartMQTT(version)
	// The last update is confirmed once the panel's port is open, below
	// (#1274, #1888). The scheduler's first check is 30 minutes away.
	modules.StartSelfUpdateScheduler(version)
	modules.StartSpeedTestScheduler()
	modules.StartSysUpdateScheduler()
	// A firmware upgrade is not done when the router reboots, it is done
	// when the router comes back working. If a flash left a preflight
	// snapshot behind, measure against it now (#1437).
	modules.StartSysUpdateVerification()
	modules.StartParentalScheduler()
	modules.StartQuotaScheduler()
	modules.StartFleetDiscovery(version, *port)
	modules.StartFleetMonitor()
	modules.StartUsteerFleetMonitor()
	modules.StartPoEWatchdog()
	modules.StartWifiScheduleScheduler()
	modules.StartBanipWarmup()
	modules.StartAdGuardDNSGuard()
	modules.StartAnnouncements()
	// The login form posts the router's root password, so how the panel
	// listens is a security decision, not a preference. With -https it
	// serves TLS on the same port: plaintext then fails at the handshake,
	// which is the point - a redirect cannot protect a password that has
	// already been sent to it.
	//
	// The certificate is opened before the server is built, so the path it
	// ended up serving is set once, at construction, and never written
	// while handlers are reading it.
	var reloader *server.CertReloader
	servingCert := ""
	if *useTLS {
		wanted, wantedKey := server.ResolveCertPaths(*tlsCert, *tlsKey)
		reloaded, certFile, err := server.OpenCertificate(*tlsCert, *tlsKey)
		if err != nil {
			// No usable pair anywhere. Never fall back to plaintext: a
			// panel quietly serving the password in clear after HTTPS was
			// asked for is worse than one that refuses to start, because
			// nothing says so.
			//
			// Two lines, because the second is the one somebody can act
			// on. procd gives up after a bounded number of retries, so
			// this is what is left in the log when the panel is down; it
			// has to say how to get it back without reading the source.
			log.Printf("-https: no usable certificate (%s and %s): %v", wanted, wantedKey, err)
			log.Fatal("-https: the panel will not serve the router's password in clear, so it is not starting. " +
				"To bring it back on HTTP: uci set netgrip.main.https=0; uci commit netgrip; /etc/init.d/netgrip restart")
		}
		if certFile != wanted {
			log.Printf("-https: %s could not be used, serving %s instead", wanted, certFile)
		}
		reloader, servingCert = reloaded, certFile
	}
	// With TLS on, plain HTTP on the standard port is answered with a
	// redirect, so typing the router's address lands on https with no port.
	// It is a redirect and not a second front door on purpose: the login form
	// posts the router's root password, and a page that asks for it in clear
	// is the thing TLS is there to avoid. If something else (LuCI) owns :80,
	// this only logs and the panel keeps answering on its own port.
	if *useTLS && *port != 80 {
		go serveHTTPRedirect(*port)
	}

	panel := server.New(resolvedRPCd, version, *useTLS, servingCert, *port)
	// A risky change whose confirm window was still open when this process
	// went away: unlike the panel port, it is not taken as confirmed just
	// because the router came back, because the change is the network itself
	// and nobody need be watching. Re-armed if there is time left, reverted
	// if the deadline passed while the panel was down (#1325).
	panel.ResolvePendingApplyOnBoot()
	panel.StartRemoteAccess(reloader)
	scheme, srv := "http", newPanelServer(addr, panel)
	// Turn the last update from "installed" into "running", or record that
	// it did not take, only once the port is open: a version that dies here
	// is still the watchdog's to roll back (#1274, #1888).
	ln, err := listenThenConfirm(addr, func() { modules.ConfirmSelfUpdate(version) })
	if err != nil {
		// One-shot actionable hint instead of a respawn loop of bare
		// "address already in use" lines (#210).
		log.Printf("cannot listen on %s: %v", addr, err)
		if strings.Contains(err.Error(), "address already in use") {
			log.Printf("port %d is busy; pick another with -port (GL.iNet firmware serves its own web UI on 8080)", *port)
		}
		log.Fatal(err)
	}
	serve := func() error { return srv.Serve(ln) }
	if reloader != nil {
		srv.TLSConfig = reloader.TLSConfig()
		serve = func() error { return srv.ServeTLS(ln, "", "") }
		scheme = "https"
	}
	log.Printf("netgrip %s listening on %s://%s (rpcd: %s)", version, scheme, addr, resolvedRPCd)
	if err := serveUntil(stopping, srv, serve, panel.CloseTerminals); err != nil {
		log.Printf("the panel stopped serving on %s: %v", addr, err)
		log.Fatal(err)
	}
	modules.WaitHistoryFlushed(time.Second)
	log.Printf("netgrip %s stopped", version)
}
