package modules

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// netifdProtoDir is where netifd looks for protocol handlers. It scans the
// directory once, when the daemon starts.
const netifdProtoDir = "/lib/netifd/proto"

// protoHandlerNames returns the protocol names netifd can load from dir
// (wireguard.sh, dhcp.sh, wireguard.uc...).
func protoHandlerNames(dir string) map[string]bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch ext := filepath.Ext(e.Name()); ext {
		case ".sh", ".uc":
			names[strings.TrimSuffix(e.Name(), ext)] = true
		}
	}
	return names
}

// configuredProto is one network interface that expects a protocol handler.
type configuredProto struct {
	Iface string
	Proto string
}

// configuredProtos parses `uci show network` and returns the interfaces with
// a proto set that are allowed to autostart.
func configuredProtos(show string) []configuredProto {
	sections := parseUCIShow(show, "network")
	out := make([]configuredProto, 0, len(sections))
	for name, s := range sections {
		proto := s.Option("proto")
		if proto == "" || proto == "none" {
			continue
		}
		if s.Option("auto") == "0" {
			continue
		}
		out = append(out, configuredProto{Iface: name, Proto: proto})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Iface < out[j].Iface })
	return out
}

// staleProtoHandlers returns the interfaces whose proto has a handler on disk
// but netifd reports as unregistered ("proto": "none"). That is the state a
// package install leaves behind when it runs with netifd already started.
func staleProtoHandlers(protos []configuredProto, handlers map[string]bool, statusProto func(string) string) []string {
	var stale []string
	for _, p := range protos {
		if !handlers[p.Proto] {
			continue
		}
		if statusProto(p.Iface) == "none" {
			stale = append(stale, p.Iface)
		}
	}
	return stale
}

// protoRegistered says whether netifd can run the protocol now. It only learns
// one installed after it started with a network restart. When it cannot be
// asked the answer is yes, so nobody restarts the network for nothing.
var protoRegistered = func(proto string) bool {
	raw, err := ubus.Call("network", "get_proto_handlers")
	return err != nil || strings.Contains(string(raw), `"`+proto+`"`)
}

// restartNetworkIfProtoStale runs after an install batch. netifd only scans
// /lib/netifd/proto at startup, so a handler installed since then stays
// invisible until the daemon restarts (verified on 25.12.5 and 25.12.6:
// network reload and ifup are not enough). One restart per batch, and only
// when a configured interface has its handler on disk but netifd reports
// proto "none".
func restartNetworkIfProtoStale() {
	show, err := uciShowNetwork()
	if err != nil {
		return
	}
	statusProto := func(iface string) string {
		raw, err := ubus.Call("network.interface."+iface, "status")
		if err != nil {
			return ""
		}
		var st struct {
			Proto string `json:"proto"`
		}
		if json.Unmarshal(raw, &st) != nil {
			return ""
		}
		return st.Proto
	}
	stale := staleProtoHandlers(configuredProtos(show), protoHandlerNames(netifdProtoDir), statusProto)
	if len(stale) == 0 {
		return
	}
	log.Printf("netifd: proto handler not registered for %s; restarting network", strings.Join(stale, ", "))
	if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"network", "restart"}}); err != nil {
		log.Printf("netifd: network restart failed: %v", err)
	}
}
