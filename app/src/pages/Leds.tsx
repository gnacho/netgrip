import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Lightbulb, Power, PowerOff } from "lucide-react";
import { api } from "../api";
import type { DeviceLED, LEDEditProbe } from "../types";
import { Banner, Button, Card, EmptyState, Field, Input, Pill, SettingRow, SkeletonRows, useToast } from "../components/ui";

/** Friendly names for the triggers; anything else (phy0rx, phy3tpt...) is
 *  shown as the kernel calls it, which is what the operator will see in LuCI
 *  and in iw. */
const TRIGGER_LABEL: Record<string, string> = {
  none: "leds.triggerNone",
  "default-on": "leds.triggerOn",
  netdev: "leds.triggerNetdev",
  timer: "leds.triggerTimer",
  heartbeat: "leds.triggerHeartbeat",
};

/** LED Configuration: what each chassis LED does. These are the board's own
 *  LEDs, not the switch port ones (those follow the link and blink with
 *  traffic on their own, and are not meant to be reconfigured from here).
 *
 *  The write goes through UCI + `led reload`, never through sysfs: writing
 *  brightness straight drops the trigger and the LED stops meaning anything
 *  until a reboot puts it back. */
export function LedsPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<LEDEditProbe>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const [allOff, setAllOff] = useState(false);

  const load = useCallback(() => {
    api.ledsEdit().then((p) => {
      setProbe(p);
      // "All off" is on when every LED is already off.
      setAllOff(p.leds.length > 0 && p.leds.every((l) => l.on === false));
    }).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  // Board LEDs: those without a port in their name. Switch LEDs are read-only
  // here on purpose.
  const { board, switchLeds } = useMemo(() => {
    const isPort = (l: DeviceLED) => /port_link/i.test(l.section) || /:green:lan|:green:wan/.test(l.sysfs);
    const list = probe?.leds ?? [];
    return { board: list.filter((l) => !isPort(l)), switchLeds: list.filter(isPort) };
  }, [probe]);

  const apply = async (patches: Array<Record<string, unknown>>, off?: boolean) => {
    setBusy("save");
    setError(undefined);
    try {
      const res = await api.setLeds({ patches, off });
      if (res?.state) {
        setProbe(res.state);
        if (typeof off === "boolean") setAllOff(off);
        else setAllOff(res.state.leds.length > 0 && res.state.leds.every((l) => l.on === false));
      }
      if (res.status === "applied") {
        push({ tone: "ok", text: t("leds.saved") });
      } else {
        setError(t("leds.failed"));
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t("leds.failed"));
    } finally {
      setBusy(undefined);
    }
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
              <Power size={14} aria-hidden="true" />
              {t("leds.allOn")}
            </Button>
            <Button size="sm" variant="secondary" loading={busy === "save"} onClick={() => void apply([], true)}>
              <PowerOff size={14} aria-hidden="true" />
              {t("leds.allOff")}
            </Button>
          </div>
        }>
        <p className="mb-4 text-small text-muted">{t("leds.intro")}</p>

        <SettingRow
          icon={allOff ? PowerOff : Power}
          title={t("leds.turnAll")}
          description={t("leds.turnAllDesc")}
          checked={allOff}
          busy={busy === "save"}
          control={
            <button
              type="button"
              disabled={busy === "save"}
              onClick={() => void apply([], !allOff)}
              aria-pressed={allOff}
              aria-label={t("leds.turnAll")}
              className={`h-6 w-11 shrink-0 rounded-full transition-colors ring-focus ${allOff ? "bg-accent" : "bg-border-strong"}`}
            >
              <span className={`block h-5 w-5 rounded-full bg-white shadow transition-transform ${allOff ? "translate-x-5" : "translate-x-0.5"}`} />
            </button>
          }
        />

        {error && <Banner tone="danger" className="mt-3">{error}</Banner>}
      </Card>

      <Card index={1} icon={Lightbulb} title={t("leds.perLed")}>
        {board.length === 0 ? (
          <EmptyState small title={t("leds.noneTitle")} body={t("leds.noneBody")} />
        ) : (
          <div className="flex flex-col gap-3">
            {board.map((led) => (
              <LedRow key={led.section} led={led} probe={probe} busy={busy === led.section} onSave={apply} setBusy={setBusy} />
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

function LedRow({ led, probe, busy, onSave, setBusy }: {
  led: DeviceLED;
  probe: LEDEditProbe;
  busy: boolean;
  onSave: (patches: Array<Record<string, unknown>>) => Promise<void>;
  setBusy: (v?: string) => void;
}) {
  const { t } = useTranslation();
  const triggers = probe.triggers[led.sysfs] ?? ["none", "default-on", "netdev", "timer", "heartbeat"];
  const [trigger, setTrigger] = useState(led.trigger || "none");
  const [dev, setDev] = useState(led.dev ?? "");
  const [delayOn, setDelayOn] = useState(String(0));
  const [delayOff, setDelayOff] = useState(String(0));

  useEffect(() => {
    setTrigger(led.trigger || "none");
    setDev(led.dev ?? "");
  }, [led.trigger, led.dev]);

  const needsDev = trigger === "netdev";
  const needsTimer = trigger === "timer";

  const save = () => {
    setBusy(led.section);
    const patch: Record<string, unknown> = { section: led.section, trigger };
    if (needsDev) patch.dev = dev;
    if (needsTimer) {
      patch.delay_on = Number(delayOn) || 0;
      patch.delay_off = Number(delayOff) || 0;
    }
    void onSave([patch]).finally(() => setBusy(undefined));
  };

  return (
    <div className="rounded-md border border-border/60 p-3">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <span className="text-small font-medium">{led.name || led.section}</span>
        <Pill tone={led.on ? "ok" : "muted"}>{led.on ? t("leds.on") : t("leds.off")}</Pill>
        <span className="font-mono text-caption text-muted">{led.sysfs}</span>
      </div>
      <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
        <Field label={t("leds.trigger")}>
          <select
            value={trigger}
            onChange={(e) => setTrigger(e.target.value)}
            className="h-9 w-full rounded-md border border-border bg-surface px-2 text-small ring-focus"
            aria-label={`${t("leds.trigger")}: ${led.name}`}
          >
            {triggers.map((tr) => (
              <option key={tr} value={tr}>{t(TRIGGER_LABEL[tr] ?? "", { defaultValue: tr }) || tr}</option>
            ))}
          </select>
        </Field>
        {needsDev ? (
          <Field label={t("leds.device")}>
            <select
              value={dev}
              onChange={(e) => setDev(e.target.value)}
              className="h-9 w-full rounded-md border border-border bg-surface px-2 text-small ring-focus"
              aria-label={`${t("leds.device")}: ${led.name}`}
            >
              <option value="">{t("leds.pickDevice")}</option>
              {probe.devices.map((d) => <option key={d} value={d}>{d}</option>)}
            </select>
          </Field>
        ) : needsTimer ? (
          <Field label={t("leds.timer")}>
            <div className="flex gap-1.5">
              <Input type="number" min={0} value={delayOn} onChange={(e) => setDelayOn(e.target.value)} aria-label={t("leds.delayOn")} />
              <Input type="number" min={0} value={delayOff} onChange={(e) => setDelayOff(e.target.value)} aria-label={t("leds.delayOff")} />
            </div>
          </Field>
        ) : (
          <span />
        )}
        <Button size="sm" loading={busy} onClick={save}>{t("common.save")}</Button>
      </div>
    </div>
  );
}
