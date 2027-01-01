package modules

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/certs"
	"github.com/gnacho/netgrip/internal/executor"
)

// AccessProbe is the read-only state of the three admin access surfaces:
// the panel itself, the router's web UI (uhttpd) and SSH (dropbear).
type AccessProbe struct {
	Panel  PanelAccess  `json:"panel"`
	Web    WebAccess    `json:"web"`
	SSH    SSHAccess    `json:"ssh"`
	Secure SecureAccess `json:"secure"`
}

// SecureAccess is the answer to "can anyone on this network read the admin
// password while somebody logs in?". Plain lists every web surface still
// answering without TLS; SSH is not part of the question, because dropbear
// encrypts its own transport and has no certificate.
type SecureAccess struct {
	Enabled bool `json:"enabled"`
	// Recommended is the exact layout the switch applies: NetGrip on HTTPS
	// 443 with HTTP 80 redirecting there (no port in the address), and LuCI
	// on HTTPS 4443 with HTTP 8080 redirecting there. Everything ciphered on
	// other ports is secure but not the recommended setup, and the card says
	// which one is on rather than marking the switch for something else.
	Recommended bool `json:"recommended"`
	// Plain is empty when everything that can be reached is encrypted.
	Plain []PlainAccess `json:"plain"`
	// Previous says whether turning the secure switch off can restore an
	// earlier state. A router secured by hand has none, and the card says so
	// instead of inventing ports to go back to.
	Previous bool `json:"previous"`
}

// PlainAccess names one admin web surface still served over plain HTTP.
type PlainAccess struct {
	Service string `json:"service"` // panel | web
	Port    int    `json:"port"`
}

// PanelAccess covers the netgrip web server.
type PanelAccess struct {
	// HTTPPort is the port the panel is configured to serve on. It is the
	// same option /etc/init.d/netgrip reads, and it carries the same
	// default (8090): the card used to report 8080 while the process
	// listened on 8090, because it read an option nothing ever wrote (#912).
	HTTPPort     int    `json:"http_port"`
	HTTPSEnabled bool   `json:"https_enabled"`
	ForceHTTPS   bool   `json:"force_https"`
	SessionTtl   string `json:"session_ttl"` // human string, e.g. "12h0m0s"
	// ServingPort and ServingHTTPS are what the process answering this
	// request is listening on. They need not match the configured pair: the
	// init script reads the port at start, so a new value applies on the
	// next restart, and TLS comes from the -https flag. ServingPort is 0
	// when the process did not report it, and ServingHTTPS is only
	// meaningful next to a non-zero ServingPort.
	ServingPort  int  `json:"serving_port"`
	ServingHTTPS bool `json:"serving_https"`
	// PendingFrom is the previous port while a panel access change waits to
	// be confirmed from the new address. It reverts on its own if the browser
	// never says it got there: a door that can close behind you needs one.
	// Zero means nothing is pending.
	PendingFrom      int    `json:"pending_from,omitempty"`
	PendingFromHTTPS bool   `json:"pending_from_https,omitempty"`
	PendingUntil     string `json:"pending_until,omitempty"`
	// PendingRemaining is the seconds left, which unlike PendingUntil hold
	// when the router sets its clock with the window open. Absent for a
	// change armed by an earlier version.
	PendingRemaining int64 `json:"pending_remaining,omitempty"`
	// PendingID names the pending change, so an old tab cannot confirm a
	// newer one. PendingToPort/PendingToHTTPS is where the panel is headed.
	PendingID      string `json:"pending_id,omitempty"`
	PendingToPort  int    `json:"pending_to_port,omitempty"`
	PendingToHTTPS bool   `json:"pending_to_https,omitempty"`
}

// WebAccess covers uhttpd, which serves the router's web UI.
type WebAccess struct {
	HTTPPort   int  `json:"http_port"`
	HTTPSPort  int  `json:"https_port"`
	ForceHTTPS bool `json:"force_https"`
	Enabled    bool `json:"enabled"`
	// HTTPListening says whether uhttpd really has an HTTP listener. The
	// ports above carry display defaults (80/443), and using those to decide
	// what is in the clear reported a plain access on a router that only
	// listens on HTTPS.
	HTTPListening bool `json:"http_listening"`
	// Installed: la interfaz web del router está instalada. Sin ella los
	// puertos de uhttpd no llevan a ningún panel y la tarjeta no debe
	// ofrecerlos (#638).
	Installed bool `json:"installed"`
}

// SSHAccess covers dropbear.
type SSHAccess struct {
	Enabled bool   `json:"enabled"`
	Port    string `json:"port"`
}

// ProbeAccess reads the current admin access state. The running listener is
// not known here: the server that owns it stamps it on with ProbeAccessServing.
func ProbeAccess() *AccessProbe {
	panel := probePanelAccess()
	if p, ok := PendingPanelChange(); ok {
		panel.PendingFrom = p.FromPort
		panel.PendingFromHTTPS = p.FromHTTPS
		panel.PendingUntil = time.Unix(p.ExpiresUnix, 0).UTC().Format(time.RFC3339)
		if left, ok := p.left(); ok {
			panel.PendingRemaining = int64(math.Ceil(left.Seconds()))
		}
		panel.PendingID = p.ID
		panel.PendingToPort = p.ToPort
		panel.PendingToHTTPS = p.ToHTTPS
	}
	p := &AccessProbe{
		Panel: panel,
		Web:   probeWebAccess(),
		SSH:   probeSSHAccess(),
	}
	fillSecure(p)
	return p
}

// fillSecure derives the secure-access view from the two web surfaces. It is
// computed rather than stored: the switch must describe the router as it is,
// not as somebody configured it once, and a hand-secured router reads as
// enabled without having gone through the switch.
func fillSecure(p *AccessProbe) {
	// Plain is always a list, never nil: Go serializes a nil slice as null,
	// and the card reads .length. A router with everything ciphered used to
	// take the whole access card down with "cannot read properties of null".
	p.Secure = SecureAccess{Plain: []PlainAccess{}, Previous: SecurePreviousExists()}
	panelTLS := p.Panel.HTTPSEnabled
	panelPort := p.Panel.HTTPPort
	if p.Panel.ServingPort > 0 {
		panelTLS = p.Panel.ServingHTTPS
		panelPort = p.Panel.ServingPort
	}
	if !panelTLS && panelPort > 0 {
		p.Secure.Plain = append(p.Secure.Plain, PlainAccess{Service: "panel", Port: panelPort})
	}
	// A uhttpd HTTP listener with redirect_https serves a redirect, not a
	// login form: it is not an access in the clear. Anything else on HTTP is.
	if p.Web.Installed && p.Web.Enabled && p.Web.HTTPListening && p.Web.HTTPPort > 0 && !p.Web.ForceHTTPS {
		p.Secure.Plain = append(p.Secure.Plain, PlainAccess{Service: "web", Port: p.Web.HTTPPort})
	}
	p.Secure.Enabled = len(p.Secure.Plain) == 0
	p.Secure.Recommended = recommendedSecure(p)
}

// recommendedSecure is the layout the switch applies, not merely "nothing is
// in the clear": NetGrip on 443 with TLS (80 redirecting there) and LuCI on
// 4443 with TLS and its HTTP listener on 8080 redirecting. A router ciphered
// on other ports is secure, and the warning stays quiet, but it is not the
// setup the recommended check claims to have applied.
func recommendedSecure(p *AccessProbe) bool {
	panelTLS := p.Panel.HTTPSEnabled
	panelPort := p.Panel.HTTPPort
	if p.Panel.ServingPort > 0 {
		panelTLS = p.Panel.ServingHTTPS
		panelPort = p.Panel.ServingPort
	}
	if !panelTLS || panelPort != securePanelPort {
		return false
	}
	if p.Web.Installed && p.Web.Enabled {
		if p.Web.HTTPSPort != secureWebHTTPSPort || !p.Web.ForceHTTPS {
			return false
		}
		if p.Web.HTTPListening && p.Web.HTTPPort != secureWebHTTPPort {
			return false
		}
	}
	return true
}

// ProbeAccessServing is ProbeAccess with the listener this process actually
// serves on, which the caller knows and UCI does not (#912).
func ProbeAccessServing(port int, https bool) *AccessProbe {
	return WithServing(ProbeAccess(), port, https)
}

// WithServing stamps the running listener onto a probe built without it, so
// the responses to a save say the same thing as a fresh read.
func WithServing(p *AccessProbe, port int, https bool) *AccessProbe {
	if p == nil {
		return p
	}
	p.Panel.ServingPort = port
	p.Panel.ServingHTTPS = https && port > 0
	// The real listener decides what is in the clear. Without this a panel
	// configured for HTTPS but started without it read as secure.
	fillSecure(p)
	return p
}

// panelSessionTTLMinutePath is the UCI option (in minutes) that governs how
// long a panel session token lives. Absent means the default of 12h.
const panelSessionTTLMinutePath = "netgrip.main.session_timeout"

// panelPortPath is the UCI option /etc/init.d/netgrip reads for the listen
// port. Absent means 8090, the same fallback the init script uses. The card
// used to read netgrip.main.http_port, a name nothing writes, so every router
// without the section reported 8080 while the panel served on 8090 (#912).
const panelPortPath = "netgrip.main.port"

// defaultPanelPort matches the init script's fallback.
const defaultPanelPort = 8090

func probePanelAccess() PanelAccess {
	p := PanelAccess{
		HTTPPort:   defaultPanelPort,
		SessionTtl: PanelSessionTTLString(),
	}
	if p.HTTPSEnabled = uciGet("netgrip.main.https") == "1"; p.HTTPSEnabled {
		p.ForceHTTPS = uciGet("netgrip.main.force_https") == "1"
	}
	if v, err := strconv.Atoi(uciGet(panelPortPath)); err == nil && v > 0 && v <= 65535 {
		p.HTTPPort = v
	}
	return p
}

// SetPanelPort moves the panel to another port, keeping the current scheme.
// It only writes the option: the caller captures the previous state, arms the
// pending window and restarts the service afterwards.
//
// Two things are checked before anything is written. The port has to be free
// right now (binding it is the only honest test, and the listener is closed
// immediately), because the process that would report a clash is the one
// being moved.
func SetPanelPort(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if port == currentPanelPort() {
		return nil
	}
	// Binding is the only honest test: the process that would report a clash
	// is the one being moved.
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return fmt.Errorf("port %d is already in use: %w", port, err)
	}
	_ = l.Close()
	return applyNetgripConfig([]executor.Op{
		{Kind: "uci_set", Args: []string{panelPortPath, strconv.Itoa(port)}},
	})
}

func currentPanelPort() int {
	if v, err := strconv.Atoi(uciGet(panelPortPath)); err == nil && v > 0 && v <= 65535 {
		return v
	}
	return defaultPanelPort
}

// PanelState is the complete access state of the panel: the four UCI values a
// door-moving save can touch.
type PanelState struct {
	Port  int
	HTTPS bool
	Cert  string
	Key   string
}

// CurrentPanelState reads the configured access state, the same values the
// init script will pick up on the next start.
func CurrentPanelState() PanelState {
	cert, key := HTTPSCertPaths()
	return PanelState{
		Port:  currentPanelPort(),
		HTTPS: HTTPSEnabled(),
		Cert:  cert,
		Key:   key,
	}
}

// PendingWeb is the uhttpd part of a pending secure-access change.
type PendingWeb struct {
	HTTPPort   int    `json:"http_port"`
	HTTPSPort  int    `json:"https_port"`
	ForceHTTPS bool   `json:"force_https"`
	Cert       string `json:"cert"`
	Key        string `json:"key"`
}

func webStateFromPending(w *PendingWeb) WebState {
	return WebState{HTTPPort: w.HTTPPort, HTTPSPort: w.HTTPSPort, ForceHTTPS: w.ForceHTTPS, Cert: w.Cert, Key: w.Key}
}

func pendingFromWebState(w WebState) *PendingWeb {
	return &PendingWeb{HTTPPort: w.HTTPPort, HTTPSPort: w.HTTPSPort, ForceHTTPS: w.ForceHTTPS, Cert: w.Cert, Key: w.Key}
}

// PanelPending is the full previous+new access state of an unconfirmed
// door-moving change. It is a file rather than process state because the
// process that applies the change is the one that restarts: whoever comes up
// next reads it and turns it into the confirmation prompt.
type PanelPending struct {
	ID        string `json:"id"`
	FromPort  int    `json:"from_port"`
	FromHTTPS bool   `json:"from_https"`
	FromCert  string `json:"from_cert"`
	FromKey   string `json:"from_key"`
	ToPort    int    `json:"to_port"`
	ToHTTPS   bool   `json:"to_https"`
	ToCert    string `json:"to_cert"`
	ToKey     string `json:"to_key"`
	// FromWeb/ToWeb carry uhttpd along when the secure switch moves both
	// doors in one save. A revert that restored only the panel would leave
	// LuCI on a port the old scheme no longer points at.
	FromWeb *PendingWeb `json:"from_web,omitempty"`
	ToWeb   *PendingWeb `json:"to_web,omitempty"`
	// SecureOff marks a switch turn-off: confirming it means the saved
	// previous state is no longer needed and is dropped.
	SecureOff   bool  `json:"secure_off,omitempty"`
	ExpiresUnix int64 `json:"expires_unix"`
	// ExpiresUptime is the same deadline in seconds of uptime, the one clock
	// the process that comes up next shares with this one and NTP does not
	// touch. Only meaningful in the boot of BootID.
	ExpiresUptime float64 `json:"expires_uptime,omitempty"`
	// BootID is the kernel boot the change was armed in. On service restart
	// the next process sees the same id and leaves the window alone; a real
	// reboot has a different one, which is what tells the two apart.
	BootID string `json:"boot_id,omitempty"`
}

// panelPendingPath lives under /etc/netgrip (persistent) rather than /tmp, so
// a reboot does not silently discard the marker while the new state stays. A
// var so tests can point it at a temporary directory.
var panelPendingPath = "/etc/netgrip/panel-pending"

// bootIDPath and uptimePath tell a real reboot apart from the service restart
// that applies the change. Both are vars so the boot test is hermetic.
var (
	bootIDPath = "/proc/sys/kernel/random/boot_id"
	uptimePath = "/proc/uptime"
)

// readBootID is the current kernel boot, empty when the platform has no id.
func readBootID() string {
	b, err := os.ReadFile(bootIDPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// systemUptime is the fallback when no boot id exists: a marker armed minutes
// before a reboot cannot be confused with one armed on a long-running router.
func systemUptime() (time.Duration, error) {
	b, err := os.ReadFile(uptimePath)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, fmt.Errorf("empty uptime")
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(secs * float64(time.Second)), nil
}

// panelConfirmTimeout matches the 30 s rollback window used by config changes
// (and by LuCI's own uci.apply()), so a panel access change is confirmed with
// the same countdown as everything else.
const panelConfirmTimeout = 30 * time.Second

// valid reports whether the record is complete enough to act on. A malformed
// or expired record is ignored (and removed) rather than trusted.
func (p *PanelPending) valid() bool {
	return p.ID != "" && p.FromPort > 0 && p.FromPort <= 65535 &&
		p.ToPort > 0 && p.ToPort <= 65535
}

// left is the time to the deadline by the uptime, false when the record does
// not have one that can be compared with the current boot.
func (p *PanelPending) left() (time.Duration, bool) {
	if p.ExpiresUptime == 0 || p.BootID == "" || p.BootID != readBootID() {
		return 0, false
	}
	up, err := systemUptime()
	if err != nil {
		return 0, false
	}
	return time.Duration(p.ExpiresUptime*float64(time.Second)) - up, true
}

func newPanelPendingID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand is not meant to fail; a time-based fallback keeps the
		// id unique enough for the window either way.
		return hex.EncodeToString([]byte(strconv.FormatInt(time.Now().UnixNano(), 16)))[:12]
	}
	return hex.EncodeToString(b)
}

func writePanelPending(p *PanelPending) error {
	if err := os.MkdirAll(filepath.Dir(panelPendingPath), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return os.WriteFile(panelPendingPath, b, 0o600)
}

// readPanelPendingRaw reads and validates the record without judging its
// deadline. Keep, revert and the boot handler use it: the watchdog and the
// browser race at the deadline, and removing an expired marker here would let
// the page cancel the revert the watchdog is about to run.
func readPanelPendingRaw() (*PanelPending, bool) {
	raw, err := os.ReadFile(panelPendingPath)
	if err != nil {
		return nil, false
	}
	var p PanelPending
	if err := json.Unmarshal(raw, &p); err != nil {
		// Unparseable is not a change anybody can act on: no id to match.
		_ = os.Remove(panelPendingPath)
		return nil, false
	}
	if !p.valid() {
		_ = os.Remove(panelPendingPath)
		return nil, false
	}
	return &p, true
}

// readPanelPending is the view for the card: a record past its deadline is no
// longer pending, but the file stays for the watchdog to revert.
func readPanelPending() (*PanelPending, bool) {
	p, ok := readPanelPendingRaw()
	if !ok {
		return nil, false
	}
	if left, ok := p.left(); ok {
		return p, left > 0
	}
	return p, time.Now().Unix() <= p.ExpiresUnix
}

func removePanelPending() error {
	if err := os.Remove(panelPendingPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PendingPanelChange reports the unconfirmed access change, if one is waiting.
func PendingPanelChange() (*PanelPending, bool) {
	return readPanelPending()
}

// ArmPanelPending records a pending door-moving change and arms the watchdog
// that reverts it if nobody confirms. It captures the full previous and new
// state so a revert can restore port, scheme AND certificate paths together.
func ArmPanelPending(from, to PanelState) (string, error) {
	return ArmPanelPendingWithWeb(from, to, nil, nil, false)
}

// ArmPanelPendingWithWeb arms a window that also carries uhttpd, for the
// secure switch: the same confirmation covers both doors, and a revert puts
// both back where they were.
func ArmPanelPendingWithWeb(from, to PanelState, fromWeb, toWeb *WebState, secureOff bool) (string, error) {
	p := &PanelPending{
		ID:          newPanelPendingID(),
		FromPort:    from.Port,
		FromHTTPS:   from.HTTPS,
		FromCert:    from.Cert,
		FromKey:     from.Key,
		ToPort:      to.Port,
		ToHTTPS:     to.HTTPS,
		ToCert:      to.Cert,
		ToKey:       to.Key,
		SecureOff:   secureOff,
		ExpiresUnix: time.Now().Add(panelConfirmTimeout).Unix(),
		BootID:      readBootID(),
	}
	if up, err := systemUptime(); err == nil {
		p.ExpiresUptime = (up + panelConfirmTimeout).Seconds()
	}
	if fromWeb != nil {
		p.FromWeb = pendingFromWebState(*fromWeb)
	}
	if toWeb != nil {
		p.ToWeb = pendingFromWebState(*toWeb)
	}
	if err := writePanelPending(p); err != nil {
		return "", err
	}
	armPanelWatchdog(p)
	return p.ID, nil
}

// KeepPanelChange confirms the change by id: the marker goes away, so the
// watchdog finds nothing to revert. An id that does not match the pending
// record is refused, so an old tab cannot confirm a newer change.
func KeepPanelChange(id string) error {
	p, ok := readPanelPendingRaw()
	if !ok {
		return fmt.Errorf("no pending panel change")
	}
	if p.ID != id {
		return fmt.Errorf("pending panel change id mismatch")
	}
	// Turning the secure switch off and confirming it means the saved
	// previous state has been restored on purpose: nothing left to go back to.
	if p.SecureOff {
		if err := ClearSecurePrevious(); err != nil {
			log.Printf("secure access: could not drop the saved previous state: %v", err)
		}
	}
	return removePanelPending()
}

// RevertPanelChange puts the panel back on the address an unconfirmed change
// came from, scheme and certificate paths included. The watchdog runs the
// same restore in shell: once the panel sits somewhere nobody reaches, nothing
// in this process can be asked for help.
func RevertPanelChange(id string) error {
	p, ok := readPanelPendingRaw()
	if !ok {
		return fmt.Errorf("no pending panel change")
	}
	if p.ID != id {
		return fmt.Errorf("pending panel change id mismatch")
	}
	if err := executor.Apply(revertPanelOps(p), nil); err != nil {
		return err
	}
	if p.FromWeb != nil {
		if err := executor.Apply(webStateOps(webStateFromPending(p.FromWeb)), nil); err != nil {
			return err
		}
	}
	_ = removePanelPending()
	go func() {
		time.Sleep(700 * time.Millisecond)
		if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"netgrip", "restart"}}); err != nil {
			log.Printf("panel access: revert restart failed: %v", err)
		}
		if p.FromWeb != nil {
			if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}}); err != nil {
				log.Printf("secure access: uhttpd revert restart failed: %v", err)
			}
		}
	}()
	return nil
}

// RestorePanelState writes a full access state (port, scheme and certificate
// pair) in one commit. It is used when the window cannot be armed: the change
// must not land without the failback that window provides.
//
// The netgrip.main section is ensured first. The secure switch can be the
// first write on a router that only ever ran the wizard, where
// `uci set netgrip.main.port=443` fails with "Invalid argument" because the
// section does not exist yet (#1261). applyNetgripConfig does the same ensure,
// but this path writes through the executor directly and skipped it.
func RestorePanelState(s PanelState) error {
	if err := ensureNetgripPackage(); err != nil {
		return err
	}
	return executor.Apply(panelStateOps(s), nil)
}

// panelStateOps is the restore plan shared by keep/revert and by the abort
// path. Split out so the plan is testable without a uci binary.
func panelStateOps(s PanelState) []executor.Op {
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{panelPortPath, strconv.Itoa(s.Port)}},
		{Kind: "uci_set", Args: []string{"netgrip.main.https", boolOption(s.HTTPS)}},
	}
	for _, opt := range []struct{ key, value string }{
		{"netgrip.main.https_cert", s.Cert},
		{"netgrip.main.https_key", s.Key},
	} {
		if opt.value == "" {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{opt.key}})
		} else {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{opt.key, opt.value}})
		}
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"netgrip"}})
	return ops
}

// revertPanelOps restores port, https flag AND https_cert/https_key in one
// commit, so a failed certificate swap cannot leave the previous scheme
// pointing at the new pair.
func revertPanelOps(p *PanelPending) []executor.Op {
	return panelStateOps(PanelState{Port: p.FromPort, HTTPS: p.FromHTTPS, Cert: p.FromCert, Key: p.FromKey})
}

// armPanelWatchdog launches a detached shell that reverts the change if the
// new listener never comes up (about 15 s) or nobody confirms before the
// deadline (panelConfirmTimeout, 30 s). A var so tests can swap it for a
// no-op; nothing changes it at runtime.
var armPanelWatchdog = func(p *PanelPending) {
	// Deliberately no deadline: this is a detached watcher that sleeps until
	// the confirm window closes, so a CommandContext would kill it (#1046).
	cmd := exec.Command("sh", "-c", panelWatchdogScript(p))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Printf("panel access: could not arm the revert watchdog: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

// shellQuote single-quotes a value for embedding in a shell script.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// panelWatchdogScript builds the detached revert script. Values are embedded
// (as before) rather than parsed from the marker, so it does not depend on jq
// or any tool OpenWrt may lack. The id check is what stops a watchdog left
// over from an earlier change from reverting a newer one: only the marker with
// this id counts.
func panelWatchdogScript(p *PanelPending) string {
	marker := shellQuote(panelPendingPath)
	id := shellQuote(p.ID)
	fromHTTPS := "0"
	if p.FromHTTPS {
		fromHTTPS = "1"
	}
	var restore strings.Builder
	fmt.Fprintf(&restore, "uci set netgrip.main.port=\"%d\"\n", p.FromPort)
	fmt.Fprintf(&restore, "uci set netgrip.main.https=\"%s\"\n", fromHTTPS)
	writeCertOps(&restore, "netgrip.main.https_cert", p.FromCert)
	writeCertOps(&restore, "netgrip.main.https_key", p.FromKey)
	restore.WriteString("uci commit netgrip\n")
	if p.FromWeb != nil {
		w := webStateFromPending(p.FromWeb)
		writeListenOp(&restore, "uhttpd.main.listen_http", w.HTTPPort)
		writeListenOp(&restore, "uhttpd.main.listen_https", w.HTTPSPort)
		fmt.Fprintf(&restore, "uci set uhttpd.main.redirect_https=%s\n", shellQuote(boolOption(w.ForceHTTPS)))
		writeCertOps(&restore, "uhttpd.main.cert", w.Cert)
		writeCertOps(&restore, "uhttpd.main.key", w.Key)
		restore.WriteString("uci commit uhttpd\n")
	}
	restore.WriteString("rm -f \"$marker\"\n")
	restore.WriteString("/etc/init.d/netgrip restart\n")
	if p.FromWeb != nil {
		restore.WriteString("/etc/init.d/uhttpd restart\n")
	}
	// A TCP/listen check via netstat is the fallback and is enough. If wget
	// exists, an HTTPS probe with --no-check-certificate confirms the new
	// listener actually serves TLS and not just a raw TCP port.
	probe := fmt.Sprintf(`netstat -ltn 2>/dev/null | grep -q ":%d "`, p.ToPort)
	if p.ToHTTPS {
		probe = fmt.Sprintf(
			`{ command -v wget >/dev/null 2>&1 && wget -q -O /dev/null --no-check-certificate -T 3 "https://127.0.0.1:%d/" 2>/dev/null; } || { %s; }`,
			p.ToPort, probe,
		)
	}
	return fmt.Sprintf(`marker=%s
id=%s
restore() {
%s}
up=0
i=0
while [ $i -lt 30 ]; do
  grep -q "\"id\":\"$id\"" "$marker" 2>/dev/null || exit 0
  if [ "$up" = "0" ]; then
    if ( %s ); then up=1; fi
    if [ $i -ge 14 ] && [ "$up" = "0" ]; then
      restore
      exit 0
    fi
  fi
  sleep 1
  i=$((i+1))
done
grep -q "\"id\":\"$id\"" "$marker" 2>/dev/null || exit 0
restore`,
		marker, id, restore.String(), probe,
	)
}

// writeCertOps writes one uci set or delete line for a path option. Empty
// means the option was not configured, so the honest restore deletes it.
func writeCertOps(b *strings.Builder, key, value string) {
	if value == "" {
		fmt.Fprintf(b, "uci delete %s 2>/dev/null\n", key)
		return
	}
	fmt.Fprintf(b, "uci set %s=%s\n", key, shellQuote(value))
}

func writeListenOp(b *strings.Builder, key string, port int) {
	if port <= 0 || port > 65535 {
		fmt.Fprintf(b, "uci set %s=%s\n", key, shellQuote(""))
		return
	}
	fmt.Fprintf(b, "uci set %s=%s\n", key, shellQuote(fmt.Sprintf("0.0.0.0:%d [::]:%d", port, port)))
}

// ResolvePanelPendingOnBoot handles a pending panel change across a reboot.
// A reboot is explicit confirmation: somebody is coming back to a router that
// just rebooted, so the change is kept rather than left to a marker that
// would silently vanish in /tmp. It must not fire on the service restart that
// applies the change, which runs this same code with the same boot id.
// Returns true when a marker was cleared.
func ResolvePanelPendingOnBoot() bool {
	p, ok := readPanelPendingRaw()
	if !ok {
		return false
	}
	rebooted := false
	if current := readBootID(); p.BootID != "" && current != "" {
		rebooted = p.BootID != current
	} else if up, err := systemUptime(); err == nil {
		// No boot ids available: a router that just came up has a short
		// uptime, while a service restart leaves the boot age untouched.
		rebooted = up < 3*time.Minute
	}
	if !rebooted {
		return false
	}
	log.Printf("panel access: pending change %s kept: the router rebooted during the confirmation window", p.ID)
	return removePanelPending() == nil
}

// PanelSessionTTLMinutes returns the configured panel session timeout in
// minutes, or 720 (12h) when unset or invalid.
func PanelSessionTTLMinutes() int {
	if v, err := strconv.Atoi(uciGet(panelSessionTTLMinutePath)); err == nil && v > 0 {
		return v
	}
	return 12 * 60
}

// PanelSessionTTLString returns a human-readable session TTL, e.g. "12h0m0s".
func PanelSessionTTLString() string {
	return (time.Duration(PanelSessionTTLMinutes()) * time.Minute).String()
}

// SetPanelSessionTTL persists the panel session timeout (minutes).
// It only affects tokens issued afterwards; existing tokens keep their
// original expiry.
func SetPanelSessionTTL(minutes int) error {
	if minutes <= 0 {
		return fmt.Errorf("session timeout must be > 0 minutes")
	}
	return applyNetgripConfig([]executor.Op{
		{Kind: "uci_set", Args: []string{panelSessionTTLMinutePath, strconv.Itoa(minutes)}},
	})
}

func probeWebAccess() WebAccess {
	l := WebAccess{
		Enabled:   executor.ServiceEnabled("uhttpd"),
		Installed: webUIInstalled(),
	}
	httpListen := uciGet("uhttpd.main.listen_http")
	l.HTTPListening = parseListenPort(httpListen) > 0
	l.HTTPPort = parseListenPort(httpListen)
	if l.HTTPPort == 0 {
		l.HTTPPort = 80
	}
	l.HTTPSPort = parseListenPort(uciGet("uhttpd.main.listen_https"))
	if l.HTTPSPort == 0 {
		l.HTTPSPort = 443
	}
	l.ForceHTTPS = uciGet("uhttpd.main.redirect_https") == "1"
	return l
}

// webUIInstalled reports whether the router's web UI is present: the
// package is the reliable signal (a build can ship uhttpd without a UI).
func webUIInstalled() bool {
	if pkgInstalled("luci-base") {
		return true
	}
	if _, err := os.Stat("/www/luci-static"); err == nil { // stock web UI assets
		return true
	}
	return false
}

func probeSSHAccess() SSHAccess {
	return SSHAccess{
		Enabled: executor.ServiceEnabled("dropbear"),
		Port:    uciGet("dropbear.main.Port"),
	}
}

// parseListenPort extracts the port from a uhttpd listen_* value such as
// "0.0.0.0:80 [::]:80". Returns 0 when not parseable.
func parseListenPort(v string) int {
	for _, token := range strings.Fields(v) {
		idx := strings.LastIndex(token, ":")
		if idx < 0 {
			continue
		}
		if port, err := strconv.Atoi(token[idx+1:]); err == nil {
			return port
		}
	}
	return 0
}

// SetWebAccess applies uhttpd HTTP/HTTPS ports and redirect_https.
func SetWebAccess(cfg WebAccess) (_ *AccessProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !executor.ServiceEnabled("uhttpd") {
		if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "enable"}}); err != nil {
			return ProbeAccess(), false, fmt.Errorf("uhttpd service missing: %w", err)
		}
	}
	snap, err := executor.Snapshot("uhttpd")
	if err != nil {
		return ProbeAccess(), false, fmt.Errorf("snapshot uhttpd: %w", err)
	}
	rollback := func() {
		undo.restore("uhttpd", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}})
	}

	if err := executor.Apply(webOps(cfg), nil); err != nil {
		rollback()
		return ProbeAccess(), true, err
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}})

	if !webHealth(cfg) {
		rollback()
		return ProbeAccess(), true, fmt.Errorf("uhttpd healthcheck failed, rolled back")
	}
	return ProbeAccess(), false, nil
}

func webOps(cfg WebAccess) []executor.Op {
	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	if cfg.HTTPPort > 0 && cfg.HTTPPort <= 65535 {
		set("uhttpd.main.listen_http", fmt.Sprintf("0.0.0.0:%d [::]:%d", cfg.HTTPPort, cfg.HTTPPort))
	} else {
		set("uhttpd.main.listen_http", "")
	}
	if cfg.HTTPSPort > 0 && cfg.HTTPSPort <= 65535 {
		set("uhttpd.main.listen_https", fmt.Sprintf("0.0.0.0:%d [::]:%d", cfg.HTTPSPort, cfg.HTTPSPort))
	} else {
		set("uhttpd.main.listen_https", "")
	}
	redirect := "0"
	if cfg.ForceHTTPS {
		redirect = "1"
	}
	set("uhttpd.main.redirect_https", redirect)
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"uhttpd"}})
	return ops
}

func webHealth(cfg WebAccess) bool {
	// The question is whether uhttpd came back after the restart, not
	// whether its certificate is trustworthy. Routers ship a self-signed
	// one - CN=OpenWrt, no IP SAN - so a verifying client fails the
	// handshake against loopback every time, and turning "force HTTPS" on
	// could never succeed: the check rolled back a change that had worked.
	// Skipping verification is safe here in a way it would not be anywhere
	// else: the request never leaves the box.
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	}
	scheme := "http"
	port := cfg.HTTPPort
	if cfg.ForceHTTPS {
		scheme = "https"
		port = cfg.HTTPSPort
		if port <= 0 {
			port = 443
		}
	} else if port <= 0 {
		port = 80
	}
	url := fmt.Sprintf("%s://127.0.0.1:%d/", scheme, port)
	for i := 0; i < 10; i++ {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// Secure access ports: the panel takes the standard HTTP and TLS ports (80
// redirects to 443) and the router web UI moves both listeners aside.
const (
	securePanelPort    = 443
	secureWebHTTPPort  = 8080
	secureWebHTTPSPort = 4443
)

// WebState is the complete uhttpd access state a door-moving save can touch:
// the two listeners, the redirect and the certificate pair. Zero means the
// listener is not configured, which is different from the display defaults.
type WebState struct {
	HTTPPort   int    `json:"http_port"`
	HTTPSPort  int    `json:"https_port"`
	ForceHTTPS bool   `json:"force_https"`
	Cert       string `json:"cert"`
	Key        string `json:"key"`
}

// CurrentWebState reads uhttpd's configuration as it is, without the display
// fallbacks probeWebAccess applies for the read view.
func CurrentWebState() WebState {
	cert, key := RouterCertPaths()
	return WebState{
		HTTPPort:   parseListenPort(uciGet("uhttpd.main.listen_http")),
		HTTPSPort:  parseListenPort(uciGet("uhttpd.main.listen_https")),
		ForceHTTPS: uciGet("uhttpd.main.redirect_https") == "1",
		Cert:       cert,
		Key:        key,
	}
}

// hardenedWebState is what "secure access" asks of LuCI: HTTPS on 4443 and
// any HTTP listener moved to 8080 and turned into a redirect, because port 80
// belongs to the panel's redirect. It never opens a port uhttpd was not
// already listening on, and never touches a plain listener somebody else
// owns.
func HardenedWebState(web WebState) WebState {
	next := web
	next.HTTPSPort = secureWebHTTPSPort
	if web.HTTPPort > 0 {
		next.HTTPPort = secureWebHTTPPort
	}
	next.ForceHTTPS = true
	return next
}

// webStateOps is the full restore/apply plan for uhttpd.
func webStateOps(s WebState) []executor.Op {
	listen := func(key string, port int) executor.Op {
		if port > 0 && port <= 65535 {
			return executor.Op{Kind: "uci_set", Args: []string{key, fmt.Sprintf("0.0.0.0:%d [::]:%d", port, port)}}
		}
		return executor.Op{Kind: "uci_set", Args: []string{key, ""}}
	}
	ops := []executor.Op{
		listen("uhttpd.main.listen_http", s.HTTPPort),
		listen("uhttpd.main.listen_https", s.HTTPSPort),
		{Kind: "uci_set", Args: []string{"uhttpd.main.redirect_https", boolOption(s.ForceHTTPS)}},
	}
	for _, opt := range []struct{ key, value string }{
		{"uhttpd.main.cert", s.Cert},
		{"uhttpd.main.key", s.Key},
	} {
		if opt.value == "" {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{opt.key}})
		} else {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{opt.key, opt.value}})
		}
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"uhttpd"}})
	return ops
}

// WebStateScript is the shell form of a uhttpd state, used when the restore
// has to run after this process is gone.
func WebStateScript(s WebState) string {
	var b strings.Builder
	writeListenOp(&b, "uhttpd.main.listen_http", s.HTTPPort)
	writeListenOp(&b, "uhttpd.main.listen_https", s.HTTPSPort)
	fmt.Fprintf(&b, "uci set uhttpd.main.redirect_https=%s\n", shellQuote(boolOption(s.ForceHTTPS)))
	writeCertOps(&b, "uhttpd.main.cert", s.Cert)
	writeCertOps(&b, "uhttpd.main.key", s.Key)
	b.WriteString("uci commit uhttpd\n")
	return b.String()
}

// RestoreWebAfterPanelStop applies uhttpd's previous state after stopping the
// panel. LuCI may be going back to 443, which the running panel still holds:
// uhttpd cannot bind it until netgrip lets go, and the request that asked for
// the change cannot wait for the process serving it to stop. The pending
// window is already armed, so a script that fails to bring the panel back is
// reverted by the watchdog.
func RestoreWebAfterPanelStop(w WebState) {
	script := fmt.Sprintf(`sleep 1
/etc/init.d/netgrip stop
%s/etc/init.d/uhttpd restart
/etc/init.d/netgrip start`, WebStateScript(w))
	// Deliberately no deadline: this script sleeps, stops and starts the
	// panel, so a CommandContext would kill it mid-restart (#1046).
	cmd := exec.Command("sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Printf("secure access: could not restore uhttpd after stopping the panel: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func webStateHealth(s WebState) bool {
	return webHealth(WebAccess{
		HTTPPort:   s.HTTPPort,
		HTTPSPort:  s.HTTPSPort,
		ForceHTTPS: s.ForceHTTPS,
	})
}

// ApplyWebState writes a complete uhttpd state, restarts it and checks the
// listener answers. On failure it restores the previous configuration and
// restarts again, so a half-applied move never stays on disk.
func ApplyWebState(s WebState) (err error) {
	var undo undoLog
	defer undo.report(nil, &err)
	snap, err := executor.Snapshot("uhttpd")
	if err != nil {
		return fmt.Errorf("snapshot uhttpd: %w", err)
	}
	restore := func() {
		undo.restore("uhttpd", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}})
	}
	if err := executor.Apply(webStateOps(s), nil); err != nil {
		restore()
		return err
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"uhttpd", "restart"}})
	if !webStateHealth(s) {
		restore()
		return fmt.Errorf("uhttpd healthcheck failed, rolled back")
	}
	return nil
}

// luciCertPath is where a replacement pair for uhttpd is generated. uhttpd's
// own /etc/uhttpd.crt is never overwritten: it is not ours, and a router
// whose pair expired still needs to keep it for whatever else serves it.
var (
	luciCertPath = sslDir + "/luci-cert.pem"
	luciKeyPath  = sslDir + "/luci-key.pem"
)

// resolveWebCert returns a pair uhttpd can serve. The router's own pair is
// preferred when it is usable; otherwise a self-signed pair is generated with
// this machine's addresses. An expired uhttpd certificate (the one the field
// incident had) counts as unusable here, which is the point: turning secure
// access on must not promise TLS and then serve something the browser
// rejects.
func resolveWebCert() (string, string, error) {
	cert, key := RouterCertPaths()
	if certs.Usable(cert, key, time.Now()) == nil {
		return cert, key, nil
	}
	if certs.Usable(luciCertPath, luciKeyPath, time.Now()) == nil {
		return luciCertPath, luciKeyPath, nil
	}
	if err := os.MkdirAll(sslDir, 0o700); err != nil {
		return "", "", fmt.Errorf("mkdir ssl: %w", err)
	}
	hostname, _ := os.Hostname()
	certPEM, keyPEM, err := buildSelfSigned(hostname, localAddresses(), time.Now())
	if err != nil {
		return "", "", err
	}
	if err := writeSelfSigned(luciCertPath, luciKeyPath, certPEM, keyPEM); err != nil {
		return "", "", err
	}
	if err := certs.Usable(luciCertPath, luciKeyPath, time.Now()); err != nil {
		return "", "", fmt.Errorf("the generated uhttpd certificate is not usable: %w", err)
	}
	return luciCertPath, luciKeyPath, nil
}

// SecurePrevious is the access state before the secure switch was turned on,
// kept so turning it off restores the ports and schemes it found. It lives
// under /etc/netgrip: a reboot must not lose the way back.
type SecurePrevious struct {
	Panel     PanelState `json:"panel"`
	Web       WebState   `json:"web"`
	WebActive bool       `json:"web_active"`
}

var securePreviousPath = "/etc/netgrip/secure-previous"

// SecurePreviousExists says whether switching secure access off can restore
// a state. A router secured by hand has no record, and the card must not
// pretend otherwise.
func SecurePreviousExists() bool {
	_, err := os.Stat(securePreviousPath)
	return err == nil
}

func SaveSecurePrevious(p PanelState, w WebState, webActive bool) error {
	if err := os.MkdirAll(filepath.Dir(securePreviousPath), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(SecurePrevious{Panel: p, Web: w, WebActive: webActive})
	if err != nil {
		return err
	}
	return os.WriteFile(securePreviousPath, b, 0o600)
}

func LoadSecurePrevious() (*SecurePrevious, error) {
	raw, err := os.ReadFile(securePreviousPath)
	if err != nil {
		return nil, err
	}
	var p SecurePrevious
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Panel.Port <= 0 || p.Panel.Port > 65535 {
		return nil, fmt.Errorf("saved secure state is not usable")
	}
	return &p, nil
}

func ClearSecurePrevious() error {
	if err := os.Remove(securePreviousPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ResolvePanelCert picks and vets the panel's own pair, generating it when it
// cannot be served. Exported for the secure switch, which must know the exact
// paths before it decides whether the panel is really moving.
func ResolvePanelCert() (string, string, error) {
	return resolveSource(CertSourcePanel)
}

// ResolveWebCert is the pair uhttpd will serve: the router's when usable, a
// generated one otherwise.
func ResolveWebCert() (string, string, error) {
	return resolveWebCert()
}

// WebActive says whether uhttpd is installed AND running, which is the only
// case where the secure switch promises anything about LuCI.
func WebActive() bool {
	return webUIInstalled() && executor.ServiceEnabled("uhttpd")
}

// SetSSHAccess applies dropbear enable + port.
func SetSSHAccess(cfg SSHAccess) (_ *AccessProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	snap, err := executor.Snapshot("dropbear")
	if err != nil {
		return ProbeAccess(), false, fmt.Errorf("snapshot dropbear: %w", err)
	}
	rollback := func() {
		undo.restore("dropbear", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dropbear", "restart"}})
	}

	if err := executor.Apply(sshOps(cfg), nil); err != nil {
		rollback()
		return ProbeAccess(), true, err
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dropbear", "restart"}})

	probe := ProbeAccess()
	if !sshHealthy(cfg) {
		rollback()
		return ProbeAccess(), true, fmt.Errorf("dropbear healthcheck failed, rolled back")
	}
	return probe, false, nil
}

func sshOps(cfg SSHAccess) []executor.Op {
	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	if cfg.Enabled {
		set("dropbear.main.enable", "1")
	} else {
		set("dropbear.main.enable", "0")
	}
	if cfg.Port != "" {
		set("dropbear.main.Port", strconv.Itoa(sshPortOrDefault(cfg.Port)))
	}
	if cfg.Enabled {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"dropbear", "enable"}})
	} else {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"dropbear", "disable"}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dropbear"}},
		executor.Op{Kind: "initd", Args: []string{"dropbear", "restart"}},
	)
	return ops
}

// sshHealthy decides whether the change that was just applied took effect.
//
// Both directions are a question about the port, and they are opposite
// questions: enabling worked when something is listening, disabling worked
// when nothing is. Asking "is dropbear running" first - before the two cases
// were separated - meant disabling SSH could never succeed, because a
// stopped service is exactly what was asked for, so the check failed and
// rolled the change straight back. That guard belongs only to the enabled
// case.
//
// The state is polled rather than sampled once: dropbear needs a moment
// after the restart either to bind the port or to let go of it.
func sshHealthy(cfg SSHAccess) bool {
	port := sshPortOrDefault(cfg.Port)
	for i := 0; i < 10; i++ {
		if listeningOnPort(port) == cfg.Enabled {
			return sshHealthyFor(cfg.Enabled, cfg.Enabled, executor.ServiceRunning("dropbear"))
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false
}

// sshHealthyFor is the decision itself, separated from how the observations
// are made so that it can be read and tested without a router.
func sshHealthyFor(wantEnabled, listening, running bool) bool {
	if !wantEnabled {
		// Nothing listening is the whole of success here. dropbear not
		// running is the point, not a failure.
		return !listening
	}
	return listening && running
}

// sshPortOrDefault is dropbear's port, falling back to 22 when the value is
// missing or not a port.
func sshPortOrDefault(v string) int {
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		return 22
	}
	return port
}

// listeningOnPort reports whether anything holds a listening socket on the
// port, on any address.
//
// Dialling 127.0.0.1 answers a different question. dropbear bound to one
// interface - `option Interface 'lan'`, which is how you keep SSH off the
// WAN - never listens on loopback, so the dial is refused and a perfectly
// healthy daemon looks dead. The healthcheck then rolls back a change that
// was fine, and says SSH is broken when it is not.
//
// Reading /proc is also cheaper than a dial with a timeout, on a path that
// runs while the user waits for a save to come back.
func listeningOnPort(port int) bool {
	for _, p := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if hasListenerOnPort(string(b), port) {
			return true
		}
	}
	return false
}

// hasListenerOnPort parses one /proc/net/tcp table: the local address column
// is HEX_ADDRESS:HEX_PORT and state 0A is TCP_LISTEN. Split out so the
// parsing is testable against captured router output.
func hasListenerOnPort(table string, port int) bool {
	lines := strings.Split(table, "\n")
	if len(lines) < 2 {
		return false
	}
	for _, line := range lines[1:] { // the first line is the header
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" {
			continue
		}
		colon := strings.LastIndex(f[1], ":")
		if colon < 0 {
			continue
		}
		p, err := strconv.ParseInt(f[1][colon+1:], 16, 32)
		if err == nil && int(p) == port {
			return true
		}
	}
	return false
}

const sslDir = "/etc/netgrip/ssl"

// Variables rather than constants so tests can point them at a temporary
// directory; nothing changes them at runtime.
var (
	certPath = sslDir + "/cert.pem"
	keyPath  = sslDir + "/key.pem"

	// uhttpd's pair, the one the router's web UI serves. Only the fallback: the paths come
	// from uhttpd's own configuration, see RouterCertPaths.
	routerCertPath = "/etc/uhttpd.crt"
	routerKeyPath  = "/etc/uhttpd.key"
)

func fileReadable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// RouterCertPaths is uhttpd's pair, read from uhttpd's own configuration.
//
// The conventional /etc/uhttpd.crt is only the default value of a UCI option,
// and a firmware that moves it would otherwise hide "the router's
// certificate" from the selector on a router that plainly has one, and
// mislabel what is being served.
//
// A variable so tests can pin the pair: reading uci first means a test that
// only overrides the fallback paths below passes on a development machine,
// where there is no uci, and quietly tests nothing on a router.
var RouterCertPaths = func() (string, string) {
	cert, key := uciGet("uhttpd.main.cert"), uciGet("uhttpd.main.key")
	if cert == "" || key == "" {
		return routerCertPath, routerKeyPath
	}
	return cert, key
}

// PanelCertPaths is the pair the panel generates for itself. Exported so the
// listener names the same two files this package writes, rather than keeping
// its own copy of the paths that would drift the first time either moved.
func PanelCertPaths() (string, string) { return certPath, keyPath }

// certServable says whether a pair could actually be served, which is the
// same question the listener asks at startup. This is what decides what to
// REPORT, so it has to agree with what the process would really do, or the
// card names one pair while another is on the wire.
func certServable(certFile, keyFile string) bool {
	if !fileReadable(certFile) || !fileReadable(keyFile) {
		return false
	}
	_, err := certs.LoadPair(certFile, keyFile)
	return err == nil
}

// HasRouterCert says whether uhttpd's pair is there to be CHOSEN, which is a
// stricter question than whether it could be served: the selector must only
// offer what saving will accept.
//
// Offering on "it loads" while EnableHTTPS gated on "it is usable" left the
// option on screen - preselected, on a router with no pair of its own - and
// Save answering 500, with nothing the card could do about it. uhttpd's
// certificate is not ours to regenerate, so the honest move is not to offer
// it.
func HasRouterCert() bool {
	cert, key := RouterCertPaths()
	return certs.Usable(cert, key, time.Now()) == nil
}

// CertSource says which pair would be used: the configured one if there is
// one and, failing that, the one startup would arrive at by elimination.
//
// Without this the selector showed "the panel's own" whenever the
// configuration was empty, even on a router where no such pair existed and
// the router's was being served. A selector naming something other than what
// is there is worse than no selector: it invites saving in the belief that
// nothing changes.
func CertSource() string {
	routerCert, _ := RouterCertPaths()
	switch c, _ := HTTPSCertPaths(); c {
	case "":
		// Unconfigured: fall through to the boot order below.
	case routerCert:
		return CertSourceRouter
	case certPath:
		return CertSourcePanel
	default:
		// A pair somebody configured by hand. Saying "the panel's own"
		// here was not merely a wrong label: the card sent that back on
		// the next Save, which rewrote the paths and threw the
		// configuration away without anyone asking for it.
		return CertSourceCustom
	}
	// Unconfigured: the same order startup follows.
	if certServable(certPath, keyPath) {
		return CertSourcePanel
	}
	if certServable(routerCert, routerCertKey()) {
		return CertSourceRouter
	}
	// Neither exists yet: the panel's own is the one that would be made.
	return CertSourcePanel
}

func routerCertKey() string {
	_, key := RouterCertPaths()
	return key
}

// HasSelfSignedCert says whether the panel's own pair is there AND could be
// served. Two os.Stat calls were not enough: a pair that exists but cannot
// serve made the card report a certificate the listener would skip over.
func HasSelfSignedCert() bool {
	return certServable(certPath, keyPath)
}

func GenerateSelfSignedCert() error {
	if err := os.MkdirAll(sslDir, 0700); err != nil {
		return fmt.Errorf("mkdir ssl: %w", err)
	}
	hostname, _ := os.Hostname()
	certPEM, keyPEM, err := buildSelfSigned(hostname, localAddresses(), time.Now())
	if err != nil {
		return err
	}
	return writeSelfSigned(certPath, keyPath, certPEM, keyPEM)
}

// HTTPSCertPaths is the pair the panel is configured to serve. A variable so
// tests can pin it without a uci binary.
var HTTPSCertPaths = func() (string, string) {
	return uciGet("netgrip.main.https_cert"), uciGet("netgrip.main.https_key")
}

// DisableHTTPS puts the panel back on HTTP. It does not delete the
// certificate: turning TLS on again need not regenerate it, and a pair
// generated by hand or supplied by the user is not ours to throw away.
func DisableHTTPS() error {
	if !uciSectionExists("netgrip.main") {
		return nil // never turned on: nothing to turn off
	}
	return applyNetgripConfig([]executor.Op{
		{Kind: "uci_set", Args: []string{"netgrip.main.https", "0"}},
	})
}

// HTTPSEnabled says whether the panel is configured to serve TLS. This is
// what the configuration holds, not how the process was started: between
// changing it and restarting, the two differ.
func HTTPSEnabled() bool {
	return uciGet("netgrip.main.https") == "1"
}

// Certificate sources the panel can serve. Named rather than inferred: the
// fallback order used to decide it silently, so clearing the configured
// paths still served the panel's own pair because the files were on disk,
// which is not what "use the router's certificate" means to anybody.
const (
	CertSourcePanel  = "panel"  // the panel's own pair, with the router's IPs in the SAN
	CertSourceRouter = "router" // uhttpd's, the same one the router web UI serves
	CertSourceCustom = "custom" // a pair configured by hand, which is left exactly as it is
)

// EnableHTTPS turns the panel's TLS on with the chosen certificate, writing
// the paths explicitly so what is served is what was asked for.
//
// The chosen pair is vetted before anything is written. Both the failure to
// write and the failure to vet leave the configuration exactly as it was:
// this used to call DisableHTTPS on the way out, which is not a rollback but
// a second state change - on a panel already serving HTTPS it committed
// https=0 without restarting, so the process kept serving TLS while the
// configuration said plaintext, and the next reboot quietly obeyed the
// configuration.
func EnableHTTPS(source string) error {
	certFile, keyFile, err := resolveSource(source)
	if err != nil {
		return err
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"netgrip.main.https", "1"}},
	}
	// A hand-configured pair is left exactly where it is. Rewriting the
	// paths to the panel's own would discard a choice nobody revisited.
	if source != CertSourceCustom {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"netgrip.main.https_cert", certFile}},
			executor.Op{Kind: "uci_set", Args: []string{"netgrip.main.https_key", keyFile}},
		)
	}
	return applyNetgripConfig(ops)
}

// EnableHTTPSWithPaths serves a specific pair, vetting it first. This is what
// an ACME-issued certificate needs: its paths belong to the acme package
// (/etc/ssl/acme), not to the panel's own pair, and they must be written
// explicitly or the next start would fall back to something else.
func EnableHTTPSWithPaths(certFile, keyFile string) error {
	if err := certs.Usable(certFile, keyFile, time.Now()); err != nil {
		return fmt.Errorf("the certificate at %s cannot be served: %w", certFile, err)
	}
	return applyNetgripConfig([]executor.Op{
		{Kind: "uci_set", Args: []string{"netgrip.main.https", "1"}},
		{Kind: "uci_set", Args: []string{"netgrip.main.https_cert", certFile}},
		{Kind: "uci_set", Args: []string{"netgrip.main.https_key", keyFile}},
	})
}

// resolveSource vets the chosen pair and returns it. Nothing is written until
// this succeeds, so a pair that cannot serve leaves the configuration alone.
func resolveSource(source string) (certFile, keyFile string, err error) {
	switch source {
	case CertSourceRouter:
		certFile, keyFile = RouterCertPaths()
		if err := certs.Usable(certFile, keyFile, time.Now()); err != nil {
			return "", "", fmt.Errorf("the router's certificate at %s cannot be served: %w", certFile, err)
		}
	case CertSourceCustom:
		certFile, keyFile = HTTPSCertPaths()
		if certFile == "" || keyFile == "" {
			return "", "", fmt.Errorf("no certificate is configured to keep")
		}
		if err := certs.Usable(certFile, keyFile, time.Now()); err != nil {
			return "", "", fmt.Errorf("the configured certificate at %s cannot be served: %w", certFile, err)
		}
	default:
		certFile, keyFile = certPath, keyPath
		if err := certs.Usable(certFile, keyFile, time.Now()); err != nil {
			// Regenerate rather than refuse. Checking only that the files
			// existed meant a pair that no browser would open - the
			// empty-SAN one px5g used to write - survived every attempt to
			// replace it, with no way back except deleting it over SSH.
			if err := regenerateSelfSigned(); err != nil {
				return "", "", err
			}
			if err := certs.Usable(certFile, keyFile, time.Now()); err != nil {
				return "", "", fmt.Errorf("the generated certificate is not usable: %w", err)
			}
		}
	}
	return certFile, keyFile, nil
}

// regenerateSelfSigned replaces the panel's pair, moving whatever was there
// aside first. The pair may have been put there by hand, and even a broken
// one is worth more than nothing to whoever has to work out what happened.
func regenerateSelfSigned() error {
	stamp := time.Now().Format("20060102-150405")
	var moved []string
	for _, p := range []string{certPath, keyPath} {
		if !fileReadable(p) {
			continue
		}
		aside := p + replacedSuffix + stamp
		if err := os.Rename(p, aside); err != nil {
			// Put back whatever was already moved. Half a pair kept aside
			// is worse than none: the leftover half looks like a usable
			// backup and is not.
			for _, done := range moved {
				_ = os.Rename(done+replacedSuffix+stamp, done)
			}
			return fmt.Errorf("move the old certificate aside: %w", err)
		}
		moved = append(moved, p)
	}
	if err := GenerateSelfSignedCert(); err != nil {
		return err
	}
	pruneReplaced()
	return nil
}

// replacedSuffix marks a pair kept aside by a regeneration.
const replacedSuffix = ".replaced-"

// pruneReplaced keeps only the most recent set aside. Flash on these boards
// is measured in tens of megabytes, and without this every regeneration
// leaves another certificate and private key behind for good, with only SSH
// to clear them.
func pruneReplaced() {
	entries, err := os.ReadDir(sslDir)
	if err != nil {
		return
	}
	var stamps []string
	seen := map[string]bool{}
	for _, e := range entries {
		i := strings.LastIndex(e.Name(), replacedSuffix)
		if i < 0 {
			continue
		}
		if stamp := e.Name()[i+len(replacedSuffix):]; !seen[stamp] {
			seen[stamp] = true
			stamps = append(stamps, stamp)
		}
	}
	if len(stamps) <= 1 {
		return
	}
	sort.Strings(stamps) // the stamp sorts chronologically by construction
	for _, old := range stamps[:len(stamps)-1] {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), replacedSuffix+old) {
				_ = os.Remove(filepath.Join(sslDir, e.Name()))
			}
		}
	}
}

// RestoreHTTPSConfig puts back an earlier TLS configuration verbatim, paths
// included. It is the undo for a change that was written and then turned out
// not to serve; turning HTTPS off instead would be a different state, not the
// one the caller had.
func RestoreHTTPSConfig(enabled bool, certFile, keyFile string) error {
	if !uciSectionExists("netgrip.main") {
		return nil
	}
	ops := []executor.Op{{Kind: "uci_set", Args: []string{"netgrip.main.https", boolOption(enabled)}}}
	// Empty means the option was not set: delete it rather than writing an
	// empty string, which would pin the pair to a path that is not there.
	for _, opt := range []struct{ key, value string }{
		{"https_cert", certFile},
		{"https_key", keyFile},
	} {
		if opt.value == "" {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"netgrip.main." + opt.key}})
			continue
		}
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"netgrip.main." + opt.key, opt.value}})
	}
	// No snapshot here, deliberately. This IS the undo; taking a fresh one
	// would capture the state being undone, so a failure partway would
	// "roll back" to exactly what the caller is trying to get rid of.
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"netgrip"}})
	return executor.Apply(ops, nil)
}

func boolOption(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// ensureNetgripPackage makes sure /etc/config/netgrip and its panel section
// exist, because everything below assumes they do.
//
// `uci set` cannot create a missing package, and `uci export` - which the
// snapshot uses - cannot read one either, so on a router that has never
// written this file every panel save failed before it began. Only `uci
// import` creates it. Verified on a router: both return "Entry not found".
//
// The -m is the whole point, and it is a GLOBAL option that goes before the
// subcommand: `uci -m import`, not `uci import -m`, which is a usage error.
// Without it, import REPLACES the package, so a document holding only the
// panel section would take netgrip.wizard and netgrip.selfupdate with it.
//
// The section is named rather than anonymous so that `uci set
// netgrip.main.<option>` resolves; a bare `config panel` would be @panel[0],
// which cannot be addressed by name.
func ensureNetgripPackage() error {
	return EnsureNetgripSection("main", "panel")
}

// EnsureNetgripSection creates one named section of the netgrip package,
// and the package itself if it is not there. It is a no-op when the section
// already exists.
func EnsureNetgripSection(name, sectionType string) error {
	if uciSectionExists("netgrip." + name) {
		return nil
	}
	if out, err := deadlineStdin(deadlineAction, fmt.Sprintf("config %s '%s'\n", sectionType, name), "uci", "-m", "import", "netgrip"); err != nil {
		return fmt.Errorf("init netgrip.%s: %s", name, strings.TrimSpace(string(out)))
	}
	if out, err := deadlineCombined(deadlineAction, "uci", "commit", "netgrip"); err != nil {
		return fmt.Errorf("commit netgrip.%s: %s", name, strings.TrimSpace(string(out)))
	}
	return nil
}

// applyNetgripConfig writes and commits a set of netgrip options, restoring
// the file if any of them fails.
//
// The commit has to be the last op and the snapshot is what makes that safe.
// Without it a failure halfway left the earlier sets staged but uncommitted
// in /tmp/.uci, where the next unrelated `uci commit netgrip` - a plain
// session-timeout save, for instance - would pick them up and apply a change
// nobody had asked for.
func applyNetgripConfig(ops []executor.Op) (err error) {
	var undo undoLog
	defer undo.report(nil, &err)
	if err := ensureNetgripPackage(); err != nil {
		return err
	}
	snap, err := executor.Snapshot("netgrip")
	if err != nil {
		return fmt.Errorf("snapshot netgrip: %w", err)
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"netgrip"}})
	if err := executor.Apply(ops, nil); err != nil {
		undo.restore("netgrip", snap)
		return err
	}
	return nil
}
