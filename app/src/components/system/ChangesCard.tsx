import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { History, Undo2 } from "lucide-react";
import { api } from "../../api";
import type { Change } from "../../types";
import { Button, Card, Pill, SkeletonRows } from "../ui";
import { useRollbackConfirm } from "../rollback";

/**
 * Historial de cambios (#1223): lo que el propio panel escribió, con el
 * estado que sobrescribió. No es el audit (#964), que dice QUIÉN llamó: esto
 * dice QUÉ cambió y permite volver a como estaba.
 *
 * Deshacer no es un botón mágico: el servidor reaplica el estado guardado y
 * abre la misma ventana de reversión de 120 s que cualquier guardado, con el
 * estado actual como objetivo de vuelta. Si el panel deja de responder, se
 * revierte solo.
 */
export function ChangesCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const [changes, setChanges] = useState<Change[]>();
  const [capped, setCapped] = useState(false);
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const rc = useRollbackConfirm();

  const load = useCallback(async () => {
    setError(false);
    try {
      const res = await api.changes();
      setChanges(res.changes ?? []);
      setCapped(!!res.capped);
    } catch {
      setError(true);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const undo = async (id: string) => {
    setBusy(id);
    try {
      const res = await api.undoChange(id);
      if (res.confirm) rc.arm(res.confirm);
      await load();
    } catch {
      setError(true);
    } finally {
      setBusy(null);
    }
  };

  return (
    <Card
      index={index}
      title={t("changes.title")}
      icon={History}
      help={t("changes.help")}
      collapsible
      action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retry")}</Button>}
    >
      {error ? (
        <p className="text-sm text-danger">{t("changes.error")}</p>
      ) : changes === undefined ? (
        <SkeletonRows rows={3} />
      ) : changes.length === 0 ? (
        <p className="text-sm text-muted">{t("changes.empty")}</p>
      ) : (
        <>
          <ul className="flex flex-col divide-y divide-border">
            {changes.slice(0, 20).map((c) => (
              <li key={c.id} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0">
                <span className="w-28 shrink-0 text-xs tabular-nums text-muted">
                  {new Date(c.time * 1000).toLocaleString()}
                </span>
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                  {c.configs.map((cfg) => (
                    <Pill key={cfg} tone="muted">{t(`changes.config.${cfg}`, { defaultValue: cfg })}</Pill>
                  ))}
                </div>
                {c.undone ? (
                  <Pill tone="ok">{t("changes.undone")}</Pill>
                ) : (
                  <Button
                    variant="secondary"
                    size="sm"
                    icon={Undo2}
                    loading={busy === c.id}
                    onClick={() => undo(c.id)}
                  >
                    {t("changes.undo")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
          {capped && <p className="mt-2 text-xs text-muted">{t("changes.capped")}</p>}
        </>
      )}
    </Card>
  );
}
