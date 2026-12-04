import { useEffect, useState } from "react";
import { Clock } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { api } from "../api";
import { Button, IconTile, Modal } from "./ui";

export interface PendingConfirm {
  id: string;
  expires: number;
  /** "config" is /api/config/confirm; "port" is the panel access marker. */
  kind: "config" | "port";
  /** Where the panel lives after the change, when it is known. */
  address?: string;
  /** The address the panel change came from, for navigating back on revert. */
  from?: { port: number; https: boolean };
}

/**
 * Rollback-confirm window, global (#the ribbon): one store, one poller and one
 * ribbon for the whole panel, so a pending change shows wherever the operator
 * is, not only on the card that started it.
 *
 * Two sources feed it: /api/config/confirm (LAN, WiFi, WAN, firewall, mode,
 * remote access) and the panel-port marker exposed by /api/access, which has
 * its own watchdog because the process restarts when the address changes.
 */

let pending: PendingConfirm | null = null;
let hintAddress: string | undefined;
const listeners = new Set<() => void>();

function publish(next: PendingConfirm | null) {
  pending = next;
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function isIpv4(host: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(host);
}

function withHost(host: string): string {
  const port = window.location.port ? `:${window.location.port}` : "";
  return `${window.location.protocol}//${host}${port}`;
}

let pollTimer: number | undefined;
let pollCount = 0;

/**
 * Reads both sources. /api/config/confirm is cheap; /api/access reads UCI, so
 * it is checked every fifth poll (15 s) or as soon as a port window is on
 * screen. With the tab hidden nothing is asked at all: the router is not a
 * page to hammer for a countdown nobody is watching.
 */
async function refresh(force = false) {
  if (typeof document !== "undefined" && document.hidden && !force) return;
  pollCount += 1;
  const checkAccess = force || pending?.kind === "port" || pollCount % 5 === 0;
  try {
    const status = await api.confirmStatus().catch(() => undefined);
    if (status?.pending && status.id && status.expires) {
      let address = hintAddress;
      // After a reload the card that armed it is gone. For a LAN change the
      // new address is in the config the router is serving right now, so it
      // can be recovered without remembering anything in the browser.
      if (!address && isIpv4(window.location.hostname)) {
        const lan = await api.lan().catch(() => undefined);
        if (lan?.ipaddr && lan.ipaddr !== window.location.hostname) address = withHost(lan.ipaddr);
      }
      publish({ id: status.id, expires: status.expires, kind: "config", address });
      return;
    }
    if (!checkAccess) return;
    const access = await api.access().catch(() => undefined);
    const panel = access?.panel;
    if (panel?.pending_from && panel.pending_until) {
      const expires = Math.floor(Date.parse(panel.pending_until) / 1000);
      if (!Number.isNaN(expires) && expires > Date.now() / 1000) {
        // We are already on the new address: the page only exists here after
        // the restart, so the current origin is the place to point at. The
        // real pending id is carried so keep/revert confirm exactly this
        // change; "port" stays only as a fallback for an older backend.
        publish({
          id: panel.pending_id || "port",
          expires,
          kind: "port",
          address: window.location.origin,
          from: { port: panel.pending_from, https: Boolean(panel.pending_from_https) },
        });
        return;
      }
    }
    publish(null);
  } catch {
    // A poll that fails leaves the last known state on screen.
  }
}

function ensurePolling() {
  if (pollTimer !== undefined) return;
  void refresh(true);
  pollTimer = window.setInterval(() => { void refresh(); }, 3000);
}

async function keepWindow(): Promise<void> {
  const current = pending;
  publish(null);
  if (!current) return;
  if (current.kind === "port") {
    await api.keepPanelPort(current.id).catch(() => {});
    return;
  }
  await api.confirmKeep(current.id).catch(() => {});
}

async function revertWindow(): Promise<void> {
  const current = pending;
  publish(null);
  if (!current) return;
  if (current.kind === "port") {
    await api.revertPanelPort(current.id).catch(() => {});
    // The watchdog restarts the panel on the old address: take the browser
    // back there instead of reloading the origin that is about to vanish.
    const from = current.from;
    if (from && from.port > 0) {
      const https = Boolean(from.https);
      const scheme = https ? "https" : "http";
      const omit = https ? from.port === 443 : from.port === 80;
      const target = `${scheme}://${window.location.hostname}${omit ? "" : `:${from.port}`}/`;
      window.setTimeout(() => { window.location.href = target; }, 2500);
      return;
    }
    window.setTimeout(() => { window.location.reload(); }, 2500);
    return;
  }
  await api.confirmRevert(current.id).catch(() => {});
}

function usePolledWindow(): { pending: PendingConfirm | null; seconds: number } {
  const [snapshot, setSnapshot] = useState<PendingConfirm | null>(pending);
  const [seconds, setSeconds] = useState(0);

  useEffect(() => {
    const unsubscribe = subscribe(() => setSnapshot(pending));
    ensurePolling();
    return unsubscribe;
  }, []);

  useEffect(() => {
    if (!snapshot) { setSeconds(0); return; }
    const tick = () => {
      const left = Math.max(0, Math.ceil(snapshot.expires - Date.now() / 1000));
      setSeconds(left);
      if (left <= 0) void refresh();
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [snapshot]);

  return { pending: snapshot, seconds };
}

/**
 * Cards that save a connectivity-risky change call `arm` with the confirm the
 * server returned, optionally with the address the panel moved to.
 */
export function useRollbackConfirm() {
  const { pending: current, seconds } = usePolledWindow();

  const arm = (confirm?: { id: string; expires: number }, hint?: { address?: string }) => {
    if (!confirm) return;
    hintAddress = hint?.address;
    publish({ id: confirm.id, expires: confirm.expires, kind: "config", address: hint?.address });
  };

  return {
    pending: current,
    seconds,
    arm,
    keep: (onDone?: () => void) => { void keepWindow().finally(() => onDone?.()); },
    revert: (onDone?: () => void) => { void revertWindow().finally(() => onDone?.()); },
  };
}

/**
 * Deprecated: the window is global now. Kept so the cards that still import it
 * keep compiling; it renders nothing on purpose, or every page would show a
 * second copy.
 */
export function RollbackConfirmModal(_props: {
  pending: PendingConfirm | null;
  seconds: number;
  onKeep: () => void;
  onRevert: () => void;
  note?: ReactNode;
}) {
  return null;
}

/**
 * The ribbon and the address dialog, mounted once in the app shell. The
 * ribbon is fixed to the top and shows on every section, including the login
 * after a port change.
 */
export function GlobalConfirmRibbon() {
  const { t } = useTranslation();
  const { pending: current, seconds } = usePolledWindow();
  const [dialogDismissed, setDialogDismissed] = useState<string | null>(null);

  useEffect(() => {
    // A new window deserves its dialog again.
    setDialogDismissed(null);
  }, [current?.id]);

  if (!current) return null;

  const showDialog = Boolean(current.address) && dialogDismissed !== current.id;
  const address = current.address;
  const isPort = current.kind === "port";

  return (
    <>
      <div
        role="status"
        aria-live="polite"
        className="sticky top-0 z-[60] flex flex-col gap-2 border-b border-warn/40 bg-warn-soft px-4 py-2 text-small shadow-sm sm:flex-row sm:items-center"
      >
        <Clock size={16} aria-hidden="true" className="shrink-0 text-warn" />
        <p className="min-w-0 flex-1">
          <span className="font-medium">{t("common.rollbackTitle")}</span>{" "}
          <span className="text-muted">{t("common.rollbackBody", { seconds })}</span>
        </p>
        <div className="flex shrink-0 gap-2">
          <Button size="sm" variant="danger" onClick={() => { void revertWindow(); }}>
            {t("common.revert")}
          </Button>
          <Button size="sm" onClick={() => { void keepWindow(); }}>
            {t("common.keep")}
          </Button>
        </div>
      </div>

      <Modal open={showDialog} onClose={() => setDialogDismissed(current.id)}>
        <div className="flex items-start gap-3">
          <IconTile icon={Clock} tone="accent" />
          <div className="min-w-0">
            <h2 className="text-h2">{t("common.movedTitle")}</h2>
            <p className="text-small text-muted mt-1">
              {t(isPort ? "common.movedBodyPort" : "common.movedBody", { seconds })}
            </p>
            {address && !isPort && (
              <a
                href={address}
                target="_blank"
                rel="noreferrer"
                className="mt-2 inline-block break-all font-mono text-accent underline"
              >
                {address}
              </a>
            )}
          </div>
        </div>
        <div className="mt-5 flex flex-wrap justify-end gap-2">
          {address && !isPort && (
            <Button variant="secondary" onClick={() => { window.location.href = address; }}>
              {t("common.openNew")}
            </Button>
          )}
          <Button variant="danger" onClick={() => { void revertWindow(); }}>
            {t("common.revert")}
          </Button>
          <Button onClick={() => { void keepWindow(); }}>
            {t("common.keep")}
          </Button>
        </div>
      </Modal>
    </>
  );
}
