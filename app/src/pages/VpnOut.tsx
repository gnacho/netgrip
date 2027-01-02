import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileUp, Globe, Lock, Network } from "lucide-react";
import { api } from "../api";
import { usePolling } from "../hooks/usePolling";
import type { ModuleResult, VPNOutProbe } from "../types";
import { Banner, Button, Card, ConfirmDialog, KeyValue, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";
import { fmtBytes } from "../lib/format";

/**
 * Outgoing VPN (#1512): every device goes out through a WireGuard server
 * somewhere else, and only through it, unless its network is left out (#1941).
 * There is one file and one switch. What
 * matters on this page is whether the house has Internet and, when it does
 * not, why.
 */
export function VpnOutPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<VPNOutProbe>();
  const [busy, setBusy] = useState(false);
  const [text, setText] = useState("");
  // The networks being chosen, before saving. Undefined: as the router has it.
  const [draft, setDraft] = useState<string[]>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);

  // A failed read keeps what is on screen: switching reloads the network.
  const load = useCallback(() => api.vpnOut().then(setProbe).catch(() => undefined), []);
  usePolling(load, 5000);

  const run = async (action: () => Promise<ModuleResult<VPNOutProbe>>, done?: string) => {
    setBusy(true);
    try {
      const res = await action();
      if (res.state) setProbe(res.state);
      if (done) push({ tone: "ok", text: done });
      return true;
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
      void load();
      return false;
    } finally {
      setBusy(false);
    }
  };

  const save = async (config: string) => {
    if (await run(() => api.importVpnOut(config), t("vpnout.saved"))) setText("");
  };

  if (!probe) return <Card title={t("vpnout.title")} icon={Globe}><SkeletonRows rows={3} /></Card>;

  const open = probe.enabled && Boolean(probe.open_until);
  const saved = probe.zones.filter((z) => z.direct).map((z) => z.name);
  const direct = draft ?? saved;
  const changed = direct.length !== saved.length || direct.some((z) => !saved.includes(z));
  const some = saved.length > 0;
  const choose = (zone: string) =>
    setDraft(direct.includes(zone) ? direct.filter((z) => z !== zone) : [...direct, zone]);
  const status = !probe.enabled ? <Pill tone="muted">{t("vpnout.state.off")}</Pill>
    : open ? <Pill tone="warn">{t("vpnout.state.open")}</Pill>
    : probe.connected ? <Pill tone="ok">{t("vpnout.state.connected")}</Pill>
    : <Pill tone="danger">{t("vpnout.state.down")}</Pill>;

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {!probe.enabled && probe.blocked && <Banner tone="warn">{t(`vpnout.blocked.${probe.blocked}`)}</Banner>}
      {probe.outside.length > 0 && (
        <Banner tone="danger" action={
          <Button size="sm" variant="secondary" loading={busy} onClick={() => void run(() => api.setVpnOutEnabled(true))}>
            {t("vpnout.fix")}
          </Button>
        }>
          {t("vpnout.outside", { list: probe.outside.map((o) => (o === "dns" ? "DNS" : o)).join(", ") })}
        </Banner>
      )}
      {probe.enabled && !probe.connected && !open && <Banner tone="danger">{t(some ? "vpnout.downSome" : "vpnout.downBody")}</Banner>}

      {!probe.configured ? (
        <Card title={t("vpnout.title")} icon={Globe}>
          <p className="text-small text-muted">{t("vpnout.intro")}</p>
          <div className="mt-3 flex flex-col gap-3">
            <input ref={fileRef} type="file" accept=".conf,.txt" className="hidden"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (file) void file.text().then(save);
              }} />
            <div>
              <Button icon={FileUp} loading={busy} onClick={() => fileRef.current?.click()}>{t("vpnout.chooseFile")}</Button>
            </div>
            <label className="flex flex-col gap-1 text-small text-muted">
              {t("vpnout.paste")}
              <textarea value={text} onChange={(e) => setText(e.target.value)} rows={7} spellCheck={false} autoComplete="off"
                placeholder={"[Interface]\nPrivateKey = …\n\n[Peer]\nEndpoint = …"}
                className="w-full rounded-md border border-border bg-surface px-3 py-2 font-mono text-small text-text ring-focus" />
            </label>
            {text.trim() && (
              <div><Button variant="secondary" loading={busy} onClick={() => void save(text)}>{t("vpnout.save")}</Button></div>
            )}
          </div>
        </Card>
      ) : (
        <Card title={t("vpnout.title")} icon={Globe} status={status}
          action={
            <Toggle checked={probe.enabled} busy={busy} disabled={!probe.enabled && Boolean(probe.blocked)}
              label={t("vpnout.title")} onChange={(v) => void run(() => api.setVpnOutEnabled(v))} />
          }>
          {!open && (
            <p className="text-small text-muted">
              {!probe.enabled && busy ? t("vpnout.waiting") : some ? t("vpnout.bodySome") : t(probe.enabled ? "vpnout.body" : "vpnout.bodyOff")}
            </p>
          )}
          <KeyValue className="mt-2" items={[
            { label: t("vpnout.server"), value: probe.endpoint ?? "", mono: true, pii: true },
            { label: t("vpnout.networks"), value: probe.networks.join(", ") || "-", mono: true },
            { label: "DNS", value: probe.dns ?? "", mono: true },
            { label: "IPv6", value: t(probe.ipv6 ? "vpnout.ipv6On" : "vpnout.ipv6Off") },
            ...(probe.enabled ? [{ label: t("vpnout.traffic"), value: `↓ ${fmtBytes(probe.rx_bytes)} · ↑ ${fmtBytes(probe.tx_bytes)}` }] : []),
          ]} />
          {probe.filter_paused && <p className="mt-2 text-small text-muted">{t("vpnout.filterPaused")}</p>}
          {!probe.enabled && (
            <div className="mt-3">
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setConfirmDelete(true)}>{t("vpnout.delete")}</Button>
            </div>
          )}
        </Card>
      )}

      {probe.configured && (probe.zones.length > 1 || some) && (
        <Card title={t("vpnout.whoTitle")} icon={Network} index={1}>
          <p className="text-small text-muted">{t("vpnout.whoBody")}</p>
          <div className="mt-2 flex flex-col">
            {probe.zones.map((z) => (
              <label key={z.name} className="flex min-h-11 items-center gap-3">
                <input type="checkbox" className="h-4 w-4 accent-accent" disabled={busy}
                  checked={!direct.includes(z.name)} onChange={() => choose(z.name)} />
                <span className="font-mono text-small text-text">{z.networks.join(", ") || z.name}</span>
              </label>
            ))}
          </div>
          {direct.length > 0 && <p className="mt-1 text-small text-muted">{t("vpnout.whoDns")}</p>}
          {changed && (
            <div className="mt-3">
              <Button size="sm" loading={busy} disabled={direct.length === probe.zones.length}
                onClick={() => void run(() => api.setVpnOutDirect(direct)).then((ok) => { if (ok) setDraft(undefined); })}>
                {t("vpnout.save")}
              </Button>
            </div>
          )}
        </Card>
      )}

      {probe.enabled && (
        <Card title={t("vpnout.loginTitle")} icon={Lock} iconTone={open ? "warn" : "accent"} index={2}
          action={
            <Button size="sm" variant="secondary" loading={busy} onClick={() => void run(() => api.openVpnOut(!open))}>
              {t(open ? "vpnout.closeNow" : "vpnout.open")}
            </Button>
          }>
          <p className="text-small text-muted">
            {open ? <Countdown until={probe.open_until ?? 0} /> : t("vpnout.loginBody")}
          </p>
        </Card>
      )}

      <ConfirmDialog open={confirmDelete} onClose={() => setConfirmDelete(false)} busy={busy}
        title={t("vpnout.deleteTitle")} consequence={t("vpnout.deleteBody")} confirmLabel={t("vpnout.delete")}
        onConfirm={() => void run(() => api.deleteVpnOut()).then(() => setConfirmDelete(false))} />
    </div>
  );
}

function Countdown({ until }: { until: number }) {
  const { t } = useTranslation();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);
  const left = Math.max(0, Math.round(until - now / 1000));
  return <>{t("vpnout.openBody", { time: `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}` })}</>;
}
