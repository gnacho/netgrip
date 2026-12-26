// remote_xfrpc.go - xfrpc as the remote access client (#1555).
//
// xfrpc speaks to the same frps as frpc and keeps what the panel's door needs
// (https proxy, TLS passed through, PROXY protocol v2) from 5.09 on. Older
// ones, like 5.06.909 in OpenWrt 24.10 and 25.12, read only INI and send no
// PROXY header, so the panel would see every remote request as loopback: they
// are left out and frpc is used instead.
package modules

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// remoteClient is the FRP client the panel runs.
type remoteClient struct {
	bin   string
	light bool // xfrpc
}

// pickRemoteClient prefers a recent xfrpc and falls back to frpc.
func pickRemoteClient() (remoteClient, bool) {
	if xfrpcRecent(binaryVersion(remoteTunnelLight)) {
		return remoteClient{bin: remoteTunnelLight, light: true}, true
	}
	if _, err := os.Stat(remoteTunnelBin); err == nil {
		return remoteClient{bin: remoteTunnelBin}, true
	}
	return remoteClient{}, false
}

func (c remoteClient) runPath() string {
	if c.light {
		// xfrpc picks its parser by the extension.
		return strings.TrimSuffix(remoteTunnelRunPath, filepath.Ext(remoteTunnelRunPath)) + ".toml"
	}
	return remoteTunnelRunPath
}

func (c remoteClient) args() []string {
	if c.light {
		return []string{"-c", c.runPath(), "-f"}
	}
	return []string{"-c", c.runPath()}
}

func (c remoteClient) config(cfg RemoteTunnelConfig, port int) ([]byte, error) {
	if c.light {
		return remoteTunnelTOML(cfg, port)
	}
	return remoteTunnelFRPC(cfg, port)
}

var xfrpcVersionRe = regexp.MustCompile(`(\d+)\.(\d+)\.\d+`)

// xfrpcRecent says whether a version of xfrpc has TOML and PROXY protocol.
func xfrpcRecent(v string) bool {
	m := xfrpcVersionRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major > 5 || major == 5 && minor >= 9
}

// The card polls the probe, so the version is asked once per binary.
var xfrpcVersionCache struct {
	sync.Mutex
	key, version string
}

// binaryVersion is what xfrpc -v prints, or "" when there is none.
func binaryVersion(bin string) string {
	st, err := os.Stat(bin)
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%s %d %d", bin, st.Size(), st.ModTime().UnixNano())
	xfrpcVersionCache.Lock()
	defer xfrpcVersionCache.Unlock()
	if xfrpcVersionCache.key != key {
		out, _ := probeOutput(bin, "-v")
		xfrpcVersionCache.key, xfrpcVersionCache.version = key, strings.TrimSpace(string(out))
	}
	return xfrpcVersionCache.version
}

// feedVersion is the version of a package in the firmware's feeds, or "".
func feedVersion(name string) string {
	if out, err := probeOutput("apk", "search", "-x", name); err == nil {
		// apk: xfrpc-5.06.909-r1
		for _, line := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), name+"-"); ok {
				return v
			}
		}
		return ""
	}
	// opkg: xfrpc - 5.06.909-1 - description
	out, _ := probeOutput("opkg", "list", name)
	if f := strings.SplitN(strings.TrimSpace(string(out)), " - ", 3); len(f) >= 2 && f[0] == name {
		return f[1]
	}
	return ""
}

// remoteTunnelTOML is remoteTunnelFRPC for xfrpc, which reads no JSON. Go's
// quoting of printable ASCII (all checkRemoteTunnel lets through) is valid in
// a TOML basic string.
func remoteTunnelTOML(cfg RemoteTunnelConfig, port int) ([]byte, error) {
	host, err := remoteTunnelHost(cfg)
	if err != nil {
		return nil, err
	}
	q := strconv.Quote
	var b strings.Builder
	fmt.Fprintf(&b, "serverAddr = %s\nserverPort = %d\nloginFailExit = false\n", q(cfg.Server), cfg.Port)
	fmt.Fprintf(&b, "auth.method = \"token\"\nauth.token = %s\n\n", q(cfg.Token))
	fmt.Fprintf(&b, "[[proxies]]\nname = %s\ntype = \"https\"\n", q(remoteTunnelProxyName(host)))
	fmt.Fprintf(&b, "localIP = \"127.0.0.1\"\nlocalPort = %d\n", port)
	fmt.Fprintf(&b, "customDomains = [%s]\ntransport.proxyProtocolVersion = \"v2\"\n", q(host))
	return []byte(b.String()), nil
}

// readXFRPCLine is what a line of xfrpc's log says. Release builds print only
// errors. sticky marks the ones that do not clear while the connection stays
// up, such as a proxy the server refused.
func readXFRPCLine(line string) (reason string, sticky bool) {
	if _, after, ok := strings.Cut(line, "New proxy response error: "); ok {
		return strings.TrimSpace(after), true
	}
	if _, after, ok := strings.Cut(line, "login response error: "); ok {
		return strings.TrimSpace(after), true
	}
	if _, after, ok := strings.Cut(line, "Connection to server "); ok {
		if _, why, ok := strings.Cut(after, "failed: "); ok {
			why = strings.TrimSpace(why)
			// errno is stale here: xfrpc prints whatever it held.
			switch why {
			case "No such file or directory", "Success":
				why = "the server closed the connection"
			case "Operation in progress":
				why = "the server does not answer"
			}
			return why, false
		}
	}
	return "", false
}

// followXFRPC reads xfrpc's errors and, as it says nothing when things go
// well, takes an established connection to the server with no error for a
// while as connected.
func followXFRPC(run int, out io.Reader, pid, serverPort int) {
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		io.Copy(io.Discard, out)
	}()
	tick := time.NewTicker(remoteTunnelTick)
	defer tick.Stop()
	var lastErr time.Time
	sticky, up := false, false
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return
			}
			if reason, s := readXFRPCLine(line); reason != "" {
				lastErr, sticky = time.Now(), sticky || s
				setRemoteTunnelState(run, "error", reason)
			}
		case <-tick.C:
			now := tcpEstablished(pid, serverPort)
			switch {
			case now && !sticky && time.Since(lastErr) > 2*remoteTunnelTick:
				setRemoteTunnelState(run, "connected", "")
			case !now && up:
				// A new connection gets a new chance.
				sticky = false
				setRemoteTunnelState(run, "connecting", "")
			}
			up = now
		}
	}
}

// tcpEstablished says whether the process has a TCP connection established
// to a remote port.
func tcpEstablished(pid, port int) bool {
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return false
	}
	inodes := map[string]bool{}
	for _, fd := range fds {
		link, _ := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
		if inode, ok := strings.CutPrefix(link, "socket:["); ok {
			inodes[strings.TrimSuffix(inode, "]")] = true
		}
	}
	for _, table := range []string{"tcp", "tcp6"} {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/net/%s", pid, table))
		if err == nil && tcpTableHas(string(data), port, inodes) {
			return true
		}
	}
	return false
}

// tcpTableHas looks in /proc/net/tcp for an established connection to the
// port owned by one of the sockets.
func tcpTableHas(table string, port int, inodes map[string]bool) bool {
	want := fmt.Sprintf(":%04X", port)
	for _, line := range strings.Split(table, "\n")[1:] {
		f := strings.Fields(line)
		// sl local rem st tx:rx tr:when retrnsmt uid timeout inode
		if len(f) < 10 || f[3] != "01" || !strings.HasSuffix(f[2], want) {
			continue
		}
		if inodes[f[9]] {
			return true
		}
	}
	return false
}
