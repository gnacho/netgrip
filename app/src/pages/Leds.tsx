import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Lightbulb, Plus, Power, PowerOff, Trash2 } from "lucide-react";
import { api } from "../api";
import type { DeviceLED, LEDEditProbe } from "../types";
import { Banner, Button, Card, EmptyState, Input, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";
import type { TFunction } from "i18next";

/** Friendly names for the triggers; anything else (phy0rx, phy3tpt...) is
 *  shown as the kernel calls it, which is what the operator sees in LuCI. */
const TRIGGER_LABEL: Record<string, string> = {
  none: "leds.triggerNone",
  "default-on": "leds.triggerOn",
  netdev: "leds.triggerNetdev",
  timer: "leds.triggerTimer",
  heartbeat: "leds.triggerHeartbeat",
};

// The netdev trigger modes, the ones the kernel exposes for an interface LED.
const MODE_OPTIONS = [
  { value: "link", labelKey: "leds.modeLink" },
  { value: "tx", labelKey: "leds.modeTx" },
  { value: "rx", labelKey: "leds.modeRx" },
] as const;

/** LED Configuration: what each chassis LED does, as a card grid (three per
 *  row). These are the board's own LEDs, not the switch port ones.
 *
 *  Each card edits the LED in place: a friendly name, the default state, the
 *  trigger and, only when the trigger needs it, the watched device with its
 *  modes (netdev) or the blink timings (timer). A card saves only when it has
 *  changed; a new rule (the Add button) or a delete go through the same UCI
 *  path. Nothing writes sysfs: writing brightness straight drops the trigger
 *  and the LED stops meaning anything until a reboot. */
export function LedsPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<LEDEditProbe>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const [allOff, setAllOff] = useState(false);
  const [showAdd, setShowAdd] = useState(false);

  const load = useCallback(() => {
    api.ledsEdit().then((p) => {
      setProbe(p);
      setAllOff(p.leds.length > 0 && p.leds.every((l) => l.on === false));
    }).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const { board, switchLeds, sysfsNames } = useMemo(() => {
    const isPort = (l: DeviceLED) => /port_link/i.test(l.section) || /:green:lan|:green:wan/.test(l.sysfs);
    const list = probe?.leds ?? [];
    return {
      board: list.filter((l) => !isPort(l)),
      switchLeds: list.filter(isPort),
      sysfsNames: list.map((l) => l.sysfs).filter(Boolean),
    };
  }, [probe]);

  const apply = async (patches: Array<Record<string, unknown>>, off?: boolean) => {
    setBusy("save"); setError(undefined);
    try {
      const res = await api.setLeds({ patches, off });
      if (res?.state) {
        setProbe(res.state);
        if (typeof off === "boolean") setAllOff(off);
        else setAllOff(res.state.leds.length > 0 && res.state.leds.every((l) => l.on === false));
      }
      if (res.status === "applied") push({ tone: "ok", text: t("leds.saved") });
      else setError(t("leds.failed"));
    } catch (e) {
      setError(e instanceof Error ? e.message : t("leds.failed"));
    } finally { setBusy(undefined); }
  };

  const addRule = async (name: string, sysfs: string, trigger: string) => {
    setBusy("add"); setError(undefined);
    try {
      setProbe(await api.addLed({ name, sysfs, trigger }));
      setShowAdd(false);
      push({ tone: "ok", text: t("leds.added") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("leds.failed"));
    } finally { setBusy(undefined); }
  };

  const deleteRule = async (section: string) => {
    setBusy(section); setError(undefined);
    try {
      setProbe(await api.deleteLed(section));
      push({ tone: "ok", text: t("leds.removed") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("leds.failed"));
    } finally { setBusy(undefined); }
  };

  if (!probe) {
    return <Card index={0} icon={Lightbulb} title={t("leds.title")}><SkeletonRows rows={3} /></Card>;
  }
  if (!probe.applicable) {
    return (
      <Card index={0} icon={Lightbulb} title={t("leds.title")}>
        <EmptyState small title={t("leds.notApplicableTitle")} body={t("leds.notApplicableBody")} />
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <Card index={0} icon={Lightbulb} title={t("leds.title")} help="leds"
        action={
          <div className="flex items-center gap-2">
            <Button size="sm" variant="secondary" loading={busy === "save"} onClick={() => void apply([], false)}>
              <Power size={14} aria-hidden="true" />{t("leds.allOn")}
            </Button>
            <Button size="sm" variant="secondary" loading={busy === "save"} onClick={() => void apply([], true)}>
              <PowerOff size={14} aria-hidden="true" />{t("leds.allOff")}
            </Button>
            <Button size="sm" variant="primary" icon={Plus} onClick={() => setShowAdd((v) => !v)}>{t("leds.addTitle")}</Button>
          </div>
        }>
        <p className="mb-3 text-small text-muted">{t("leds.intro")}</p>
        <div className="flex items-center gap-3">
          <span className="text-small">{allOff ? t("leds.turnAllOn") : t("leds.turnAllOff")}</span>
          <Toggle checked={allOff} busy={busy === "save"} onChange={(v) => void apply([], v)} label={t("leds.turnAll")} />
        </div>
        {error && <Banner tone="danger" className="mt-3">{error}</Banner>}
      </Card>

      {showAdd && (
        <AddLedCard sysfsNames={sysfsNames} busy={busy === "add"} onAdd={addRule} onCancel={() => setShowAdd(false)} t={t} />
      )}

      <Card index={1} icon={Lightbulb} title={t("leds.perLed")}>
        {board.length === 0 ? (
          <EmptyState small title={t("leds.noneTitle")} body={t("leds.noneBody")} />
        ) : (
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {board.map((led) => (
              <LedCard key={led.section} led={led} probe={probe}
                busy={busy === led.section || busy === "save"}
                onSave={apply} onDelete={deleteRule} t={t} />
            ))}
          </div>
        )}
      </Card>

      {switchLeds.length > 0 && (
        <Card index={2} icon={Lightbulb} title={t("leds.switchTitle")}>
          <p className="mb-3 text-small text-muted">{t("leds.switchBody")}</p>
          <ul className="flex flex-col divide-y divide-border/60">
            {switchLeds.map((l) => (
              <li key={l.section} className="flex items-center justify-between gap-3 py-2 text-small first:pt-0 last:pb-0">
                <span className="min-w-0 truncate font-medium">{l.name || l.section}</span>
                <Pill tone={l.on ? "ok" : "muted"}>{l.on ? t("leds.on") : t("leds.off")}</Pill>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  );
}

/** One LED as an editable card. It keeps its own draft and only enables Save
 *  when the draft differs from what the probe says, like the reference. */
function LedCard({ led, probe, busy, onSave, onDelete, t }: {
  led: DeviceLED;
  probe: LEDEditProbe;
  busy: boolean;
  onSave: (patches: Array<Record<string, unknown>>) => Promise<void>;
  onDelete: (section: string) => Promise<void>;
  t: TFunction;
}) {
  const triggers = probe.triggers[led.sysfs] ?? ["none", "default-on", "netdev", "timer", "heartbeat"];
  const [name, setName] = useState(led.name || "");
  const [trigger, setTrigger] = useState(led.trigger || "none");
  const [defOn, setDefOn] = useState(led.default_on);
  const [dev, setDev] = useState(led.dev ?? "");
  const [mode, setMode] = useState<string[]>(splitMode(led.mode));
  const [delayOn, setDelayOn] = useState(String(led.delay_on || 0));
  const [delayOff, setDelayOff] = useState(String(led.delay_off || 0));

  useEffect(() => {
    setName(led.name || ""); setTrigger(led.trigger || "none"); setDefOn(led.default_on);
    setDev(led.dev ?? ""); setMode(splitMode(led.mode));
    setDelayOn(String(led.delay_on || 0)); setDelayOff(String(led.delay_off || 0));
  }, [led]);

  const needsDev = trigger === "netdev";
  const needsTimer = trigger === "timer";
  const dirty = name !== (led.name || "") || trigger !== (led.trigger || "none") || defOn !== led.default_on
    || (needsDev && (dev !== (led.dev ?? "") || mode.join(" ") !== (led.mode ?? "")))
    || (needsTimer && (Number(delayOn) !== (led.delay_on ?? 0) || Number(delayOff) !== (led.delay_off ?? 0)));

  const save = () => {
    const patch: Record<string, unknown> = { section: led.section, trigger, default: defOn ? "1" : "0" };
    if (name !== (led.name || "")) patch.name = name;
    if (needsDev) { patch.dev = dev; patch.mode = mode.join(" "); }
    if (needsTimer) { patch.delay_on = Number(delayOn) || 0; patch.delay_off = Number(delayOff) || 0; }
    void onSave([patch]);
  };

  const toggleMode = (v: string) => setMode((cur) => cur.includes(v) ? cur.filter((x) => x !== v) : [...cur, v]);

  return (
    <div className="flex flex-col gap-1.5 rounded-md border border-border/60 p-2.5">
      <div className="flex items-center gap-1.5">
        <Lightbulb size={14} className="shrink-0 text-muted" aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate text-small font-medium" title={led.sysfs}>{led.name || led.section}</span>
        <Pill tone={led.on ? "ok" : "muted"}>{led.on ? t("leds.on") : t("leds.off")}</Pill>
      </div>

      <label className="flex items-center gap-2 text-caption text-muted">
        <span className="w-16 shrink-0">{t("leds.name")}</span>
        <Input value={name} onChange={(e) => setName(e.target.value)} className="h-8" aria-label={t("leds.name")} />
      </label>

      <div className="flex items-center justify-between gap-2 text-caption text-muted">
        <span>{t("leds.defaultState")}</span>
        <Toggle checked={defOn} onChange={setDefOn} label={t("leds.defaultState")} />
      </div>

      <label className="flex items-center gap-2 text-caption text-muted">
        <span className="w-16 shrink-0">{t("leds.trigger")}</span>
        <select value={trigger} onChange={(e) => setTrigger(e.target.value)} aria-label={`${t("leds.trigger")}: ${led.name}`}
          className="h-8 min-w-0 flex-1 rounded-md border border-border bg-surface px-1.5 text-small ring-focus">
          {triggers.map((tr) => <option key={tr} value={tr}>{t(TRIGGER_LABEL[tr] ?? "", { defaultValue: tr }) || tr}</option>)}
        </select>
      </label>

      {needsDev && (
        <>
          <label className="flex items-center gap-2 text-caption text-muted">
            <span className="w-16 shrink-0">{t("leds.device")}</span>
            <select value={dev} onChange={(e) => setDev(e.target.value)} aria-label={`${t("leds.device")}: ${led.name}`}
              className="h-8 min-w-0 flex-1 rounded-md border border-border bg-surface px-1.5 text-small ring-focus">
              <option value="">{t("leds.pickDevice")}</option>
              {probe.devices.map((d) => <option key={d} value={d}>{d}</option>)}
            </select>
          </label>
          <div className="flex flex-wrap items-center gap-2 pl-[4.5rem] text-caption">
            {MODE_OPTIONS.map((m) => (
              <label key={m.value} className="inline-flex items-center gap-1">
                <input type="checkbox" checked={mode.includes(m.value)} onChange={() => toggleMode(m.value)} />
                {t(m.labelKey)}
              </label>
            ))}
          </div>
        </>
      )}

      {needsTimer && (
        <div className="flex items-center gap-1.5 pl-[4.5rem] text-caption text-muted">
          <span>{t("leds.blinkOn")}</span>
          <Input type="number" min={1} className="h-8 w-16" value={delayOn} onChange={(e) => setDelayOn(e.target.value)} aria-label={t("leds.delayOn")} />
          <span>{t("leds.blinkOff")}</span>
          <Input type="number" min={1} className="h-8 w-16" value={delayOff} onChange={(e) => setDelayOff(e.target.value)} aria-label={t("leds.delayOff")} />
          <span>ms</span>
        </div>
      )}

      <div className="mt-1 flex items-center justify-between gap-2">
        <button type="button" disabled={busy} onClick={() => void onDelete(led.section)}
          className="inline-flex items-center gap-1 text-caption text-muted hover:text-danger ring-focus rounded-sm">
          <Trash2 size={13} aria-hidden="true" />{t("leds.remove")}
        </button>
        <Button size="sm" variant={dirty ? "primary" : "secondary"} disabled={!dirty} loading={busy} onClick={save}>
          {dirty ? t("common.save") : t("leds.savedShort")}
        </Button>
      </div>
    </div>
  );
}

function AddLedCard({ sysfsNames, busy, onAdd, onCancel, t }: {
  sysfsNames: string[];
  busy: boolean;
  onAdd: (name: string, sysfs: string, trigger: string) => Promise<void>;
  onCancel: () => void;
  t: TFunction;
}) {
  const [name, setName] = useState("");
  const [sysfs, setSysfs] = useState("");
  const [trigger, setTrigger] = useState("none");
  return (
    <Card index={1} icon={Plus} title={t("leds.addTitle")}>
      <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto_auto] sm:items-end">
        <label className="text-caption text-muted">
          <span className="mb-0.5 block">{t("leds.name")}</span>
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t("leds.namePlaceholder")} />
        </label>
        <label className="text-caption text-muted">
          <span className="mb-0.5 block">{t("leds.sysfs")}</span>
          <select value={sysfs} onChange={(e) => setSysfs(e.target.value)} aria-label={t("leds.sysfs")}
            className="h-[var(--input-h)] w-full rounded-[10px] border border-border bg-surface px-2 text-small ring-focus">
            <option value="">{t("leds.pickSysfs")}</option>
            {sysfsNames.map((s) => <option key={s} value={s}>{s}</option>)}
          </select>
        </label>
        <label className="text-caption text-muted">
          <span className="mb-0.5 block">{t("leds.trigger")}</span>
          <select value={trigger} onChange={(e) => setTrigger(e.target.value)} aria-label={t("leds.trigger")}
            className="h-[var(--input-h)] w-full rounded-[10px] border border-border bg-surface px-2 text-small ring-focus">
            {["none", "default-on", "netdev", "timer", "heartbeat"].map((tr) => <option key={tr} value={tr}>{tr}</option>)}
          </select>
        </label>
        <div className="flex items-center gap-2">
          <Button variant="secondary" onClick={onCancel}>{t("common.cancel")}</Button>
          <Button variant="primary" loading={busy} disabled={!sysfs} onClick={() => void onAdd(name, sysfs, trigger)}>{t("leds.add")}</Button>
        </div>
      </div>
    </Card>
  );
}

function splitMode(mode?: string): string[] {
  return (mode ?? "").split(/\s+/).filter(Boolean);
}
