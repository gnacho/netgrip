import { useEffect, useState } from "react";
import { Clock } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { api } from "../api";
import { Button, IconTile, Modal } from "./ui";

export interface PendingConfirm {
  id: string;
  expires: number;
}

/**
 * Rollback-confirm window for connectivity-risky saves (LAN, WAN, WiFi,
 * firewall). The server auto-reverts unless the UI confirms it can still
 * reach the panel; `arm` opens the window from a save response, `keep` and
 * `revert` close it. Re-hydrates from the server on mount so a page reload
 * does not strand a pending window.
 */
export function useRollbackConfirm() {
  const [pending, setPending] = useState<PendingConfirm | null>(null);
  const [seconds, setSeconds] = useState(0);

  useEffect(() => {
    api.confirmStatus()
      .then((c) => { if (c?.pending && c.id && c.expires) setPending({ id: c.id, expires: c.expires }); })
      .catch(() => {});
  }, []);

  useEffect(() => {
    if (!pending) return;
    const tick = () => {
      const left = Math.max(0, Math.ceil(pending.expires - Date.now() / 1000));
      setSeconds(left);
      if (left <= 0) setPending(null);
    };
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [pending]);

  // Both return nothing to the caller, as they always did: the buttons that
  // use them do not wait for the answer. A caller that needs to know when the
  // window closed (the access card reloads the probe) passes a callback
  // instead of awaiting the call, which would have turned every existing
  // call site into an unhandled promise (#912).
  const keep = (onDone?: () => void) => {
    const id = pending?.id;
    setPending(null);
    if (!id) {
      onDone?.();
      return;
    }
    void api.confirmKeep(id).catch(() => {}).finally(onDone);
  };

  const revert = (onDone?: () => void) => {
    const id = pending?.id;
    setPending(null);
    if (!id) {
      onDone?.();
      return;
    }
    void api.confirmRevert(id).catch(() => {}).finally(onDone);
  };

  const arm = (confirm?: { id: string; expires: number }) => {
    if (confirm) setPending(confirm);
  };

  return { pending, seconds, keep, revert, arm };
}

export function RollbackConfirmModal({ pending, seconds, onKeep, onRevert, note }: {
  pending: PendingConfirm | null;
  seconds: number;
  onKeep: () => void;
  onRevert: () => void;
  /** Línea extra bajo el texto, p. ej. la dirección nueva a la que ir. */
  note?: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <Modal open={pending !== null} onClose={onKeep}>
      <div className="flex items-start gap-3">
        <IconTile icon={Clock} tone="accent" />
        <div className="min-w-0">
          <h2 className="text-h2">{t("common.rollbackTitle")}</h2>
          <p className="text-small text-muted mt-1">{t("common.rollbackBody", { seconds })}</p>
          {note && <div className="text-small mt-2">{note}</div>}
        </div>
      </div>
      <div className="mt-5 flex justify-end gap-2">
        <Button variant="danger" onClick={onRevert}>{t("common.revert")}</Button>
        <Button onClick={onKeep}>{t("common.keep")}</Button>
      </div>
    </Modal>
  );
}
