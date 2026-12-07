import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Download, ExternalLink, Eye, EyeOff, RefreshCw, Shield, Square, TriangleAlert } from "lucide-react";
import { api } from "../../api";
import type { AdGuardCredentials, AdGuardJailProbe, DNSConfig } from "../../types";
import { Button, Card, ConfirmDialog, Field, HelpTip, Input, Pill, SkeletonRows, Toggle, useToast } from "../ui";
import { InstallProgress, useInstallJob } from "../wizard/common";
import { CopyButton, TechName } from "./shared";
import { useRollbackConfirm } from "../rollback";

/** Select con el mismo estilo "filled" del Input de foundations (§4). */
const SELECT_CLS = `h-[var(--input-h)] rounded-[10px] border border-transparent bg-fill px-2 text-small
  outline-none transition-[background-color,border-color,box-shadow] duration-[var(--dur-fast)]
  hover:border-border-strong focus:bg-surface focus:shadow-[0_0_0_2px_var(--color-accent)]`;

/**
 * AdGuard Home (#359, #360): un único toggle de "protección DNS" que hace el
 * handoff completo. ON = paquete instalado, servicio en marcha y dnsmasq
 * entregándole toda la red (con backup y healthcheck, en el backend). OFF =
 * config DNS previa restaurada y servicio parado, sin desinstalar. El estado
 * intermedio "en marcha pero sin filtrado" lleva su propia pill.
 */
export function AdguardCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const { begin, running: installing, job } = useInstallJob();
  const [cfg, setCfg] = useState<DNSConfig>();
  const [jail, setJail] = useState<AdGuardJailProbe>();
  const [busyWith, setBusyWith] = useState<"enable" | "disable" | null>(null);
  const busy = busyWith !== null;
  const [confirmEnable, setConfirmEnable] = useState(false);
  const [confirmDisable, setConfirmDisable] = useState(false);
  // DoH (#364)
  const [provider, setProvider] = useState<string>("");
  const [customUrl, setCustomUrl] = useState("");
  const [dohBusy, setDohBusy] = useState(false);
  // Credenciales web provisionadas por NetGrip (#424)
  const [cred, setCred] = useState<AdGuardCredentials>();
  const [showPass, setShowPass] = useState(false);
  const [credBusy, setCredBusy] = useState(false);
  const [confirmRegen, setConfirmRegen] = useState(false);
  // Clientes reales (#671): redirige el DNS de la LAN a AdGuard.
  const [clientsBusy, setClientsBusy] = useState(false);
  // Forwarders de dnsmasq que se saltan AdGuard (#673).
  const [fwdBusy, setFwdBusy] = useState(false);
  const rc = useRollbackConfirm();

  const load = () => api.dns().then(setCfg).catch(() => {});
  useEffect(() => { void load(); }, []);
  useEffect(() => {
    api.adguardJail().then(setJail).catch(() => setJail(undefined));
  }, []);

  const credState = cfg?.adguard_credentials;
  useEffect(() => {
    if (credState === "managed") api.adguardCredentials().then(setCred).catch(() => {});
    else setCred(undefined);
  }, [credState]);

  if (!cfg) return <Card index={index} icon={Shield} iconTone="success" title={t("adguard.title")}><SkeletonRows rows={2} /></Card>;
  if (!cfg.applicable && !cfg.adguard_active) return null;

  const dashboardUrl = `http://${window.location.hostname}:3000`;
  const protection = cfg.adguard_protection;
  // Memoria y listas (#1016): el pico es lo que decide si la próxima
  // actualización de filtros cabe en la RAM del router.
  const rssMB = Math.round((cfg.adguard_rss_kb ?? 0) / 1024);
  const peakMB = Math.round((cfg.adguard_peak_rss_kb ?? 0) / 1024);
  const totalMB = Math.round((cfg.adguard_mem_total_kb ?? 0) / 1024);
  const freeMB = Math.round((cfg.adguard_mem_available_kb ?? 0) / 1024);
  const rules = cfg.adguard_rules ?? 0;
  const lists = cfg.adguard_lists ?? 0;
  const peakPct = totalMB > 0 ? Math.round((peakMB * 100) / totalMB) : 0;
  const memoryWarn = Boolean(cfg.adguard_memory_warning || cfg.adguard_rules_warning);
  const fmtRules = rules >= 1000 ? `${Math.round(rules / 1000)}k` : String(rules);

  const doEnable = async () => {
    setConfirmEnable(false);
    setBusyWith("enable");
    try {
      if (!cfg.adguard_installed) {
        const j = await begin(() => api.wizardPackages(["adguard"]));
        if (j.phase !== "done") {
          push({ tone: "danger", text: j.error || t("adguard.installFailed") });
          return;
        }
      }
      const res = await api.adguardProtection(true);
      if (res.error) push({ tone: "danger", text: t("adguard.protectionFailed"), detail: res.error });
      else {
        if (res.state) setCfg(res.state);
        push({ tone: "ok", text: t("adguard.protectionEnabled") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.protectionFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusyWith(null);
      void load();
    }
  };

  const doDisable = async () => {
    setConfirmDisable(false);
    setBusyWith("disable");
    try {
      const res = await api.adguardProtection(false);
      if (res.error) push({ tone: "danger", text: t("adguard.protectionFailed"), detail: res.error });
      else {
        if (res.state) setCfg(res.state);
        push({ tone: "ok", text: t("adguard.protectionDisabled") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.protectionFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusyWith(null);
      void load();
    }
  };

  const stopService = async () => {
    setBusyWith("disable");
    try {
      const res = await api.adguardAction("stop");
      if (res.error) push({ tone: "danger", text: t("adguard.actionFailed"), detail: res.error });
      else {
        if (res.state) setCfg(res.state);
        void load();
      }
    } finally {
      setBusyWith(null);
    }
  };

  const dohUpstreamCount = (cfg.doh_upstreams ?? []).filter((u) => u.startsWith("https://")).length;
  const effectiveProvider = provider || cfg.doh_providers?.[0]?.id || "custom";

  const resolveUpstreams = (): string[] => {
    if (effectiveProvider === "custom") return customUrl.trim() ? [customUrl.trim()] : [];
    const p = (cfg.doh_providers ?? []).find((x) => x.id === effectiveProvider);
    return p ? [p.url] : [];
  };
  const canActivate = resolveUpstreams().length > 0;

  // Redirige el DNS de los clientes a AdGuard (#671). Toca el cortafuegos de
  // un router en producción: el servidor hace snapshot, verifica el DNAT en
  // el ruleset y arma la ventana de reversión.
  const toggleClients = async (on: boolean) => {
    setClientsBusy(true);
    try {
      const res = await api.adguardClients(on);
      if (res.error) {
        push({ tone: "danger", text: t("adguard.clientsFailed"), detail: res.error });
      } else {
        if (res.state) setCfg(res.state);
        rc.arm(res.confirm);
        push({ tone: "ok", text: on ? t("adguard.clientsOn") : t("adguard.clientsOff") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.clientsFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setClientsBusy(false);
      void load();
    }
  };

  // Quita los servidores globales de dnsmasq que no son AdGuard (#673).
  const dropForwarders = async () => {
    setFwdBusy(true);
    try {
      const res = await api.adguardForwarders();
      if (res.error) {
        push({ tone: "danger", text: t("adguard.forwardersFailed"), detail: res.error });
      } else {
        if (res.state) setCfg(res.state);
        push({ tone: "ok", text: t("adguard.forwardersDropped") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.forwardersFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setFwdBusy(false);
      void load();
    }
  };

  const doActivateDoH = async () => {
    setDohBusy(true);
    try {
      const res = await api.adguardDoh("enable", resolveUpstreams());
      if (res.error) push({ tone: "danger", text: t("adguard.dohFailed"), detail: res.error });
      else {
        if (res.state) setCfg(res.state);
        push({ tone: "ok", text: t("adguard.dohEnabled") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.dohFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setDohBusy(false);
      void load();
    }
  };

  const doDeactivateDoH = async () => {
    setDohBusy(true);
    try {
      const res = await api.adguardDoh("disable", []);
      if (res.error) push({ tone: "danger", text: t("adguard.dohFailed"), detail: res.error });
      else {
        if (res.state) setCfg(res.state);
        push({ tone: "ok", text: t("adguard.dohDisabled") });
      }
    } catch (e) {
      push({ tone: "danger", text: t("adguard.dohFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setDohBusy(false);
      void load();
    }
  };

  // Regenerar (o crear, en instalaciones antiguas sin ella) la contraseña
  // provisionada (#424). El endpoint devuelve las credenciales nuevas.
  const doRegenerate = async () => {
    setConfirmRegen(false);
    setCredBusy(true);
    try {
      const fresh = await api.adguardRegeneratePassword();
      setCred(fresh);
      setShowPass(true);
      push({ tone: "ok", text: t("adguard.credRegenerated") });
    } catch (e) {
      push({ tone: "danger", text: t("adguard.credFailed"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setCredBusy(false);
      void load();
    }
  };

  return (
    <Card
      index={index}
      icon={Shield}
      iconTone="success"
      title={t("adguard.title")}
      action={cfg.adguard_installed ? (
        protection ? (
          <Pill tone="ok" live>{t("adguard.protectionOn")}</Pill>
        ) : cfg.adguard_running ? (
          <Pill tone="warn">{t("adguard.runningNoFilter")}</Pill>
        ) : (
          <Pill tone="muted">{t("adguard.stopped")}</Pill>
        )
      ) : undefined}
    >
      <TechName>AdGuard Home</TechName>

      {jail?.installed && (
        <div className="mt-3 rounded-[10px] border border-border/60 p-3">
          <p className="text-small font-medium">{t("adguard.jailTitle")}</p>
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-small text-muted">
            <span>{t("adguard.jailUser", { user: jail.user, group: jail.group })}</span>
            {jail.run_user && <span>{t("adguard.jailRunUser", { user: jail.run_user })}</span>}
            <span>{jail.no_update_check ? t("adguard.jailNoUpdate") : t("adguard.jailUpdateCheck")}</span>
            <span>{jail.jail ? t("adguard.jailOn") : t("adguard.jailOff")}</span>
            {jail.capabilities && <span>{t("adguard.jailCaps")}</span>}
          </div>
          {jail.warnings?.length > 0 && (
            <ul className="mt-2 flex flex-col gap-1 text-small text-danger">
              {jail.warnings.map((w) => <li key={w}>{w}</li>)}
            </ul>
          )}
        </div>
      )}

      {!cfg.adguard_installed ? (
        <div className="mt-3 flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <Button variant="secondary" size="sm" loading={installing} onClick={() => setConfirmEnable(true)}>
              <Download size={14} aria-hidden="true" /> {t("adguard.install")}
            </Button>
            <HelpTip title={t("adguard.title")} body={t("adguard.notInstalledDesc")} />
          </div>
          <InstallProgress job={installing ? job : null} />
        </div>
      ) : (
        <>
          <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2">
            {cfg.adguard_running && (
              <a
                href={dashboardUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-small text-accent hover:text-accent-hover ring-focus rounded-sm"
              >
                {t("adguard.openDashboard")}
                <ExternalLink size={12} aria-hidden="true" />
              </a>
            )}
            {credState === "managed" && (
              <span className="flex flex-wrap items-center gap-1.5">
                <HelpTip title={t("adguard.credTitle")} body={t("adguard.credHint")} />
                <code className="rounded-sm bg-fill px-1.5 py-0.5 font-mono text-small">{cred?.username ?? "admin"}</code>
                <code className="rounded-sm bg-fill px-1.5 py-0.5 font-mono text-small">
                  {showPass ? cred?.password ?? "…" : "••••••••••••"}
                </code>
                <button
                  type="button"
                  aria-label={showPass ? t("adguard.credHide") : t("adguard.credShow")}
                  title={showPass ? t("adguard.credHide") : t("adguard.credShow")}
                  onClick={() => setShowPass((v) => !v)}
                  className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-sm text-muted hover:text-text hover:bg-surface-2 ring-focus transition-colors duration-[var(--dur-fast)]"
                >
                  {showPass ? <EyeOff size={14} aria-hidden="true" /> : <Eye size={14} aria-hidden="true" />}
                </button>
                {cred?.password && <CopyButton text={cred.password} label={t("adguard.credCopy")} />}
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t("adguard.credRegenerate")}
                  title={t("adguard.credRegenerate")}
                  disabled={busy || credBusy}
                  loading={credBusy}
                  onClick={() => setConfirmRegen(true)}
                >
                  <RefreshCw size={14} aria-hidden="true" />
                </Button>
              </span>
            )}
            {credState === "external" && (
              <span className="inline-flex items-center gap-1.5 text-small text-secondary">
                {t("adguard.credTitle")}
                <HelpTip title={t("adguard.credTitle")} body={t("adguard.credExternal")} />
              </span>
            )}
            {credState === "none" && (
              <span className="inline-flex items-center gap-1.5">
                <Button variant="secondary" size="sm" loading={credBusy} disabled={busy} onClick={doRegenerate}>
                  {t("adguard.credCreate")}
                </Button>
                <HelpTip title={t("adguard.credTitle")} body={t("adguard.credNoneHint")} />
              </span>
            )}
          </div>

          {/* Protección, DoH y parar en una sola fila (#630, #971). */}
          <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2">
            <span className="flex items-center gap-2">
              <Toggle
                checked={protection}
                busy={busy || dohBusy}
                onChange={(on) => (on ? setConfirmEnable(true) : setConfirmDisable(true))}
                label={t("adguard.protectionSwitch")}
              />
              <span className="text-small text-secondary">{t("adguard.protectionSwitch")}</span>
              <HelpTip
                title={t("adguard.protectionSwitch")}
                body={protection
                  ? t("adguard.protectionOnDesc")
                  : cfg.adguard_has_backup
                    ? t("adguard.protectionOffBackupDesc")
                    : t("adguard.protectionOffDesc")}
              />
            </span>

            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span className="flex items-center gap-1.5 text-small font-medium text-secondary">
                {t("adguard.dohTitle")}
                <HelpTip title={t("adguard.dohTitle")} body={t("adguard.dohHint")} />
              </span>
              {!cfg.doh_enabled ? (
                <select
                  value={effectiveProvider}
                  onChange={(e) => setProvider(e.target.value)}
                  aria-label={t("adguard.dohProviderLabel")}
                  className={SELECT_CLS}
                >
                  {(cfg.doh_providers ?? []).map((p) => (
                    <option key={p.id} value={p.id}>{t(`adguard.dohProviders.${p.id}`)}</option>
                  ))}
                  <option value="custom">{t("adguard.dohCustomOption")}</option>
                </select>
              ) : (
                <span className="text-small text-muted">{t("adguard.dohActive", { count: dohUpstreamCount })}</span>
              )}
              {/* #715: la misma palanca que el resto de opciones. */}
              <Toggle
                checked={cfg.doh_enabled}
                busy={dohBusy}
                disabled={busy || (!cfg.doh_enabled && !canActivate)}
                onChange={(v) => (v ? doActivateDoH() : doDeactivateDoH())}
                label={t("adguard.dohTitle")}
              />
            </div>

            {cfg.adguard_running && !protection && (
              <Button variant="ghost" size="sm" className="text-danger hover:text-danger" disabled={busy} onClick={stopService}>
                <Square size={14} aria-hidden="true" /> {t("adguard.stop")}
              </Button>
            )}
          </div>

          {cfg.adguard_running && rssMB > 0 && (
            <>
              {memoryWarn && (
                <div className="mt-3 rounded-lg border border-warn/40 bg-warn-soft px-3 py-2.5">
                  <div className="flex items-start gap-2">
                    <TriangleAlert size={16} className="mt-0.5 shrink-0 text-warn" aria-hidden="true" />
                    <div className="min-w-0">
                      <p className="text-small font-medium">{t("adguard.memoryWarnTitle")}</p>
                      <div className="mt-0.5 flex flex-col gap-0.5 text-caption text-muted">
                        {cfg.adguard_rules_warning && <p>{t("adguard.memoryWarnRules", { rules: fmtRules })}</p>}
                        {cfg.adguard_memory_warning && <p>{t("adguard.memoryWarnPeak", { peak: peakMB, total: totalMB })}</p>}
                      </div>
                    </div>
                  </div>
                </div>
              )}
              <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1.5 rounded-lg border border-border/60 px-3 py-2.5">
                <span className="flex items-center gap-1.5 text-caption font-semibold uppercase tracking-wide text-muted w-full sm:w-40 shrink-0">
                  {t("adguard.memoryTitle")}
                  <HelpTip title={t("adguard.memoryTitle")} body={t("adguard.memoryHint")} />
                </span>
                <span className="text-small text-muted">{t("adguard.memoryNow")}</span>
                <span className="font-mono text-small">{rssMB} MB</span>
                <span className="text-border-strong" aria-hidden="true">·</span>
                <span className="text-small text-muted">{t("adguard.memoryPeak")}</span>
                <span className="font-mono text-small">{peakMB} MB ({peakPct}%)</span>
                <span className="text-border-strong" aria-hidden="true">·</span>
                <span className="text-small text-muted">{t("adguard.memoryTotal")}</span>
                <span className="font-mono text-small">{totalMB} MB</span>
                <span className="text-border-strong" aria-hidden="true">·</span>
                <span className="text-small text-muted">{t("adguard.memoryFree")}</span>
                <span className="font-mono text-small">{freeMB} MB</span>
                <span className="text-border-strong" aria-hidden="true">·</span>
                <span className="text-small text-muted">{t("adguard.memoryRules")}</span>
                <span className="font-mono text-small">{fmtRules}</span>
                <span className="text-small text-muted">{t("adguard.memoryLists", { count: lists })}</span>
              </div>
            </>
          )}

          {busyWith && (
            <div className="mt-3 flex flex-col gap-1.5" role="status">
              <span className="text-small text-muted">
                {busyWith === "enable" ? t("adguard.protectionEnabling") : t("adguard.protectionDisabling")}
              </span>
              <div aria-hidden="true" className="h-1.5 w-full overflow-hidden rounded-full bg-border">
                <div className="h-full w-1/3 rounded-full bg-accent" style={{ animation: "progress-slide 1.1s ease-in-out infinite" }} />
              </div>
            </div>
          )}

          {protection && (
            <div className="mt-4 border-t border-border pt-3">
              <span className="flex flex-wrap items-center gap-2">
                <Toggle
                  checked={!!cfg.adguard_clients}
                  busy={clientsBusy || busy}
                  onChange={toggleClients}
                  label={t("adguard.clientsSwitch")}
                />
                <span className="text-small text-secondary">{t("adguard.clientsSwitch")}</span>
                <HelpTip title={t("adguard.clientsSwitch")} body={t("adguard.clientsHint")} />
              </span>
              <p className="text-caption text-muted mt-1">{t("adguard.clientsCaveat")}</p>
              {(cfg.adguard_other_forwarders ?? []).length > 0 && (
                <div className="mt-3 flex flex-wrap items-center gap-2" role="status">
                  <Pill tone="warn">{t("adguard.forwardersPill", { count: (cfg.adguard_other_forwarders ?? []).length })}</Pill>
                  <span className="text-small text-secondary">
                    {t("adguard.forwardersBody", { list: (cfg.adguard_other_forwarders ?? []).join(", ") })}
                  </span>
                  <Button
                    variant="secondary"
                    size="sm"
                    loading={fwdBusy}
                    disabled={busy || clientsBusy}
                    onClick={dropForwarders}
                  >
                    {t("adguard.forwardersDrop")}
                  </Button>
                  <HelpTip title={t("adguard.forwardersTitle")} body={t("adguard.forwardersHint")} />
                </div>
              )}
            </div>
          )}

          <div className="mt-2">

            {!cfg.doh_enabled && effectiveProvider === "custom" && (
              <div className="mt-2">
                <Field label={t("adguard.dohProviderLabel")} mono>
                  <Input
                    value={customUrl}
                    onChange={(e) => setCustomUrl(e.target.value)}
                    placeholder={t("adguard.dohCustomPlaceholder")}
                    aria-label={t("adguard.dohCustomUrl")}
                  />
                </Field>
              </div>
            )}

            {dohBusy && (
              <div className="mt-3 flex flex-col gap-1.5" role="status">
                <span className="text-small text-muted">{t("adguard.dohApplying")}</span>
                <div aria-hidden="true" className="h-1.5 w-full overflow-hidden rounded-full bg-border">
                  <div className="h-full w-1/3 rounded-full bg-accent" style={{ animation: "progress-slide 1.1s ease-in-out infinite" }} />
                </div>
              </div>
            )}
          </div>
        </>
      )}

      <ConfirmDialog
        open={confirmRegen}
        onClose={() => setConfirmRegen(false)}
        onConfirm={doRegenerate}
        title={t("adguard.credRegenerateTitle")}
        consequence={t("adguard.credRegenerateBody")}
        confirmLabel={t("adguard.credRegenerate")}
        busy={credBusy}
      />
      <ConfirmDialog
        open={confirmEnable}
        onClose={() => setConfirmEnable(false)}
        onConfirm={doEnable}
        title={cfg.adguard_installed ? t("adguard.enableTitle") : t("adguard.enableInstallTitle")}
        consequence={cfg.adguard_installed ? t("adguard.enableBody") : t("adguard.enableInstallBody")}
        confirmLabel={cfg.adguard_installed ? t("adguard.enableConfirm") : t("adguard.install")}
        busy={busy}
      />
      <ConfirmDialog
        open={confirmDisable}
        onClose={() => setConfirmDisable(false)}
        onConfirm={doDisable}
        title={t("adguard.disableTitle")}
        consequence={t("adguard.disableBody")}
        confirmLabel={t("adguard.disableConfirm")}
        busy={busy}
      />
</Card>
  );
}
