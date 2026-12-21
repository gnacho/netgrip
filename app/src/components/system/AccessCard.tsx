import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Lock, Pencil, ShieldCheck, TriangleAlert, X } from "lucide-react";
import { api, isDemo } from "../../api";
import type { AccessProbe, PlainAccess } from "../../types";
import {
  ActionBanner, AdvancedDisclosure, Button, Card, ConfirmDialog, HelpTip, Input, Pill,
  SegmentedControl, SkeletonRows, Toggle, useToast,
} from "../ui";
import { useRollbackConfirm } from "../rollback";
import { useActionCycle } from "../wifi/action";
import { classifySchemeChange, schemeWarningKey } from "../../lib/schemeWarning";
import { defaultPort, planPanelApply } from "../../lib/panelApply";

/** Which certificate the panel serves. "custom" is a pair somebody
 *  configured by hand; it is offered so that saving anything else in the card
 *  does not quietly rewrite the paths and throw that choice away. */
type CertSource = "panel" | "router" | "custom";

/** What the keep/revert window should tell the user, if anything. */
// durationToMin turns a Go time.Duration ("12h0m0s") into minutes.
function durationToMin(d: string): number {
  if (!d) return 720;
  let total = 0;
  const re = /(\d+)([hms])/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(d)) !== null) {
    const n = Number(m[1]);
    if (m[2] === "h") total += n * 60;
    else if (m[2] === "m") total += n;
    else total += n / 60;
  }
  return Math.round(total) || 720;
}

function fmtMinutes(min: number): string {
  return min % 60 === 0 ? `${min / 60} h` : `${min} min`;
}

/** Three separate services live in this card: the panel, the router web UI
 *  and SSH.
 *
 *  It opens in reading mode, because it is a page of facts about where each
 *  door is before it is a form (#912). The pencil turns it into the form, and
 *  cancelling puts back exactly what the probe said.
 *
 *  Each service saves on its own deliberately - with a single button,
 *  changing the router web UI's ports reapplied SSH as well and could fail
 *  with an error about dropbear, which is not what anybody had touched. */
export function AccessCard({ index = 2 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<AccessProbe>();
  const [editing, setEditing] = useState(false);
  const [webHttp, setWebHttp] = useState(80);
  const [webHttps, setWebHttps] = useState(443);
  const [webForce, setWebForce] = useState(false);
  const [sshEnabled, setSshEnabled] = useState(true);
  const [sshPort, setSshPort] = useState("22");
  const [ttlMin, setTtlMin] = useState(720);
  const [panelPort, setPanelPort] = useState(8090);
  const [hasCert, setHasCert] = useState(false);
  const [hasRouterCert, setHasRouterCert] = useState(false);
  // What is being served right now, which need not be what is configured:
  // if the configured pair is missing the panel serves another and says so.
  const [servingTls, setServingTls] = useState(false);
  const [serving, setServing] = useState<"" | "panel" | "router" | "custom">("");
  // What is already applied, so Save can tell whether anything really
  // changed: only then is a restart needed, taking the browser with it.
  const [appliedHttps, setAppliedHttps] = useState(false);
  const [appliedCert, setAppliedCert] = useState<CertSource>("panel");
  const [panelHttps, setPanelHttps] = useState(false);
  const [panelCert, setPanelCert] = useState<CertSource>("panel");
  const [confirmScheme, setConfirmScheme] = useState(false);
  // El interruptor único: NetGrip en 443 y LuCI en 4443, con certificados.
  const [secureOn, setSecureOn] = useState(false);
  const [securePrev, setSecurePrev] = useState(false);
  const [confirmSecure, setConfirmSecure] = useState(false);

  const panel = useActionCycle();
  const web = useActionCycle();
  const ssh = useActionCycle();
  const secure = useActionCycle();
  // The same keep/revert window LAN uses: the server arms it and reverts
  // unless the browser says it can still reach what it just changed.
  const rc = useRollbackConfirm();

  const reload = () => {
    api.access().then((p) => {
      setProbe(p);
      setWebHttp(p.web.http_port);
      setWebHttps(p.web.https_port);
      setWebForce(p.web.force_https);
      setSshEnabled(p.ssh.enabled);
      setSshPort(p.ssh.port || "22");
      setTtlMin(durationToMin(p.panel.session_ttl));
      setPanelPort(p.panel.http_port);
      setSecureOn(p.secure?.recommended ?? false);
      setSecurePrev(p.secure?.previous ?? false);
    }).catch(() => {});
    api.httpsState().then((s) => {
      setHasCert(s.has_cert);
      setHasRouterCert(s.router_cert);
      setPanelHttps(s.enabled);
      setAppliedHttps(s.enabled);
      setPanelCert(s.cert);
      setAppliedCert(s.cert);
      setServingTls(s.serving);
      setServing(s.serving_source ?? "");
    }).catch(() => {});
  };
  useEffect(reload, []);

  // Editing can always be backed out, and Escape is what people try first.
  // It is ignored while the rollback window is up: that one owns the modal
  // and its own Escape.
  useEffect(() => {
    if (!editing || rc.pending) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setEditing(false);
      reload();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [editing, rc.pending]);

  const schemeTarget = (https: boolean) =>
    `${https ? "https" : "http"}://${window.location.host}${window.location.pathname}`;

  // The router web UI answers on the router, so its new address is the host
  // this panel was reached on plus the port that was just applied.
  const routerUrl = (https: boolean, port: number) =>
    `${https ? "https" : "http"}://${window.location.hostname}:${port}/`;

  // La dirección "sin puerto": el puerto estándar del esquema no se escribe.
  const bareUrl = (https: boolean, port: number) =>
    `${https ? "https" : "http"}://${window.location.hostname}${port === defaultPort(https) ? "" : `:${port}`}/`;

  // Un acceso en claro se nombra con su dirección real, la misma que hay que
  // abrir para arreglarlo.
  const plainUrl = (p: PlainAccess) =>
    `http://${window.location.hostname}${p.port === 80 ? "" : `:${p.port}`}/`;

  // La explicación del interruptor vive en el chip, nunca duplicada debajo
  // (norma de UI de las apps propias).
  const secureHintBody = [
    t("access.secureHint"),
    ...(secureOn && !securePrev ? [t("access.secureNoPrevious")] : []),
  ].join(" ");

  // El interruptor es la acción: no hay un segundo botón que guardar. Se
  // pregunta antes porque mueve las dos puertas, y el check vuelve a su sitio
  // si se cancela.
  const toggleSecure = (value: boolean) => {
    setSecureOn(value);
    setConfirmSecure(true);
  };

  const applySecure = (value: boolean) =>
    secure.run(async () => {
      const res = await api.setSecureAccess(value);
      if (!res.restarting) {
        setEditing(false);
        reload();
        return { status: "applied" as const };
      }
      push({
        tone: "ok",
        text: t(value ? "access.secureRestarting" : "access.secureOffRestarting"),
      });
      const port = res.port ?? (value ? 443 : probe?.panel.http_port ?? 8090);
      const https = res.https ?? value;
      if (!(await waitForRestart())) {
        push({ tone: "danger", text: t("access.panelHttpsNoRestart", { url: bareUrl(https, port) }) });
        return { status: "applied" as const };
      }
      window.location.href = bareUrl(https, port);
      return { status: "applied" as const };
    }).then((res) => {
      if (res?.status === "applied") { setEditing(false); reload(); }
    });

  // Anything that restarts the panel is asked about first rather than done
  // underneath the person who pressed Save. A certificate change counts: it
  // restarts too, and it often lands the browser on an interstitial for a
  // certificate it has never been shown.
  // What this save does to the scheme decides both whether to ask and what to
  // warn about: dropping HTTPS costs the session, turning it on costs an
  // interstitial, and the 30 s window is the same for both (#1311).
  const schemeChange = classifySchemeChange({
    from: appliedHttps,
    to: panelHttps,
    certChanged: panelHttps && panelCert !== appliedCert,
  });

  const savePanel = () => {
    if (schemeChange !== "none") {
      setConfirmScheme(true);
      return;
    }
    void applyPanel();
  };

  // Everything in the panel section is applied here, on Save. The HTTPS
  // switch used to apply on the toggle itself, which is exactly what a Save
  // button says will not happen.
  const applyPanel = () =>
    panel.run(async () => {
      // Que hay que aplicar lo decide planPanelApply, fuera del componente y
      // con prueba propia (#1378). Antes era una cadena de if cuyo ultimo
      // tramo - el unico que trataba el certificado sin tocar el puerto - era
      // inalcanzable, porque certChanged compartia condicion con el esquema.
      const plan = planPanelApply({
        https: panelHttps,
        cert: panelCert,
        port: panelPort,
        appliedHttps,
        appliedCert,
        appliedPort: probe?.panel.http_port ?? panelPort,
      });
      await api.setPanelSessionTtl(ttlMin);
      if (plan.kind === "none") return { status: "applied" as const };

      if (plan.kind === "scheme") {
        // Simplificado a propósito: HTTPS va al puerto estándar (443) y HTTP
        // al suyo (80), en el mismo reinicio. Dejar TLS en 8090 obliga a
        // escribir el puerto y HTTP en ese mismo puerto responde "Client sent
        // an HTTP request to an HTTPS server".
        setPanelPort(plan.port);
        // El puerto escrito se descarta, pero se dice: cambiarlo en silencio
        // es lo que convertia una regla razonable en una sorpresa.
        if (plan.discardedPort !== undefined) {
          push({ tone: "warn", text: t("access.panelPortDiscarded", { typed: plan.discardedPort, port: plan.port }) });
        }
        const res = await api.setPanelHttps(panelHttps, panelCert, plan.port);
        setAppliedHttps(panelHttps);
        setAppliedCert(panelCert);
        if (!res.restarting) return { status: "applied" as const };
        push({ tone: "ok", text: t("access.panelHttpsRestarting") });
        if (!(await waitForRestart())) {
          push({ tone: "danger", text: t("access.panelHttpsNoRestart", { url: bareUrl(panelHttps, plan.port) }) });
          return { status: "applied" as const };
        }
        window.location.href = bareUrl(panelHttps, plan.port);
        return { status: "applied" as const };
      }

      if (plan.kind === "port") {
        const res = await api.setPanelPort(plan.port);
        if (res.restarting) {
          push({ tone: "ok", text: t("access.panelPortRestarting", { port: plan.port }) });
          if (!(await waitForRestart())) {
            push({ tone: "danger", text: t("access.panelPortNoRestart") });
            return { status: "applied" as const };
          }
          window.location.href = bareUrl(panelHttps, plan.port);
        }
        return { status: "applied" as const };
      }

      // Solo el certificado: reinicia, pero la puerta no se mueve.
      const res = await api.setPanelHttps(panelHttps, panelCert);
      setAppliedCert(panelCert);
      // The server decides whether a restart is owed; it answers
      // "unchanged" when the running state already matches. Waiting for a
      // restart that was never scheduled would time out and report a
      // failure that did not happen.
      if (!res.restarting) return { status: "applied" as const };
      // Changing the certificate without changing the scheme restarts too,
      // but the URL does not move: waiting for it to come back is enough.
      push({ tone: "ok", text: t("access.panelHttpsRestarting") });
      if (!(await waitForRestart())) {
        // The restart never happened, so the certificate in use is still the
        // old one. The URL does not move either way, so there is nothing to
        // follow: say so and leave the tab where it is.
        push({ tone: "danger", text: t("access.panelHttpsNoRestart", { url: bareUrl(panelHttps, probe?.panel.http_port ?? panelPort) }) });
        return { status: "applied" as const };
      }
      reload();
      return { status: "applied" as const };
    }).then((res) => { if (res?.status === "applied") { setEditing(false); reload(); } });

  const saveWeb = async () => {
    if (!probe) return;
    // A new port or scheme is the door being moved: the server then arms the
    // revert window, and the browser has to say it can still get in.
    const risky = webHttp !== probe.web.http_port
      || webHttps !== probe.web.https_port
      || webForce !== probe.web.force_https;
    const res = await web.run(() => api.setWebAccess(
      { http_port: webHttp, https_port: webHttps, force_https: webForce, enabled: true },
      risky,
    ));
    if (res?.status !== "applied") return;
    if (res.confirm) {
      rc.arm(res.confirm, { address: routerUrl(webForce, webForce ? webHttps : webHttp) });
    }
    setEditing(false);
    reload();
  };

  const saveSsh = async () => {
    if (!probe) return;
    // Changing the port or turning SSH off can leave somebody outside, so
    // those two arm the window. Turning it on cannot.
    const risky = sshPort !== (probe.ssh.port || "22") || (probe.ssh.enabled && !sshEnabled);
    const res = await ssh.run(() => api.setSshAccess({ enabled: sshEnabled, port: sshPort }, risky));
    if (res?.status !== "applied") return;
    if (res.confirm) {
      rc.arm(res.confirm);
    }
    setEditing(false);
    reload();
  };

  // Changing the panel's own scheme means restarting it, so the tab that
  // asked is left on a URL that no longer answers.
  //
  // What can be observed from here is only that the OLD process goes away.
  // The new one cannot be asked whether it is up: on the old scheme it no
  // longer answers, and on the new one the request is cross-origin and, with
  // a self-signed certificate the browser has not been shown yet, fails for
  // a reason indistinguishable from "not up". So the old listener dying is
  // the signal, and it is the one that matters - if it never dies the
  // restart did not happen and following the new URL would land on a port
  // still speaking the old scheme.
  //
  // Returns whether the restart was actually observed. A fixed timer used to
  // stand in for this and fired early, so the browser asked for HTTP from a
  // listener that was still TLS: "Client sent an HTTP request to an HTTPS
  // server".
  const waitForRestart = async (): Promise<boolean> => {
    if (isDemo()) return true; // no process to wait for, and no /api/me either
    const deadline = Date.now() + 15000;
    while (Date.now() < deadline) {
      try {
        await fetch(`/api/me?probe=${Date.now()}`, { cache: "no-store" });
      } catch {
        // Gone. Now give the replacement time to bind before following it:
        // it has the whole of main() to get through - collectors, monitors,
        // the certificate - before it listens, and on a router that is
        // seconds. Navigating on the death signal alone lands on
        // connection-refused, which is the same error by another route.
        await new Promise((r) => setTimeout(r, 2500));
        return true;
      }
      await new Promise((r) => setTimeout(r, 300));
    }
    return false;
  };

  // The router's option appears only when that pair can be served: offering
  // one that saving would refuse is a promise the card cannot keep. The
  // current value is always among the options, or the control renders with
  // nothing selected and the card stops saying what is in use.
  const certOptions = [
    { value: "panel" as const, label: t("access.certOwn") },
    ...(hasRouterCert || panelCert === "router"
      ? [{ value: "router" as const, label: t("access.certRouter") }]
      : []),
    ...(panelCert === "custom" || appliedCert === "custom"
      ? [{ value: "custom" as const, label: t("access.certCustomOption") }]
      : []),
  ];

  // Chip (i) del certificado (#499): la explicación específica de la
  // opción elegida, más el estado del certificado propio si aplica.
  const certHintBody = [
    panelCert === "router"
      ? t("access.certRouterHint")
      : panelCert === "custom"
        ? t("access.certCustomHint")
        : t("access.certOwnHint"),
    ...(panelCert === "panel" ? [t(hasCert ? "access.ownCertReady" : "access.ownCertNone")] : []),
  ].join(" ");

  const numPort = (value: number, onChange: (v: number) => void, ariaLabel: string) => (
    <Input
      type="number" mono min={1} max={65535} value={value || ""} aria-label={ariaLabel}
      onChange={(e) => onChange(Number(e.target.value))}
      className="w-20"
    />
  );

  /** Sección de UNA fila (#500): título, controles en línea y Guardar. */
  const sectionRow = (title: ReactNode, controls: ReactNode, save: () => void, cycle: ReturnType<typeof useActionCycle>, disabled?: boolean) => (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border/60 px-3 py-2.5">
      <span className="flex items-center gap-1.5 text-caption font-semibold uppercase tracking-wide text-muted w-full sm:w-48 shrink-0">{title}</span>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 flex-1 min-w-0">{controls}</div>
      <div className="flex items-center gap-3 shrink-0">
        <Button size="sm" onClick={save} loading={cycle.busy} disabled={disabled}>{t("access.save")}</Button>
        {cycle.phase && (
          <ActionBanner phase={cycle.phase} text={cycle.phase === "done" ? t("access.saved") : undefined}
            detail={cycle.detail} onDone={cycle.clear} />
        )}
      </div>
    </div>
  );

  /** Bloque de lectura, con la misma rejilla que la fila editable. */
  const readBlock = (title: ReactNode, value: ReactNode) => (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 rounded-lg border border-border/60 px-3 py-2.5">
      <span className="flex items-center gap-1.5 text-caption font-semibold uppercase tracking-wide text-muted w-full sm:w-48 shrink-0">
        {title}
        {title === t("access.webSection") && probe?.web.http_port === 80 && (
          <HelpTip hover title={t("access.plainHttpWarnTitle")} body={t("access.plainHttpWarn")} />
        )}
      </span>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 flex-1 min-w-0">{value}</div>
    </div>
  );

  // What this process is really serving. serving_port is 0 when the server
  // did not report it (an older build), and then the configured value is the
  // only one there is; the two are never mixed up silently.
  const runningPort = probe && probe.panel.serving_port && probe.panel.serving_port > 0
    ? probe.panel.serving_port
    : probe?.panel.http_port;
  const portDiffers = !!probe && (probe.panel.serving_port ?? 0) > 0
    && probe.panel.serving_port !== probe.panel.http_port;
  const panelTls = probe && (probe.panel.serving_port ?? 0) > 0 ? !!probe.panel.serving_https : servingTls;
  // The router web UI only belongs here while it is actually serving: installed
  // but stopped means those ports lead nowhere, so the row is not shown at all.
  const webActive = !!probe && probe.web.installed && probe.web.enabled;
  // El backend actual manda siempre una lista, pero un panel antiguo o una
  // respuesta a medio actualizar pueden dejarla en null. La tarjeta no se
  // cae por eso.
  const plainAccesses = probe?.secure?.plain ?? [];


  const dot = <span className="text-border-strong" aria-hidden="true">·</span>;

  return (
    <Card
      index={index}
      title={t("access.title")}
      icon={Lock}
      help="access"
      action={probe && (
        <div className="flex items-center gap-2">
          {!editing && plainAccesses.length > 0 && (
            <Pill tone="warn">{t("access.secureShort")}</Pill>
          )}
          {editing ? (
            <Button variant="secondary" size="sm" onClick={() => { setEditing(false); reload(); }}
              aria-label={t("common.cancel")}
              disabled={panel.busy || web.busy || ssh.busy || secure.busy}>
              <X size={16} aria-hidden="true" /> {t("common.cancel")}
            </Button>
          ) : (
            <Button variant="ghost" size="sm" onClick={() => setEditing(true)}
              aria-label={t("access.edit")} title={t("access.edit")}>
              <Pencil size={16} />
            </Button>
          )}
        </div>
      )}
    >
      <ConfirmDialog
        open={confirmScheme}
        onClose={() => setConfirmScheme(false)}
        onConfirm={() => { setConfirmScheme(false); void applyPanel(); }}
        title={t("access.panelSection")}
        consequence={t(schemeWarningKey(schemeChange), {
          // The address the save actually produces, not the current host with
          // the scheme swapped: a panel on 8443 moving to HTTP lands on 80.
          url: schemeChange === "certificate"
            ? schemeTarget(panelHttps)
            : bareUrl(panelHttps, defaultPort(panelHttps)),
          // Where the watchdog puts it back: the address being used right now.
          current: `${window.location.origin}/`,
        })}
        confirmLabel={t("access.save")}
      />
      <ConfirmDialog
        open={confirmSecure}
        onClose={() => { setConfirmSecure(false); setSecureOn(probe?.secure?.recommended ?? false); }}
        onConfirm={() => { setConfirmSecure(false); void applySecure(secureOn); }}
        title={t("access.secureSection")}
        consequence={secureOn
          ? t("access.secureConfirm", { url: bareUrl(true, 443), luci: bareUrl(true, 4443) })
          : t("access.secureOffConfirm")}
        confirmLabel={t("access.save")}
      />
      {!probe ? (
        <SkeletonRows rows={3} />
      ) : editing ? (
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border/60 px-3 py-2.5">
            <span className="flex items-center gap-1.5 text-caption font-semibold uppercase tracking-wide text-muted w-full sm:w-48 shrink-0">
              {t("access.secureSection")}
              <HelpTip title={t("access.secureSection")} body={secureHintBody} />
            </span>
            <div className="flex flex-1 flex-wrap items-center gap-x-3 gap-y-2 min-w-0">
              <Pill tone="ok">{t("access.secureRecommended")}</Pill>
              <span className="text-small">{t("access.secureToggle")}</span>
              <Toggle
                checked={secureOn}
                onChange={toggleSecure}
                label={t("access.secureToggle")}
                disabled={secureOn && !securePrev}
                busy={secure.busy}
              />
              {secure.phase && (
                <ActionBanner phase={secure.phase}
                  text={secure.phase === "done" ? t("access.saved") : undefined}
                  detail={secure.detail} onDone={secure.clear} />
              )}
            </div>
          </div>

          <AdvancedDisclosure label={t("common.advanced")}>
            <div className="flex flex-col gap-2">
          {sectionRow(
            t("access.panelSection"),
            <>
              {secureOn ? (
                // Con el acceso seguro activo el puerto y el esquema los fija
                // el interruptor: 443 y HTTPS, sin campo que invite a moverlo.
                <span className="text-caption text-muted">{t("access.securePanelFixed")}</span>
              ) : (
                <>
                  {/* HTTPS manda: al activarlo el panel se va al 443 y al
                      desactivarlo al 80, así que el puerto normal no se escribe.
                      El campo queda para casos raros (80 ocupado por LuCI). */}
                  <span className="text-small whitespace-nowrap">{t("access.panelHttps")}</span>
                  <HelpTip title={t("access.panelHttps")} body={t("access.panelHttpsHint")} />
                  <Toggle checked={panelHttps} onChange={setPanelHttps} label={t("access.panelHttps")} />
                  {dot}
                  <span className="text-small text-muted whitespace-nowrap">{t("access.port")}</span>
                  <HelpTip title={t("access.port")} body={t("access.panelPortHint")} />
                  {numPort(panelPort, setPanelPort, t("access.panelPort"))}
                </>
              )}
              {dot}
              <span className="text-small text-muted whitespace-nowrap">{t("access.sessionTtl")}</span>
              <div className="flex items-center gap-1.5">
                <Input type="number" mono min={1} max={100000} value={ttlMin || ""}
                  aria-label={t("access.sessionTtl")}
                  onChange={(e) => setTtlMin(Number(e.target.value))} className="w-16" />
                <span className="text-small text-muted">{t("access.minutes")}</span>
              </div>
              {panelHttps && (
                <>
                  {dot}
                  <span className="text-small text-muted whitespace-nowrap">{t("access.certSource")}</span>
                  <HelpTip title={t("access.certSource")} body={certHintBody} />
                  <SegmentedControl
                    size="sm"
                    ariaLabel={t("access.certSource")}
                    value={panelCert}
                    onChange={(v) => setPanelCert(v)}
                    options={certOptions}
                  />
                </>
              )}
              <span className="flex items-center gap-1.5 min-w-0">
                <ShieldCheck size={14} className={servingTls ? "text-ok" : "text-faint"} aria-hidden="true" />
                <span className="text-caption text-muted truncate">
                  {servingTls
                    ? t("access.servingWith", {
                        // An unknown source still means TLS is on: say so
                        // rather than claiming plain HTTP, which is the one
                        // thing that must never be shown wrongly.
                        cert:
                          serving === "panel" ? t("access.certOwn")
                            : serving === "router" ? t("access.certRouter")
                              : t("access.certCustom"),
                      })
                    : t("access.servingPlain")}
                </span>
              </span>
            </>,
            savePanel, panel, ttlMin <= 0,
          )}

          {/* Sin interfaz web en el router esos puertos no llevan a ningún
              panel (#638). */}
          {webActive && sectionRow(
            <>
              {t("access.webSection")}
              {probe.web.http_port === 80 && (
                <HelpTip hover title={t("access.plainHttpWarnTitle")} body={t("access.plainHttpWarn")} />
              )}
            </>,
            <>
              <span className="text-small text-muted whitespace-nowrap">{t("access.webPorts")}</span>
              <div className="flex items-center gap-1.5">
                {numPort(webHttp, setWebHttp, t("access.webHttp"))}
                <span className="text-small text-muted">/</span>
                {numPort(webHttps, setWebHttps, t("access.webHttps"))}
              </div>
              {dot}
              <span className="text-small whitespace-nowrap">{t("access.forceHttps")}</span>
              <Toggle checked={webForce} onChange={setWebForce} label={t("access.forceHttps")} />
              <HelpTip title={t("access.webPortHintTitle")} body={t("access.webPortHint")} />
            </>,
            () => { void saveWeb(); }, web,
          )}
            </div>
          </AdvancedDisclosure>

          {sectionRow(
            t("access.sshSection"),
            <>
              <span className="text-small whitespace-nowrap">{t("access.enableSsh")}</span>
              <HelpTip title={t("access.enableSsh")} body={t("access.sshHint")} />
              <Toggle checked={sshEnabled} onChange={setSshEnabled} label={t("access.enableSsh")} />
              {dot}
              <span className="text-small text-muted whitespace-nowrap">{t("access.sshPort")}</span>
              <Input type="number" mono min={1} max={65535} value={sshPort}
                aria-label={t("access.sshPort")} onChange={(e) => setSshPort(e.target.value)} className="w-20" />
            </>,
            () => { void saveSsh(); }, ssh,
          )}

          <p className="mt-1 text-caption text-muted">{t("access.cancelHint")}</p>
        </div>
      ) : (
        <div className="flex flex-col gap-2">
          {plainAccesses.length > 0 ? (
            <div className="rounded-lg border border-warn/40 bg-warn-soft px-3 py-2.5">
              <div className="flex items-start gap-2">
                <TriangleAlert size={16} className="mt-0.5 shrink-0 text-warn" aria-hidden="true" />
                <div className="min-w-0">
                  <p className="text-small font-medium">{t("access.securePlainTitle")}</p>
                  <p className="text-caption text-muted mt-0.5">{t("access.securePlainBody")}</p>
                  <ul className="mt-1 flex flex-col gap-0.5">
                    {plainAccesses.map((p) => (
                      <li key={p.service} className="font-mono text-caption break-all">
                        {t(p.service === "panel" ? "access.securePlainPanel" : "access.securePlainWeb",
                          { url: plainUrl(p) })}
                      </li>
                    ))}
                  </ul>
                </div>
              </div>
            </div>
          ) : (
            <p className="flex items-center gap-1.5 text-caption text-muted">
              <ShieldCheck size={14} className="text-ok" aria-hidden="true" />
              {t("access.secureAllGood")}
            </p>
          )}

          {readBlock(t("access.panelSection"), <>
            <span className="text-small text-muted">{t("access.port")}</span>
            <span className="font-mono text-body">{runningPort}</span>
            <Pill tone={panelTls ? "ok" : "muted"}>{panelTls ? t("access.schemeHttps") : t("access.schemeHttp")}</Pill>
            {dot}
            <span className="text-small text-muted">{t("access.sessionLasts")}</span>
            <span className="text-small">{fmtMinutes(ttlMin)}</span>
            {portDiffers && (
              <span className="text-caption text-warn w-full">
                {t("access.portDiffers", { running: runningPort, configured: probe.panel.http_port })}
              </span>
            )}
          </>)}

          {webActive && readBlock(t("access.webSection"), <>
            <span className="text-small text-muted">{t("access.portHttp")}</span>
            <span className="font-mono text-body">{probe.web.http_port}</span>
            {dot}
            <span className="text-small text-muted">{t("access.portHttps")}</span>
            <span className="font-mono text-body">{probe.web.https_port}</span>
            {dot}
            <span className="text-small text-muted">{t("access.forceHttps")}</span>
            <Pill tone={probe.web.force_https ? "ok" : "muted"}>
              {probe.web.force_https ? t("access.on") : t("access.off")}
            </Pill>
          </>)}

          {readBlock(t("access.sshSection"), <>
            <Pill tone={probe.ssh.enabled ? "ok" : "muted"}>
              {probe.ssh.enabled ? t("access.enabled") : t("access.disabled")}
            </Pill>
            {dot}
            <span className="text-small text-muted">{t("access.sshPort")}</span>
            <span className="font-mono text-body">{probe.ssh.port || "22"}</span>
          </>)}
        </div>
      )}

    </Card>
  );
}
