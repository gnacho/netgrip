# NetGrip

<p align="center">
  <a href="README.md">English</a> |
  <a href="README.es.md">Español</a>
</p>

<p align="center">
  <a href="https://netgrip.cloudless.club"><img alt="Sitio web" src="https://img.shields.io/badge/website-netgrip.cloudless.club-2E6BE6"></a>
  <a href="https://demo.netgrip.cloudless.club"><img alt="Demo en vivo" src="https://img.shields.io/badge/demo-demo.netgrip.cloudless.club-0D9488"></a>
  <a href="https://github.com/gnacho/netgrip/releases"><img alt="Release" src="https://img.shields.io/github/v/release/gnacho/netgrip"></a>
  <a href="https://github.com/gnacho/netgrip/releases"><img alt="Descargas" src="https://img.shields.io/github/downloads/gnacho/netgrip/total"></a>
  <a href="LICENSE"><img alt="Licencia" src="https://img.shields.io/github/license/gnacho/netgrip"></a>
</p>

<p align="center">
  <strong>Cada servicio de tu router OpenWrt, detrás de un interruptor que
  puede pulsar tu familia.</strong><br>
  NetGrip es un panel independiente que corre en el propio router:
  WireGuard, WiFi de invitados, QoS, DNS y más, un clic cada uno, con
  snapshot, comprobación de salud y rollback automático si algo sale mal.<br>
  <strong>Un solo binario estático, 4 MB instalado, interfaz incluida.</strong>
</p>

<p align="center">
  <a href="https://demo.netgrip.cloudless.club"><strong>Prueba la demo en vivo</strong></a> ·
  <a href="https://netgrip.cloudless.club"><strong>Visita la web</strong></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/hero-es-dark.png">
    <img alt="Resumen de NetGrip: tarjetas de sistema y WAN, gráfico de tráfico en vivo y panel de puertos ethernet, en tema claro" src="assets/hero-es-light.png" width="800">
  </picture>
</p>

## Míralo antes de instalarlo

- **[demo.netgrip.cloudless.club](https://demo.netgrip.cloudless.club)** corre
  el panel real con datos de ejemplo: pulsa cada interruptor, abre cada
  tarjeta, no se aplica nada en ningún sitio.
- **[netgrip.cloudless.club](https://netgrip.cloudless.club)** lista
  **todas y cada una de las funcionalidades**, pantalla a pantalla, con el
  razonamiento detrás de cada una.

## ¿Por qué NetGrip?

Seguía entregándoles routers OpenWrt a personas que solo quieren WiFi y una
VPN que funcionen. La interfaz web de serie de OpenWrt es una herramienta
para ingenieros: cada toggle te pide una sección, una interfaz y una opción. Los portales del fabricante son
más amables, pero son apps cerradas que solo funcionan en su firmware. Yo
quería la máquina intermedia: el router de verdad, detrás de botones que
pueda pulsar un familiar. NetGrip toma los servicios que OpenWrt ya expone vía
rpcd y les pone un interruptor delante. Lo pulsas, y NetGrip hace snapshot
de la config, aplica el cambio, espera, comprueba que el servicio levantó, y
se deshace solo si no fue así.

Cuatro reglas lo dan forma:

- **Vive en el router.** Un único binario Go estático con la UI embebida,
  **4 MB instalado** (la release lo publica empaquetado con UPX y también
  sin empaquetar), empaquetado como `.apk`/`.ipk` real de OpenWrt que
  sobrevive al sysupgrade. Sin contenedores, sin caja extra, sin Node en un
  router, sin PHP ni Python en ningún sitio, y sin otra pila web: sirve su
  propia UI y
  habla directo con rpcd/ubus de OpenWrt. Sus dependencias extra son
  `ethtool-full` y `rpcd-mod-rpcsys`.
- **Seguro por construcción.** Cada cambio pasa por un executor con
  allowlist, con snapshot de config y rollback automático. El panel no puede
  salirse del camino trazado.
- **Se adapta al dispositivo.** El mismo binario lee la caja donde corre y
  muestra solo lo que aplica allí: un router, un punto de acceso o un switch
  gestionado reciben cada uno las pantallas que tienen sentido, y lo que
  necesita algo que esa caja no tiene (una radio, un uplink, un paquete)
  simplemente se aparta.
- **Sin cuentas nuevas.** El login se valida contra rpcd por el socket de
  ubus, la misma sesión de administración del propio router, así que no hay
  que instalar ningún panel web ni servidor web; un admin por router, nada
  extra que administrar. AGPL-3.0, sin premium de ningún tipo.

## Qué te llevas

**Un resumen que responde a "¿está todo bien?"** Salud del sistema, estado
WAN y tráfico en vivo en una sola pantalla, más un chasis ethernet con
estado por puerto, nombres de dispositivo y detección de switches no
gestionados. Es la captura de arriba.

**Clientes que se pueden gestionar de verdad.** Cada estación con velocidad
y señal, reservas de IP en un clic, bloqueo y límites de ancho de banda por
dispositivo.

<p align="center">
  <img alt="Página de clientes: tabla ordenable con nombres, tipo de conexión, señal y uso por cliente" src="assets/screenshot-clients-es.png" width="800">
</p>

**Una tarjeta por servicio, cada una con su interruptor real.** WireGuard
(peers con código QR) y OpenVPN (`.ovpn` listo para descargar), DNS con
protección rebind, SQM basado en cake con nota de bufferbloat, DDNS, WiFi
de invitados e IoT en subredes aisladas, reenvío de puertos y un conmutador
router/AP que mueve el rol WAN sin editar `network` y `firewall` a mano.

<p align="center">
  <img alt="Página de servicios con tarjetas de WireGuard, DDNS, SQM y el firewall visual" src="assets/screenshot-services-es.png" width="800">
</p>

**Cuidado del sistema sin ceremonia.** Acceso y sesión, tarjetas de
seguridad, asistente de primer arranque, auto-actualización (el panel se
actualiza a sí mismo en el sitio, sin reinstalar), actualizaciones de
firmware vía owut/ASU que reconstruyen la imagen con tus paquetes dentro, y
la malla de roaming dibujada como grafo radial vía usteer.

<p align="center">
  <img alt="Página de sistema con acceso, seguridad, modo Router/AP y tarjetas de actualización" src="assets/screenshot-system-es.png" width="800">
</p>

**Y más:** análisis de tráfico avanzado por aplicación (netifyd) con
timeline de 24 h, e interfaz en quince idiomas que cambia en un clic. Y esto todavía no es
todo: **[en la web están todas las
funcionalidades](https://netgrip.cloudless.club)**, cada una con sus
capturas a tamaño real.

**Agente de NetPulse integrado.** El mismo binario reporta métricas, eventos
WiFi y clientes a [NetPulse](https://netpulse.cloudless.club): el router
aparece etiquetado como NetGrip en su flota sin instalar nada más. También
informa paso a paso del avance de una auto-actualización pedida desde NetPulse.
Es una capacidad adicional, no un requisito: si no usas NetPulse, nada cambia.
Un servidor encontrado en la red local aparece en Ajustes y solo se usa cuando un
owner lo confirma, y la búsqueda se puede apagar.

**MQTT y Home Assistant, si los quieres.** Opcional y desactivado por defecto:
apúntalo a un broker MQTT y Home Assistant descubre el router solo. Publica el
estado en `netgrip/<router>/state` y crea **23 entidades**: 17 sensores (CPU,
núcleo más cargado, temperatura, memoria, uptime, modo, versión, clientes
totales/WiFi/cable/débil, señal WiFi mínima y media, tasa de entrada y salida y
totales recibidos y enviados de la red local), 4 interruptores (WiFi de
invitados, banIP, IPv6 y SQM) y 2 botones (recargar los feeds de banIP y
reiniciar). Los interruptores y botones actúan: Home Assistant manda la orden
por `netgrip/<router>/command/...` y el router contesta en
`netgrip/<router>/result`.

Se configura desde la tarjeta MQTT de la página Sistema, o escribiendo
`/etc/netgrip/mqtt.env` (permisos 600). La tarjeta prueba la conexión antes
de guardar, y un servidor de NetPulse puede enviarle la configuración del
broker al router (aplicada con el mismo snapshot-y-rollback que cualquier
otro cambio). Con TLS: el certificado se verifica contra las raíces del
sistema, con una casilla para aceptar uno autofirmado. No se
publica nada hasta que lo actives.

Publica las órdenes sin `retain`, que es como lo hacen las entidades que NetGrip
crea en Home Assistant. El broker vuelve a entregar una orden retenida cada vez
que el router se conecta, también tras un reinicio. Un ON u OFF retenido de WiFi
de invitados, banIP, IPv6 o SQM se aplica de nuevo cada vez y sustituye lo que
hayas cambiado en el panel entretanto, así que ahí usa `retain` solo para fijar
un estado. Un reinicio o una recarga de banIP retenidos que llegan al conectar
se ignoran.

Para borrar una orden retenida, desactiva "MQTT activo" en la tarjeta y pulsa
"Guardar": el router sigue conectado hasta que guardas. Después publica un
mensaje vacío y retenido en el mismo topic, vuelve a activarlo y guarda:

```sh
mosquitto_pub -h <broker> -r -n -t 'netgrip/<router>/command/<orden>'
```

`<orden>` es `guest_wifi`, `banip`, `ipv6`, `sqm` o `reboot`. Mientras el router
está conectado también recibe ese mensaje vacío como una orden: en `reboot`
reinicia el router, y en las demás no cambia nada y avisa de un error en
`netgrip/<router>/result`.

**Asistentes de IA (MCP), si los quieres.** NetGrip puede exponer un
endpoint local de [MCP](https://modelcontextprotocol.io/) para que un
asistente de IA consulte el estado del router en su propio vocabulario.
Está desactivado por defecto y todas las tools son de solo lectura:

1. Actívalo y pon un token:
   `uci set netgrip.mcp='mcp'; uci set netgrip.mcp.enabled=1; uci set netgrip.mcp.token=<aleatorio largo>; uci commit netgrip`
   (el primer comando crea la sección; un `uci set netgrip.mcp.enabled=1`
   directo en una instalación nueva falla con "Invalid argument").
2. Apunta tu cliente MCP a `http://<router>:8080/mcp` (o el puerto que use
   el panel) y envía el token como `Authorization: Bearer <token>`.

El endpoint nunca acepta la cookie de sesión del navegador, responde 404
mientras está desactivado y tiene rate limit por IP (60 peticiones/minuto
por defecto, ajustable con `uci set netgrip.mcp.rate_per_min=<n>`). Las
diez tools leen las mismas sondas y cachés que el panel y cada llamada queda en
el log: `server_status`, `list_clients`, `wireless_status`, `wan_status`,
`multiwan_status`, `list_leases`, `list_devices`, `channel_recommendation`
(sugerencia determinista de canal por radio, nunca aplica nada),
`wifi_schedule_status` y `snmp_status`.

## Lista de funcionalidades

| Área | Qué te llevas |
| --- | --- |
| Resumen | Salud del sistema, estado WAN, gráfica de tráfico en vivo, chasis ethernet por puerto, detección de switch no gestionado |
| Clientes | Velocidad y señal por estación, IPs reservadas, bloqueo, límite de ancho de banda por dispositivo |
| Puertos de red | Admin, notas y PoE por boca, VLANs, LAG, STP, SFP, espejo, storm control y límites de tasa |
| LAN y DHCP | Reservas, rango, tiempo de concesión |
| IPv6 | Servidor / relay, DNS anunciado |
| Dual WAN | Políticas y reparto de mwan3 |
| Modo router / AP | Mover el rol WAN sin editar network y firewall a mano |
| WiFi | SSID, WPA2/WPA3, canal y ancho, potencia, separar o unificar bandas, red oculta |
| WiFi invitados e IoT | Subredes aisladas, un interruptor cada una |
| Malla / roaming | Grafo radial, 802.11r/k/v vía usteer |
| VPN | VPN de salida para toda la casa, WireGuard (servidor + cliente, peers con QR) y OpenVPN (servidor + cliente, descarga .ovpn). La app fuera de casa por tu propio servidor FRP |
| DNS | Protección contra rebinding |
| QoS | SQM/cake con nota de bufferbloat |
| DDNS | Actualización DNS dinámica |
| Redirección de puertos | Redirects DNAT |
| UPnP | miniupnpd / NAT-PMP |
| Firewall | Reglas de tráfico y políticas de zona |
| Control parental | Horarios de internet por dispositivo |
| Tráfico | Análisis por aplicación (netifyd), línea de 24 h |
| Historial de uso | Totales diarios y mensuales (vnstat + nlbwmon) |
| Protección | Feeds de banIP y detección de AdGuard Home |
| Almacenamiento USB | Montar y desmontar discos, compartición SMB (ksmbd o samba), DLNA |
| Asistente inicial | Configuración guiada |
| Auto-actualización | Actualización en sitio con firma del binario verificada |
| Firmware | Reconstrucción owut/ASU con tus paquetes dentro |
| Seguridad | Snapshots de config, rollback automático, temporizador de confirmación anti-bloqueo |
| Copia de seguridad | Descargar y restaurar la config |
| Diagnóstico | Autodiagnóstico, ping, traceroute, DNS y TCP, test de cable |
| Flota | Comprobar, adoptar y actualizar en lote los demás routers NetGrip de la red, reiniciarlos todos, compartir una plantilla de SQM o WiFi y avisar cuando uno se cae |
| Servicios locales | Atajos a los servicios self-hosted que corren en tu LAN |
| Administración | Acceso, sesión, seguridad, contraseña, reinicio programado |
| Software | Lista de paquetes vía apk/opkg |
| Logs | Log del sistema |
| Auditoría | Quién cambió qué, con el token que lo hizo |
| MQTT / Home Assistant | Discovery + 23 entidades (sensores, interruptores, botones) |
| Avisos | Telegram, ntfy y email (SMTP, contraseña de escritura única) |
| Agente de NetPulse | Telemetría de flota integrada, opcional |
| MCP | Endpoint con token Bearer y tools de solo lectura para agentes |
| Idioma | ES / EN |

## Ponlo en tu router

Requisitos: un target amd64, ARM64, ARMv5/6/7, MIPS little-endian o MIPS
big-endian compatible, con OpenWrt 24.10 o 25.12. El instalador consulta al
gestor de paquetes la arquitectura exacta del router y elige el paquete y ABI
Go genérico correspondientes. El panel escucha en el puerto 8090 y entra con
la contraseña de root del router, que se le pregunta a rpcd por el socket de
ubus, el demonio que hay detrás de las herramientas del propio router. No hace
falta ningún panel web ni ningún servidor web delante, y rpcd viene con el
paquete.

SSH al router y ejecuta:

```sh
wget -qO- https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
```

El script elige el paquete correcto para la arquitectura y el gestor del
router (`apk` en OpenWrt 25.12+, `opkg` en 24.10), instala la última
release, habilita y arranca el servicio, e imprime la URL del panel. El
instalador necesita un `wget` o `curl` compatible con HTTPS. En OpenWrt 25.12,
si `wget` no puede descargar los assets de GitHub, instala `wget-ssl` con
`apk add wget-ssl` y vuelve a intentarlo. ¿Prefieres revisarlo antes? Lee
[install.sh](install.sh). Para fijar
versión: `NETGRIP_VERSION=vX.Y.Z sh install.sh`.

Abre `http://<ip-del-router>:8090` y entra con el mismo usuario y contraseña
la contraseña de root del router.

<details>
<summary><strong>Instalación manual (paquetes)</strong></summary>

Descarga el paquete correcto desde la página de
[releases](https://github.com/gnacho/netgrip/releases/latest) y, en el
router:

```sh
# OpenWrt 25.12: comprueba la arquitectura nativa antes de elegir el paquete
cat /etc/apk/arch
# Los targets existentes conservan el sufijo ABI (p. ej. arm64); Pi 4 usa aarch64_cortex-a72
apk add netgrip-<version>-r1-<release-suffix>.apk

# OpenWrt 24.10 (ipk; el sufijo es la arquitectura exacta del paquete)
opkg install netgrip_<version>-1_aarch64_cortex-a53.ipk

/etc/init.d/netgrip enable && /etc/init.d/netgrip start
```

El postinst añade el binario, el init y el enlace rc.d a
`/etc/sysupgrade.conf`, así que el panel vuelve tras una actualización de
firmware.

El índice de paquetes también se publica como feed firmado, con un directorio
por arquitectura de paquete:

```sh
wget -O /etc/apk/keys/netgrip-feed.pem https://gnacho.github.io/netgrip/netgrip-feed.pem
echo "https://gnacho.github.io/netgrip/$(cat /etc/apk/arch)/packages.adb" > /etc/apk/repositories.d/netgrip.list
apk update
apk add netgrip
```

El índice va firmado con la clave de `deploy/openwrt/keys/netgrip-feed.pem`, así
que nada de eso necesita `--allow-untrusted`: apk verifica el índice y comprueba
cada paquete contra el hash que el índice registra. Si tu arquitectura todavía no
tiene directorio en el feed, `apk update` la marca como no disponible y los
assets de la release siguen siendo la vía de entrada. Usar el feed desde
owut/ASU no está verificado aún
([#582](https://github.com/gnacho/netgrip/issues/582)). Este layout se publica
desde la próxima release: los feeds anteriores eran un índice plano y sin firma.

</details>

<details>
<summary><strong>Instalación manual (binario suelto) y build desde fuente</strong></summary>

Un binario suelto funciona, pero muere en cada actualización de firmware;
el paquete es el camino recomendado.

```sh
# dropbear de busybox no tiene scp; mejor por pipe:
cat netgrip-linux-arm64 | ssh root@<ip-del-router> "cat > /usr/sbin/netgrip && chmod 755 /usr/sbin/netgrip"
/usr/sbin/netgrip -listen 0.0.0.0 -port 8090
```

Compilar desde fuente requiere Go 1.27+ y Node 24+:

```sh
git clone https://github.com/gnacho/netgrip.git
cd netgrip
cd app && npm ci && npm run build && cd ..
VERSION=dev sh deploy/build-binaries.sh
```

Ese comando compila el frontend una vez y genera binarios genéricos para amd64,
ARM64, ARMv5/6/7, mipsle y mips en `dist/`. Puedes pasar uno o más targets,
como `linux-armv7` o `linux-mipsle`, para compilar solo esos binarios.

</details>

<details>
<summary><strong>Referencia para curiosos: flags, servicio y API JSON</strong></summary>

Flags (los defaults sirven para casi cualquier router):

| Flag | Default | Descripción |
| --- | --- | --- |
| `-listen` | `0.0.0.0` | Dirección a la que bindear. |
| `-port` | `8090` | Puerto. El firmware GL.iNet sirve su propia web en el 8080, de ahí el default. |
| `-rpcd-url` | `http://127.0.0.1/ubus` | Endpoint de rpcd de reserva para validar el login. El panel pregunta primero por el socket de ubus. |

El timeout de sesión se cambia desde la tarjeta Acceso de la UI
(`options.main.session_timeout` en UCI). El servicio corre con procd:

```sh
/etc/init.d/netgrip status
logread -e netgrip -f
/etc/init.d/netgrip restart
```

Detrás de cada tarjeta hay una API JSON, la misma que usa el frontend:
`GET /api/<área>` para las lecturas (`board`, `system`, `wan`, `wifi`, `lan`,
`clients`, `dpi`, `nftqos`, `storage`, `fleet`, `banip`, `ddns`, `mcp`...) y el
`POST` o `PUT` correspondiente para cambiar algo, la mayoría con forma
`{ "state": ..., "rolled_back": ..., "status": "applied|rolled_back|failed" }`.
Toda escritura exige cookie de sesión o un token, y un token viewer se rechaza
en todo lo que no sea GET. El endpoint MCP conserva su propio token Bearer.

</details>

## Actualizar y desinstalar

### Actualizar

El panel se actualiza solo. Entra en **Ajustes → Sistema**, tarjeta de actualización, y pulsa comprobar actualizaciones, o deja activada la programación automática (diaria o semanal, dentro de la franja que elijas). Descarga la última release y la instala en el sitio; en el router no hay que hacer nada.

Para actualizar a mano, vuelve a lanzar el instalador; coge la última release y la instala encima de la actual:

```sh
wget -qO- https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
```

### Desinstalar

En OpenWrt 25.12 o superior (`apk`):

```sh
apk del netgrip
```

En OpenWrt 24.10 (`opkg`):

```sh
opkg remove netgrip
```

Al desinstalar el paquete se paran el panel y su servidor WebDAV, se deshabilitan sus servicios, se descargan las tablas de nftables con los horarios parentales, las cuotas y las listas de acceso por MAC, y se borran los ficheros del paquete: binario e init scripts. Esto se queda en el router:

- `/etc/netgrip/`, con tu configuración y el historial.
- `/etc/config/netgrip`, si se ha modificado.
- Las líneas que el paquete añadió a `/etc/sysupgrade.conf`.
- Los ficheros de firewall que el panel escribe en `/etc/nftables.d/`: `90-netgrip-wireguard-inside.nft` con el servidor WireGuard y `91-netgrip-vpnout-inbound.nft` con la VPN de salida. El firewall los sigue incluyendo en cada recarga.
- Las líneas de los horarios de PoE en `/etc/crontabs/root`, que llaman al binario que ya no está.

Para quitarlo también:

```sh
rm -rf /etc/netgrip
rm -f /etc/config/netgrip
sed -i '/netgrip/d' /etc/sysupgrade.conf

# Reglas del servidor WireGuard y de la VPN de salida
rm -f /etc/nftables.d/90-netgrip-wireguard-inside.nft
rm -f /etc/nftables.d/91-netgrip-vpnout-inbound.nft
fw4 reload

# Horarios de PoE
sed -i '/^# netgrip-netgrip-poe-/d; / \/usr\/sbin\/netgrip poe /d' /etc/crontabs/root
/etc/init.d/cron restart
```

## La app Android

[NetGrip Mobile](https://github.com/gnacho/netgrip-mobile) es el cliente Android
nativo, en su propio repositorio. Kotlin Multiplatform y Compose, AGPL-3.0,
Android 8 o superior, sin WebView. El APK firmado está en su
[página de releases](https://github.com/gnacho/netgrip-mobile/releases/latest).

Habla con la misma API JSON que el panel y cubre:

- **Panel**: salud, CPU, memoria, firmware y la gráfica de tráfico de
  `GET /api/history`, con ventanas de 1, 6 y 24 horas y guía al tocar.
- **Clientes y WiFi**: renombrar un dispositivo, fijar su tipo, bloquearlo por
  banda, fijar su IP o enviar Wake on LAN. La pantalla de WiFi cambia clave,
  seguridad, canal, ancho y potencia de cada radio, configura las redes de
  invitados e IoT y pone horarios semanales.
- **Escrituras confirmadas**: cada cambio pregunta antes, enseña el error del
  router y relee el estado. Los cambios de WiFi y de red arman la ventana de
  reversión del router con cuenta atrás.
- **Tráfico**: bytes por dispositivo, protocolos, aplicaciones y sitios de
  `nlbwmon` y `netifyd`, más cuota de datos, límite de velocidad y horario
  parental por equipo.
- **SQM y acceso remoto**: nota y tiempos de bufferbloat, tasas con
  confirmación, Tailscale, WireGuard, OpenVPN, DDNS y los permisos de entrada
  desde la WAN.
- **Flota, copias, almacenamiento y diagnóstico**: varios routers con su
  versión y alcance, adopción de los routers que se anuncian en la LAN,
  actualizaciones por lotes con resultado por router, reinicio de flota, copias
  de configuración con comparación antes de restaurar, montaje y desmontaje de
  discos, autocomprobación y pruebas de ping, ruta, DNS y puerto.
- **Ajustes**: reiniciar y esperar a que el router responda, cambiar la
  contraseña de administración, instalar firmware cuando owut lo considera
  seguro, actualizar el panel con programación y configurar avisos por
  Telegram, ntfy y email.
- **Varias redes y routers**, cada uno con su sesión cifrada, y emparejamiento
  por QR o enlace con un token por dispositivo.

### Emparejar un móvil

El router puede emitir un token por móvil en vez de repartir su contraseña. Los
tokens tienen nombre, se guardan hasheados, se revocan de uno en uno y llevan
un rol:

```sh
netgrip token add phone --role viewer   # imprime el token una vez
netgrip token list
netgrip token del phone
netgrip pair --url http://192.168.1.1:8090 --name phone --role viewer
```

`netgrip pair` imprime un enlace `netgrip://pair?u=&t=&n=` que NetGrip Mobile
escanea o pega. Con HTTPS el enlace lleva también la huella del certificado,
para que la app compruebe que habla con este router. Al emparejar, la app guarda el token cifrado y el móvil nunca
tiene la contraseña del router. `viewer` es solo lectura: el panel rechaza
cualquier petición que no sea GET hecha con ese token. `owner` se comporta como
la sesión con contraseña. Cambiar la contraseña no revoca los tokens. Borrar
uno es inmediato. Detalle en [ADR-007](docs/ADR/007-device-tokens.md).

`netgrip doctor` dice qué soporta este router y qué falta, y
`netgrip doctor --report` imprime una línea lista para pegar en
[docs/HARDWARE_MATRIX.md](docs/HARDWARE_MATRIX.md).

### Si una restricción te deja fuera

Si una regla parental, una cuota, un límite de velocidad, una lista de acceso
por MAC o un bloqueo de cliente hecho en NetGrip te deja sin acceso al panel,
entra por SSH:

```sh
netgrip unlock   # suspende todas las restricciones de clientes y lista lo que ha quitado
netgrip resume   # las repone tal como están configuradas
```

`unlock` funciona con el panel parado, aguanta un reinicio y conserva la
configuración guardada. Mientras dura, el panel muestra un aviso con un botón
para reanudar, y una restricción que guardes se queda guardada sin aplicarse.
No toca el SQM, el firewall, la VPN, el aislamiento de invitados, los horarios
del wifi ni nada que no haya creado NetGrip. Los bloqueos wifi anteriores a este
comando no tienen registro de quién los hizo: `unlock` los lista como `kept` y
se quitan desde el panel o LuCI.

## Qué viene

Reciente: login por el socket de ubus, así que el panel funciona en un router
sin panel web ni servidor web instalado, las listas de dispositivos ya no van a
tirones al deslizar en el móvil, el apk se nombra por la arquitectura del
paquete y se auto-actualiza con `apk`, y el endpoint MCP tiene su propia tarjeta
con diez tools de solo lectura. Lo siguiente: mantener la demo pública al día
del panel y resolver la confianza del índice del feed para que owut/ASU
conserve NetGrip dentro de tu imagen de firmware
([#582](https://github.com/gnacho/netgrip/issues/582)). Las ideas y reportes en
los [issues](https://github.com/gnacho/netgrip/issues) dirigen qué se
construye.

## Desarrollo

Stack: Go (binario estático único) + React 19 + TypeScript + Vite + Tailwind,
embebido con `go:embed`. Sin base de datos externa.

```sh
cd app && npm ci
npm run dev      # dev server del frontend (el proxy /api está en vite.config.ts)
go build -o netgrip ./cmd/netgrip
go test ./...
```

En cada tag de release, el CI compila y precomprime el frontend una sola vez,
cross-compila siete binarios para ABI Go genéricos y los distribuye en paquetes
`.apk`/`.ipk` específicos de cada target mediante el SDK de OpenWrt. El resumen
de la release muestra el tamaño de cada binario y del frontend comprimido.

Tamaño del binario (assets de release, con la UI embebida):

| Arquitectura | Sin empaquetar | Asset de release (UPX) |
| --- | ---: | ---: |
| arm64 | 13,9 MB | 4,0 MB |
| amd64 | 15,1 MB | 4,9 MB |
| armv5 / armv6 | 14,5 MB | 4,1 MB |
| armv7 | 14,5 MB | 4,1 MB |
| mips / mipsle | 16,4 MB | 4,0 MB |

Esos son los assets de `v0.83.0`. Los assets de release salen **comprimidos con UPX al 24-32 % del tamaño sin empaquetar** (arm64: de 13,9 MB a 4,0 MB), así que lo que ocupa en el router es más o menos un cuarto de la tabla. UPX comprime el ejecutable y su stub lo descomprime en memoria al arrancar. El binario sin empaquetar se publica junto al comprimido con sufijo `.raw`, sin firmar y solo para depurar, porque `gdb` ve el stub y no el programa. Para descomprimir in situ: `upx -d /usr/sbin/netgrip`.

El binario sin empaquetar es el daemon autónomo entero, no la UI: el runtime
de Go más el backend (cliente ubus/rpcd, sondas, MQTT, el agente de NetPulse,
self-update) más el frontend embebido. El frontend en sí son ~355 KB gzip;
el resto es lo que hace que NetGrip corra autónomo donde una capa solo-UI
pesa unos cientos de KB sobre servicios que OpenWrt ya trae.

## Licencia

AGPL-3.0-only. Ver [LICENSE](LICENSE).

Construido por gnacho como proyecto personal self-hosted. Si NetGrip te
sirve, una estrella en GitHub es la forma de dar las gracias; issues y PRs
son bienvenidos.
