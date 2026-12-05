/* ==========================================================================
   NetGrip - Landing · app.js
   ========================================================================== */
const DEMO_URL     = "https://demo.netgrip.cloudless.club";
const REPO_URL     = "https://github.com/gnacho/netgrip";
const NETPULSE_URL = "https://netpulse.cloudless.club";

/* ---------- Screenshots del hero por tema ---------- */
const HERO_SHOT = {
  light: "assets/shot-overview-light.webp",
  dark:  "assets/shot-overview-dark.webp"
};

/* ==========================================================================
   Diccionario i18n - ES (defecto) / EN
   Tokens disponibles en los valores: {DEMO_URL} {REPO_URL} {NETPULSE_URL}
   ========================================================================== */
const I18N = {
  es: {
    "a11y.skip": "Saltar al contenido",
    "a11y.theme": "Cambiar entre tema claro y oscuro",
    "a11y.star": "Dale una estrella a NetGrip en GitHub",
    "a11y.menu": "Abrir o cerrar el menú de navegación",
    "a11y.close": "Cerrar la imagen ampliada",
    "a11y.prev": "Ver la captura anterior",
    "a11y.next": "Ver la captura siguiente",
    "a11y.lightbox": "Imagen ampliada de NetGrip",

    "nav.features": "Funcionalidades",
    "nav.what": "Qué es",
    "nav.shots": "Capturas",
    "nav.community": "Comunidad",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Software libre · AGPL · Hecho por la comunidad",
    "hero.title": "Lo mejor de OpenWrt, sin pelearte con LuCI.",
    "hero.sub": "NetGrip es un panel de 4 MB que corre en tu propio router: cada servicio detrás de un interruptor, con copia, comprobación y vuelta atrás automática. Sin LuCI, sin cuentas y sin nube.",
    "hero.fact": "4 MB el binario instalado · cero runtimes · dos paquetes extra en OpenWrt",
    "hero.ctaDemo": "Probar la demo",
    "hero.ctaGithub": "Ver en GitHub",
    "hero.micro": "La demo es de juguete: datos de ejemplo, nada se aplica de verdad.",
    "hero.shotAlt": "Panel Overview de NetGrip en modo claro: salud del router, tráfico en vivo y CPU por núcleos",
    "hero.shotAltDark": "Panel Overview de NetGrip en modo oscuro: salud del router, tráfico en vivo y CPU por núcleos",

    "strip.gpl.t": "100% libre (AGPL)",
    "strip.gpl.d": "Para siempre. Sin versión pro.",
    "strip.local.t": "Sin cuentas ni nube",
    "strip.local.d": "Todo ocurre en tu router, en tu red.",
    "strip.zero.t": "Servicios de OpenWrt",
    "strip.zero.d": "Más MQTT, MCP y autoactualización, que sí son nuestros.",
    "strip.community.t": "Community-driven",
    "strip.community.d": "Las prioridades las marca la comunidad.",

    "what.eyebrow": "Qué es",
    "what.title": "Toda la potencia de OpenWrt, sin la curva de aprendizaje.",
    "what.p1": "OpenWrt es increíblemente capaz: VPN, cortafuegos, priorización de tráfico, redes separadas… está todo ahí dentro.",
    "what.p2": "Las herramientas de serie de OpenWrt son potentes y completas, pero están pensadas para gente técnica. NetGrip es una alternativa amable: los mismos servicios, el mismo router, explicados en tu idioma.",
    "what.cardTitle": "¿Qué añade NetGrip? Cuatro cosas, y las decimos.",
    "what.cardText": "Los servicios son los de OpenWrt: WireGuard, SQM, DNS, cortafuegos. Lo que sí es propio: el panel, MQTT con descubrimiento en Home Assistant, el agente de NetPulse, un endpoint MCP de solo lectura y la autoactualización con rollback.",
    "what.listTitle": "Amable =",
    "what.li1": "Ayudas contextuales en cada ajuste",
    "what.li2": "Confirmaciones con deshacer",
    "what.li3": "Gráficos en vez de tablas",
    "what.li4": "Asistente de primer arranque",
    "what.netpulse": "También hace de agente de <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a>: el mismo router reporta métricas, eventos WiFi y clientes sin instalar nada más.",
    "what.footprint": "Ligero y comprobable: el binario instalado ocupa 4 MB. La release publica también el mismo binario sin empaquetar (13,9 MB), por si prefieres inspeccionarlo.",

    "weight.eyebrow": "Peso y funciones",
    "weight.title": "Lo que ocupa, y todo lo que hace.",
    "weight.sub": "El binario instalado ocupa 4 MB. Esto es lo que cuesta tenerlo y lo que llevas dentro, sin letra pequeña.",
    "weight.costTitle": "Lo que cuesta",
    "weight.number": "4 MB",
    "weight.numberNote": "el binario instalado, interfaz incluida",
    "weight.cost2t": "Cero runtimes",
    "weight.cost2d": "sin PHP, sin Python, sin Node, sin contenedor",
    "weight.cost3t": "Dos paquetes más",
    "weight.cost3d": "ethtool-full y rpcd-mod-rpcsys, nada más",
    "weight.cost4t": "Ninguna cuenta nueva",
    "weight.cost4d": "la sesión del router, la misma que ya usas",
    "weight.insideTitle": "Lo que llevas dentro",
    "weight.chip1": "WireGuard y OpenVPN",
    "weight.chip2": "WiFi de invitados e IoT",
    "weight.chip3": "SQM con nota de bufferbloat",
    "weight.chip4": "DNS con protección de rebind",
    "weight.chip5": "Cortafuegos visual",
    "weight.chip6": "VLANs y puertos reales",
    "weight.chip7": "DDNS",
    "weight.chip8": "Home Assistant por MQTT",
    "weight.chip9": "banIP y bloqueo de anuncios",
    "weight.chip10": "Firmware con owut/ASU",
    "weight.chip11": "Autoactualización con rollback",
    "weight.chip12": "Agente de NetPulse",
    "weight.note": "La release publica también el mismo binario sin empaquetar (13,9 MB), por si quieres inspeccionarlo. Las cifras salen de medir el binario que se instala.",

    "feat.eyebrow": "Funcionalidades",
    "feat.title": "Todo lo que tu router ya hace, en amable.",
    "feat.f1.t": "WiFi sin líos",
    "feat.f1.d": "Redes de invitados e IoT con dos toques, QR incluido.",
    "feat.f2.t": "VPN con WireGuard",
    "feat.f2.d": "Entra a tu casa desde fuera escaneando un código QR.",
    "feat.f3.t": "Quién usa tu red",
    "feat.f3.d": "Dispositivos, consumo y tráfico en vivo, con gráficos.",
    "feat.f4.t": "Cortafuegos visual",
    "feat.f4.d": "Zonas y reglas explicadas con un diagrama, no con tablas.",
    "feat.f5.t": "Adiós al lag (SQM)",
    "feat.f5.d": "Videollamadas fluidas aunque alguien suba 200 fotos.",
    "feat.f6.t": "Un nombre para tu casa (DDNS)",
    "feat.f6.d": "Acceso remoto sin pelearte con IPs que cambian.",
    "feat.f7.t": "Copias y plantillas",
    "feat.f7.d": "Snapshots antes de tocar nada, y plantillas listas para usar.",
    "feat.f8.t": "Toda la red con NetPulse",
    "feat.f8.d": "¿Varios routers? Nuestra app hermana los gestiona en conjunto.",
    "feat.f9.t": "VLANs y puertos",
    "feat.f9.d": "Redes por cable separadas, con los puertos reales de tu placa y la de acceso protegida.",
    "feat.f10.t": "CPU núcleo a núcleo",
    "feat.f10.d": "El promedio engaña: mira el núcleo más cargado y los paquetes que se pierden.",
    "feat.f11.t": "Diagnóstico que explica",
    "feat.f11.d": "Ping, traceroute y DNS con resultados legibles, y un autochequeo que dice el porqué.",
    "feat.f12.t": "Qué tienes abierto a internet",
    "feat.f12.d": "Todo lo visible desde fuera, forwards y listeners incluidos; lo creado fuera, en solo lectura.",
    "feat.f13.t": "Home Assistant y MQTT",
    "feat.f13.d": "El router se descubre solo en Home Assistant: sensores de estado y tráfico, interruptores que actúan (WiFi de invitados, banIP, IPv6, SQM) y botón de reinicio. Desactivado por defecto.",
    "feat.f14.t": "Protección y baneo de IPs",
    "feat.f14.d": "banIP integrado: feeds de listas negras, listas locales y un monitor que bloquea lo que insiste, con aviso cuando la RAM aprieta.",
    "feat.f15.t": "Tu router, hablando con asistentes de IA",
    "feat.f15.d": "Endpoint MCP con 10 herramientas de solo lectura (estado, clientes, WiFi, WAN, SNMP) para que un asistente lea tu router en nuestro vocabulario. Desactivado por defecto, con token propio.",
    "feat.f16.t": "Modo avanzado opt-in",
    "feat.f16.d": "VLANs, SNMP, storm control y ACLs de MAC tras un check en Ajustes: potencia real fuera de vista hasta que la pides, y un menú que solo muestra lo que tu equipo tiene.",
    "feat.f17.t": "WiFi que se ajusta solo",
    "feat.f17.d": "Canal recomendado a partir de la utilización real del aire, aplicable en un clic, y horarios semanales por red: la de invitados, fuera de madrugada.",

    "shots.eyebrow": "Capturas",
    "shots.title": "Se ve tan bien como funciona.",
    "shots.cap1": "VLANs por puerto con su matriz de etiquetado, estadísticas y agregación LAG.",
    "shots.cap2": "Bloqueo de anuncios, cortafuegos visual, DDNS y uso por dispositivo: cada servicio en su tarjeta.",
    "shots.cap3": "WiFi de invitados e IoT con QR listo para compartir.",
    "shots.cap4": "Autodiagnóstico que dice qué falla y por qué, más ping, traceroute, DNS y puertos.",
    "shots.cap5": "El modo oscuro también es cosa seria.",
    "shots.note": "Capturas reales del modo demo.",
    "shots.alt1": "Pantalla de puertos de NetGrip: tabla de VLANs por puerto con etiquetado U/T, estadísticas y LAG",
    "shots.alt2": "Pantalla de servicios de NetGrip: bloqueo de anuncios, cortafuegos visual, DDNS y consumo por dispositivo",
    "shots.alt3": "Pantalla de WiFi de NetGrip con redes de invitados e IoT y códigos QR",
    "shots.alt4": "Pantalla de diagnóstico de NetGrip con autochequeo explicado y herramientas ping, traceroute, DNS y puerto",
    "shots.alt5": "Panel Overview de NetGrip en modo oscuro con gráficos de tráfico",

    "comm.eyebrow": "Comunidad",
    "comm.title": "Libre hoy, libre siempre.",
    "comm.p": "NetGrip es AGPL y lo seguirá siendo: sin planes de pago, sin funciones capadas, sin sorpresas. El rumbo lo decide la comunidad en GitHub: issues, ideas, traducciones y código.",
    "comm.c1.t": "Reporta o pide",
    "comm.c1.d": "Abre un issue con ese fallo que te persigue o la función que echas de menos.",
    "comm.c2.t": "Traduce",
    "comm.c2.d": "NetGrip ya habla español e inglés. Añade tu idioma y ayuda a más gente.",
    "comm.c3.t": "Programa",
    "comm.c3.d": "React en el front, Go en el router. Los PRs son bienvenidos, grandes o pequeños.",
    "comm.github": "Échale un ojo en GitHub",
    "comm.netpulse": "¿Tienes varios routers? <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a>, nuestra app hermana, los gestiona en conjunto.",
    "comm.star": "¿Te sirve NetGrip? <a href=\"https://github.com/gnacho/netgrip/stargazers\" target=\"_blank\" rel=\"noopener\">Una estrella en GitHub</a> ayuda mucho y no cuesta nada.",

    "cta.title": "¿Le das una vuelta?",
    "cta.demo": "Probar la demo",
    "cta.github": "Ver en GitHub",
    "cta.micro": "5 minutos en la demo, sin instalar nada.",

    "nav.android": "Android",
    "nav.new": "Nuevo",
    "nav.why": "Por qué",
    "nav.install": "Instalar",
    "hero.ctaInstall": "Instálalo en un minuto",
    "hero.sound": "Verlo con sonido",
    "hero.videoAria": "Vídeo de 40 segundos: NetGrip en acción",
    "why.eyebrow": "Por qué cambiar",
    "why.title": "OpenWrt se queda. Lo que cambia es cómo lo usas.",
    "why.sub": "LuCI enseña cada opción de OpenWrt, y para eso es perfecta. NetGrip enseña lo que quieres conseguir. Un ejemplo: una WiFi de invitados aislada.",
    "why.luciTag": "Con LuCI",
    "why.luciCount": "5 pantallas",
    "why.ngTag": "Con NetGrip",
    "why.ngCount": "2 toques",
    "why.l1a": "Red › Interfaces",
    "why.l1b": "Crear la interfaz guest con su IP estática",
    "why.l2a": "Red › Interfaces › guest",
    "why.l2b": "Activar y ajustar el servidor DHCP",
    "why.l3a": "Red › Cortafuegos",
    "why.l3b": "Crear la zona, el reenvío a wan y las reglas de DHCP y DNS",
    "why.l4a": "Red › Inalámbrico",
    "why.l4b": "Añadir la SSID y asociarla a guest",
    "why.l5a": "Guardar y aplicar",
    "why.l5b": "Y comprobar a mano que nada se ha roto",
    "why.ngCard": "WiFi de invitados",
    "why.ngCardD": "Nombre de la red y listo",
    "why.n1": "Crea la red, el DHCP, la zona del cortafuegos y la SSID",
    "why.n2": "Guarda una copia antes de tocar nada",
    "why.n3": "Comprueba que todo arranca y, si no, vuelve atrás solo",
    "why.n4": "Te da el QR para compartirla",
    "why.r1t": "La misma configuración",
    "why.r1d": "NetGrip escribe la configuración UCI de OpenWrt, la misma que lee LuCI. Puedes volver cuando quieras.",
    "why.r2t": "No necesita LuCI",
    "why.r2d": "Entra con tu contraseña de root a través de rpcd, sin servidor web. Si tienes LuCI, conviven: NetGrip va en el puerto 8090.",
    "why.r3t": "Con red de seguridad",
    "why.r3d": "Copia antes de cada cambio, comprobación después y vuelta atrás automática. Hasta si cambias la IP del router.",
    "shots.cap0": "El resumen: salud del router, internet, tráfico en vivo y CPU núcleo a núcleo.",
    "inst.eyebrow": "Instalar",
    "inst.title": "Un minuto. Un comando.",
    "inst.sub": "Para OpenWrt 24.10 y 25.12, en amd64, ARM y MIPS. El instalador elige el paquete de tu router, arranca el servicio y te dice la dirección del panel.",
    "inst.copy": "Copiar",
    "inst.copied": "Copiado",
    "inst.s1t": "Entra por SSH",
    "inst.s2t": "Pega el comando",
    "inst.s2d": "Usa apk u opkg según tu versión.",
    "inst.s3t": "Abre el panel",
    "inst.s3d": "En <code>http://&lt;router&gt;:8090</code>, con tu contraseña de root.",
    "inst.notes": "¿Prefieres leerlo antes? Aquí está <a href=\"https://github.com/gnacho/netgrip/blob/main/install.sh\" target=\"_blank\" rel=\"noopener\">install.sh</a>. Se quita con <code>apk del netgrip</code> (u <code>opkg remove netgrip</code>) y tu configuración de OpenWrt se queda como está.",
    "inst.demo": "Antes, prueba la demo",
    "hero.ctaVideo": "Ver el vídeo · 40 s",
    "a11y.video": "Vídeo de NetGrip",
    "a11y.closeVideo": "Cerrar el vídeo",
    "omt.kicker": "Ah, y una cosa más…",
    "omt.title": "NetGrip, en tu bolsillo.",
    "omt.sub": "NetGrip Mobile es la app nativa para Android: todos tus routers, puntos de acceso y switches, en todas tus redes. Libre y AGPL, como el panel.",
    "omt.m1.t": "Todas tus redes, una app",
    "omt.m1.d": "Casa, oficina, el pueblo: cada router con su sesión cifrada. En la LAN cuando estás en casa, por Tailscale cuando no.",
    "omt.m2.t": "Actualiza la flota entera",
    "omt.m2.d": "Comprueba versión y alcance de todos a la vez y actualiza de uno en uno, con el resultado de cada equipo.",
    "omt.m3.t": "Adopta y reinicia",
    "omt.m3.d": "Los equipos nuevos se anuncian en la LAN: adóptalos desde el móvil. Reiniciar toda la flota es una acción.",
    "omt.m4.t": "Empareja con un QR",
    "omt.m4.d": "Un token por dispositivo, también de solo lectura para la familia, y revocable sin cambiar la contraseña.",
    "omt.m5.t": "WiFi, clientes y tráfico",
    "omt.m5.d": "Cambia claves y canales con ventana de reversión, bloquea un dispositivo y ponle cuota, límite u horario.",
    "omt.m6.t": "Segura por defecto",
    "omt.m6.d": "La contraseña no se guarda, la sesión va cifrada en el Keystore de Android y cada router tiene su huella TLS.",
    "omt.ctaApk": "Descargar para Android",
    "omt.ctaCode": "Código de la app",
    "omt.ctaVideo": "Verla en el vídeo",
    "omt.micro": "Android 8.0 o superior · AGPL-3.0 · Sin cuentas ni nube, igual que el panel. Capturas con datos de ejemplo.",
    "omt.alt1": "NetGrip Mobile: lista de redes guardadas",
    "omt.alt2": "NetGrip Mobile: dispositivos de una red con rol y estado",
    "omt.alt3": "NetGrip Mobile: panel con la salud del router y el tráfico de 24 horas",

    "footer.tag": "NetGrip es software libre (AGPL) hecho por su comunidad.",
    "footer.disclaimer": "OpenWrt es una marca de su proyecto; NetGrip no está afiliado oficialmente.",

    "meta.title": "NetGrip - OpenWrt sin LuCI, con app Android",
    "meta.description": "Panel de 4 MB para OpenWrt: WiFi de invitados, VPN, DNS, SQM y cortafuegos visual, cada servicio detrás de un interruptor, con copia y vuelta atrás automática. Sin LuCI, sin cuentas y sin nube, con app Android nativa."
  },

  en: {
    "a11y.skip": "Skip to content",
    "a11y.theme": "Switch between light and dark theme",
    "a11y.star": "Star NetGrip on GitHub",
    "a11y.menu": "Open or close the navigation menu",
    "a11y.close": "Close the enlarged image",
    "a11y.prev": "View the previous screenshot",
    "a11y.next": "View the next screenshot",
    "a11y.lightbox": "Enlarged NetGrip image",

    "nav.features": "Features",
    "nav.what": "What it is",
    "nav.shots": "Screenshots",
    "nav.community": "Community",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Free software · AGPL · Built by the community",
    "hero.title": "The best of OpenWrt, without wrestling LuCI.",
    "hero.sub": "NetGrip is a 4 MB panel that runs on your own router: every service behind a switch, with a snapshot, a health check and an automatic rollback. No LuCI, no accounts, no cloud.",
    "hero.fact": "4 MB installed binary · zero runtimes · two extra OpenWrt packages",
    "hero.ctaDemo": "Try the demo",
    "hero.ctaGithub": "View on GitHub",
    "hero.micro": "The demo is a playground: sample data, nothing is applied for real.",
    "hero.shotAlt": "NetGrip Overview dashboard in light mode: router health, live traffic and per-core CPU",
    "hero.shotAltDark": "NetGrip Overview dashboard in dark mode: router health, live traffic and per-core CPU",

    "strip.gpl.t": "100% free (AGPL)",
    "strip.gpl.d": "Forever. No “pro” version.",
    "strip.local.t": "No accounts, no cloud",
    "strip.local.d": "Everything happens on your router, on your network.",
    "strip.zero.t": "OpenWrt's services",
    "strip.zero.d": "Plus MQTT, MCP and self-update, which are ours.",
    "strip.community.t": "Community-driven",
    "strip.community.d": "The community sets the priorities.",

    "what.eyebrow": "What it is",
    "what.title": "All the power of OpenWrt, without the learning curve.",
    "what.p1": "OpenWrt is incredibly capable: VPN, firewall, traffic shaping, separate networks… it's all in there.",
    "what.p2": "OpenWrt's stock tools are powerful and complete, but built for technical folks. NetGrip is a friendlier alternative: the same services, on the same router, explained in your language.",
    "what.cardTitle": "What does NetGrip add? Four things, and we name them.",
    "what.cardText": "The services are OpenWrt's: WireGuard, SQM, DNS, firewall. What is ours: the panel itself, MQTT with Home Assistant discovery, the NetPulse agent, a read-only MCP endpoint and self-update with rollback.",
    "what.listTitle": "Friendly =",
    "what.li1": "Contextual help on every setting",
    "what.li2": "Confirmations with undo",
    "what.li3": "Charts instead of tables",
    "what.li4": "First-run setup wizard",
    "what.netpulse": "It doubles as a <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a> agent: the same router reports metrics, WiFi events and clients, with nothing extra to install.",
    "what.footprint": "Light and checkable: the installed binary takes 4 MB. The release also publishes the same binary unpacked (13.9 MB), in case you want to inspect it.",

    "weight.eyebrow": "Weight and features",
    "weight.title": "What it takes, and everything it does.",
    "weight.sub": "The installed binary takes 4 MB. This is what it costs to keep it around and what you get inside, with no fine print.",
    "weight.costTitle": "What it costs",
    "weight.number": "4 MB",
    "weight.numberNote": "the installed binary, interface included",
    "weight.cost2t": "Zero runtimes",
    "weight.cost2d": "no PHP, no Python, no Node, no container",
    "weight.cost3t": "Two extra packages",
    "weight.cost3d": "ethtool-full and rpcd-mod-rpcsys, nothing else",
    "weight.cost4t": "No new account",
    "weight.cost4d": "the router session you already use",
    "weight.insideTitle": "What you get inside",
    "weight.chip1": "WireGuard and OpenVPN",
    "weight.chip2": "Guest and IoT Wi-Fi",
    "weight.chip3": "SQM with a bufferbloat grade",
    "weight.chip4": "DNS with rebind protection",
    "weight.chip5": "Visual firewall",
    "weight.chip6": "VLANs and real ports",
    "weight.chip7": "DDNS",
    "weight.chip8": "Home Assistant over MQTT",
    "weight.chip9": "banIP and ad blocking",
    "weight.chip10": "Firmware with owut/ASU",
    "weight.chip11": "Self-update with rollback",
    "weight.chip12": "NetPulse agent",
    "weight.note": "The release also publishes the same binary unpacked (13.9 MB), in case you want to inspect it. The numbers come from measuring the binary that gets installed.",

    "feat.eyebrow": "Features",
    "feat.title": "Everything your router already does, made friendly.",
    "feat.f1.t": "Wi-Fi without the fuss",
    "feat.f1.d": "Guest and IoT networks in two taps, QR code included.",
    "feat.f2.t": "VPN with WireGuard",
    "feat.f2.d": "Get into your home from anywhere by scanning a QR code.",
    "feat.f3.t": "Who's on your network",
    "feat.f3.d": "Devices, usage and live traffic, with charts.",
    "feat.f4.t": "Visual firewall",
    "feat.f4.d": "Zones and rules explained with a diagram, not tables.",
    "feat.f5.t": "Bye-bye lag (SQM)",
    "feat.f5.d": "Smooth video calls even while someone uploads 200 photos.",
    "feat.f6.t": "A name for your home (DDNS)",
    "feat.f6.d": "Remote access without fighting ever-changing IPs.",
    "feat.f7.t": "Backups & templates",
    "feat.f7.d": "Snapshots before you touch anything, plus ready-made templates.",
    "feat.f8.t": "Your whole network with NetPulse",
    "feat.f8.d": "Multiple routers? Our sister app manages them together.",
    "feat.f9.t": "VLANs and ports",
    "feat.f9.d": "Separate wired networks, your board's real port list, and the one you reach the router on protected.",
    "feat.f10.t": "CPU, core by core",
    "feat.f10.d": "The average lies: see the busiest core and the packets it is dropping.",
    "feat.f11.t": "Diagnostics that explain",
    "feat.f11.d": "Ping, traceroute and DNS with readable results, and a self-test that says why.",
    "feat.f12.t": "What's open to the Internet",
    "feat.f12.d": "Everything visible from outside, forwards and listeners included; what was made elsewhere stays read-only.",
    "feat.f13.t": "Home Assistant and MQTT",
    "feat.f13.d": "The router discovers itself in Home Assistant: state and traffic sensors, switches that act (guest Wi-Fi, banIP, IPv6, SQM) and a reboot button. Off by default.",
    "feat.f14.t": "IP protection and banning",
    "feat.f14.d": "banIP built in: blocklist feeds, local allow/block lists and a monitor that blocks persistent abusers, with a heads-up when RAM runs short.",
    "feat.f15.t": "Your router, talking to AI assistants",
    "feat.f15.d": "An MCP endpoint with 10 read-only tools (status, clients, Wi-Fi, WAN, SNMP) so an assistant can read your router in our vocabulary. Off by default, with its own token.",
    "feat.f16.t": "Opt-in advanced mode",
    "feat.f16.d": "VLANs, SNMP, storm control and MAC ACLs behind one settings toggle: real power out of sight until you ask, and a menu that only shows what your device has.",
    "feat.f17.t": "Wi-Fi that tunes itself",
    "feat.f17.d": "A channel recommendation built on real airtime utilization, one click to apply, plus weekly per-network schedules: the guest network, off at 3 am.",

    "shots.eyebrow": "Screenshots",
    "shots.title": "Looks as good as it works.",
    "shots.cap1": "Per-port VLANs with their tagging matrix, statistics and link aggregation.",
    "shots.cap2": "Ad blocking, a visual firewall, DDNS and per-device usage: every service gets its own card.",
    "shots.cap3": "Guest and IoT Wi-Fi with a QR code ready to share.",
    "shots.cap4": "A self-test that says what fails and why, plus ping, traceroute, DNS and port checks.",
    "shots.cap5": "Dark mode means business too.",
    "shots.note": "Real screenshots from demo mode.",
    "shots.alt1": "NetGrip ports screen: per-port VLAN table with U/T tagging, statistics and LAG",
    "shots.alt2": "NetGrip services screen: ad blocking, visual firewall, DDNS and per-device usage",
    "shots.alt3": "NetGrip Wi-Fi screen with guest and IoT networks and QR codes",
    "shots.alt4": "NetGrip diagnostics screen with an explained self-test plus ping, traceroute, DNS and port tools",
    "shots.alt5": "NetGrip Overview dashboard in dark mode with traffic charts",

    "comm.eyebrow": "Community",
    "comm.title": "Free today, free forever.",
    "comm.p": "NetGrip is AGPL and will stay that way: no paid plans, no crippled features, no surprises. The community steers the project on GitHub: issues, ideas, translations and code.",
    "comm.c1.t": "Report or request",
    "comm.c1.d": "Open an issue about that bug that keeps chasing you, or the feature you miss.",
    "comm.c2.t": "Translate",
    "comm.c2.d": "NetGrip already speaks Spanish and English. Add your language and help more people.",
    "comm.c3.t": "Code",
    "comm.c3.d": "React up front, Go on the router. PRs welcome, big or small.",
    "comm.github": "Check it out on GitHub",
    "comm.netpulse": "Running several routers? <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a>, our sister app, manages them together.",
    "comm.star": "Does NetGrip help you? <a href=\"https://github.com/gnacho/netgrip/stargazers\" target=\"_blank\" rel=\"noopener\">A star on GitHub</a> helps a lot and costs nothing.",

    "cta.title": "Take it for a spin?",
    "cta.demo": "Try the demo",
    "cta.github": "View on GitHub",
    "cta.micro": "5 minutes in the demo, nothing to install.",

    "nav.android": "Android",
    "nav.new": "New",
    "nav.why": "Why",
    "nav.install": "Install",
    "hero.ctaInstall": "Install it in a minute",
    "hero.sound": "Watch with sound",
    "hero.videoAria": "40-second video: NetGrip in action",
    "why.eyebrow": "Why switch",
    "why.title": "OpenWrt stays. What changes is how you use it.",
    "why.sub": "LuCI shows every OpenWrt option, and it is great at that. NetGrip shows what you want to get done. One example: an isolated guest Wi-Fi.",
    "why.luciTag": "With LuCI",
    "why.luciCount": "5 screens",
    "why.ngTag": "With NetGrip",
    "why.ngCount": "2 taps",
    "why.l1a": "Network › Interfaces",
    "why.l1b": "Create the “guest” interface with its static IP",
    "why.l2a": "Network › Interfaces › guest",
    "why.l2b": "Enable and tune the DHCP server",
    "why.l3a": "Network › Firewall",
    "why.l3b": "Create the zone, the forwarding to wan and the DHCP and DNS rules",
    "why.l4a": "Network › Wireless",
    "why.l4b": "Add the SSID and attach it to “guest”",
    "why.l5a": "Save & Apply",
    "why.l5b": "Then check by hand that nothing broke",
    "why.ngCard": "Guest Wi-Fi",
    "why.ngCardD": "Name the network, done",
    "why.n1": "Creates the network, DHCP, firewall zone and SSID",
    "why.n2": "Takes a snapshot before touching anything",
    "why.n3": "Checks everything came up and, if not, rolls back on its own",
    "why.n4": "Gives you the QR code to share it",
    "why.r1t": "The same configuration",
    "why.r1d": "NetGrip writes OpenWrt’s UCI configuration, the same one LuCI reads. You can go back any time.",
    "why.r2t": "No LuCI needed",
    "why.r2d": "Log in with your root password through rpcd, no web server. Already have LuCI? They live side by side: NetGrip uses port 8090.",
    "why.r3t": "With a safety net",
    "why.r3d": "A snapshot before every change, a check after it and an automatic rollback. Even when you change the router’s IP.",
    "shots.cap0": "The overview: router health, internet, live traffic and CPU core by core.",
    "inst.eyebrow": "Install",
    "inst.title": "One minute. One command.",
    "inst.sub": "For OpenWrt 24.10 and 25.12, on amd64, ARM and MIPS. The installer picks your router’s package, starts the service and prints the panel address.",
    "inst.copy": "Copy",
    "inst.copied": "Copied",
    "inst.s1t": "SSH in",
    "inst.s2t": "Paste the command",
    "inst.s2d": "It uses apk or opkg, whichever your version has.",
    "inst.s3t": "Open the panel",
    "inst.s3d": "At <code>http://&lt;router&gt;:8090</code>, with your root password.",
    "inst.notes": "Rather read it first? Here is <a href=\"https://github.com/gnacho/netgrip/blob/main/install.sh\" target=\"_blank\" rel=\"noopener\">install.sh</a>. Remove it with <code>apk del netgrip</code> (or <code>opkg remove netgrip</code>) and your OpenWrt configuration stays as it is.",
    "inst.demo": "Try the demo first",
    "hero.ctaVideo": "Watch the video · 40 s",
    "a11y.video": "NetGrip video",
    "a11y.closeVideo": "Close the video",
    "omt.kicker": "Oh, and one more thing…",
    "omt.title": "NetGrip, in your pocket.",
    "omt.sub": "NetGrip Mobile is the native Android app: every router, access point and switch, across all your networks. Free and AGPL, like the panel.",
    "omt.m1.t": "Every network, one app",
    "omt.m1.d": "Home, office, the cabin: each router keeps its own encrypted session. Over the LAN at home, over Tailscale when you are not.",
    "omt.m2.t": "Update the whole fleet",
    "omt.m2.d": "Check version and reachability of every device at once, then update them one at a time with a result for each.",
    "omt.m3.t": "Adopt and reboot",
    "omt.m3.d": "New devices announce themselves on the LAN: adopt them from your phone. Rebooting the whole fleet is one action.",
    "omt.m4.t": "Pair with a QR code",
    "omt.m4.d": "One token per device, read-only ones for the family too, revocable without changing the password.",
    "omt.m5.t": "Wi-Fi, clients and traffic",
    "omt.m5.d": "Change keys and channels with a rollback window, block a device and give it a quota, a limit or a schedule.",
    "omt.m6.t": "Secure by default",
    "omt.m6.d": "The password is never stored, the session is encrypted in the Android Keystore and every router has its TLS fingerprint.",
    "omt.ctaApk": "Download for Android",
    "omt.ctaCode": "App source code",
    "omt.ctaVideo": "See it in the video",
    "omt.micro": "Android 8.0 or later · AGPL-3.0 · No accounts, no cloud, just like the panel. Screens use sample data.",
    "omt.alt1": "NetGrip Mobile: list of saved networks",
    "omt.alt2": "NetGrip Mobile: devices of a network with role and status",
    "omt.alt3": "NetGrip Mobile: dashboard with router health and 24-hour traffic",

    "footer.tag": "NetGrip is free software (AGPL) made by its community.",
    "footer.disclaimer": "OpenWrt is a trademark of its project; NetGrip is not officially affiliated.",

    "meta.title": "NetGrip - OpenWrt without LuCI, with an Android app",
    "meta.description": "A 4 MB panel for OpenWrt: guest Wi-Fi, VPN, DNS, SQM and a visual firewall, every service behind a switch, with snapshots and automatic rollback. No LuCI, no accounts, no cloud, with a native Android app."
  }
};

/* ========================================================================== */
(function () {
  "use strict";
  document.documentElement.classList.add("js");

  const root = document.documentElement;
  const LS_THEME = "netgrip-web-theme";
  const LS_LANG = "netgrip-web-lang";

  /* ---------- URLs desde constantes ---------- */
  const URLS = { demo: DEMO_URL, repo: REPO_URL, netpulse: NETPULSE_URL };
  document.querySelectorAll("[data-url]").forEach((el) => {
    const u = URLS[el.getAttribute("data-url")];
    if (u) el.setAttribute("href", u);
  });

  /* ---------- Tema ---------- */
  const themeToggle = document.getElementById("theme-toggle");
  const heroShot = document.getElementById("hero-shot");

  function currentTheme() {
    return root.getAttribute("data-theme") === "dark" ? "dark" : "light";
  }

  function applyTheme(theme, persist) {
    root.setAttribute("data-theme", theme);
    if (persist) {
      try { localStorage.setItem(LS_THEME, theme); } catch (e) { /* noop */ }
    }
    updateHeroShot();
  }

  function updateHeroShot() {
    if (!heroShot) return;
    const theme = currentTheme();
    const src = HERO_SHOT[theme];
    if (heroShot.getAttribute("src") !== src) heroShot.setAttribute("src", src);
    const lang = currentLang();
    const altKey = theme === "dark" ? "hero.shotAltDark" : "hero.shotAlt";
    if (I18N[lang] && I18N[lang][altKey]) heroShot.setAttribute("alt", I18N[lang][altKey]);
  }

  themeToggle.addEventListener("click", () => {
    applyTheme(currentTheme() === "dark" ? "light" : "dark", true);
  });

  /* Si el usuario no ha elegido tema, seguir al sistema */
  try {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    mq.addEventListener("change", (e) => {
      let saved = null;
      try { saved = localStorage.getItem(LS_THEME); } catch (err) { /* noop */ }
      if (saved !== "light" && saved !== "dark") {
        applyTheme(e.matches ? "dark" : "light", false);
      }
    });
  } catch (e) { /* noop */ }

  /* ---------- Idioma ---------- */
  const langButtons = document.querySelectorAll(".lang-btn");

  function currentLang() {
    return root.getAttribute("lang") === "en" ? "en" : "es";
  }

  function translate(str) {
    return str
      .replaceAll("{DEMO_URL}", DEMO_URL)
      .replaceAll("{REPO_URL}", REPO_URL)
      .replaceAll("{NETPULSE_URL}", NETPULSE_URL);
  }

  function applyLang(lang, persist) {
    const dict = I18N[lang] || I18N.es;
    root.setAttribute("lang", lang);
    if (persist) {
      try { localStorage.setItem(LS_LANG, lang); } catch (e) { /* noop */ }
    }

    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const key = el.getAttribute("data-i18n");
      if (dict[key] !== undefined) el.innerHTML = translate(dict[key]);
    });
    document.querySelectorAll("[data-i18n-alt]").forEach((el) => {
      const key = el.getAttribute("data-i18n-alt");
      if (dict[key] !== undefined) el.setAttribute("alt", dict[key]);
    });
    document.querySelectorAll("[data-i18n-aria]").forEach((el) => {
      const key = el.getAttribute("data-i18n-aria");
      if (dict[key] !== undefined) el.setAttribute("aria-label", dict[key]);
    });

    document.title = dict["meta.title"];
    const metaDesc = document.querySelector('meta[name="description"]');
    if (metaDesc) metaDesc.setAttribute("content", dict["meta.description"]);

    langButtons.forEach((btn) => {
      const active = btn.getAttribute("data-lang") === lang;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-pressed", active ? "true" : "false");
    });

    updateHeroShot();
  }

  langButtons.forEach((btn) => {
    btn.addEventListener("click", () => applyLang(btn.getAttribute("data-lang"), true));
  });

  /* Idioma inicial: ES por defecto; solo se cambia si el usuario lo guardó */
  let initialLang = "es";
  try {
    const saved = localStorage.getItem(LS_LANG);
    if (saved === "es" || saved === "en") initialLang = saved;
  } catch (e) { /* noop */ }
  if (initialLang !== "es") applyLang(initialLang, false);
  else applyLang("es", false); // asegura estado de botones y meta

  /* ---------- Header con blur al scroll ---------- */
  const header = document.getElementById("header");
  function onScroll() {
    header.classList.toggle("scrolled", window.scrollY > 12);
  }
  window.addEventListener("scroll", onScroll, { passive: true });
  onScroll();

  /* ---------- Nav móvil hamburguesa ---------- */
  const hamburger = document.getElementById("hamburger");
  const nav = document.getElementById("nav");

  function closeNav() {
    header.classList.remove("nav-open");
    hamburger.setAttribute("aria-expanded", "false");
  }
  hamburger.addEventListener("click", () => {
    const open = header.classList.toggle("nav-open");
    hamburger.setAttribute("aria-expanded", open ? "true" : "false");
  });
  nav.querySelectorAll("a").forEach((a) => a.addEventListener("click", closeNav));
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeNav();
  });
  window.addEventListener("resize", () => {
    if (window.innerWidth > 1199) closeNav();
  });

  /* ---------- Reveal on scroll (IntersectionObserver + stagger) ---------- */
  const revealEls = document.querySelectorAll(".reveal");
  const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  if (reducedMotion || !("IntersectionObserver" in window)) {
    revealEls.forEach((el) => el.classList.add("in"));
  } else {
    /* Stagger: pequeño retardo a los hermanos consecutivos dentro del mismo grid */
    document.querySelectorAll(".strip-grid, .feat-grid, .comm-grid, .what-list ul").forEach((group) => {
      group.querySelectorAll(".reveal").forEach((el, i) => {
        el.style.setProperty("--reveal-delay", `${Math.min(i * 70, 350)}ms`);
      });
    });

    const io = new IntersectionObserver((entries) => {
      entries.forEach((entry) => {
        if (entry.isIntersecting) {
          entry.target.classList.add("in");
          io.unobserve(entry.target);
        }
      });
    }, { threshold: 0.12, rootMargin: "0px 0px -40px 0px" });

    revealEls.forEach((el) => io.observe(el));
  }

  /* ---------- Hero: arranca solo, en silencio y en bucle; con sonido al pedirlo ---------- */
  const heroVideo = document.getElementById("hero-video");
  if (heroVideo) {
    const wrap = heroVideo.parentElement;
    const soundBtn = document.getElementById("hero-sound");
    const saveData = navigator.connection && navigator.connection.saveData;
    const tryPlay = () => { const p = heroVideo.play(); if (p && p.catch) p.catch(() => {}); };
    if (reducedMotion || saveData) {
      heroVideo.removeAttribute("autoplay");
      heroVideo.removeAttribute("loop");
      heroVideo.setAttribute("controls", "");
      heroVideo.pause();
    } else {
      tryPlay();
      document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible" && heroVideo.muted) tryPlay();
        else if (document.visibilityState === "hidden") heroVideo.pause();
      });
    }
    soundBtn.addEventListener("click", () => {
      heroVideo.muted = false;
      heroVideo.loop = false;
      heroVideo.setAttribute("controls", "");
      try { heroVideo.currentTime = 0; } catch (err) { /* noop */ }
      tryPlay();
      wrap.classList.add("has-sound");
    });
  }

  /* ---------- Instalar: copiar el comando ---------- */
  const copyBtn = document.getElementById("install-copy");
  if (copyBtn) {
    const label = copyBtn.querySelector("span");
    copyBtn.addEventListener("click", async () => {
      const cmd = copyBtn.getAttribute("data-cmd");
      let copied = false;
      try {
        await navigator.clipboard.writeText(cmd);
        copied = true;
      } catch (err) {
        const r = document.createRange(); r.selectNodeContents(document.getElementById("install-cmd"));
        const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
        try { copied = document.execCommand("copy"); } catch (err2) { copied = false; }
      }
      const dict = I18N[root.getAttribute("lang")] || I18N.es;
      if (!copied) { label.textContent = dict["inst.copy"]; return; }
      copyBtn.classList.add("copied"); label.textContent = dict["inst.copied"];
      window.setTimeout(() => { copyBtn.classList.remove("copied"); label.textContent = dict["inst.copy"]; }, 1800);
    });
  }

  /* ---------- Vídeo de 40 s: modal con sonido, solo al pedirlo ---------- */
  const vmodal = document.getElementById("vmodal");
  if (vmodal) {
    const video = document.getElementById("vmodal-video");
    let vLastFocus = null;
    function vOpen(e) {
      vLastFocus = e && e.currentTarget;
      vmodal.hidden = false;
      requestAnimationFrame(() => vmodal.classList.add("open"));
      try { video.currentTime = 0; } catch (err) { /* noop */ }
      const p = video.play();
      if (p && typeof p.catch === "function") p.catch(() => { /* el usuario puede pulsar play */ });
      vmodal.querySelector(".vmodal-close").focus();
      document.body.style.overflow = "hidden";
    }
    function vClose() {
      video.pause();
      vmodal.classList.remove("open");
      document.body.style.overflow = "";
      window.setTimeout(() => { vmodal.hidden = true; }, reducedMotion ? 0 : 180);
      if (vLastFocus && typeof vLastFocus.focus === "function") vLastFocus.focus();
    }
    document.querySelectorAll("[data-video-open]").forEach((b) => b.addEventListener("click", vOpen));
    vmodal.querySelectorAll("[data-video-close]").forEach((b) => b.addEventListener("click", vClose));
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !vmodal.hidden) vClose();
    });
  }

  /* ---------- Lightbox: capturas a tamano real (1440px) ---------- */
  const lightbox = document.getElementById("lightbox");
  if (lightbox) {
    const lbImg = document.getElementById("lightbox-img");
    const lbCaption = document.getElementById("lightbox-caption");
    const lbCloseBtn = document.getElementById("lightbox-close");
    const lbPrev = document.getElementById("lightbox-prev");
    const lbNext = document.getElementById("lightbox-next");
    const shots = Array.from(document.querySelectorAll(".browser img"));
    let lbIndex = -1;
    let lbLastFocus = null;

    function lbShow(i) {
      if (!shots.length) return;
      lbIndex = (i + shots.length) % shots.length;
      const img = shots[lbIndex];
      lbImg.src = img.src;
      lbImg.alt = img.alt || "";
      const fig = img.closest("figure");
      const cap = fig && fig.querySelector("figcaption");
      lbCaption.textContent = cap ? cap.textContent : "";
    }

    function lbOpen(i) {
      lbLastFocus = document.activeElement;
      lbShow(i);
      lightbox.hidden = false;
      requestAnimationFrame(() => lightbox.classList.add("open"));
      document.body.style.overflow = "hidden";
      lbCloseBtn.focus();
    }

    function lbCloseNow() {
      lightbox.classList.remove("open");
      document.body.style.overflow = "";
      window.setTimeout(() => { lightbox.hidden = true; }, reducedMotion ? 0 : 180);
      if (lbLastFocus && typeof lbLastFocus.focus === "function") lbLastFocus.focus();
      lbIndex = -1;
    }

    shots.forEach((img, i) => {
      img.addEventListener("click", () => lbOpen(i));
      img.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); lbOpen(i); }
      });
    });

    lbCloseBtn.addEventListener("click", lbCloseNow);
    document.getElementById("lightbox-backdrop").addEventListener("click", lbCloseNow);
    lbPrev.addEventListener("click", () => lbShow(lbIndex - 1));
    lbNext.addEventListener("click", () => lbShow(lbIndex + 1));
    lightbox.addEventListener("keydown", (e) => {
      if (e.key === "Escape") lbCloseNow();
      else if (e.key === "ArrowLeft") lbShow(lbIndex - 1);
      else if (e.key === "ArrowRight") lbShow(lbIndex + 1);
    });
  }

  // Contador de estrellas del repo (fail-soft: si la API limita, el botón sigue funcionando)
  (async () => {
    try {
      const r = await fetch("https://api.github.com/repos/gnacho/netgrip", { headers: { Accept: "application/vnd.github+json" } });
      if (!r.ok) return;
      const d = await r.json();
      if (typeof d.stargazers_count !== "number") return;
      document.querySelectorAll(".star-count[data-n]").forEach((el) => {
        el.textContent = d.stargazers_count;
        el.hidden = false;
      });
    } catch { /* sin red o API limitada */ }
  })();
})();

/* Clic en la demo: se cuenta como evento de GoatCounter (path demo-click) para
   verlo en las estadísticas y poder filtrar solo eventos en goatdash. */
(() => {
  const HOST = 'demo.netgrip.cloudless.club';
  document.addEventListener('click', (e) => {
    const t = e.target;
    if (!t || typeof t.closest !== 'function') return;
    if (!t.closest('a[href*="' + HOST + '"]')) return;
    const gc = window.goatcounter;
    if (!gc || typeof gc.count !== 'function') return;
    gc.count({ path: 'demo-click', title: 'Demo click', event: true });
  }, true);
})();
