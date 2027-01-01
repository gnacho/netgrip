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
   Diccionario i18n - ES y EN van aquí; los otros 13 idiomas del panel están
   en i18n/<código>.json y se descargan solo cuando se eligen.
   Tokens disponibles en los valores: {DEMO_URL} {REPO_URL} {NETPULSE_URL}
   ========================================================================== */
const I18N = {
  es: {
    "a11y.skip": "Saltar al contenido",
    "a11y.lang": "Idioma",
    "a11y.theme": "Cambiar entre tema claro y oscuro",
    "a11y.star": "Dale una estrella a NetGrip en GitHub",
    "a11y.menu": "Abrir o cerrar el menú de navegación",
    "a11y.close": "Cerrar la imagen ampliada",
    "a11y.prev": "Ver la captura anterior",
    "a11y.next": "Ver la captura siguiente",
    "a11y.lightbox": "Imagen ampliada de NetGrip",

    "nav.features": "Funcionalidades",
    "nav.shots": "Capturas",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Software libre · AGPL",
    "hero.title": "OpenWrt para todos, sin complicaciones.",
    "hero.sub": "4 MB en tu router: interruptores, textos claros y vuelta atrás. Sin nube.",
    "hero.ctaDemo": "Probar la demo",
    "hero.ctaGithub": "Ver en GitHub",
    "hero.micro": "Demo con datos de ejemplo.",
    "hero.shotAlt": "Panel Overview de NetGrip en modo claro: salud del router, tráfico en vivo y CPU por núcleos",
    "hero.shotAltDark": "Panel Overview de NetGrip en modo oscuro: salud del router, tráfico en vivo y CPU por núcleos",

    "what.eyebrow": "Qué es",
    "what.title": "OpenWrt entero, sin la curva.",
    "what.p1": "OpenWrt lo tiene todo, pero está pensado para gente técnica.",
    "what.p2": "NetGrip lo pone detrás de interruptores y textos claros.",
    "what.cardTitle": "Lo propio de NetGrip",
    "what.cardText": "Panel, MQTT, agente de NetPulse y MCP.",
    "what.footprint": "10 MB en disco, 15 MB de RAM.",
    "weight.costTitle": "Lo que cuesta",
    "weight.number": "4 MB",
    "weight.numberNote": "binario e interfaz",
    "weight.cost2t": "Cero runtimes",
    "weight.cost2d": "sin PHP, Python, Node ni contenedor",
    "weight.cost3t": "Dos paquetes más",
    "weight.cost3d": "ethtool-full y rpcd-mod-rpcsys",
    "weight.cost4t": "Ninguna cuenta nueva",
    "weight.cost4d": "la sesión que ya usas",

    "feat.eyebrow": "Funcionalidades",
    "feat.title": "Todo lo que tu router ya hace, en amable.",
    "feat.f1.t": "WiFi sin líos",
    "feat.f1.d": "Redes de invitados e IoT en dos toques, con QR.",
    "feat.f2.t": "VPN con WireGuard",
    "feat.f2.d": "Entra desde fuera escaneando un QR.",
    "feat.f3.t": "Quién usa tu red",
    "feat.f3.d": "Dispositivos, consumo y tráfico en vivo.",
    "feat.f4.t": "Cortafuegos visual",
    "feat.f4.d": "Zonas y reglas con un diagrama.",
    "feat.f5.t": "Adiós al lag (SQM)",
    "feat.f5.d": "Videollamadas fluidas.",
    "feat.f6.t": "Un nombre para tu casa (DDNS)",
    "feat.f6.d": "Acceso remoto sin IPs.",
    "feat.f7.t": "Copias y plantillas",
    "feat.f7.d": "Antes de cada cambio.",
    "feat.f9.t": "VLANs y puertos",
    "feat.f9.d": "Redes por cable separadas.",
    "feat.f10.t": "CPU núcleo a núcleo",
    "feat.f10.d": "Núcleo más cargado y paquetes perdidos.",
    "feat.f11.t": "Diagnóstico que explica",
    "feat.f11.d": "Ping, traceroute y DNS con autochequeo.",
    "feat.f12.t": "Qué tienes abierto a internet",
    "feat.f12.d": "Lo visible desde fuera.",
    "feat.f13.t": "Home Assistant y MQTT",
    "feat.f13.d": "Sensores y switches.",
    "feat.f14.t": "Protección y baneo de IPs",
    "feat.f14.d": "Listas de banIP y bloqueo.",
    "feat.f15.t": "Tu router, hablando con asistentes de IA",
    "feat.f15.d": "MCP con 10 herramientas de lectura.",
    "feat.f16.t": "Modo avanzado opt-in",
    "feat.f16.d": "VLANs, SNMP, storm control y ACLs.",
    "feat.f17.t": "WiFi que se ajusta solo",
    "feat.f17.d": "Canal recomendado y horarios por red.",

    "shots.eyebrow": "Capturas",
    "shots.title": "Se ve tan bien como funciona.",
    "shots.cap1": "VLANs por puerto, estadísticas y LAG.",
    "shots.cap2": "Anuncios, cortafuegos y DDNS.",
    "shots.cap3": "Invitados e IoT con QR.",
    "shots.cap4": "Autodiagnóstico y herramientas.",
    "shots.cap5": "Modo oscuro.",
    "shots.note": "Capturas del modo demo.",
    "shots.alt1": "Pantalla de puertos de NetGrip: tabla de VLANs por puerto con etiquetado U/T, estadísticas y LAG",
    "shots.alt2": "Pantalla de servicios de NetGrip: bloqueo de anuncios, cortafuegos visual, DDNS y consumo por dispositivo",
    "shots.alt3": "Pantalla de WiFi de NetGrip con redes de invitados e IoT y códigos QR",
    "shots.alt4": "Pantalla de diagnóstico de NetGrip con autochequeo explicado y herramientas ping, traceroute, DNS y puerto",
    "shots.alt5": "Panel Overview de NetGrip en modo oscuro con gráficos de tráfico",

    "comm.eyebrow": "Comunidad",
    "comm.title": "Libre hoy, libre siempre.",
    "comm.p": "AGPL, sin planes de pago ni funciones capadas.",
    "comm.c1.t": "Reporta o pide",
    "comm.c1.d": "Abre un issue con el fallo o la idea.",
    "comm.c2.t": "Traduce",
    "comm.c2.d": "Español e inglés. Añade el tuyo.",
    "comm.c3.t": "Programa",
    "comm.c3.d": "React y Go. PRs bienvenidos.",
    "comm.github": "Échale un ojo en GitHub",
    "comm.netpulse": "¿Varios routers? <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a>.",
    "comm.star": "¿Te sirve? <a href=\"https://github.com/gnacho/netgrip/stargazers\" target=\"_blank\" rel=\"noopener\">Una estrella</a> ayuda.",
    "cta.github": "Ver en GitHub",

    "nav.android": "Android",
    "nav.new": "Nuevo",
    "nav.why": "Por qué",
    "nav.install": "Instalar",
    "hero.ctaInstall": "Instálalo en un minuto",
    "hero.sound": "Verlo con sonido",
    "hero.videoAria": "Vídeo de 38 segundos: NetGrip en acción",
    "hero.loading": "Cargando vídeo…",
    "why.eyebrow": "Por qué cambiar",
    "why.title": "OpenWrt se queda. Lo que cambia es cómo lo usas.",
    "why.sub": "LuCI enseña opciones. NetGrip te lleva al resultado: una WiFi de invitados aislada.",
    "why.luciTag": "Con LuCI",
    "why.luciCount": "5 pantallas",
    "why.ngTag": "Con NetGrip",
    "why.ngCount": "2 toques",
    "why.l1a": "Red › Interfaces",
    "why.l1b": "Crear la interfaz guest con su IP",
    "why.l2a": "Red › Interfaces › guest",
    "why.l2b": "Activar el DHCP",
    "why.l3a": "Red › Cortafuegos",
    "why.l3b": "Crear zona, reenvío y reglas DNS",
    "why.l4a": "Red › Inalámbrico",
    "why.l4b": "Añadir la SSID y asociarla",
    "why.l5a": "Guardar y aplicar",
    "why.l5b": "A mano",
    "why.ngCard": "WiFi de invitados",
    "why.ngCardD": "Nombre y listo",
    "why.n1": "Crea red, DHCP, zona y SSID",
    "why.n2": "Guarda una copia antes",
    "why.n3": "Comprueba y revierte solo",
    "why.n4": "Te da el QR",
    "why.r1t": "La misma configuración",
    "why.r1d": "La misma configuración UCI que LuCI.",
    "why.r2t": "No necesita LuCI",
    "why.r2d": "Entra por rpcd, sin servidor web. Convive con LuCI.",
    "shots.cap0": "Resumen: salud, internet, tráfico y CPU.",
    "inst.eyebrow": "Instalar",
    "inst.title": "Un minuto. Un comando.",
    "inst.sub": "OpenWrt 24.10 y 25.12, amd64, ARM y MIPS.",
    "inst.copy": "Copiar",
    "inst.copied": "Copiado",
    "inst.s1t": "Entra por SSH",
    "inst.s2t": "Pega el comando",
    "inst.s2d": "apk u opkg, según tu versión.",
    "inst.s3t": "Abre el panel",
    "inst.s3d": "En <code>http://&lt;router&gt;:8090</code>, con la contraseña de root.",
    "inst.notes": "Léelo antes: <a href=\"https://github.com/gnacho/netgrip/blob/main/install.sh\" target=\"_blank\" rel=\"noopener\">install.sh</a>. Se quita con <code>apk del netgrip</code> o <code>opkg remove netgrip</code>. Tu configuración no se toca.",
    "inst.demo": "Antes, prueba la demo",
    "a11y.video": "Vídeo de NetGrip",
    "a11y.closeVideo": "Cerrar el vídeo",
    "omt.kicker": "Ah, y una cosa más…",
    "omt.title": "NetGrip, en tu bolsillo.",
    "omt.sub": "La app Android nativa: tus redes y routers, con sesión cifrada.",
    "omt.m1.t": "Todas tus redes, una app",
    "omt.m1.d": "Sesión cifrada por router. LAN o Tailscale.",
    "omt.m2.t": "Actualiza la flota entera",
    "omt.m2.d": "Versión y actualización individual.",
    "omt.m3.t": "Adopta y reinicia",
    "omt.m3.d": "Adopta equipos y reinicia la flota.",
    "omt.m4.t": "Empareja con un QR",
    "omt.m4.d": "Token por dispositivo, revocable.",
    "omt.m5.t": "WiFi, clientes y tráfico",
    "omt.m5.d": "Claves, bloqueo, cuota y horario.",
    "omt.m6.t": "Segura por defecto",
    "omt.m6.d": "Sin contraseña guardada y huella TLS.",
    "omt.ctaApk": "Descargar para Android",
    "omt.ctaCode": "Código de la app",
    "omt.ctaVideo": "Verla en el vídeo",
    "omt.micro": "Android 8.0 · AGPL-3.0.",
    "omt.alt1": "NetGrip Mobile: lista de redes guardadas",
    "omt.alt2": "NetGrip Mobile: dispositivos de una red con rol y estado",
    "omt.alt3": "NetGrip Mobile: panel con la salud del router y el tráfico de 24 horas",

    "footer.tag": "Software libre (AGPL), hecho por su comunidad.",
    "footer.disclaimer": "OpenWrt es una marca de su proyecto; NetGrip no está afiliado oficialmente.",

    "meta.title": "NetGrip - OpenWrt para todos, con app Android",
    "meta.description": "Panel de 4 MB para OpenWrt: servicios detrás de un interruptor, con vuelta atrás automática. Sin cuentas ni nube, con app Android."
  },

  en: {
    "a11y.skip": "Skip to content",
    "a11y.lang": "Language",
    "a11y.theme": "Switch between light and dark theme",
    "a11y.star": "Star NetGrip on GitHub",
    "a11y.menu": "Open or close the navigation menu",
    "a11y.close": "Close the enlarged image",
    "a11y.prev": "View the previous screenshot",
    "a11y.next": "View the next screenshot",
    "a11y.lightbox": "Enlarged NetGrip image",

    "nav.features": "Features",
    "nav.shots": "Screenshots",
    "nav.github": "GitHub",
    "nav.demo": "Demo",
    "nav.star": "Star",

    "hero.eyebrow": "Free software · AGPL",
    "hero.title": "OpenWrt for everyone, made simple.",
    "hero.sub": "4 MB on your router: switches, plain words and rollback. No cloud.",
    "hero.ctaDemo": "Try the demo",
    "hero.ctaGithub": "View on GitHub",
    "hero.micro": "Demo with sample data.",
    "hero.shotAlt": "NetGrip Overview dashboard in light mode: router health, live traffic and per-core CPU",
    "hero.shotAltDark": "NetGrip Overview dashboard in dark mode: router health, live traffic and per-core CPU",

    "what.eyebrow": "What it is",
    "what.title": "All of OpenWrt, without the curve.",
    "what.p1": "OpenWrt has everything, but it is built for technical people.",
    "what.p2": "NetGrip puts it behind switches and plain words.",
    "what.cardTitle": "What is ours",
    "what.cardText": "Panel, MQTT, NetPulse agent and MCP.",
    "what.footprint": "10 MB on disk, 15 MB of RAM.",
    "weight.costTitle": "What it costs",
    "weight.number": "4 MB",
    "weight.numberNote": "binary and interface",
    "weight.cost2t": "Zero runtimes",
    "weight.cost2d": "no PHP, Python, Node or container",
    "weight.cost3t": "Two extra packages",
    "weight.cost3d": "ethtool-full and rpcd-mod-rpcsys",
    "weight.cost4t": "No new account",
    "weight.cost4d": "the session you already use",

    "feat.eyebrow": "Features",
    "feat.title": "Everything your router already does, made friendly.",
    "feat.f1.t": "Wi-Fi without the fuss",
    "feat.f1.d": "Guest and IoT networks in two taps, with a QR code.",
    "feat.f2.t": "VPN with WireGuard",
    "feat.f2.d": "Get in from anywhere with a QR code.",
    "feat.f3.t": "Who's on your network",
    "feat.f3.d": "Devices, usage and live traffic.",
    "feat.f4.t": "Visual firewall",
    "feat.f4.d": "Zones and rules as a diagram.",
    "feat.f5.t": "Bye-bye lag (SQM)",
    "feat.f5.d": "Smooth video calls.",
    "feat.f6.t": "A name for your home (DDNS)",
    "feat.f6.d": "Remote access without IPs.",
    "feat.f7.t": "Backups & templates",
    "feat.f7.d": "Before every change.",
    "feat.f9.t": "VLANs and ports",
    "feat.f9.d": "Separate wired networks.",
    "feat.f10.t": "CPU, core by core",
    "feat.f10.d": "Busiest core and dropped packets.",
    "feat.f11.t": "Diagnostics that explain",
    "feat.f11.d": "Ping, traceroute and DNS with a self-check.",
    "feat.f12.t": "What's open to the Internet",
    "feat.f12.d": "What is visible from outside.",
    "feat.f13.t": "Home Assistant and MQTT",
    "feat.f13.d": "Sensors and switches.",
    "feat.f14.t": "IP protection and banning",
    "feat.f14.d": "banIP lists and blocking.",
    "feat.f15.t": "Your router, talking to AI assistants",
    "feat.f15.d": "MCP with 10 read-only tools.",
    "feat.f16.t": "Opt-in advanced mode",
    "feat.f16.d": "VLANs, SNMP, storm control and ACLs.",
    "feat.f17.t": "Wi-Fi that tunes itself",
    "feat.f17.d": "Recommended channel and per-network schedules.",

    "shots.eyebrow": "Screenshots",
    "shots.title": "Looks as good as it works.",
    "shots.cap1": "Per-port VLANs, stats and LAG.",
    "shots.cap2": "Ads, firewall and DDNS.",
    "shots.cap3": "Guest and IoT with QR.",
    "shots.cap4": "Self-check and tools.",
    "shots.cap5": "Dark mode.",
    "shots.note": "Screenshots from demo mode.",
    "shots.alt1": "NetGrip ports screen: per-port VLAN table with U/T tagging, statistics and LAG",
    "shots.alt2": "NetGrip services screen: ad blocking, visual firewall, DDNS and per-device usage",
    "shots.alt3": "NetGrip Wi-Fi screen with guest and IoT networks and QR codes",
    "shots.alt4": "NetGrip diagnostics screen with an explained self-test plus ping, traceroute, DNS and port tools",
    "shots.alt5": "NetGrip Overview dashboard in dark mode with traffic charts",

    "comm.eyebrow": "Community",
    "comm.title": "Free today, free forever.",
    "comm.p": "AGPL, no paid plans or capped features.",
    "comm.c1.t": "Report or request",
    "comm.c1.d": "Open an issue with the bug or the idea.",
    "comm.c2.t": "Translate",
    "comm.c2.d": "Spanish and English. Add yours.",
    "comm.c3.t": "Code",
    "comm.c3.d": "React and Go. PRs welcome.",
    "comm.github": "Check it out on GitHub",
    "comm.netpulse": "Several routers? <a href=\"{NETPULSE_URL}\" target=\"_blank\" rel=\"noopener\">NetPulse</a>.",
    "comm.star": "Useful? <a href=\"https://github.com/gnacho/netgrip/stargazers\" target=\"_blank\" rel=\"noopener\">A star</a> helps.",
    "cta.github": "View on GitHub",

    "nav.android": "Android",
    "nav.new": "New",
    "nav.why": "Why",
    "nav.install": "Install",
    "hero.ctaInstall": "Install it in a minute",
    "hero.sound": "Watch with sound",
    "hero.videoAria": "38-second video: NetGrip in action",
    "hero.loading": "Loading video…",
    "why.eyebrow": "Why switch",
    "why.title": "OpenWrt stays. What changes is how you use it.",
    "why.sub": "LuCI shows options. NetGrip takes you to the result: an isolated guest WiFi.",
    "why.luciTag": "With LuCI",
    "why.luciCount": "5 screens",
    "why.ngTag": "With NetGrip",
    "why.ngCount": "2 taps",
    "why.l1a": "Network › Interfaces",
    "why.l1b": "Create the guest interface with its IP",
    "why.l2a": "Network › Interfaces › guest",
    "why.l2b": "Enable DHCP",
    "why.l3a": "Network › Firewall",
    "why.l3b": "Create the zone, forward and DNS rules",
    "why.l4a": "Network › Wireless",
    "why.l4b": "Add the SSID and attach it",
    "why.l5a": "Save & Apply",
    "why.l5b": "By hand",
    "why.ngCard": "Guest Wi-Fi",
    "why.ngCardD": "Name it and done",
    "why.n1": "Creates the network, DHCP, zone and SSID",
    "why.n2": "Saves a snapshot first",
    "why.n3": "Checks and rolls back on its own",
    "why.n4": "Gives you the QR code",
    "why.r1t": "The same configuration",
    "why.r1d": "The same UCI config as LuCI.",
    "why.r2t": "No LuCI needed",
    "why.r2d": "It goes through rpcd, no web server. It lives with LuCI.",
    "shots.cap0": "Overview: health, internet, traffic and CPU.",
    "inst.eyebrow": "Install",
    "inst.title": "One minute. One command.",
    "inst.sub": "OpenWrt 24.10 and 25.12, amd64, ARM and MIPS.",
    "inst.copy": "Copy",
    "inst.copied": "Copied",
    "inst.s1t": "SSH in",
    "inst.s2t": "Paste the command",
    "inst.s2d": "apk or opkg, depending on your version.",
    "inst.s3t": "Open the panel",
    "inst.s3d": "At <code>http://&lt;router&gt;:8090</code>, with the root password.",
    "inst.notes": "Read it first: <a href=\"https://github.com/gnacho/netgrip/blob/main/install.sh\" target=\"_blank\" rel=\"noopener\">install.sh</a>. Remove it with <code>apk del netgrip</code> or <code>opkg remove netgrip</code>. Your config is untouched.",
    "inst.demo": "Try the demo first",
    "a11y.video": "NetGrip video",
    "a11y.closeVideo": "Close the video",
    "omt.kicker": "Oh, and one more thing…",
    "omt.title": "NetGrip, in your pocket.",
    "omt.sub": "The native Android app: your networks and routers, with an encrypted session.",
    "omt.m1.t": "Every network, one app",
    "omt.m1.d": "Encrypted session per router. LAN or Tailscale.",
    "omt.m2.t": "Update the whole fleet",
    "omt.m2.d": "Version and one-by-one updates.",
    "omt.m3.t": "Adopt and reboot",
    "omt.m3.d": "Adopt devices and restart the fleet.",
    "omt.m4.t": "Pair with a QR code",
    "omt.m4.d": "Per-device token, revocable.",
    "omt.m5.t": "Wi-Fi, clients and traffic",
    "omt.m5.d": "Keys, blocking, quota and schedule.",
    "omt.m6.t": "Secure by default",
    "omt.m6.d": "No stored password, TLS pinning.",
    "omt.ctaApk": "Download for Android",
    "omt.ctaCode": "App source code",
    "omt.ctaVideo": "See it in the video",
    "omt.micro": "Android 8.0 · AGPL-3.0.",
    "omt.alt1": "NetGrip Mobile: list of saved networks",
    "omt.alt2": "NetGrip Mobile: devices of a network with role and status",
    "omt.alt3": "NetGrip Mobile: dashboard with router health and 24-hour traffic",

    "footer.tag": "Free software (AGPL), built by its community.",
    "footer.disclaimer": "OpenWrt is a trademark of its project; NetGrip is not officially affiliated.",

    "meta.title": "NetGrip - OpenWrt for everyone, with an Android app",
    "meta.description": "A 4 MB OpenWrt panel: every service behind a switch, with automatic rollback. No accounts, no cloud, with a native Android app."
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
  /* Los mismos 15 idiomas que el panel y la app, en el mismo orden. */
  const LANGS = ["en", "de", "es", "fr", "id", "it", "pt", "tr", "vi", "ru", "zh", "ja", "ko", "hi", "bn"];
  const langSelect = document.getElementById("lang-select");

  function currentLang() {
    const l = root.getAttribute("lang");
    return I18N[l] ? l : "es";
  }

  /* Descarga el catálogo de un idioma que no viene en este fichero. */
  function loadLang(lang) {
    if (I18N[lang]) return Promise.resolve(lang);
    return fetch("i18n/" + lang + ".json")
      .then((r) => { if (!r.ok) throw new Error(r.status); return r.json(); })
      .then((dict) => { I18N[lang] = dict; return lang; });
  }

  /* El primer idioma del navegador que el sitio habla, o null. */
  function browserLang() {
    const prefs = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language || ""];
    for (const p of prefs) {
      const base = String(p).toLowerCase().split("-")[0];
      if (LANGS.includes(base)) return base;
    }
    return null;
  }

  function translate(str) {
    return str
      .replaceAll("{DEMO_URL}", DEMO_URL)
      .replaceAll("{REPO_URL}", REPO_URL)
      .replaceAll("{NETPULSE_URL}", NETPULSE_URL);
  }

  function applyLang(lang, persist) {
    if (!I18N[lang]) {
      loadLang(lang).then(() => applyLang(lang, persist))
        .catch(() => { if (lang !== "en") applyLang("en", false); });
      return;
    }
    const dict = I18N[lang];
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

    if (langSelect) {
      langSelect.value = lang;
      const code = document.getElementById("lang-code");
      if (code) code.textContent = lang.toUpperCase();
      if (dict["a11y.lang"]) langSelect.setAttribute("aria-label", dict["a11y.lang"]);
    }

    updateHeroShot();
  }

  if (langSelect) {
    langSelect.addEventListener("change", () => applyLang(langSelect.value, true));
  }

  /* Idioma inicial: ?lang= (enlaces hreflang), luego lo que el usuario
     eligió, luego el idioma del navegador y, si no lo hablamos, inglés. */
  let initialLang = null;
  try {
    const q = new URLSearchParams(window.location.search).get("lang");
    if (q && LANGS.includes(q)) initialLang = q;
  } catch (e) { /* noop */ }
  if (!initialLang) {
    try {
      const saved = localStorage.getItem(LS_LANG);
      if (saved && LANGS.includes(saved)) initialLang = saved;
    } catch (e) { /* noop */ }
  }
  if (!initialLang) initialLang = browserLang() || "en";
  applyLang(initialLang, false);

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

  /* ---------- Hero: reproduce solo mientras se ve; con sonido al pedirlo ---------- */
  const heroVideo = document.getElementById("hero-video");
  if (heroVideo) {
    const wrap = heroVideo.parentElement;
    const soundBtn = document.getElementById("hero-sound");
    const saveData = navigator.connection && navigator.connection.saveData;
    const tryPlay = () => { const p = heroVideo.play(); if (p && p.catch) p.catch(() => {}); };
    const markReady = () => wrap.classList.add("is-ready");
    ["loadeddata", "canplay", "playing"].forEach((ev) => heroVideo.addEventListener(ev, markReady));
    heroVideo.addEventListener("error", () => {
      markReady();
      heroVideo.setAttribute("controls", "");
    });
    if (heroVideo.readyState >= 2) markReady();
    if (reducedMotion || saveData) {
      heroVideo.removeAttribute("autoplay");
      heroVideo.removeAttribute("loop");
      heroVideo.preload = "none";
      heroVideo.setAttribute("controls", "");
      heroVideo.pause();
      markReady();
    } else {
      let heroInView = false;
      const setHeroState = (onScreen) => {
        heroInView = onScreen;
        if (onScreen) tryPlay();
        else heroVideo.pause();
      };
      if ("IntersectionObserver" in window) {
        new IntersectionObserver((entries) => {
          entries.forEach((entry) => setHeroState(entry.isIntersecting));
        }, { threshold: 0.01 }).observe(heroVideo);
      } else {
        heroInView = true;
        tryPlay();
      }
      document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "hidden") heroVideo.pause();
        else if (heroInView && heroVideo.muted) tryPlay();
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
      const dict = I18N[currentLang()];
      if (!copied) { label.textContent = dict["inst.copy"]; return; }
      copyBtn.classList.add("copied"); label.textContent = dict["inst.copied"];
      window.setTimeout(() => { copyBtn.classList.remove("copied"); label.textContent = dict["inst.copy"]; }, 1800);
    });
  }

  /* ---------- Vídeo de 38 s: modal con sonido, solo al pedirlo ---------- */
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
