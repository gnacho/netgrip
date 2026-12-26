package modules

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestOptionalCatalogWellFormed(t *testing.T) {
	seen := map[string]bool{}
	re := regexp.MustCompile(`^[a-z0-9][a-z0-9+_.-]*$`)
	for _, e := range optionalCatalog {
		if seen[e.ID] {
			t.Fatalf("duplicate id: %s", e.ID)
		}
		seen[e.ID] = true
		if len(e.Packages) == 0 {
			t.Fatalf("%s: no packages", e.ID)
		}
		for _, p := range e.Packages {
			if !re.MatchString(p) {
				t.Fatalf("%s: invalid package name %q", e.ID, p)
			}
		}
		if e.I18nKey == "" || e.Module == "" {
			t.Fatalf("%s: missing i18n key or module", e.ID)
		}
	}
}

func TestOptionalCatalogCoversServices(t *testing.T) {
	// nft-qos is NOT here on purpose: the package does not exist in the
	// official feeds (verified on 25.12, see issue #138).
	want := []string{
		"wireguard-tools", "kmod-wireguard", "ddns-scripts",
		"openvpn-openssl", "openvpn-easy-rsa", "sqm-scripts",
		"nlbwmon", "tailscale", "adguardhome", "travelmate",
	}
	have := map[string]bool{}
	for _, e := range optionalCatalog {
		for _, p := range e.Packages {
			have[p] = true
		}
	}
	for _, w := range want {
		if !have[w] {
			t.Fatalf("catalog missing package %q", w)
		}
	}
}

func TestRemoveOptionalPackagesRejectsUnknownID(t *testing.T) {
	if _, err := RemoveOptionalPackages([]string{"does-not-exist"}); err == nil {
		t.Fatal("expected error for unknown id")
	}
}

func TestRemoveOptionalPackagesRefusesForeignNames(t *testing.T) {
	// The whitelist must never expose base-system packages: unknown ids are
	// rejected even if they look like real package names.
	for _, id := range []string{"dropbear", "kmod-nft-core", "firewall4"} {
		if _, err := RemoveOptionalPackages([]string{id}); err == nil {
			t.Fatalf("expected rejection for %q", id)
		}
	}
}

func TestInstallOptionalPackagesRejectsUnknownID(t *testing.T) {
	if _, err := InstallOptionalPackages([]string{"does-not-exist"}); err == nil {
		t.Fatal("expected error for unknown id")
	}
}

func TestResolveOptionalPackageIDsEmpty(t *testing.T) {
	if _, err := ResolveOptionalPackageIDs(nil); err == nil {
		t.Errorf("empty ids must fail instead of returning a silent empty job")
	}
	if _, err := ResolveOptionalPackageIDs([]string{}); err == nil {
		t.Errorf("empty ids must fail instead of returning a silent empty job")
	}
}

func TestApkAvailableFrom(t *testing.T) {
	// Real `apk search -x` output: one name-version line per match, and
	// variants answer for the plain name (snmpd -> snmpd-nossl/snmpd-ssl).
	out := strings.Join([]string{
		"adguardhome-1.0.0-r1",
		"curl-8.23.0-r2",
		"nlbwmon-2025.06.02~29236be6-r2",
		"snmpd-nossl-5.9.5.2-r2",
		"snmpd-ssl-5.9.5.2-r2",
		"tailscale-1.104.6-r1",
		"",
	}, "\n")
	got := apkAvailableFrom([]string{"adguardhome", "nlbwmon", "netifyd", "snmpd", "tailscale", "zlib"}, out)
	want := map[string]bool{
		"adguardhome": true,
		"nlbwmon":     true,
		"netifyd":     false,
		"snmpd":       true,
		"tailscale":   true,
		"zlib":        false,
	}
	for name, available := range want {
		if got[name] != available {
			t.Fatalf("%s: available=%v, want %v", name, got[name], available)
		}
	}
}

func TestApkAvailableFromRequiresDashSeparator(t *testing.T) {
	// A shorter name must not be satisfied by a longer one that happens to
	// share its prefix: the version separator is what makes it the same name.
	if got := apkAvailableFrom([]string{"netify"}, "netifyd-4.4.7-r2\n"); got["netify"] {
		t.Fatal("netify must not be reported available by netifyd")
	}
}

func TestOptionalPkgAvailableNeedsEveryPackage(t *testing.T) {
	entry := OptionalPkg{ID: "usbstorage", Packages: []string{"kmod-usb-storage", "block-mount"}}
	if optionalPkgAvailable(entry, map[string]bool{"kmod-usb-storage": true, "block-mount": false}) {
		t.Fatal("one missing package must make the entry unavailable")
	}
	if !optionalPkgAvailable(entry, map[string]bool{"kmod-usb-storage": true, "block-mount": true}) {
		t.Fatal("entry with every package available must be available")
	}
}

func TestOptionalCatalogCoversUSBWan(t *testing.T) {
	// The USB WAN page (#1102) needs a driver before any interface exists,
	// and the feed tab refuses every kmod- name, so the catalog is the only
	// way in (#1565).
	want := map[string][]string{
		"usbwan":    {"kmod-usb-net-rndis", "kmod-usb-net-cdc-ether", "kmod-usb-net-cdc-ncm"},
		"usbmodem":  {"uqmi", "umbim", "comgt", "kmod-usb-net-qmi-wwan", "kmod-usb-net-cdc-mbim", "kmod-usb-serial-option"},
		"usbiphone": {"kmod-usb-net-ipheth", "usbmuxd"},
	}
	for id, pkgs := range want {
		var entry *OptionalPkg
		for i := range optionalCatalog {
			if optionalCatalog[i].ID == id {
				entry = &optionalCatalog[i]
				break
			}
		}
		if entry == nil {
			t.Fatalf("catalog has no %q entry", id)
		}
		have := map[string]bool{}
		for _, p := range entry.Packages {
			have[p] = true
		}
		for _, p := range pkgs {
			if !have[p] {
				t.Errorf("%s: missing package %q", id, p)
			}
		}
	}
}

// Los paquetes del catalogo que empiezan por kmod- son justo los que la
// pestaña de paquetes del feed rechaza: si alguien "arregla" el hueco
// quitando el prefijo de la lista de denegacion, abriria tambien el borrado,
// y quitar kmod-nft-core desde ahi tira el cortafuegos.
func TestCatalogKmodsAreTheOnesTheFeedTabRefuses(t *testing.T) {
	kmods := 0
	for _, e := range optionalCatalog {
		for _, p := range e.Packages {
			if !strings.HasPrefix(p, "kmod-") {
				continue
			}
			kmods++
			if !pkgDenied(p) {
				t.Errorf("%s: %q ya no lo rechaza la pestaña del feed, el catalogo deja de ser la unica via", e.ID, p)
			}
		}
	}
	if kmods < 5 {
		t.Fatalf("solo %d kmods en el catalogo: la prueba dejo de medir nada", kmods)
	}
}

// Los modulos base compartidos no se listan: el borrado de una entrada hace
// pkg_del de TODOS sus paquetes, y kmod-usb-net lo usan los demas drivers de
// red por USB (kmod-usb-serial, igual con los serie).
func TestCatalogLeavesSharedUSBBaseModulesOut(t *testing.T) {
	shared := map[string]bool{"kmod-usb-net": true, "kmod-usb-serial": true, "kmod-usb-serial-wwan": true, "kmod-usb-core": true}
	for _, e := range optionalCatalog {
		for _, p := range e.Packages {
			if shared[p] {
				t.Errorf("%s: lista el modulo base compartido %q, que el borrado arrastraria", e.ID, p)
			}
		}
	}
}

// Cada driver que el backend pide por su nombre en un mensaje de error tiene
// que estar en el catalogo: si no, el mensaje manda a instalar algo que desde
// el panel no se puede instalar, que era exactamente el defecto de #1565.
func TestEveryDriverTheWwanErrorsAskForIsInTheCatalog(t *testing.T) {
	src, err := os.ReadFile("wwan.go")
	if err != nil {
		t.Fatalf("no se pudo leer wwan.go: %v", err)
	}
	asked := regexp.MustCompile(`\(install [a-z0-9+_.-]+ and (kmod-[a-z0-9+_.-]+)\)`).FindAllStringSubmatch(string(src), -1)
	if len(asked) < 3 {
		t.Fatalf("solo %d mensajes casados: la prueba dejo de medir nada", len(asked))
	}
	have := map[string]bool{}
	for _, e := range optionalCatalog {
		for _, p := range e.Packages {
			have[p] = true
		}
	}
	for _, m := range asked {
		if !have[m[1]] {
			t.Errorf("wwan.go manda instalar %q y el catalogo no lo ofrece", m[1])
		}
	}
}

// El defecto de #1567: el sondeo aceptaba cdc_ncm (un Pixel 6 o mas nuevo
// comparte datos por ahi, no por RNDIS) y el catalogo no traia su driver, asi
// que la pagina esperaba para siempre una interfaz que no podia aparecer. La
// tabla es solo de moviles: los chipsets de adaptador USB-Ethernet no los
// promete la pagina y cada uno trae su paquete con otro nombre.
func TestPhoneTetheringDriversHaveTheirPackage(t *testing.T) {
	phones := []struct {
		driver, pkg, what string
	}{
		{"rndis_host", "kmod-usb-net-rndis", "Android por RNDIS"},
		{"cdc_ncm", "kmod-usb-net-cdc-ncm", "Android por NCM (Pixel 6 en adelante)"},
		{"ipheth", "kmod-usb-net-ipheth", "iPhone"},
	}
	inCatalog := map[string]bool{}
	for _, e := range optionalCatalog {
		for _, p := range e.Packages {
			inCatalog[p] = true
		}
	}
	for _, c := range phones {
		if !inCatalog[c.pkg] {
			t.Errorf("%s: el catalogo no trae %q, el panel no puede hacer que aparezca la interfaz", c.what, c.pkg)
		}
		// El sondeo tiene que darle un protocolo: los dos primeros estan en
		// el mapa, ipheth cae al dhcp de los drivers desconocidos, que es lo
		// que quiere.
		if _, ok := modemDrivers[c.driver]; ok {
			t.Errorf("%s: %q esta en modemDrivers, el panel pediria un protocolo que no necesita", c.what, c.driver)
		}
	}
}

// usbmuxd no es un driver, es un demonio: sin el, el iPhone no se empareja y
// no aparece ninguna interfaz. Si se ofrece en el catalogo, el borrado tiene
// que pararlo como con el resto de servicios (#1567).
func TestTheIPhoneEntryStopsItsDaemonOnRemoval(t *testing.T) {
	var entry *OptionalPkg
	for i := range optionalCatalog {
		if optionalCatalog[i].ID == "usbiphone" {
			entry = &optionalCatalog[i]
			break
		}
	}
	if entry == nil {
		t.Fatal("catalog has no \"usbiphone\" entry")
	}
	svc, ok := optionalServices[entry.Module]
	if !ok {
		t.Fatalf("el modulo %q no tiene servicio en optionalServices: el borrado dejaria usbmuxd corriendo", entry.Module)
	}
	// El init se llama usbmuxd en el paquete oficial (utils/usbmuxd/Makefile
	// de openwrt/packages: INSTALL_BIN ./files/usbmuxd.init .../init.d/usbmuxd).
	if svc != "usbmuxd" {
		t.Errorf("servicio %q: el paquete oficial instala /etc/init.d/usbmuxd", svc)
	}
}
