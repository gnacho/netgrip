import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Clock, Plus, Trash2 } from "lucide-react";
import { api } from "../../api";
import type { CronProbe, CronTask } from "../../types";
import { Button, Card, Field, Input, Pill, SkeletonRows, useToast } from "../ui";

/**
 * Tareas programadas (cron): lo que el router ejecuta solo, a una hora. La
 * tabla muestra TODO el crontab, pero solo son borrables las líneas que creó
 * este panel (llevan marcador "# netgrip-cron-<id>"); las de los paquetes
 * (banIP, DDNS, acme...) se listan en solo lectura con su etiqueta, porque su
 * orden y su formato importan y no son del panel.
 *
 * El horario son los cinco campos clásicos de cron; se valida antes de escribir
 * y, tras guardar, se reinicia cron. Nada de "@reboot": busybox cron no lo
 * entiende igual en todas las versiones, así que se pide el formato explícito.
 */
export function CronCard({ index = 1 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<CronProbe>();
  const [busy, setBusy] = useState(false);
  const [schedule, setSchedule] = useState("0 4 * * *");
  const [command, setCommand] = useState("");
  const [description, setDescription] = useState("");
  const [error, setError] = useState<string>();

  const load = useCallback(() => {
    api.cron().then(setProbe).catch(() => setProbe({ applicable: false, tasks: [] }));
  }, []);
  useEffect(() => { load(); }, [load]);

  const add = async () => {
    setBusy(true); setError(undefined);
    try {
      const p = await api.addCronTask({ schedule: schedule.trim(), command: command.trim(), description: description.trim() });
      setProbe(p);
      setCommand(""); setDescription("");
      push({ tone: "ok", text: t("cron.added") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("cron.failed"));
    } finally { setBusy(false); }
  };

  const remove = async (id: string) => {
    setBusy(true); setError(undefined);
    try {
      setProbe(await api.removeCronTask(id));
      push({ tone: "ok", text: t("cron.removed") });
    } catch (e) {
      setError(e instanceof Error ? e.message : t("cron.failed"));
    } finally { setBusy(false); }
  };

  if (!probe) {
    return <Card index={index} icon={Clock} title={t("cron.title")}><SkeletonRows rows={3} /></Card>;
  }

  const managed = probe.tasks.filter((x) => x.managed);
  const system = probe.tasks.filter((x) => !x.managed);

  return (
    <Card index={index} icon={Clock} title={t("cron.title")} help="cron">
      {!probe.applicable ? (
        <p className="text-small text-muted">{t("cron.notApplicable")}</p>
      ) : (
        <>
          <p className="mb-3 text-small text-muted">{t("cron.intro")}</p>

          {probe.tasks.length === 0 ? (
            <p className="text-small text-muted">{t("cron.empty")}</p>
          ) : (
            <div className="mb-4 overflow-x-auto">
              <table className="w-full text-small">
                <thead className="text-muted">
                  <tr className="text-left">
                    <th className="py-1 pr-3 font-medium">{t("cron.colSchedule")}</th>
                    <th className="py-1 pr-3 font-medium">{t("cron.colCommand")}</th>
                    <th className="py-1 font-medium" />
                  </tr>
                </thead>
                <tbody className="divide-y divide-border/60">
                  {[...managed, ...system].map((task) => (
                    <TaskRow key={task.id || task.raw} task={task} busy={busy} onRemove={remove} />
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <div className="border-t border-border/60 pt-3">
            <p className="mb-2 text-small font-medium">{t("cron.addTitle")}</p>
            <div className="grid gap-2 sm:grid-cols-[10rem_1fr]">
              <Field label={t("cron.schedule")} hint={t("cron.scheduleHint")}>
                <Input mono value={schedule} onChange={(e) => setSchedule(e.target.value)} placeholder="0 4 * * *" />
              </Field>
              <Field label={t("cron.command")}>
                <Input mono value={command} onChange={(e) => setCommand(e.target.value)} placeholder="/usr/bin/logger backup" />
              </Field>
            </div>
            <div className="mt-2 flex items-end gap-2">
              <div className="flex-1">
                <Field label={t("cron.description")}>
                  <Input value={description} onChange={(e) => setDescription(e.target.value)} placeholder={t("cron.descriptionPlaceholder")} />
                </Field>
              </div>
              <Button icon={Plus} loading={busy} disabled={!command.trim()} onClick={() => void add()}>{t("cron.add")}</Button>
            </div>
          </div>

          {error && <p className="mt-2 text-small text-danger">{error}</p>}
        </>
      )}
    </Card>
  );
}

function TaskRow({ task, busy, onRemove }: {
  task: CronTask;
  busy: boolean;
  onRemove: (id: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <tr>
      <td className="py-1.5 pr-3 align-top">
        <span className="font-mono text-caption">{task.schedule}</span>
        {!task.managed && <Pill className="ml-2" tone="muted">{t("cron.system")}</Pill>}
      </td>
      <td className="py-1.5 pr-3 align-top">
        <span className="block min-w-0 break-words font-mono text-caption">{task.command}</span>
        {task.description && <span className="block text-caption text-muted">{task.description}</span>}
      </td>
      <td className="py-1.5 align-top text-right">
        {task.managed && task.id && (
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => onRemove(task.id!)} aria-label={t("cron.remove")}>
            <Trash2 size={14} aria-hidden="true" />
          </Button>
        )}
      </td>
    </tr>
  );
}
