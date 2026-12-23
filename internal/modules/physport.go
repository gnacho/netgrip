package modules

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Configuracion fisica por puerto (#485): negociacion, velocidad/duplex,
// EEE, MTU y diagnostico de modulos SFP. Todo via ethtool (ethtool-full en
// OpenWrt) y sysfs; los errores del driver se devuelven limpios, sin stack.

type LinkMode struct {
	SpeedMbps int    `json:"speed_mbps"`
	Duplex    string `json:"duplex"`
}

// SFPInfo es el resultado de `ethtool -m`: datos del EEPROM del modulo y
// lecturas DOM. State distingue: module (modulo presente), empty (jaula sin
// modulo), unsupported (puerto sin EEPROM, ej. cobre) y error.
type SFPInfo struct {
	State      string  `json:"state"`
	Identifier string  `json:"identifier,omitempty"`
	Vendor     string  `json:"vendor,omitempty"`
	PN         string  `json:"pn,omitempty"`
	SN         string  `json:"sn,omitempty"`
	Date       string  `json:"date,omitempty"`
	TempC      float64 `json:"temp_c,omitempty"`
	Voltage    float64 `json:"voltage,omitempty"`
	BiasMA     float64 `json:"bias_ma,omitempty"`
	TxPowerMW  float64 `json:"tx_power_mw,omitempty"`
	TxPowerDBM float64 `json:"tx_power_dbm,omitempty"`
	RxPowerMW  float64 `json:"rx_power_mw,omitempty"`
	RxPowerDBM float64 `json:"rx_power_dbm,omitempty"`
}

type PhysPort struct {
	Name      string     `json:"name"`
	Autoneg   bool       `json:"autoneg"`
	SpeedMbps int        `json:"speed_mbps"`
	Duplex    string     `json:"duplex"`
	Supported []LinkMode `json:"supported"`
	// PartnerMaxMbps es el techo que anuncia el otro extremo
	// ("Link partner advertised link modes"): 0 si el driver no lo reporta.
	// Una boca de 1 G con un aparato de 100 Mb negocia a 100 y no tiene
	// nada que arreglar (#612).
	PartnerMaxMbps int  `json:"partner_max_mbps,omitempty"`
	EeeSupported   bool `json:"eee_supported"`
	EeeEnabled     bool `json:"eee_enabled"`
	// EeeWritable es false en switches Realtek DSA (rtl83xx/rtl93xx):
	// `ethtool --set-eee` reinicia el SoC (bug del driver, verificado en un
	// rtl9311, #485), asi que la UI muestra el estado en solo lectura.
	EeeWritable  bool     `json:"eee_writable"`
	MTU          int      `json:"mtu"`
	MTUMax       int      `json:"mtu_max"`
	MTUSupported bool     `json:"mtu_supported"`
	SFP          *SFPInfo `json:"sfp,omitempty"`
}

type PhysPortsProbe struct {
	Applicable bool       `json:"applicable"`
	Ports      []PhysPort `json:"ports"`
}

// ProbePhysPorts sondea cada puerto del bridge. Sin bridge no aplica. El
// techo de MTU se descubre una sola vez por probe (el primer puerto): se
// intenta 1522 y se revierte a 1500; si el driver lo rechaza, ningun puerto
// del chip lo soporta.
func ProbePhysPorts() *PhysPortsProbe {
	ports := bridgePortList()
	probe := &PhysPortsProbe{Applicable: false, Ports: []PhysPort{}}
	if len(ports) == 0 {
		return probe
	}
	probe.Applicable = true
	mtuSupported := probeMTUCeiling(ports[0])
	eeeWritable := eeeWritableFn()
	for _, name := range ports {
		p := PhysPort{Name: name, Supported: []LinkMode{}, MTUSupported: mtuSupported, MTUMax: 1500, EeeWritable: eeeWritable}
		if mtuSupported {
			p.MTUMax = 1522
		}
		if data, err := os.ReadFile("/sys/class/net/" + name + "/mtu"); err == nil {
			p.MTU, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		p.Autoneg, p.SpeedMbps, p.Duplex, p.Supported, p.PartnerMaxMbps = ethtoolPort(name)
		p.EeeSupported, p.EeeEnabled = ethtoolEEE(name)
		if sfp := ethtoolModule(name); sfp != nil {
			p.SFP = sfp
		}
		probe.Ports = append(probe.Ports, p)
	}
	return probe
}

var linkModeRe = regexp.MustCompile(`^(\d+)base[TFX]/([A-Za-z]+)`)

// ethtoolPort parsea la salida de `ethtool <dev>`: negociacion, velocidad y
// duplex actuales y modos soportados. Un puerto caido contesta "Speed:
// Unknown!": se devuelve 0 y la UI lo muestra como sin enlace.
//
// El slice de modos NUNCA es nulo (#534): un nil se serializa como null en
// JSON y la banda de detalle hacia modes.length sobre el, tirando el panel
// entero. Pasa en cualquier target sin ethtool instalado (rt-lab) y en un
// puerto cuyo bloque "Supported link modes" viene vacio, asi que la garantia
// vive aqui, en el unico borde que produce el valor.
func ethtoolPort(dev string) (autoneg bool, speedMbps int, duplex string, supported []LinkMode, partnerMax int) {
	out, err := ethtoolOutputFn(dev)
	if err != nil {
		return false, 0, "", []LinkMode{}, 0
	}
	autoneg, speedMbps, duplex, supported = parseEtoolOutput(string(out))
	if supported == nil {
		supported = []LinkMode{}
	}
	return autoneg, speedMbps, duplex, supported, parsePartnerMax(string(out))
}

// parsePartnerMax lee "Link partner advertised link modes" y devuelve la
// velocidad maxima que anuncia el otro extremo, o 0 cuando el driver no lo
// reporta (o contesta "Not reported"). Sirve para no marcar como degradada
// una boca de 1 G conectada a un aparato de 100 Mb (#612): ahi 100 es lo
// maximo posible, no un cable malo.
func parsePartnerMax(output string) int {
	inPartner := false
	max := 0
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		// Algunas versiones de ethtool usan el singular "link mode".
		if strings.HasPrefix(line, "Link partner advertised link mode") {
			inPartner = true
			if i := strings.Index(line, ":"); i >= 0 {
				max = maxLinkModeSpeed(max, parseLinkModes(line[i+1:]))
			}
			continue
		}
		if !inPartner {
			continue
		}
		if linkModeRe.MatchString(line) {
			max = maxLinkModeSpeed(max, parseLinkModes(line))
			continue
		}
		inPartner = false
	}
	return max
}

func maxLinkModeSpeed(max int, modes []LinkMode) int {
	for _, m := range modes {
		if m.SpeedMbps > max {
			max = m.SpeedMbps
		}
	}
	return max
}

// ethtoolOutputFn aisla la ejecucion de ethtool para que los tests puedan
// forzar el fallo del binario ausente (#534).
var ethtoolOutputFn = func(dev string) ([]byte, error) {
	return deadlineOutput("ethtool", dev)
}

func parseEtoolOutput(output string) (autoneg bool, speedMbps int, duplex string, supported []LinkMode) {
	inSupported := false
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "Supported link modes:"):
			inSupported = true
			supported = append(supported, parseLinkModes(strings.TrimPrefix(line, "Supported link modes:"))...)
		case inSupported:
			// Las lineas de modos van indentadas; cualquier otra cosa cierra el bloque.
			if m := linkModeRe.FindStringSubmatch(line); m != nil {
				supported = append(supported, parseLinkModes(line)...)
			} else {
				inSupported = false
			}
		}
		if strings.HasPrefix(line, "Speed:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && strings.HasSuffix(fields[1], "Mb/s") {
				speedMbps, _ = strconv.Atoi(strings.TrimSuffix(fields[1], "Mb/s"))
			}
		}
		if strings.HasPrefix(line, "Duplex:") {
			fields := strings.Fields(line)
			// Puerto caido: "Duplex: Unknown! (255)". Se normaliza a "".
			if len(fields) >= 2 && !strings.HasPrefix(strings.ToLower(fields[1]), "unknown") {
				duplex = strings.ToLower(fields[1])
			}
		}
		if strings.HasPrefix(line, "Auto-negotiation:") {
			// Ojo: "Auto-negotiation" contiene "on"; se compara el valor.
			fields := strings.Fields(line)
			autoneg = len(fields) >= 2 && fields[1] == "on"
		}
	}
	return autoneg, speedMbps, duplex, dedupeLinkModes(supported)
}

func parseLinkModes(s string) []LinkMode {
	var modes []LinkMode
	for _, tok := range strings.Fields(s) {
		if m := linkModeRe.FindStringSubmatch(tok); m != nil {
			modes = append(modes, LinkMode{SpeedMbps: mustAtoi(m[1]), Duplex: strings.ToLower(m[2])})
		}
	}
	return modes
}

func dedupeLinkModes(modes []LinkMode) []LinkMode {
	seen := map[string]bool{}
	out := make([]LinkMode, 0, len(modes))
	for _, m := range modes {
		key := fmt.Sprintf("%d/%s", m.SpeedMbps, m.Duplex)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, m)
	}
	return out
}

func mustAtoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

// compatibleIsRealtekDSA detecta la familia de chips Realtek DSA en el
// `compatible` del devicetree (NUL-separado), p.ej.
// "linksys,lgs352c\0realtek,rtl9311-soc\0". Verificado en hardware real
// (#485): leer /sys/firmware/devicetree/base/compatible en el switch.
func compatibleIsRealtekDSA(content string) bool {
	for _, part := range strings.Split(content, "\x00") {
		part = strings.ToLower(part)
		if strings.Contains(part, "rtl83") || strings.Contains(part, "rtl93") {
			return true
		}
	}
	return false
}

// detectEeeWritable reporta si la plataforma permite escribir EEE. En los
// switches Realtek DSA (rtl83xx/rtl93xx) aplicar EEE reinicia el SoC (bug
// del driver rtl931x), asi que EEE se trata como de solo lectura. El
// resultado se cachea: el compatible no cambia en caliente.
func detectEeeWritable() bool {
	for _, path := range []string{
		"/sys/firmware/devicetree/base/compatible",
		"/proc/device-tree/compatible",
	} {
		if data, err := os.ReadFile(path); err == nil {
			return !compatibleIsRealtekDSA(string(data))
		}
	}
	return true
}

// eeeWritableFn envuelve la deteccion para que los tests puedan forzar la
// plataforma sin tocar sysfs.
var eeeWritableFn = sync.OnceValue(detectEeeWritable)

// ethtoolEEE devuelve (soportado, activado). Sin modos EEE soportados el
// hardware no tiene EEE aunque el comando exista; es el criterio que usa la
// UI para mostrar u ocultar el toggle.
func ethtoolEEE(dev string) (supported bool, enabled bool) {
	out, err := deadlineOutput("ethtool", "--show-eee", dev)
	if err != nil {
		return false, false
	}
	return parseEeeOutput(string(out))
}

func parseEeeOutput(output string) (supported bool, enabled bool) {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "EEE status:") {
			// "disabled" contiene "enabled" como subcadena: se compara la
			// palabra completa, no el substring.
			fields := strings.Fields(line)
			enabled = len(fields) >= 3 && fields[2] == "enabled"
		}
		if strings.HasPrefix(line, "Supported EEE link modes:") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "Supported EEE link modes:"))
			if rest != "" && rest != "Not reported" {
				supported = true
			}
		}
	}
	return supported, enabled
}

// ethtoolModule detecta la capacidad SFP del puerto con `ethtool -m`: si
// devuelve datos o el error de jaula vacia, hay jaula; "not supported" es
// un puerto de cobre corriente.
func ethtoolModule(dev string) *SFPInfo {
	out, err := ethtoolModuleOutputFn(dev)
	if err != nil {
		msg := string(out)
		switch {
		// Sin ethtool en el target (rt-lab) la salida llega vacia: no es un
		// fallo al leer un modulo, es que no hay nada que leer, y pintar el
		// error en cada puerto RJ45 es ruido (#535). Igual que el cobre
		// corriente ("not supported"): sin seccion SFP.
		case strings.TrimSpace(msg) == "", strings.Contains(strings.ToLower(msg), "not supported"):
			return nil
		case strings.Contains(msg, "No such device"):
			return &SFPInfo{State: "empty"}
		default:
			return &SFPInfo{State: "error"}
		}
	}
	info := parseSFPEeprom(string(out))
	info.State = "module"
	return info
}

// ethtoolModuleOutputFn aisla la ejecucion de `ethtool -m` para que los tests
// fuercen los tres escenarios (#535): sin binario, puerto de cobre y jaula
// con modulo.
var ethtoolModuleOutputFn = func(dev string) ([]byte, error) {
	return deadlineCombined(deadlineProbe, "ethtool", "-m", dev)
}

var eepromKVRe = regexp.MustCompile(`^\s*([^:]+?)\s*:\s*(.*)$`)

// parseSFPEeprom parsea las lineas "Clave : valor" del EEPROM. Los valores
// de potencia vienen como "0.50 mW / -3.01 dBm".
func parseSFPEeprom(output string) *SFPInfo {
	info := &SFPInfo{}
	for _, raw := range strings.Split(output, "\n") {
		m := eepromKVRe.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		key, val := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		switch {
		case key == "Identifier":
			info.Identifier = val
		case key == "Vendor name":
			info.Vendor = val
		case key == "Vendor PN":
			info.PN = val
		case key == "Vendor SN":
			info.SN = val
		case strings.HasPrefix(key, "Date code"):
			info.Date = val
		case key == "Temperature":
			info.TempC = parseLeadingFloat(val)
		case key == "Supply voltage":
			info.Voltage = parseLeadingFloat(val)
		case key == "Laser bias current":
			info.BiasMA = parseLeadingFloat(val)
		case key == "TX power":
			info.TxPowerMW, info.TxPowerDBM = parsePower(val)
		case key == "RX power":
			info.RxPowerMW, info.RxPowerDBM = parsePower(val)
		}
	}
	return info
}

func parseLeadingFloat(s string) float64 {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

func parsePower(s string) (mw float64, dbm float64) {
	for _, part := range strings.Split(s, "/") {
		part = strings.TrimSpace(part)
		fields := strings.Fields(part)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		switch fields[1] {
		case "mW":
			mw = v
		case "dBm":
			dbm = v
		}
	}
	return mw, dbm
}

// probeMTUCeiling intenta subir el MTU del puerto a 1522 y lo revierte.
// Si el driver rechaza el cambio (EINVAL en este hardware), el chip no
// soporta jumbo frames y la UI muestra "no soportado" en vez de un error.
func probeMTUCeiling(dev string) bool {
	mtuPath := "/sys/class/net/" + dev + "/mtu"
	data, err := os.ReadFile(mtuPath)
	if err != nil {
		return false
	}
	orig := strings.TrimSpace(string(data))
	if err := os.WriteFile(mtuPath, []byte("1522"), 0644); err != nil {
		return false
	}
	if err := os.WriteFile(mtuPath, []byte(orig), 0644); err != nil {
		// No deberia pasar (ya escribimos antes); si pasa, al menos no mentimos.
		return true
	}
	return true
}

type PhysPortEdit struct {
	Name      string `json:"name"`
	Autoneg   *bool  `json:"autoneg,omitempty"`
	SpeedMbps *int   `json:"speed_mbps,omitempty"`
	Duplex    string `json:"duplex,omitempty"`
	MTU       *int   `json:"mtu,omitempty"`
	EEE       *bool  `json:"eee,omitempty"`
}

// SetPhysPort aplica la configuracion fisica pedida. Las escrituras van en
// el orden MTU (la mas probable de fallar) -> EEE -> negociacion/velocidad,
// asi el error que llega al usuario es del driver que realmente lo rechazo.
func SetPhysPort(e PhysPortEdit) error {
	if e.Name == "" {
		return fmt.Errorf("port name is required")
	}
	if !validNetdevName(e.Name) {
		return fmt.Errorf("invalid port name %q", e.Name)
	}
	if _, err := os.Stat("/sys/class/net/" + e.Name); err != nil {
		return fmt.Errorf("port %s not found", e.Name)
	}
	if e.MTU != nil {
		if err := setPhysPortMTU(e.Name, *e.MTU); err != nil {
			return err
		}
	}
	if e.EEE != nil {
		// Defensa en profundidad: la UI ya lo muestra en solo lectura, pero
		// un POST manual tambien debe rebotar (#485).
		if !eeeWritableFn() {
			return fmt.Errorf("EEE is read-only on this device (Realtek DSA)")
		}
		if err := setPhysPortEEE(e.Name, *e.EEE); err != nil {
			return err
		}
	}
	if e.Autoneg != nil {
		if err := setPhysPortAutoneg(e.Name, *e.Autoneg, e.SpeedMbps, e.Duplex); err != nil {
			return err
		}
	}
	return nil
}

func setPhysPortMTU(dev string, mtu int) error {
	if mtu < 576 || mtu > 9700 {
		return fmt.Errorf("MTU must be 576-9700")
	}
	if mtu > 1500 {
		if !probeMTUCeiling(dev) {
			return fmt.Errorf("MTU above 1500 is not supported by this device")
		}
	}
	out, err := deadlineCombined(deadlineAction, "ip", "link", "set", "dev", dev, "mtu", strconv.Itoa(mtu))
	if err != nil {
		return fmt.Errorf("MTU %d rejected by the driver on %s: %s", mtu, dev, execErrDetail(out, err))
	}
	return nil
}

// execErrDetail explica por que fallo un write contra el driver: el mensaje
// del propio driver si lo hay, y si la salida esta vacia (tipico: el binario
// no existe en este target) el error de ejecucion, para no enseñar al
// usuario un detalle vacio (#535).
func execErrDetail(out []byte, err error) string {
	if d := strings.TrimSpace(string(out)); d != "" {
		return d
	}
	return err.Error()
}

func setPhysPortEEE(dev string, enabled bool) error {
	// ethtool 6.15 (OpenWrt 25.12) rechaza "enabled"/"disabled" para eee y
	// acepta on/off; verificado en hardware real (#485).
	state := "off"
	if enabled {
		state = "on"
	}
	out, err := deadlineCombined(deadlineAction, "ethtool", "--set-eee", dev, "eee", state)
	if err != nil {
		return fmt.Errorf("EEE %s rejected on %s: %s", state, dev, execErrDetail(out, err))
	}
	return nil
}

func setPhysPortAutoneg(dev string, autoneg bool, speedMbps *int, duplex string) error {
	var args []string
	if autoneg {
		args = []string{"-s", dev, "autoneg", "on"}
	} else {
		speed := 0
		if speedMbps != nil {
			speed = *speedMbps
		}
		d := strings.ToLower(duplex)
		if speed <= 0 || (d != "full" && d != "half") {
			return fmt.Errorf("speed and duplex are required when auto-negotiation is off")
		}
		if speed != 10 && speed != 100 && speed != 1000 && speed != 2500 && speed != 10000 {
			return fmt.Errorf("speed must be 10, 100, 1000, 2500 or 10000 Mbps")
		}
		args = []string{"-s", dev, "autoneg", "off", "speed", strconv.Itoa(speed), "duplex", d}
	}
	out, err := deadlineCombined(deadlineAction, "ethtool", args...)
	if err != nil {
		return fmt.Errorf("link settings rejected on %s: %s", dev, execErrDetail(out, err))
	}
	return nil
}
