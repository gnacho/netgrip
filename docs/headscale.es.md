# Acceso remoto con tu propio servidor Headscale

[Read in English](headscale.md)

NetGrip usa el cliente oficial de Tailscale para el acceso remoto. Por defecto
ese cliente habla con la nube de Tailscale. [Headscale](https://github.com/juanfont/headscale)
es un sustituto libre de esa nube: el mismo cliente, las mismas apps en el
móvil, pero el servidor es tuyo. Sin cuenta y sin terceros.

Esta guía monta Headscale y [Headplane](https://github.com/tale/headplane)
(una interfaz web) en un VPS pequeño con un solo comando.

## Qué consigues

- Routers, móviles y portátiles en una misma red privada, conectados
  directamente entre sí siempre que se puede.
- La LAN de casa accesible desde cualquier sitio (SSH, LuCI, NetGrip, cámaras)
  sin abrir ni un puerto en casa. Funciona detrás de CGNAT.
- Un relay propio (DERP) para cuando no hay conexión directa posible. No se
  usan los relays públicos de Tailscale.
- Una web en `https://<tu-dominio>/admin` para ver equipos, aprobar rutas,
  crear claves y editar reglas de acceso.

## Qué necesitas

- Un VPS con Debian 12/13 o Ubuntu 22.04/24.04, amd64 o arm64. Basta el plan
  más pequeño: 1 vCPU y 1 GB de RAM (usa unos 200 MB).
- Un dominio o subdominio, por ejemplo `headscale.example.com`, con un
  **registro A** apuntando a la IP pública del VPS.
- TCP 80, TCP 443 y UDP 3478 abiertos hacia el VPS. Si tu proveedor tiene
  firewall en la nube, ábrelos también allí.
- Nada más escuchando en los puertos 80 y 443 de ese VPS.

## 1. Instalar el servidor

Entra por SSH en el VPS y ejecuta:

```sh
curl -fsSL https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh \
  | sudo bash -s -- --domain headscale.example.com
```

Tarda dos o tres minutos. El script:

1. Comprueba el sistema y que el dominio apunta a este VPS.
2. Instala Headscale desde su paquete oficial (versión fijada y suma de
   control verificada) como servicio systemd, con SQLite y el relay integrado.
3. Instala Caddy, que obtiene y renueva el certificado HTTPS.
4. Arranca Headplane desde su imagen oficial de contenedor (instala Docker si
   hace falta).
5. Crea un usuario, una API key para la web y una clave para tus routers.

Al terminar muestra todo lo necesario. Los mismos datos quedan en
`/root/headscale-credentials.txt`, que solo puede leer root.

Opciones: `--user NOMBRE` (por defecto `home`), `--email DIRECCIÓN` para
Let's Encrypt, `--no-ui` para no instalar Headplane. Se puede volver a
ejecutar sin miedo: conserva la base de datos y las claves y reescribe la
configuración guardando una copia con fecha.

¿Prefieres leerlo antes de ejecutarlo? Descárgalo, léelo y lánzalo:

```sh
curl -fsSLO https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh
less install.sh
sudo bash install.sh --domain headscale.example.com
```

## 2. Conectar un router

El router necesita Tailscale instalado. NetGrip lo instala desde
**VPN > Tailscale** (o `apk add tailscale` / `opkg install tailscale`).

En la misma tarjeta, abre **Usar mi propio servidor o una clave**, escribe
`https://headscale.example.com` y pega la clave de router. Sin clave, NetGrip te
da un enlace a tu servidor que explica cómo aprobar el router.

Para llegar a la LAN que hay detrás del router, anúnciala por SSH:

```sh
tailscale set --advertise-routes=192.168.1.0/24
```

Sin NetGrip, o para hacerlo todo de una vez por SSH:

```sh
tailscale up --login-server https://headscale.example.com \
  --authkey <ROUTER_PREAUTH_KEY> \
  --advertise-routes=192.168.1.0/24 --accept-dns=false
```

- Cambia `192.168.1.0/24` por el rango de tu LAN.
- En la web, abre el router y **aprueba la ruta**. Hasta entonces la LAN no es
  accesible a través de él.
- El router conserva este servidor tras reinicios y actualizaciones: el login
  se guarda en `/etc/tailscale/tailscaled.state`.

La clave de router que muestra el instalador se puede reutilizar durante 24
horas, así que sirve para varios routers. Para otra nueva, en el VPS:

```sh
headscale preauthkeys create --user 1 --reusable --expiration 24h
```

## 3. Conectar el móvil o el portátil

Usa la app oficial de Tailscale (en Android también está en F-Droid).

- **Android**: ajustes (arriba a la derecha) > Accounts > ⋮ > *Use an alternate
  server*, escribe `https://headscale.example.com`. Cierra la página de login
  que se abre y luego Accounts > ⋮ > *Use an auth key* y pega una clave.
- **iOS / macOS**: icono de cuenta > *Log in…* > opciones > *Use custom
  coordination server*, escribe `https://headscale.example.com`.
- **Linux / Windows**:
  `tailscale up --login-server https://headscale.example.com --authkey <CLAVE>`

Una clave por equipo, válida una hora:

```sh
headscale preauthkeys create --user 1 --expiration 1h
```

Si entras sin clave, la página de login muestra un comando de registro
(`headscale auth register ...`): ejecútalo en el VPS o registra el equipo desde
la web.

## Uso diario

| Tarea | Comando en el VPS |
|---|---|
| Ver equipos | `headscale nodes list` |
| Aprobar la ruta LAN de un router | desde la web, o `headscale nodes approve-routes -i <ID> -r 192.168.1.0/24` |
| Quitar un equipo | `headscale nodes delete -i <ID>` |
| Nueva API key para la web (duran 90 días) | `headscale apikeys create --expiration 90d` |
| Registros | `journalctl -u headscale -f` / `docker logs -f headplane` |

**Copia de seguridad**: copia `/var/lib/headscale/` y `/etc/headscale/` (para
antes el servicio, o usa `sqlite3 db.sqlite ".backup ..."`). Ese es todo el
estado.

**Actualizar**: vuelve a lanzar el instalador con la versión nueva, por
ejemplo `HEADSCALE_VERSION=0.30.0 sudo -E bash install.sh --domain ...`. Lee
antes las [notas de versión de Headscale](https://github.com/juanfont/headscale/releases):
algunas versiones piden pasos a mano.

## Si algo falla

- **`does not resolve yet` / `points to ... but this VPS is ...`**: falta el
  registro A o está mal. Espera a que propague el DNS y repite.
- **`port 80 is in use`**: hay otro servidor web. El script quiere el VPS para
  él solo; usa uno limpio.
- **No llega el certificado**: TCP 80 y 443 tienen que llegar al VPS desde
  Internet, también a través del firewall en la nube del proveedor.
- **Los equipos conectan pero siempre por el relay**: comprueba que UDP 3478
  está abierto. `tailscale netcheck` en un cliente debe mostrar `UDP: true` y
  tu relay.
- **El router está conectado pero no se llega a la LAN**: aprueba la ruta en
  la web. Si sigue sin ir, puede que el firewall del router descarte el tráfico
  reenviado desde `tailscale0`. Mételo en una zona que pueda reenviar a `lan`:

  ```sh
  uci set network.tailscale=interface
  uci set network.tailscale.proto=none
  uci set network.tailscale.device=tailscale0
  uci add firewall zone
  uci set firewall.@zone[-1].name=tailscale
  uci set firewall.@zone[-1].input=ACCEPT
  uci set firewall.@zone[-1].output=ACCEPT
  uci set firewall.@zone[-1].forward=ACCEPT
  uci add_list firewall.@zone[-1].network=tailscale
  uci add firewall forwarding
  uci set firewall.@forwarding[-1].src=tailscale
  uci set firewall.@forwarding[-1].dest=lan
  uci commit && service network reload && service firewall restart
  ```

## Desinstalar

```sh
docker rm -f headplane
apt-get purge -y headscale caddy
rm -rf /etc/headscale /var/lib/headscale /etc/headplane /var/lib/headplane \
  /root/headscale-credentials.txt
```

## Que lo haga un asistente de IA

Si usas un asistente con acceso a terminal (o quieres que un chat te guíe paso
a paso), pega este prompt y rellena los dos datos:

```text
Ayúdame a montar un servidor Headscale propio para el acceso remoto a mis
routers OpenWrt gestionados con NetGrip.

Mi VPS: <usuario>@<ip>   (Debian o Ubuntu, tengo sudo)
Mi dominio: <headscale.example.com>   (el registro A ya apunta al VPS)

Hazlo paso a paso y explícame qué hace cada comando antes de ejecutarlo:

1. Comprueba que el registro A del dominio resuelve a la IP pública del VPS
   (getent hosts <dominio>; curl -4 ifconfig.me en el VPS). Si no, para.
2. Comprueba que los puertos 80/tcp y 443/tcp están libres en el VPS
   (ss -tlnp). Si no, para.
3. Descarga el instalador oficial, enséñamelo y luego ejecútalo:
   curl -fsSLO https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh
   sudo bash install.sh --domain <dominio>
4. Verifica: curl -s -o /dev/null -w '%{http_code}' https://<dominio>/health
   tiene que dar 200, y https://<dominio>/admin tiene que mostrar el login de
   Headplane.
5. Dime dónde están las credenciales (/root/headscale-credentials.txt) y
   explícame cómo conectar un router (tailscale up --login-server ...
   --authkey ... --advertise-routes=<mi LAN>) y cómo aprobar la ruta en la web.

Reglas: no desactives el firewall, no abras más puertos que 80/tcp, 443/tcp y
3478/udp, no muestres la API key ni las claves en registros compartidos, y si
algo falla para y pregúntame en vez de improvisar.
Referencia: https://github.com/gnacho/netgrip/blob/main/docs/headscale.es.md
```
