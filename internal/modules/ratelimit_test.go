package modules

import (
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

func TestRootQdiscKind(t *testing.T) {
	cases := []struct {
		name string
		show string
		want string
	}{
		{"multicola de fabrica", qdiscMq, "mq"},
		{"cola unica de fabrica", qdiscNoqueue, "noqueue"},
		{"tbf nuestro", qdiscTbf, "tbf"},
		{"raiz ajena con tbf debajo", qdiscForeignWithTbfChild, "htb"},
		{"solo el clsact de los filtros", "qdisc clsact ffff: parent ffff:fff1 \n", ""},
		{"tc no respondio", "", ""},
	}
	for _, c := range cases {
		if got := rootQdiscKind(c.show); got != c.want {
			t.Errorf("%s: rootQdiscKind = %q, se esperaba %q", c.name, got, c.want)
		}
	}
}

func TestEgressRootReplaceableFrom(t *testing.T) {
	cases := []struct {
		name string
		show string
		want bool
	}{
		// La raiz de fabrica en ipq807x. Antes se rechazaba y el limite de
		// salida era imposible en toda la plataforma (#1561).
		{"multicola de fabrica", qdiscMq, true},
		{"cola unica de fabrica", qdiscNoqueue, true},
		{"tbf nuestro, se re-aplica", qdiscTbf, true},
		// Un SQM del usuario no se pisa ni aunque tenga un tbf debajo.
		{"raiz ajena con tbf debajo", qdiscForeignWithTbfChild, false},
		{"cake de un SQM", "qdisc cake 8001: root refcnt 2 bandwidth 100Mbit \n", false},
		{"tc no respondio", "", false},
	}
	for _, c := range cases {
		if got := egressRootReplaceableFrom(c.show); got != c.want {
			t.Errorf("%s: egressRootReplaceableFrom = %v, se esperaba %v", c.name, got, c.want)
		}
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
	swOffloaded := "ipv4     2 tcp      6 src=192.168.1.81 dst=213.32.24.173 sport=33900 dport=22222 packets=79245 bytes=5826110 src=213.32.24.173 dst=79.112.84.186 sport=22222 dport=33900 packets=135965 bytes=202822101 [OFFLOAD] mark=0 zone=0 use=3\n"
	plain := "ipv4     2 tcp      6 97 TIME_WAIT src=192.168.1.81 dst=213.32.24.173 sport=48874 dport=22222 packets=29510 bytes=43527578 src=213.32.24.173 dst=79.112.84.186 sport=22222 dport=48874 packets=16089 bytes=899425 [ASSURED] mark=0 zone=0 use=2\n"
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
