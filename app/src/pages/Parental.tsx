import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Ban, Pause, Play, ShieldCheck, UserRound } from "lucide-react";
import { api } from "../api";
import type { Client, ParentalProbe, ParentalRule } from "../types";
import { Banner, Button, Card, EmptyState, Input, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";
import { deviceTypeIcon } from "../components/clients/catalog";

/**
 * Parental controls, with the layout of the reference: the devices on the
 * left, the chosen one on the right. Three things per device, and they are
 * different tools, so they stay apart:
 *
 *  - pause: drops it off the internet right now, until resumed. The blunt one.
 *  - block: the same, but as an explicit decision; shown as blocked.
 *  - schedule: bedtime hours on chosen days, overnight allowed (end before
 *    start means it crosses midnight). This is what the backend stores.
 *
 * The schedule is the part the backend owns (#304): a per-MAC window applied
 * through the same per-client block. Pause is the immediate override on top.
 */
export function ParentalPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [clients, setClients] = useState<Client[]>();
  const [probe, setProbe] = useState<ParentalProbe>();
  const [selected, setSelected] = useState<string>();
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();

  const load = useCallback(() => {
    api.clients().then((r) => setClients(r.clients)).catch(() => setClients([]));
    api.parental().then(setProbe).catch(() => setProbe({ rules: {}, ts: 0 }));
  }, []);
  useEffect(() => { load(); }, [load]);

  const list = useMemo(() => {
    const all = (clients ?? []).filter((c) => !c.self);
    const q = query.trim().toLowerCase();
    if (!q) return all;
    return all.filter((c) => (c.name ?? "").toLowerCase().includes(q) || c.mac.toLowerCase().includes(q) || (c.ip ?? "").includes(q));
  }, [clients, query]);

  const current = (clients ?? []).find((c) => c.mac === selected);
  const rule = selected ? probe?.rules[selected] : undefined;

  const saveRule = async (next: ParentalRule) => {
    setBusy("rule");
    setError(undefined);
    try {
      const p = await api.setParental(next);
      setProbe(p);
      push({ tone: "ok", text: t("parental.saved") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("parental.failed"));
    } finally { setBusy(undefined); }
  };

  const removeRule = async (mac: string) => {
    setBusy("rule");
    try {
      const p = await api.deleteParental(mac);
      setProbe(p);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("parental.failed"));
    } finally { setBusy(undefined); }
  };

  const toggleBlock = async (c: Client, blocked: boolean) => {
    setBusy(c.mac);
    try {
      await api.blockClient(c.mac, c.type, blocked);
      load();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("parental.failed"));
    } finally { setBusy(undefined); }
  };

  if (!clients || !probe) {
    return <Card index={0} icon={UserRound} title={t("parental.title")}><SkeletonRows rows={4} /></Card>;
  }

  return (
    <div className="grid gap-[var(--card-gap)] lg:grid-cols-[minmax(0,20rem)_minmax(0,1fr)]">
      <Card index={0} icon={UserRound} title={t("parental.devices")} action={<Pill tone="muted">{clients.length}</Pill>}>
        <div className="mb-3">
          <Input value={query} onChange={(e) => setQuery(e.target.value)}
            placeholder={t("parental.search")} aria-label={t("parental.search")} />
        </div>
        {list.length === 0 ? (
          <EmptyState small title={t("parental.noDevices")} />
        ) : (
          <ul className="flex max-h-[calc(100vh-16rem)] flex-col gap-1.5 overflow-y-auto pr-0.5">
            {list.map((c) => {
              const r = probe.rules[c.mac];
              const active = c.parental_blocked;
              const DevIcon = deviceTypeIcon(c.device_type, c.name);
              return (
                <li key={c.mac}>
                  <button type="button" onClick={() => setSelected(c.mac)}
                    aria-pressed={selected === c.mac}
                    className={`flex w-full items-center gap-2.5 rounded-md border px-3 py-2 text-left ring-focus transition-colors
                      ${selected === c.mac ? "border-accent bg-accent-soft" : "border-border/60 hover:bg-surface-2"}`}>
                    <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-teal-soft text-teal" aria-hidden="true">
                      <DevIcon size={15} />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center justify-between gap-2">
                        <span className="min-w-0 truncate text-small font-medium">{c.name || c.mac}</span>
                        {active ? <Pill tone="danger">{t("parental.paused")}</Pill>
                          : r?.enabled ? <Pill tone="warn">{r.start}–{r.end}</Pill>
                          : <Pill tone="ok">{t("parental.allowed")}</Pill>}
                      </span>
                      <span className="block font-mono text-caption text-muted">{c.ip ?? c.mac}</span>
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </Card>

      <Card index={1} icon={ShieldCheck} title={current ? (current.name || current.mac) : t("parental.pick")}>
        {!current ? (
          <EmptyState small title={t("parental.pickTitle")} body={t("parental.pickBody")} />
        ) : (
          <>
            <p className="mb-3 font-mono text-caption text-muted">{current.mac} · {current.ip ?? "—"}</p>

            <div className="mb-4 flex flex-wrap gap-2">
              <Button variant={current.parental_blocked ? "secondary" : "primary"} loading={busy === current.mac}
                onClick={() => void toggleBlock(current, !current.parental_blocked)}>
                {current.parental_blocked ? <Play size={14} aria-hidden="true" /> : <Pause size={14} aria-hidden="true" />}
                {current.parental_blocked ? t("parental.resume") : t("parental.pauseNow")}
              </Button>
              <Button variant="secondary" loading={busy === current.mac}
                onClick={() => void toggleBlock(current, true)}>
                <Ban size={14} aria-hidden="true" />
                {t("parental.blockNow")}
              </Button>
            </div>

            <ScheduleEditor
              key={current.mac}
              mac={current.mac}
              initial={rule}
              busy={busy === "rule"}
              onSave={saveRule}
              onRemove={() => void removeRule(current.mac)}
            />
            {error && <Banner tone="danger" className="mt-3">{error}</Banner>}
          </>
        )}
      </Card>
    </div>
  );
}

const DAYS = [1, 2, 3, 4, 5, 6, 0]; // Mon..Sun, the order people read it

function ScheduleEditor({ mac, initial, busy, onSave, onRemove }: {
  mac: string;
  initial?: ParentalRule;
  busy: boolean;
  onSave: (r: ParentalRule) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useState(initial?.enabled ?? false);
  const [days, setDays] = useState<number[]>(initial?.days ?? [1, 2, 3, 4, 5]);
  const [start, setStart] = useState(initial?.start ?? "21:00");
  const [end, setEnd] = useState(initial?.end ?? "07:00");

  const overnight = start > end;
  const toggleDay = (d: number) =>
    setDays((cur) => (cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d].sort()));

  return (
    <section className="border-t border-border/60 pt-4">
      <div className="flex items-start justify-between gap-3">
        <div>
          <p className="text-body font-medium">{t("parental.schedule")}</p>
          <p className="text-caption text-muted">{t("parental.scheduleHint")}</p>
        </div>
        <Toggle checked={enabled} onChange={setEnabled} label={t("parental.schedule")} />
      </div>

      {enabled && (
        <div className="mt-4 flex flex-col gap-3">
          <div>
            <p className="mb-1.5 text-caption text-muted">{t("parental.days")}</p>
            <div className="flex flex-wrap gap-1.5" role="group" aria-label={t("parental.days")}>
              {DAYS.map((d) => (
                <button key={d} type="button" onClick={() => toggleDay(d)}
                  aria-pressed={days.includes(d)}
                  className={`rounded-full border px-3 py-1 text-small ring-focus transition-colors
                    ${days.includes(d) ? "border-accent bg-accent-soft font-medium" : "border-border hover:bg-surface-2"}`}>
                  {t(`parental.day.${d}`)}
                </button>
              ))}
            </div>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <label className="text-small">
              <span className="mb-1 block text-caption text-muted">{t("parental.from")}</span>
              <Input type="time" value={start} onChange={(e) => setStart(e.target.value)} aria-label={t("parental.from")} />
            </label>
            <label className="text-small">
              <span className="mb-1 block text-caption text-muted">{t("parental.to")}</span>
              <Input type="time" value={end} onChange={(e) => setEnd(e.target.value)} aria-label={t("parental.to")} />
            </label>
            {overnight && <Pill tone="accent">{t("parental.overnight")}</Pill>}
          </div>
        </div>
      )}

      <div className="mt-4 flex justify-end gap-2">
        {initial && (
          <Button variant="secondary" size="sm" disabled={busy} onClick={onRemove}>{t("common.remove")}</Button>
        )}
        <Button size="sm" loading={busy}
          onClick={() => onSave({ mac, enabled, days, start, end, paused: false })}>
          {t("parental.saveSchedule")}
        </Button>
      </div>
    </section>
  );
}
