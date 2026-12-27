package modules

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseRateConfigs(t *testing.T) {
	// Formato real escrito por writeRateConfigs.
	text := "lan20=10,25\nlan21=100,0\n"
	configs := parseRateConfigs(text)
	if c := configs["lan20"]; c.ingress != 10 || c.egress != 25 {
		t.Fatalf("lan20: se obtuvo %+v, se esperaba {10 25}", c)
	}
	if c := configs["lan21"]; c.ingress != 100 || c.egress != 0 {
		t.Fatalf("lan21: se obtuvo %+v, se esperaba {100 0}", c)
	}

	// Comentarios, basura y porcentajes fuera de rango se toleran/saltan.
	text = "# limites\n\nlan20=10,25\ngarbage\nlan21=10\ntrans=150,10\nlan22=-5,3\n"
	configs = parseRateConfigs(text)
	if len(configs) != 1 || configs["lan20"].ingress != 10 {
		t.Fatalf("tolerancia: se obtuvo %v", configs)
	}

	if got := parseRateConfigs(""); len(got) != 0 {
		t.Fatalf("vacio: se obtuvo %v", got)
	}
}

func TestRatePercentToKbps(t *testing.T) {
	cases := []struct {
		speed, percent, want int
	}{
		{1000, 10, 100000}, // 10% de 1 Gb/s
		{1000, 100, 1000000},
		{1000, 1, 10000},
		{100, 50, 50000}, // 100 Mb/s (boca con enlace rapido/feo)
		{0, 10, 100000},  // sin enlace: se asume 1000 Mb/s, como storm
		{-1, 10, 100000},
		{1000, 0, 0},
	}
	for _, tc := range cases {
		if got := ratePercentToKbps(tc.speed, tc.percent); got != tc.want {
			t.Fatalf("ratePercentToKbps(%d, %d): se obtuvo %d, se esperaba %d", tc.speed, tc.percent, got, tc.want)
		}
	}
}

func TestParseTbfRateKbps(t *testing.T) {
	// `tc qdisc show` imprime "rate 100Mbit" aunque se configure 100000kbit
	// (verificado en el LGS352C).
	show := "qdisc tbf 1: root refcnt 2 rate 100Mbit burst 32Kb lat 100ms \n"
	if got := parseTbfRateKbps(show); got != 100000 {
		t.Fatalf("100Mbit debe parsearse como 100000 kbit, se obtuvo %d", got)
	}
	if got := parseTbfRateKbps("qdisc noqueue 0: root refcnt 2 \n"); got != 0 {
		t.Fatalf("sin tbf debe dar 0, se obtuvo %d", got)
	}
	if got := parseTbfRateKbps("qdisc tbf 1: root rate 50000Kbit burst 32Kb lat 100ms \n"); got != 50000 {
		t.Fatalf("50000Kbit debe mantenerse, se obtuvo %d", got)
	}
}

func TestParseTcRateValue(t *testing.T) {
	cases := map[string]int{
		"100Mbit":   100000,
		"50Mbit":    50000,
		"50000Kbit": 50000,
		"50000kbit": 50000,
		"32k":       0, // sin sufijo de bits no es un rate de tc
		"abc":       0,
	}
	for in, want := range cases {
		if got := parseTcRateValue(in); got != want {
			t.Fatalf("parseTcRateValue(%q): se obtuvo %d, se esperaba %d", in, got, want)
		}
	}
}

func TestPoliceFilterArgs(t *testing.T) {
	// Con matchall la accion debe llevar "action" delante: sin ella tc
	// responde 'What is "police"?' (verificado en el LGS352C).
	args := policeFilterArgs("lan20", "ingress", prioRateIngress, 100000)
	want := "filter add dev lan20 ingress protocol all prio 20 matchall action police rate 100000kbit burst 3750000 drop"
	if strings.Join(args, " ") != want {
		t.Fatalf("se obtuvo %q, se esperaba %q", strings.Join(args, " "), want)
	}
}

func TestRateSupportCachedAndSeam(t *testing.T) {
	oldProbe := probeTcRate
	t.Cleanup(func() { probeTcRate = oldProbe; resetRateSupportForTest() })

	calls := 0
	probeTcRate = func() (bool, bool) { calls++; return true, false }
	resetRateSupportForTest()

	i, e := rateSupport()
	if !i || e || calls != 1 {
		t.Fatalf("primera llamada: (%v,%v) calls=%d", i, e, calls)
	}
	rateSupport()
	if calls != 1 {
		t.Fatalf("la cache debe evitar re-probar, calls=%d", calls)
	}
}

// Salidas reales de `tc qdisc show dev <port>`, copiadas de los routers.
const (
	qdiscMq = "qdisc mq 0: root \n" +
		"qdisc fq_codel 0: parent :4 limit 10240p flows 1024 quantum 1514 target 5ms interval 100ms memory_limit 4Mb ecn drop_batch 64 \n" +
		"qdisc fq_codel 0: parent :3 limit 10240p flows 1024 quantum 1514 target 5ms interval 100ms memory_limit 4Mb ecn drop_batch 64 \n"
	qdiscNoqueue = "qdisc noqueue 0: root refcnt 2 \n"
	qdiscTbf     = "qdisc tbf 1: root refcnt 5 rate 30Mbit burst 32Kb lat 100ms \n"
	// Cola ajena con un tbf colgando de ella: la raiz es del usuario.
	qdiscForeignWithTbfChild = "qdisc htb 1: root refcnt 5 r2q 10 default 0x10 direct_packets_stat 0 direct_qlen 1000\n" +
		"qdisc tbf 20: parent 1:10 rate 10Mbit burst 32Kb lat 100ms \n"
)

func TestEgressRootReplaceableFrom(t *testing.T) {
	for _, c := range egressRootCases {
		if got := egressRootReplaceableFrom(c.show); got != (c.ours || c.factory) {
			t.Errorf("%s: egressRootReplaceableFrom = %v", c.name, got)
		}
		if got := ourEgressRoot(c.show); got != c.ours {
			t.Errorf("%s: ourEgressRoot = %v", c.name, got)
		}
	}
}

// netgrip-restore-rules decides the same at boot, with awk.
func TestRestoreScriptAgreesOnReplaceableRoots(t *testing.T) {
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("no awk")
	}
	script, err := os.ReadFile("selfupdate_helpers/netgrip-restore-rules")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(script), "\negress_root_replaceable() {\n")
	body, _, ok2 := strings.Cut(rest, "\n}\n")
	if !ok || !ok2 {
		t.Fatal("egress_root_replaceable not found in the script")
	}
	for _, c := range egressRootCases {
		t.Run(c.name, func(t *testing.T) {
			fakeTcShow(t, c.show, c.fails)
			fn := "awk() { '" + awk + "' \"$@\"; }\nf() {\n" + body + "\n}\nf lan3"
			err := exec.Command("/bin/sh", "-c", fn).Run()
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatal(err)
			}
			if got := err == nil; got != (c.ours || c.factory) {
				t.Fatalf("the script says %v for:\n%s", got, c.show)
			}
		})
	}
}

// A port with somebody else's queue refuses the upload limit before anything
// changes, the ingress side and the other ports included.
func TestSetRateLimitForeignRootChangesNothing(t *testing.T) {
	e := newSuspendEnv(t)
	mustWrite(t, filepath.Join(e.dir, "tc.lan3"), "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit\n")
	before := loadRateConfigs()
	err := SetRateLimit(RateSetRequest{All: true, Ingress: 10, Egress: 10})
	if err == nil || !strings.Contains(err.Error(), "lan3") || !strings.Contains(err.Error(), "cake 8005:") {
		t.Fatalf("err = %v, want the port and the queue in the way", err)
	}
	for _, op := range toolLog(e.dir, "tc") {
		if !strings.Contains(op, " show ") {
			t.Errorf("changed before refusing: tc %s", op)
		}
	}
	if !maps.Equal(before, loadRateConfigs()) {
		t.Errorf("rate.conf changed: %v", loadRateConfigs())
	}
}

// What `tc qdisc show dev <port>` prints for the roots a port can have. The
// factory roots and our tbf are the router outputs above; the fq_codel root
// is from a single-queue NIC on iproute2 7.4. The foreign hierarchies were
// not captured from a device: they follow the format tc prints for each.
const qdiscClsact = "qdisc clsact ffff: parent ffff:fff1 \n"

var egressRootCases = []struct {
	name    string
	show    string
	fails   bool
	ours    bool // the limit this module adds
	factory bool // what the kernel puts there by itself
}{
	{name: "our tbf", show: qdiscTbf, ours: true},
	{name: "our tbf next to the clsact of the ingress limit", show: qdiscTbf + qdiscClsact, ours: true},
	{name: "our tbf at 9.9 Gbit/s", show: "qdisc tbf 1: root refcnt 2 rate 9900Mbit burst 32709b lat 100ms \n", ours: true},
	{name: "our tbf as an older tc prints it", show: "qdisc tbf 1: root refcnt 2 rate 30000Kbit burst 32Kb/8 mpu 0b lat 100.0ms \n", ours: true},
	{name: "someone else's tbf at the root", show: "qdisc tbf 8001: root refcnt 2 rate 5Mbit burst 32Kb lat 100ms \n"},
	{name: "someone else's tbf with our handle", show: "qdisc tbf 1: root refcnt 2 rate 1Mbit burst 4Kb lat 400ms \n"},
	{name: "someone else's tbf with our handle and latency", show: "qdisc tbf 1: root refcnt 2 rate 1Mbit burst 4Kb lat 100ms \n"},
	{name: "someone else's tbf with our handle and burst", show: "qdisc tbf 1: root refcnt 2 rate 1Mbit burst 32Kb lat 400ms \n"},
	{name: "factory mq with a cake set on one queue", show: "qdisc mq 0: root \n" +
		"qdisc cake 8002: parent :2 bandwidth 100Mbit \n" +
		"qdisc fq_codel 0: parent :1 limit 10240p flows 1024 quantum 1514 \n"},
	{name: "fq_codel set by hand", show: "qdisc fq_codel 8002: root refcnt 2 limit 10240p flows 1024 quantum 1514 target 5ms interval 100ms \n"},
	{name: "noqueue set by hand", show: "qdisc noqueue 8003: root refcnt 2 \n", factory: true},
	{name: "only the clsact", show: qdiscClsact},
	{name: "htb root with a tbf leaf", show: qdiscForeignWithTbfChild},
	{name: "hfsc root with a tbf leaf", show: "qdisc hfsc 1: root refcnt 2 default 0x10 \n" +
		"qdisc tbf 10: parent 1:10 rate 10Mbit burst 32Kb lat 100ms \n"},
	{name: "prio root with a tbf leaf", show: "qdisc prio 1: root refcnt 2 bands 3 priomap 1 2 2 2 1 2 0 0 1 1 1 1 1 1 1 1\n" +
		"qdisc tbf 30: parent 1:3 rate 1Mbit burst 32Kb lat 400ms \n"},
	{name: "mq root with a tbf on one queue", show: "qdisc mq 1: root \n" +
		"qdisc tbf 10: parent 1:1 rate 10Mbit burst 32Kb lat 100ms \n" +
		"qdisc fq_codel 0: parent 1:2 limit 10240p flows 1024 quantum 1514 target 5ms interval 100ms memory_limit 4Mb ecn drop_batch 64 \n"},
	{name: "cake root", show: "qdisc cake 8001: root refcnt 2 bandwidth 100Mbit diffserv3 triple-isolate nonat nowash no-ack-filter split-gso rtt 100ms raw overhead 0 \n"},
	{name: "factory mq with its fq_codel queues", show: qdiscMq, factory: true},
	{name: "factory noqueue", show: qdiscNoqueue, factory: true},
	{name: "factory noqueue with our clsact", show: qdiscNoqueue + qdiscClsact, factory: true},
	{name: "default fq_codel root", show: "qdisc fq_codel 0: root refcnt 2 limit 10240p flows 1024 quantum 1514 target 5ms interval 100ms memory_limit 32Mb ecn drop_batch 64 \n", factory: true},
	{name: "tc prints nothing", show: ""},
	{name: "tc fails", fails: true},
}

// fakeTcShow puts a tc on PATH that answers `tc qdisc show dev lan3` with the
// given text, or fails the way tc does for a device it cannot read, and
// returns the calls it received.
func fakeTcShow(t *testing.T, show string, fails bool) func() []string {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	out := filepath.Join(dir, "show")
	if err := os.WriteFile(out, []byte(show), 0o644); err != nil {
		t.Fatal(err)
	}
	answer := "exec /bin/cat '" + out + "'"
	if fails {
		answer = `echo 'Cannot find device "lan3"' >&2; exit 1`
	}
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + calls + "'\n" +
		"[ \"$*\" = 'qdisc show dev lan3' ] || exit 0\n" +
		answer + "\n"
	if err := os.WriteFile(filepath.Join(dir, "tc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return func() []string {
		data, err := os.ReadFile(calls)
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
}

// Egress at 0% deletes the root only when it is our limit.
func TestClearEgressRateOnlyDeletesOurs(t *testing.T) {
	for _, c := range egressRootCases {
		t.Run(c.name, func(t *testing.T) {
			calls := fakeTcShow(t, c.show, c.fails)
			clearEgressRate("lan3")

			got := calls()
			want := []string{"qdisc show dev lan3"}
			if c.ours {
				want = append(want, "qdisc del dev lan3 root")
			}
			deleted := slices.Contains(got, "qdisc del dev lan3 root")
			if !slices.Equal(got, want) {
				t.Fatalf("tc calls = %q, want %q", got, want)
			}
			// Never a root that adding a limit would have refused to replace.
			if deleted && !egressRootReplaceableFrom(c.show) {
				t.Fatalf("deleted a root that is not replaceable:\n%s", c.show)
			}
		})
	}
}

// The egress limit shows as active only while the root is ours.
func TestRatePortActiveEgressLooksAtTheRoot(t *testing.T) {
	for _, c := range egressRootCases {
		t.Run(c.name, func(t *testing.T) {
			calls := fakeTcShow(t, c.show, c.fails)
			got := ratePortActive("lan3", ratePortConfig{egress: 50})
			if got != c.ours {
				t.Fatalf("ratePortActive = %v, want %v for:\n%s", got, c.ours, c.show)
			}
			if want := []string{"qdisc show dev lan3"}; !slices.Equal(calls(), want) {
				t.Fatalf("tc calls = %q, want %q", calls(), want)
			}
		})
	}
}

func TestKeepPhysicalEthPortsLeavesTheWiFiApsOut(t *testing.T) {
	orig := physicalEthPort
	defer func() { physicalEthPort = orig }()
	// Puente real de un ipq807x: los AP cuelgan del puente y salen en brif.
	physicalEthPort = func(p string) bool { return !strings.HasPrefix(p, "phy") }

	got := keepPhysicalEthPorts([]string{"lan1", "lan2", "lan3", "lan4", "phy2-ap0", "phy3-ap0"})
	want := []string{"lan1", "lan2", "lan3", "lan4"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("keepPhysicalEthPorts = %v, se esperaba %v", got, want)
	}

	// La ULTIMA boca es la que se sondea: tiene que ser una LAN, no un AP.
	if got[len(got)-1] != "lan4" {
		t.Fatalf("el sondeo caeria en %q en vez de en lan4", got[len(got)-1])
	}

	// Un equipo sin bocas cableadas no responde desde el WiFi.
	if n := len(keepPhysicalEthPorts([]string{"phy0-ap0"})); n != 0 {
		t.Fatalf("solo WiFi: se esperaban 0 bocas limitables, hay %d", n)
	}
}

func TestHWOffloadedFlowsFrom(t *testing.T) {
	// Lineas reales de /proc/net/nf_conntrack del AX9000. El kernel marca
	// [HW_OFFLOAD] o [OFFLOAD], nunca las dos: nf_conntrack_standalone.c
	// mira IPS_HW_OFFLOAD_BIT primero y el otro va en el else.
	swOffloaded := "ipv4     2 tcp      6 src=192.168.1.81 dst=203.0.113.10 sport=33900 dport=22222 packets=79245 bytes=5826110 src=203.0.113.10 dst=198.51.100.20 sport=22222 dport=33900 packets=135965 bytes=202822101 [OFFLOAD] mark=0 zone=0 use=3\n"
	plain := "ipv4     2 tcp      6 97 TIME_WAIT src=192.168.1.81 dst=203.0.113.10 sport=48874 dport=22222 packets=29510 bytes=43527578 src=203.0.113.10 dst=198.51.100.20 sport=22222 dport=48874 packets=16089 bytes=899425 [ASSURED] mark=0 zone=0 use=2\n"
	hwOffloaded := strings.Replace(swOffloaded, "[OFFLOAD]", "[HW_OFFLOAD]", 1)

	cases := []struct {
		name  string
		table string
		want  bool
	}{
		// El caso medido en ipq807x: 144 flujos por el fast path del kernel
		// y ni uno por el chip. Aqui es donde el aviso era falso.
		{"solo offload por software", plain + swOffloaded + swOffloaded, false},
		{"tabla sin offload", plain, false},
		{"conntrack no expuesto", "", false},
		{"el chip reenvia un flujo", plain + swOffloaded + hwOffloaded, true},
		{"la marca de hardware va primera", hwOffloaded + plain, true},
	}
	for _, c := range cases {
		if got := hwOffloadedFlowsFrom(strings.NewReader(c.table)); got != c.want {
			t.Errorf("%s: hwOffloadedFlowsFrom = %v, se esperaba %v", c.name, got, c.want)
		}
	}
}

func TestHWOffloadedFlowsFromReadsPastAVeryLongLine(t *testing.T) {
	// La tabla puede traer lineas largas (helpers, etiquetas); el scanner por
	// defecto corta a 64 KiB y devolveria false callando.
	long := "ipv4 2 tcp 6 src=10.0.0.1 " + strings.Repeat("x", 70*1024) + " [ASSURED]\n"
	table := long + "ipv4 2 tcp 6 src=10.0.0.2 dst=10.0.0.3 [HW_OFFLOAD] mark=0\n"
	if !hwOffloadedFlowsFrom(strings.NewReader(table)) {
		t.Fatal("una linea larga antes no debe ocultar la marca de hardware")
	}
}

// Resuming the restrictions applies the stored limits port by port: a port
// with somebody else's queue keeps its ingress side as it was too.
func TestApplyRatePortForeignRootChangesNothing(t *testing.T) {
	e := newSuspendEnv(t)
	writeToolFile(t, e.dir, "tc.lan3", "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit\n")
	e.clearLogs()
	if err := applyRatePort("lan3", 10, 10); err == nil || !strings.Contains(err.Error(), "cake 8005:") {
		t.Fatalf("err = %v, want the queue in the way", err)
	}
	if got := e.changes(); len(got) != 0 {
		t.Fatalf("changed before refusing: %q", got)
	}
}

// The support probe never tries its queue over one that is already set. Our
// own limit on a port proves the kernel takes it.
func TestProbeRateSupportEgress(t *testing.T) {
	const foreign = "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit\n"
	for _, tc := range []struct {
		name, lan1, lan3 string
		want             bool
		probed           string
	}{
		{"our limit on the last port", qdiscNoqueue, tcPortOurs, true, ""},
		{"factory queue", qdiscNoqueue, qdiscMq, true, "lan3"},
		{"foreign queue on the last port", qdiscNoqueue, foreign, true, "lan1"},
		{"only foreign queues", foreign, foreign, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSuspendEnv(t)
			setForTest(t, &limitablePortsFn, func() []string { return []string{"lan1", "lan3"} })
			writeToolFile(t, e.dir, "tc.lan1", tc.lan1)
			writeToolFile(t, e.dir, "tc.lan3", tc.lan3)
			e.clearLogs()
			if _, egress := probeRateSupport(); egress != tc.want {
				t.Errorf("egress = %v, want %v", egress, tc.want)
			}
			probed := ""
			for _, c := range e.changes() {
				if f := strings.Fields(c); len(f) > 5 && f[5] == "root" {
					probed = f[4]
				}
			}
			if probed != tc.probed {
				t.Errorf("tried a root on %q, want %q", probed, tc.probed)
			}
		})
	}
}

// The boot script leaves a port with somebody else's queue as it is.
func TestRestoreScriptForeignRootStays(t *testing.T) {
	script, err := os.ReadFile("selfupdate_helpers/netgrip-restore-rules")
	if err != nil {
		t.Fatal(err)
	}
	e := newSuspendEnv(t)
	writeToolFile(t, e.conf, "client-limits.json", "[]")
	writeToolFile(t, e.conf, "rate.conf", "lan1=0,20\nlan3=10,20\n")
	writeToolFile(t, e.dir, "tc.lan3", "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit\n")
	e.clearLogs()
	body := strings.ReplaceAll(string(script), "/etc/netgrip/", e.conf+"/")
	body = strings.ReplaceAll(body, "/usr/sbin/netgrip", filepath.Join(e.dir, "no-binary"))
	out, _ := exec.Command("sh", "-c", body).CombinedOutput()
	tc := strings.Join(e.changes(), "\n")
	if strings.Contains(tc, "dev lan3 root") || !strings.Contains(tc, "dev lan3 ingress prio 20") {
		t.Errorf("lan3 must only get its ingress limit:\n%s\n%s", tc, out)
	}
	if !strings.Contains(tc, "qdisc add dev lan1 root handle 1:") {
		t.Errorf("lan1 must get its limit:\n%s\n%s", tc, out)
	}
}
