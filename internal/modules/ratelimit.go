package modules

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Banda ancha por boca (#443): limite de velocidad por boca en % del
// ancho de enlace. La entrada se frena con un police en el gancho ingress
// (mismo estilo que el control de tormentas); la salida con un qdisc raiz
// tbf (los puertos DSA traen noqueue en el LGS352C y mq en ipq807x, y
// aceptan el tbf en los dos casos). Persistencia en /etc/netgrip/rate.conf; el hook
// /usr/libexec/netgrip-restore-rules lo re-aplica en el arranque.

// var so tests can point it at a temporary file.
var rateConfPath = "/etc/netgrip/rate.conf"

// ratePortConfig guarda los porcentajes configurados de una boca
// (0 = sin limite en ese sentido).
type ratePortConfig struct {
	ingress int
	egress  int
}

type RatePort struct {
	Port           string `json:"port"`
	LinkSpeedMbps  int    `json:"link_speed_mbps"`
	IngressPercent int    `json:"ingress_percent"`
	EgressPercent  int    `json:"egress_percent"`
	Active         bool   `json:"active"`
}

type RateProbe struct {
	Applicable       bool       `json:"applicable"`
	Ports            []RatePort `json:"ports"`
	TcInstalled      bool       `json:"tc_installed"`
	IngressSupported bool       `json:"ingress_supported"`
	EgressSupported  bool       `json:"egress_supported"`
	// OffloadHW is hardware flow offloading being asked for in the config.
	// Software offloading is not reported: the limit was measured to hold with
	// it (#1047).
	OffloadHW bool `json:"offload_hw"`
	// HWOffloadFlows is the chip actually forwarding flows by itself, which
	// is what makes a limit not hold. It is read from conntrack and not from
	// the config, because flow_offloading_hw is a no-op on a target without
	// hardware offloading and the warning was showing up where the limit
	// demonstrably holds (#1563).
	HWOffloadFlows bool `json:"hw_offload_flows"`
}

type RateSetRequest struct {
	// Port aplica a una boca; Ports a una lista; All a todas las del
	// puente (mismo contrato que storm, #487).
	Port    string   `json:"port"`
	Ports   []string `json:"ports,omitempty"`
	All     bool     `json:"all,omitempty"`
	Ingress int      `json:"ingress_percent"`
	Egress  int      `json:"egress_percent"`
}

var probeTcRate = probeRateSupport

var (
	rateSupportMu      sync.Mutex
	rateSupportDone    bool
	rateSupportIngress bool
	rateSupportEgress  bool
)

func rateSupport() (ingress, egress bool) {
	rateSupportMu.Lock()
	defer rateSupportMu.Unlock()
	if !rateSupportDone {
		rateSupportIngress, rateSupportEgress = probeTcRate()
		rateSupportDone = true
	}
	return rateSupportIngress, rateSupportEgress
}

// resetRateSupportForTest invalida la cache de capacidad (tests).
func resetRateSupportForTest() {
	rateSupportMu.Lock()
	rateSupportDone = false
	rateSupportMu.Unlock()
}

// probeRateSupport comprueba de verdad que el kernel acepta un police en
// ingress y un tbf como qdisc raiz (add + del transitorios, sin efecto
// apreciable en el trafico). Solo se prueba en bocas que este modulo pueda
// limitar despues, y nunca sobre una cola raiz ajena.
func probeRateSupport() (ingress, egress bool) {
	if !tcInstalled() {
		return false, false
	}
	ports := limitablePorts()
	if len(ports) == 0 {
		return false, false
	}

	// Ingress: filtro police temporal en la ULTIMA boca cableada del orden
	// alfabetico: no es la tipica boca de gestion (lan1) y el add/del dura
	// milisegundos.
	src := ports[len(ports)-1]
	hadClsact := tcHasClsact(src)
	if !hadClsact {
		if out, err := addClsactRaw(src); err != nil {
			if !strings.Contains(out, "File exists") && !strings.Contains(out, "Exclusivity") {
				return false, false
			}
		}
	}
	_, ingress = policeFilterAdd(src, "ingress", 99, 1000)
	tcDelPrio(src, "ingress", 99)
	if !hadClsact && !portTcInUse(src) {
		_, _ = tcRun("qdisc", "del", "dev", src, "clsact")
	}

	// Egress: tbf raiz temporal en la ultima boca cuya cola raiz se pueda
	// reemplazar, por el mismo motivo que el police (evitar lan1). Si no hay
	// ninguna, se reporta sin soporte en vez de responder desde otra boca.
	for i := len(ports) - 1; i >= 0; i-- {
		port := ports[i]
		if !egressRootReplaceable(port) {
			continue
		}
		if _, err := tcRun("qdisc", "add", "dev", port, "root",
			"handle", "99:", "tbf", "rate", "1mbit", "burst", "32k", "latency", "100ms"); err == nil {
			egress = true
			_, _ = tcRun("qdisc", "del", "dev", port, "root")
		}
		break
	}
	return ingress, egress
}

// limitablePorts son las bocas del puente que este modulo puede limitar de
// verdad: las fisicas ethernet. /sys/class/net/<bridge>/brif incluye los
// netdev de WiFi cuando los AP cuelgan del puente (phy2-ap0 y phy3-ap0 en
// ipq807x), y sondear ahi medía otra interfaz: el tbf entraba en un AP, con
// cola raiz noqueue, y se reportaba egress_supported aunque luego fallara
// cada boca LAN. De paso dejaba el AP a 1 Mbit mientras duraba el sondeo.
func limitablePorts() []string {
	return keepPhysicalEthPorts(sortedBridgePorts())
}

// keepPhysicalEthPorts conserva el orden y deja fuera lo que no sea una boca
// fisica ethernet. physicalEthPort es la costura que ya usa la resolucion de
// la boca WAN (netinfo.go), asi la topologia de una placa se describe en el
// test en vez de tener que estar presente.
func keepPhysicalEthPorts(all []string) []string {
	ports := make([]string, 0, len(all))
	for _, p := range all {
		if physicalEthPort(p) {
			ports = append(ports, p)
		}
	}
	return ports
}

// policeBurst is how much traffic the policer lets through before it starts
// dropping: 300 ms of the limit, never under 128 KiB. A policer drops instead
// of queueing, and with the 32 KB it had, a 64 KB aggregated packet never
// fitted: an upload capped at 50 or 100 Mbit/s stayed at 3 to 5 (#1047).
func policeBurst(kbps int) string {
	return strconv.Itoa(max(kbps*75/2, 128*1024))
}

// policeFilterArgs construye los argumentos del filtro matchall + police
// (funcion pura, testeable). Con matchall la accion lleva la palabra clave
// "action" (verificado en el LGS352C: sin ella tc responde
// 'What is "police"?'); el estilo "police ..." a pelo solo vale tras un
// selector como "basic match".
func policeFilterArgs(port, direction string, prio, kbps int) []string {
	return []string{"filter", "add", "dev", port, direction,
		"protocol", "all", "prio", strconv.Itoa(prio), "matchall",
		"action", "police", "rate", fmt.Sprintf("%dkbit", kbps), "burst", policeBurst(kbps), "drop"}
}

// policeFilterAdd crea el filtro; devuelve la salida y el exito.
func policeFilterAdd(port, direction string, prio, kbps int) (string, bool) {
	out, err := tcRun(policeFilterArgs(port, direction, prio, kbps)...)
	return string(out), err == nil
}

func ProbeRateLimit() RateProbe {
	portMap := bridgePorts()
	if len(portMap) == 0 {
		return RateProbe{Applicable: false}
	}

	configs := loadRateConfigs()
	ingressOK, egressOK := rateSupport()

	var ports []RatePort
	for _, port := range sortedBridgePorts() {
		cfg := configs[port]
		rp := RatePort{
			Port:           port,
			LinkSpeedMbps:  linkSpeedMbps(port),
			IngressPercent: cfg.ingress,
			EgressPercent:  cfg.egress,
			Active:         ratePortActive(port, cfg),
		}
		ports = append(ports, rp)
	}

	off := ProbeOffload()
	return RateProbe{
		Applicable:       true,
		Ports:            ports,
		TcInstalled:      tcInstalled(),
		IngressSupported: ingressOK,
		EgressSupported:  egressOK,
		OffloadHW:        off != nil && off.Software && off.Hardware,
		HWOffloadFlows:   hwOffloadedFlows(),
	}
}

// hwOffloadedFlows reporta si el chip esta reenviando algun flujo por su
// cuenta. El kernel marca cada entrada de conntrack con [HW_OFFLOAD] o con
// [OFFLOAD], excluyentes entre si (nf_conntrack_standalone.c comprueba
// IPS_HW_OFFLOAD_BIT primero y el otro va en el else), asi que la primera
// marca de hardware que aparezca prueba que el fast path del chip esta
// activo. La config no vale como prueba: flow_offloading_hw='1' es un no-op
// en los targets sin offload de hardware. Medido en ipq807x: 0 entradas
// [HW_OFFLOAD] con 144 [OFFLOAD] a la vez, hw-tc-offload "off [fixed]" en
// las bocas y el limite cumpliendose (#1563).
func hwOffloadedFlows() bool {
	f, err := os.Open("/proc/net/nf_conntrack")
	if err != nil {
		return false
	}
	defer f.Close()
	return hwOffloadedFlowsFrom(f)
}

// hwOffloadedFlowsFrom para en la primera marca: la tabla puede tener
// decenas de miles de lineas y basta una para saberlo.
func hwOffloadedFlowsFrom(r io.Reader) bool {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "[HW_OFFLOAD]") {
			return true
		}
	}
	return false
}

// ratePortActive reporta si la boca tiene aplicado lo que dice su config:
// police prio 20 en ingress y/o tbf como cola raiz.
func ratePortActive(port string, cfg ratePortConfig) bool {
	active := false
	if cfg.ingress > 0 {
		show := tcFilterShow(port, "ingress")
		active = strings.Contains(show, "police") && strings.Contains(show, "pref "+strconv.Itoa(prioRateIngress))
	}
	if cfg.egress > 0 {
		active = active || rootQdiscKind(tcQdiscShow(port)) == "tbf"
	}
	return active
}

func SetRateLimit(req RateSetRequest) error {
	if req.Ingress < 0 || req.Ingress > 100 || req.Egress < 0 || req.Egress > 100 {
		return fmt.Errorf("invalid percent")
	}

	targets, err := rateTargets(req)
	if err != nil {
		return err
	}

	release, suspended := beginRestriction()
	defer release()
	if suspended {
		for _, port := range targets {
			saveRateConfig(port, req.Ingress, req.Egress)
		}
		return nil
	}

	// Aplicar con un limite exige tc; el 0 (revertir) solo borra de
	// rate.conf y hace un best-effort de las reglas, igual que storm.
	if req.Ingress > 0 || req.Egress > 0 {
		if err := ensureTc(); err != nil {
			return err
		}
	}

	for _, port := range targets {
		if err := setRatePort(port, req.Ingress, req.Egress); err != nil {
			return err
		}
	}
	return nil
}

// rateTargets resuelve la lista de bocas destino (misma logica que storm).
// ratePortsFn es la costura de los tests: sin router no hay puente.
var ratePortsFn = bridgePorts

func rateTargets(req RateSetRequest) ([]string, error) {
	portMap := ratePortsFn()
	if req.All {
		ports := make([]string, 0, len(portMap))
		for p := range portMap {
			ports = append(ports, p)
		}
		sort.Strings(ports)
		return ports, nil
	}
	if len(req.Ports) > 0 {
		for _, p := range req.Ports {
			if _, ok := portMap[p]; !ok {
				return nil, fmt.Errorf("port %s not in bridge", p)
			}
		}
		return req.Ports, nil
	}
	if req.Port == "" {
		return nil, fmt.Errorf("invalid port")
	}
	if _, ok := portMap[req.Port]; !ok {
		return nil, fmt.Errorf("port not in bridge")
	}
	return []string{req.Port}, nil
}

func setRatePort(port string, ingressPct, egressPct int) error {
	if err := applyRatePort(port, ingressPct, egressPct); err != nil {
		return err
	}
	if ingressPct == 0 && egressPct == 0 {
		removeRateConfig(port)
		maybeDropClsact(port)
	} else {
		saveRateConfig(port, ingressPct, egressPct)
	}
	return nil
}

// applyRatePort pone las reglas de una boca sin tocar rate.conf.
func applyRatePort(port string, ingressPct, egressPct int) error {
	// Entrada: police en el gancho ingress (comparte clsact con storm y
	// el espejo; cada funcion borra solo su prioridad).
	if ingressPct == 0 {
		tcDelPrio(port, "ingress", prioRateIngress)
	} else {
		if err := ensureClsact(port); err != nil {
			return err
		}
		tcDelPrio(port, "ingress", prioRateIngress)
		rate := ratePercentToKbps(linkSpeedMbps(port), ingressPct)
		if out, ok := policeFilterAdd(port, "ingress", prioRateIngress, rate); !ok {
			return fmt.Errorf("add ingress rate limit on %s: %s", port, strings.TrimSpace(out))
		}
	}

	// Salida: tbf como cola raiz. Solo tocamos la raiz si la cola actual
	// es noqueue o un tbf nuestro: una cola ajena no se pisa.
	if egressPct == 0 {
		clearEgressRate(port)
	} else {
		if !egressRootReplaceable(port) {
			return fmt.Errorf("root qdisc on %s is not replaceable (not noqueue/tbf)", port)
		}
		rate := ratePercentToKbps(linkSpeedMbps(port), egressPct)
		_, _ = tcRun("qdisc", "del", "dev", port, "root")
		if out, err := tcRun("qdisc", "add", "dev", port, "root",
			"handle", "1:", "tbf", "rate", fmt.Sprintf("%dkbit", rate),
			"burst", "32k", "latency", "100ms"); err != nil {
			return fmt.Errorf("add egress rate limit on %s: %v (%s)", port, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// clearEgressRate removes the egress limit, which is our tbf and always the
// ROOT qdisc. It asks about the root, like the branch that adds the limit: a
// tbf anywhere in the output used to be enough, and a hierarchy that is not
// ours (an htb with a tbf leaf) lost its root here.
func clearEgressRate(port string) {
	if rootQdiscKind(tcQdiscShow(port)) == "tbf" {
		_, _ = tcRun("qdisc", "del", "dev", port, "root")
	}
}

// rootQdiscKind devuelve la clase de la cola RAIZ a partir de la salida de
// `tc qdisc show dev <port>`: la linea que lleva el token "root". El resto
// son colas hijas (un fq_codel por cola en las bocas mq) o el clsact de los
// filtros, y mirar la salida entera confunde: buscar "qdisc tbf" en todo el
// texto daba por reemplazable una boca con cola raiz ajena que solo tuviera
// un tbf colgando debajo.
func rootQdiscKind(show string) string {
	for _, line := range strings.Split(show, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "qdisc" {
			continue
		}
		for _, f := range fields[2:] {
			if f == "root" {
				return fields[1]
			}
		}
	}
	return ""
}

// egressRootReplaceableFrom decide sobre la salida de tc ya leida, para
// poder probarla sin router. Vale la cola de fabrica, que es noqueue en las
// bocas de cola unica y mq en las multicola (ipq807x y cualquier chasis con
// varias colas por puerto), y un tbf puesto antes por este modulo. Quitar
// nuestro tbf con `tc qdisc del dev <port> root` devuelve exactamente la que
// habia, mq incluido con su fq_codel por cola: medido en 25.12.7. Una cola
// ajena (htb, cake de un SQM) no se pisa.
func egressRootReplaceableFrom(show string) bool {
	switch rootQdiscKind(show) {
	case "noqueue", "mq", "tbf":
		return true
	}
	return false
}

// egressRootReplaceable reporta si la cola raiz de la boca se puede
// reemplazar con seguridad.
func egressRootReplaceable(port string) bool {
	return egressRootReplaceableFrom(tcQdiscShow(port))
}

// ratePercentToKbps convierte un porcentaje del ancho de enlace a kbit/s
// (funcion pura, testeable). Velocidades <= 0 se tratan como 1000 Mb/s
// (boca sin enlace, mismo criterio que storm).
func ratePercentToKbps(speedMbps, percent int) int {
	if speedMbps <= 0 {
		speedMbps = 1000
	}
	return speedMbps * 1000 * percent / 100
}

// parseTbfRateKbps extrae el rate de la salida de `tc qdisc show` en
// kbit/s (0 si no hay tbf). `tc` imprime "rate 100Mbit" aunque se
// configure 100000kbit (funcion pura, testeable).
func parseTbfRateKbps(show string) int {
	for _, line := range strings.Split(show, "\n") {
		if !strings.Contains(line, "qdisc tbf") {
			continue
		}
		fields := strings.Fields(line)
		for i, f := range fields {
			if f == "rate" && i+1 < len(fields) {
				return parseTcRateValue(fields[i+1])
			}
		}
	}
	return 0
}

// parseTcRateValue interpreta "100Mbit", "50000Kbit", "50000kbit" como
// numero entero de kbit/s (funcion pura, testeable).
func parseTcRateValue(val string) int {
	mult := 1
	if strings.HasSuffix(val, "Mbit") {
		mult = 1000
		val = strings.TrimSuffix(val, "Mbit")
	}
	val = strings.TrimSuffix(val, "Kbit")
	val = strings.TrimSuffix(val, "kbit")
	v, err := strconv.Atoi(val)
	if err != nil {
		return 0
	}
	return v * mult
}

// loadRateConfigs lee /etc/netgrip/rate.conf, una boca por linea:
//
//	lan20=10,25
//
// (entrada,salida en %; una entrada 0,0 no se guarda).
func loadRateConfigs() map[string]ratePortConfig {
	configs := map[string]ratePortConfig{}
	data, err := os.ReadFile(rateConfPath)
	if err != nil {
		return configs
	}
	return parseRateConfigs(string(data))
}

// parseRateConfigs interpreta el contenido del fichero (funcion pura,
// testeable).
func parseRateConfigs(text string) map[string]ratePortConfig {
	configs := map[string]ratePortConfig{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		ing, eg, ok := strings.Cut(strings.TrimSpace(val), ",")
		if !ok {
			continue
		}
		ingN, err1 := strconv.Atoi(strings.TrimSpace(ing))
		egN, err2 := strconv.Atoi(strings.TrimSpace(eg))
		if err1 != nil || err2 != nil || ingN < 0 || ingN > 100 || egN < 0 || egN > 100 {
			continue
		}
		port := strings.TrimSpace(key)
		if port != "" {
			configs[port] = ratePortConfig{ingress: ingN, egress: egN}
		}
	}
	return configs
}

func saveRateConfig(port string, ingress, egress int) {
	configs := loadRateConfigs()
	if ingress == 0 && egress == 0 {
		delete(configs, port)
	} else {
		configs[port] = ratePortConfig{ingress: ingress, egress: egress}
	}
	writeRateConfigs(configs)
}

func removeRateConfig(port string) {
	configs := loadRateConfigs()
	delete(configs, port)
	writeRateConfigs(configs)
}

func writeRateConfigs(configs map[string]ratePortConfig) {
	os.MkdirAll(filepath.Dir(rateConfPath), 0755)
	ports := make([]string, 0, len(configs))
	for p := range configs {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	var lines []string
	for _, p := range ports {
		c := configs[p]
		lines = append(lines, fmt.Sprintf("%s=%d,%d", p, c.ingress, c.egress))
	}
	content := strings.Join(lines, "\n")
	if len(lines) > 0 {
		content += "\n"
	}
	os.WriteFile(rateConfPath, []byte(content), 0600)
}
