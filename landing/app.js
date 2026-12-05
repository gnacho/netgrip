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
    "nav.android": "Android",
    "nav.community": "Comunidad",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Software libre · AGPL · Hecho por la comunidad",
    "hero.title": "4 MB en el router. Todo esto dentro.",
    "hero.sub": "Un solo binario estático para OpenWrt: WireGuard, WiFi de invitados, QoS, DNS, cortafuegos visual, Home Assistant y agente de flota. Sin PHP, sin Python, sin contenedor y sin caja aparte.",
    "hero.fact": "4 MB el binario instalado · cero runtimes · dos paquetes extra en OpenWrt",
    "hero.ctaDemo": "Probar la demo",
    "hero.ctaGithub": "Ver en GitHub",
    "hero.micro": "La demo es de juguete: datos de ejemplo, nada se aplica de verdad.",
    "hero.shotAlt": "Panel Overview de NetGrip en modo claro: salud del router, tráfico en vivo y CPU por núcleos",
    "hero.shotAltDark": "Panel Overview de NetGrip en modo oscuro: salud del router, tráfico en vivo y CPU por núcleos",

    "strip.gpl.t": "100% libre (AGPL)",
    "strip.gpl.d": "Para siempre. Sin versión «pro».",
    "strip.local.t": "Sin cuentas ni nube",
    "strip.local.d": "Todo ocurre en tu router, en tu red.",
    "strip.zero.t": "Servicios de OpenWrt",
    "strip.zero.d": "Y cuatro cosas propias: MQTT, agente de NetPulse, MCP y autoactualización.",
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

    "android.eyebrow": "One more thing",
    "android.title": "NetGrip también vive en tu bolsillo.",
    "android.sub": "Una app Android nativa, escrita en Kotlin y Compose, no la web metida en un marco. Se empareja con un token por dispositivo y cubre las tareas del día a día del panel, también las escrituras: cada cambio se confirma y se puede deshacer.",
    "android.videoAria": "Vídeo de presentación de NetGrip, 40 segundos, con las funciones del panel y la app Android",
    "android.videoCap": "El tour de 40 segundos: un binario, tres interfaces y la app Android al final.",
    "android.videoDesc": "Un repaso rápido: un solo binario para router, punto de acceso y switch; un interruptor para AdGuard, Tailscale, WireGuard y SQM; cambio de rango LAN con vuelta atrás; y el panel en el móvil.",
    "android.videoFallback": "Tu navegador no puede reproducir el vídeo. <a href=\"assets/netgrip-promo.mp4\">Descárgalo aquí</a>.",
    "android.f1.t": "El panel, en nativo",
    "android.f1.d": "Salud, CPU, memoria, firmware y la gráfica de 1, 6 o 24 horas con guía al tocar. Compose y los mismos iconos Lucide del panel.",
    "android.f2.t": "Clientes y WiFi",
    "android.f2.d": "Renombrar, cambiar el tipo, bloquear por banda, fijar la IP o despertar un equipo. Clave, canal, potencia, invitados, IoT y horarios semanales.",
    "android.f3.t": "Cambios con vuelta atrás",
    "android.f3.d": "Toda escritura pide confirmación, enseña el error del router y relee el estado. WiFi arma la ventana de reversión con cuenta atrás.",
    "android.f4.t": "Tráfico con nombres",
    "android.f4.d": "Bytes por dispositivo, protocolos, apps y sitios tal como los mide el router. Cuota, límite de velocidad y horario parental por equipo.",
    "android.f5.t": "SQM y acceso remoto",
    "android.f5.d": "Nota de bufferbloat, tasas aplicables, Tailscale, WireGuard, OpenVPN, DDNS y lo expuesto a Internet, con aviso antes de publicar.",
    "android.f6.t": "Flota y copias",
    "android.f6.d": "Varios routers, adopción con su contraseña, actualización por lotes con resultado por nodo y reinicio de flota. Snapshots con comparación y restauración.",
    "android.f7.t": "Ajustes y diagnóstico",
    "android.f7.d": "Reinicio, contraseña, firmware con owut, actualización del panel programada, avisos Telegram, ntfy y email, autotest y ping, ruta, DNS y puertos.",
    "android.f8.t": "Empareja sin contraseña",
    "android.f8.d": "Token por dispositivo guardado cifrado, QR, rol viewer de solo lectura y confirmación de la huella. Varias redes y routers, cada uno con su sesión.",
    "android.ctaApp": "Descargar NetGrip Android",
    "android.ctaCode": "Ver el código",
    "android.note": "APK firmado en GitHub Releases · Android 8 o superior · AGPL-3.0 · misma app, sin WebView",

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

    "footer.tag": "NetGrip es software libre (AGPL) hecho por su comunidad.",
    "footer.disclaimer": "OpenWrt es una marca de su proyecto; NetGrip no está afiliado oficialmente.",

    "meta.title": "NetGrip - el panel de 4 MB para OpenWrt y Android",
    "meta.description": "Panel de software libre (AGPL) para OpenWrt: WireGuard, WiFi de invitados, QoS, DNS, cortafuegos visual y Home Assistant en un solo binario estático de 4 MB, con app Android nativa. Sin PHP, sin Python, sin contenedor."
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
    "nav.android": "Android",
    "nav.community": "Community",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Free software · AGPL · Built by the community",
    "hero.title": "4 MB on the router. All of this inside.",
    "hero.sub": "One static binary for OpenWrt: WireGuard, guest Wi-Fi, QoS, DNS, a visual firewall, Home Assistant and a fleet agent. No PHP, no Python, no container, no extra box.",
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
    "strip.zero.d": "Plus four things of our own: MQTT, NetPulse agent, MCP and self-update.",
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

    "android.eyebrow": "One more thing",
    "android.title": "NetGrip lives in your pocket too.",
    "android.sub": "A native Android app in Kotlin and Compose, not the web panel in a frame. It pairs with a per-device token and covers the day-to-day panel, writes included: every change is confirmed and can be rolled back.",
    "android.videoAria": "NetGrip 40 second promo video, with the panel features and the Android app",
    "android.videoCap": "The 40 second tour: one binary, three interfaces and the Android app at the end.",
    "android.videoDesc": "A quick pass: one binary for router, access point and switch; one switch for AdGuard, Tailscale, WireGuard and SQM; a LAN range change with rollback; and the panel on your phone.",
    "android.videoFallback": "Your browser cannot play this video. <a href=\"assets/netgrip-promo.mp4\">Download it here</a>.",
    "android.f1.t": "The panel, natively",
    "android.f1.d": "Health, CPU, memory, firmware and the 1, 6 or 24 hour chart with a touch crosshair. Compose and the same Lucide icons as the panel.",
    "android.f2.t": "Clients and Wi-Fi",
    "android.f2.d": "Rename, change the type, block per band, pin the IP or wake a device. Key, channel, power, guest, IoT and weekly schedules.",
    "android.f3.t": "Changes you can undo",
    "android.f3.d": "Every write asks for confirmation, shows the router error and re-reads the state. Wi-Fi arms the rollback window with a countdown.",
    "android.f4.t": "Traffic with names",
    "android.f4.d": "Bytes per device, protocols, apps and sites as the router measured them. Quota, bandwidth limit and parental schedule per device.",
    "android.f5.t": "SQM and remote access",
    "android.f5.d": "Bufferbloat grade, rates, Tailscale, WireGuard, OpenVPN, DDNS and what is exposed to the Internet, with a warning first.",
    "android.f6.t": "Fleet and snapshots",
    "android.f6.d": "Several routers, adoption with their password, batch updates with a per-node result and fleet reboot. Snapshots with a diff and restore.",
    "android.f7.t": "Settings and diagnostics",
    "android.f7.d": "Reboot, password, firmware with owut, scheduled panel updates, Telegram, ntfy and email alerts, self test and ping, traceroute, DNS and ports.",
    "android.f8.t": "Pair without the password",
    "android.f8.d": "Encrypted per-device token, QR, read-only viewer role and certificate fingerprint confirmation. Several networks and routers, each with its own session.",
    "android.ctaApp": "Get NetGrip for Android",
    "android.ctaCode": "View the source",
    "android.note": "Signed APK on GitHub Releases · Android 8 or newer · AGPL-3.0 · native, no WebView",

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

    "footer.tag": "NetGrip is free software (AGPL) made by its community.",
    "footer.disclaimer": "OpenWrt is a trademark of its project; NetGrip is not officially affiliated.",

    "meta.title": "NetGrip - the 4 MB panel for OpenWrt and Android",
    "meta.description": "Free software (AGPL) panel for OpenWrt: WireGuard, guest Wi-Fi, QoS, DNS, a visual firewall and Home Assistant in one static 4 MB binary, with a native Android app. No PHP, no Python, no container."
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
    if (window.innerWidth > 860) closeNav();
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
