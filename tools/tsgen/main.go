// Command tsgen writes app/src/types.generated.ts from the Go structs the
// panel's handlers serialise, so the TypeScript side cannot drift from the
// JSON the server actually sends (#1049).
//
// The registry below is the list of payloads that are generated. Adding a new
// shape to it is a one-line change; the tool walks the struct, follows nested
// structs, slices, maps and pointers, and emits one interface per Go type.
//
// Usage:
//
//	go run ./tools/tsgen            # write app/src/types.generated.ts
//	go run ./tools/tsgen -check     # fail if the committed file is stale
//	go run ./tools/tsgen -stdout    # print it instead
//
// Conventions:
//   - a pointer field, or a field tagged omitempty, becomes optional (`?`);
//   - `tsenum:"a|b|c"` turns a string field into a union of literals, which is
//     how the panel keeps its closed sets typed;
//   - a registry entry with Generic and Raw emits a generic interface: the
//     field named in Raw is the parameter (envelopes whose payload is whatever
//     the endpoint returned);
//   - an unexported field, or one tagged `json:"-"`, is skipped;
//   - anything the tool cannot express (chan, func, anonymous struct) aborts
//     generation instead of emitting a wrong type.
package main

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/gnacho/netgrip/internal/apiview"
	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/ubus"
)

type entry struct {
	// Value is an instance of the Go type the handler writes as JSON.
	Value any
	// Name overrides the interface name (the Go type is the default). It
	// exists for payloads whose Go name and panel name already differ.
	Name string
	// Endpoint records where the panel receives it, emitted as a comment.
	Endpoint string
	// Generic, when set, is the type parameter name: the interface is
	// emitted as `interface Name<T>` and the JSON fields listed in Raw use
	// T instead of their Go type. It covers envelopes whose payload is
	// whatever the endpoint returned (json.RawMessage on the Go side).
	Generic string
	// Raw maps a JSON field name to the TypeScript type to emit for it, used
	// with Generic.
	Raw map[string]string
}

var registry = []entry{
	{Value: modules.WifiChanReport{}, Name: "WifiChanProbe", Endpoint: "GET /api/wifichan"},
	{Value: modules.OffloadProbe{}, Endpoint: "GET /api/offload"},             // card: OffloadCard
	{Value: modules.NlbwmonProbe{}, Endpoint: "GET /api/nlbwmon"},             // card: NlbwmonCard
	{Value: modules.BanipReport{}, Endpoint: "GET /api/banip (report field)"}, // cards: Banip*
	{Value: modules.PingResult{}, Endpoint: "POST /api/diagnostics (ping)"},
	{Value: modules.TracerouteResult{}, Endpoint: "POST /api/diagnostics (traceroute)"},
	{Value: modules.DNSResult{}, Endpoint: "POST /api/diagnostics (dns)"},
	{Value: modules.TCPResult{}, Endpoint: "POST /api/diagnostics (tcp)"},
	{Value: modules.Client{}, Endpoint: "GET /api/clients"},
	{Value: modules.BanipProbe{}, Endpoint: "GET /api/banip"},
	{Value: modules.BanipStatus{}, Endpoint: "GET /api/banip/status"},
	{Value: modules.WANConfig{}, Endpoint: "GET /api/wan/config"},
	{Value: modules.DisplayNameState{}, Endpoint: "GET /api/board (added fields), POST /api/system/display-name"},
	{Value: modules.WANPlan{}, Endpoint: "POST /api/wan/config/plan"},
	{Value: modules.PublicIP{}, Endpoint: "GET /api/wan/public-ip"},
	{Value: modules.WanAvailability{}, Endpoint: "GET /api/wan/availability"}, // card: WanAvailabilityCard
	{Value: ubus.WanStatus{}, Endpoint: "WAN status (ubus)"},
	{Value: apiview.ModuleResult{}, Endpoint: "every mutating endpoint", Generic: "T", Raw: map[string]string{"state": "T"}},
	{Value: modules.UpnpProbe{}, Endpoint: "GET /api/upnp"},
	{Value: modules.MeshProbe{}, Endpoint: "GET /api/mesh"},
	{Value: modules.TopologyNode{}, Endpoint: "GET /api/topology"},
	{Value: modules.ReleaseSupportProbe{}, Endpoint: "GET /api/release-support"},
	{Value: modules.KernelCVEProbe{}, Endpoint: "GET /api/kernel-cve"},
	{Value: modules.RemoteTunnelProbe{}, Endpoint: "GET /api/remote-tunnel"},
	{Value: modules.ClientLimitsProbe{}, Endpoint: "GET /api/client-limits"},
	{Value: modules.RestrictionsState{}, Endpoint: "GET /api/restrictions"},
	{Value: modules.LEDEditProbe{}, Endpoint: "GET /api/leds/edit"},
	{Value: modules.PkgSearch{}, Endpoint: "GET /api/packages/all"},
	{Value: modules.StorageProbe{}, Endpoint: "GET /api/storage"},
	{Value: modules.DNSConfig{}, Endpoint: "GET /api/dns"},
	{Value: modules.AdGuardCredentials{}, Endpoint: "GET /api/dns/adguard/credentials"},
	{Value: modules.MACACLProbe{}, Endpoint: "GET /api/mac-acl"},
	{Value: modules.ClientRestrictions{}, Endpoint: "GET /api/clients/restrictions"},
	{Value: modules.WifiUI{}, Endpoint: "GET /api/wifi"},
	{Value: modules.ProcessesProbe{}, Endpoint: "GET /api/processes"},
	{Value: modules.StartupProbe{}, Endpoint: "GET /api/startup"},
	{Value: modules.CronProbe{}, Endpoint: "GET /api/cron"},
	{Value: modules.ApkTrustProbe{}, Endpoint: "GET /api/apk/trust"},
	{Value: modules.AdGuardJailProbe{}, Endpoint: "GET /api/dns/adguard/jail"},
	{Value: modules.AdGuardFallbackStatus{}, Endpoint: "GET /api/dns/adguard/fallback"},
	{Value: modules.IPv6PassthroughProbe{}, Endpoint: "GET /api/ipv6/passthrough"},
	{Value: modules.TerminalProbe{}, Endpoint: "GET /api/terminal"},
	{Value: modules.TLSCertsProbe{}, Endpoint: "GET /api/tls"},
	{Value: modules.AcmeProbe{}, Endpoint: "GET /api/acme"},
	{Value: modules.WwanProbe{}, Endpoint: "GET /api/wan/usb"},
	{Value: modules.ThermalProbe{}, Endpoint: "GET /api/thermal"},
	{Value: modules.LANRiskReport{}, Endpoint: "POST /api/lan/assess"},
	{Value: modules.ModeRiskReport{}, Endpoint: "POST /api/mode/assess"},
	{Value: modules.WifiImpactReport{}, Endpoint: "POST /api/wifi/assess"},
	{Value: modules.Capabilities{}, Endpoint: "GET /api/capabilities"},
	{Value: modules.FanProbe{}, Endpoint: "GET /api/fan"},
	{Value: modules.RepeaterProbe{}, Endpoint: "GET /api/repeater"},
	{Value: modules.VPNOutProbe{}, Endpoint: "GET /api/vpnout"},
	{Value: modules.RepeaterScan{}, Endpoint: "POST /api/repeater/scan (scan field)"},
	{Value: modules.UCIChangesProbe{}, Endpoint: "GET /api/uci/changes"},
	{Value: modules.ChangeJournal{}, Endpoint: "GET /api/changes"},
	{Value: modules.EthPort{}, Endpoint: "GET /api/ethports"},
}

func main() {
	out := flag.String("o", "app/src/types.generated.ts", "output file")
	check := flag.Bool("check", false, "exit 1 when the output file is stale")
	stdout := flag.Bool("stdout", false, "print to stdout instead of writing")
	flag.Parse()

	got, err := render(registry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsgen:", err)
		os.Exit(1)
	}
	if *stdout {
		fmt.Print(got)
		return
	}
	if *check {
		want, err := os.ReadFile(*out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tsgen: %s is missing (%v); run npm run schema:generate\n", *out, err)
			os.Exit(1)
		}
		if string(want) != got {
			fmt.Fprintf(os.Stderr, "tsgen: %s is stale; run npm run schema:generate\n", *out)
			os.Exit(1)
		}
		return
	}
	if err := os.WriteFile(*out, []byte(got), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "tsgen:", err)
		os.Exit(1)
	}
}

// render turns the registry into the TypeScript file contents.
func render(entries []entry) (string, error) {
	g := &generator{seen: map[string]reflect.Type{}}
	var roots []string
	for _, e := range entries {
		name := e.Name
		if name == "" {
			name = reflect.TypeOf(e.Value).Name()
		}
		if err := g.add(name, reflect.TypeOf(e.Value), e.Endpoint, e.Generic, e.Raw); err != nil {
			return "", err
		}
		roots = append(roots, name)
	}
	return g.file(roots, entries), nil
}

type generator struct {
	seen    map[string]reflect.Type
	structs map[string]*structOut
}

type structOut struct {
	name    string
	doc     string
	generic string
	fields  []fieldOut
}

type fieldOut struct {
	name string
	typ  string
	doc  string
	opt  bool
}

func (g *generator) add(name string, t reflect.Type, doc, generic string, raw map[string]string) error {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return fmt.Errorf("%s: %s is not a struct", name, t)
	}
	if prev, ok := g.seen[name]; ok {
		if prev != t {
			return fmt.Errorf("interface %s is used for both %s and %s", name, prev, t)
		}
		return nil
	}
	if generic != "" && strings.Contains(generic, "<") {
		return fmt.Errorf("generic parameter %q must be a bare name", generic)
	}
	g.seen[name] = t
	if g.structs == nil {
		g.structs = map[string]*structOut{}
	}
	out := &structOut{name: name, doc: doc, generic: generic}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" { // unexported
			continue
		}
		tag := f.Tag.Get("json")
		jsonName, opts, _ := strings.Cut(tag, ",")
		if jsonName == "-" {
			continue
		}
		if jsonName == "" {
			jsonName = f.Name
		}
		tsType, err := g.fieldType(f.Type)
		if override, ok := raw[jsonName]; ok {
			tsType, err = override, nil
		}
		if err != nil {
			return fmt.Errorf("%s.%s: %w", name, f.Name, err)
		}
		if enum := f.Tag.Get("tsenum"); enum != "" {
			parts := strings.Split(enum, "|")
			for i := range parts {
				parts[i] = `"` + parts[i] + `"`
			}
			tsType = strings.Join(parts, " | ")
		}
		opt := strings.Contains(opts, "omitempty") || f.Type.Kind() == reflect.Pointer
		out.fields = append(out.fields, fieldOut{name: jsonName, typ: tsType, opt: opt})
	}
	g.structs[name] = out
	return nil
}

// fieldType maps one Go type to TypeScript, registering nested structs.
func (g *generator) fieldType(t reflect.Type) (string, error) {
	switch t.Kind() {
	case reflect.Pointer:
		return g.fieldType(t.Elem())
	case reflect.String:
		return "string", nil
	case reflect.Bool:
		return "boolean", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.Interface:
		return "unknown", nil
	case reflect.Slice, reflect.Array:
		elem, err := g.fieldType(t.Elem())
		if err != nil {
			return "", err
		}
		if strings.Contains(elem, " | ") {
			return "(" + elem + ")[]", nil
		}
		return elem + "[]", nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return "", fmt.Errorf("map with a %s key is not a JSON object", t.Key())
		}
		elem, err := g.fieldType(t.Elem())
		if err != nil {
			return "", err
		}
		return "Record<string, " + elem + ">", nil
	case reflect.Struct:
		name := t.Name()
		if name == "" {
			return "", fmt.Errorf("anonymous structs are not supported; name the type")
		}
		if err := g.add(name, t, "", "", nil); err != nil {
			return "", err
		}
		return name, nil
	}
	return "", fmt.Errorf("unsupported kind %s", t.Kind())
}

func (g *generator) file(roots []string, entries []entry) string {
	var b strings.Builder
	b.WriteString("// Code generated by tools/tsgen from the Go structs the handlers return. DO NOT EDIT.\n")
	b.WriteString("// Regenerate with `npm run schema:generate` inside app/, and keep it current:\n")
	b.WriteString("// `npm run schema:check` fails when this file does not match the Go source (#1049).\n")
	b.WriteString("//\n// Root payloads:\n")
	for _, e := range entries {
		name := e.Name
		if name == "" {
			name = reflect.TypeOf(e.Value).Name()
		}
		if e.Endpoint != "" {
			fmt.Fprintf(&b, "//   %-24s %s\n", name, e.Endpoint)
		}
	}
	b.WriteString("\n")
	names := make([]string, 0, len(g.structs))
	for name := range g.structs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		s := g.structs[name]
		if s.doc != "" {
			fmt.Fprintf(&b, "/** %s */\n", s.doc)
		}
		if s.generic != "" {
			fmt.Fprintf(&b, "export interface %s<%s> {\n", s.name, s.generic)
		} else {
			fmt.Fprintf(&b, "export interface %s {\n", s.name)
		}
		for _, f := range s.fields {
			q := ""
			if f.opt {
				q = "?"
			}
			fmt.Fprintf(&b, "  %s%s: %s;\n", f.name, q, f.typ)
		}
		b.WriteString("}\n\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}
