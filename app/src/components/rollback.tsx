import { useEffect, useState } from "react";
import { Clock, ShieldCheck } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { api, HttpError } from "../api";
import { closesWindow, createPollGuard } from "../lib/confirmPoll";
import { routerNow, secondsLeft } from "../lib/routerClock";
import { Button, IconTile, Modal, Pill } from "./ui";

export interface PendingConfirm {
  id: string;
  expires: number;
  /**
   * The same moment on the browser's clock, when the router said how many
   * seconds are left. It holds if the router sets its clock meanwhile.
   */
  deadline?: number;
  /** "config" is /api/config/confirm; "port" is the panel access marker. */
  kind: "config" | "port";
  /** Where the panel lives after the change, when it is known. */
  address?: string;
  /** The address the panel change came from, for navigating back on revert. */
  from?: { port: number; https: boolean };
  /**
   * The router is checking this change by itself and will keep it as soon as
   * it works: a WAN change whose uplink was healthy before (#1330). Changes
   * what the dialog says, not what the buttons do - Keep still keeps.
   */
  watched?: boolean;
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
// Same reason as hintAddress: the poller reads the window back from the
// router, which reports the countdown but not why it is long, so what the
// card knew when it armed it has to survive here.
let hintWatched = false;
// The window the user just kept or reverted: a poll already on its way still
// reports it as pending, and would put the dialog back on screen.
let closedId: string | undefined;
// A Keep that arrived once the router had already gone back.
let keptTooLate = false;
const guard = createPollGuard();
const listeners = new Set<() => void>();

function publish(next: PendingConfirm | null) {
  pending = next;
  for (const listener of listeners) listener();
}

/** For what the user or a card does: a poll already on its way is ignored. */
function publishNow(next: PendingConfirm | null) {
  guard.invalidate();
  keptTooLate = false;
  publish(next);
}

function setKeptTooLate(value: boolean) {
  keptTooLate = value;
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

function deadlineIn(remaining: number | undefined): number | undefined {
  return remaining === undefined ? undefined : Date.now() / 1000 + remaining;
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
  const counts = guard.start();
  try {
    const status = await api.confirmStatus().catch(() => undefined);
    const deadline = deadlineIn(status?.remaining);
    if (status?.pending && status.id && status.expires) {
      if (status.id === closedId) return;
      let address = hintAddress;
      // After a reload the card that armed it is gone. For a LAN change the
      // new address is in the config the router is serving right now, so it
      // can be recovered without remembering anything in the browser.
      if (!address && isIpv4(window.location.hostname)) {
        const lan = await api.lan().catch(() => undefined);
        if (lan?.ipaddr && lan.ipaddr !== window.location.hostname) address = withHost(lan.ipaddr);
      }
      if (!counts()) return;
      publish({ id: status.id, expires: status.expires, deadline, kind: "config", address, watched: hintWatched });
      return;
    }
    if (!counts()) return;
    if (pending?.kind === "config" && closesWindow("config", { status: Boolean(status), access: false })) publish(null);
    if (!checkAccess) return;
    const access = await api.access().catch(() => undefined);
    if (!counts()) return;
    const panel = access?.panel;
    if (panel?.pending_from && panel.pending_until) {
      const expires = Math.floor(Date.parse(panel.pending_until) / 1000);
      if (!Number.isNaN(expires) && (panel.pending_remaining || expires > routerNow())) {
        // We are already on the new address: the page only exists here after
        // the restart, so the current origin is the place to point at. The
        // real pending id is carried so keep/revert confirm exactly this
        // change; "port" stays only as a fallback for an older backend.
        publish({
          id: panel.pending_id || "port",
          expires,
          deadline: deadlineIn(panel.pending_remaining),
          kind: "port",
          address: window.location.origin,
          from: { port: panel.pending_from, https: Boolean(panel.pending_from_https) },
        });
        return;
      }
    }
    if (closesWindow(pending?.kind, { status: Boolean(status), access: Boolean(access) })) publish(null);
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
  publishNow(null);
  if (!current) return;
  if (current.kind === "port") {
    await api.keepPanelPort(current.id).catch(() => {});
    return;
  }
  closedId = current.id;
  try {
    await api.confirmKeep(current.id);
  } catch (err) {
    closedId = undefined;
    if (!(err instanceof HttpError) || err.status !== 404) return;
    // Not kept. With another window open the change is still in it, and the
    // next poll shows it. With none, or with this one past its deadline and
    // waiting for another change to finish, the router goes back.
    const status = await api.confirmStatus().catch(() => undefined);
    if (status?.pending && status.id !== current.id) void refresh(true);
    else setKeptTooLate(true);
  }
}

async function revertWindow(): Promise<void> {
  const current = pending;
  publishNow(null);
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
  closedId = current.id;
  await api.confirmRevert(current.id).catch(() => { closedId = undefined; });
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
    const tick = () => setSeconds(secondsLeft(snapshot.expires, snapshot.deadline));
    tick();
    // Only the interval asks again once the time is up. Every answer publishes
    // a new snapshot and runs this effect, so asking from here as well would
    // loop as fast as the router answers (#1606).
    const timer = window.setInterval(() => {
      tick();
      const over = snapshot.deadline === undefined
        ? snapshot.expires <= routerNow()
        : snapshot.deadline <= Date.now() / 1000;
      if (over) void refresh();
    }, 1000);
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

  const arm = (
    confirm?: { id: string; expires: number; watched?: boolean },
    hint?: { address?: string },
  ) => {
    if (!confirm) return;
    hintAddress = hint?.address;
    hintWatched = Boolean(confirm.watched);
    publishNow({
      id: confirm.id, expires: confirm.expires, kind: "config",
      address: hint?.address, watched: hintWatched,
    });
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
  // The dialog is not a one-off: it opens on a pending change even when the
  // panel did not move, so the operator sees the countdown instead of only a
  // narrow ribbon. It can be closed to go on working; then the ribbon takes
  // over. Showing both at once duplicates the countdown and the actions.
  const [dialogDismissed, setDialogDismissed] = useState<string | null>(null);
  // Length of the window, captured once per pending change so the bar fills
  // smoothly instead of recomputing its own maximum every tick.
  const [windowSeconds, setWindowSeconds] = useState(0);

  const [tooLate, setTooLate] = useState(keptTooLate);
  useEffect(() => subscribe(() => setTooLate(keptTooLate)), []);

  // Keyed on the id only: every poll publishes the window again, and its
  // length must not change while the countdown runs. It comes from the
  // deadline because `seconds` is still 0 on the first render (#1677).
  useEffect(() => {
    setDialogDismissed(null);
    if (current) setWindowSeconds(Math.max(1, secondsLeft(current.expires, current.deadline)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current?.id]);

  if (!current) {
    if (!tooLate) return null;
    return (
      <div
        role="alert"
        className="sticky top-0 z-[60] flex flex-col gap-2 border-b border-warn/40 bg-warn-soft px-4 py-2 text-small shadow-sm sm:flex-row sm:items-center"
      >
        <Clock size={16} aria-hidden="true" className="shrink-0 text-warn" />
        <p className="min-w-0 flex-1">{t("common.rollbackTooLate")}</p>
        <Button size="sm" variant="secondary" onClick={() => setKeptTooLate(false)}>{t("common.close")}</Button>
      </div>
    );
  }

  const showDialog = dialogDismissed !== current.id;
  const showRibbon = !showDialog;
  const address = current.address;
  const isPort = current.kind === "port";
  // The dev server origin is not a place the router moved to.
  const realAddress = address && !/:(5199|5173)\b/.test(address) ? address : undefined;
  const progress = windowSeconds > 0 ? Math.max(0, Math.min(100, (seconds / windowSeconds) * 100)) : 0;

  return (
    <>
      {showRibbon && (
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
      )}

      <Modal open={showDialog} onClose={() => setDialogDismissed(current.id)} wide>
        <div className="flex items-start gap-3">
          <IconTile icon={Clock} tone="warn" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-h2">{isPort ? t("common.movedTitle") : t("common.rollbackKeepTitle")}</h2>
              <Pill tone="warn">{t("common.rollbackPending")}</Pill>
            </div>
            <p className="text-small text-muted mt-1.5">
              {isPort
                ? t("common.movedBodyPort", { seconds })
                : realAddress
                  ? // Reaching the new address and logging in is what keeps the
                    // change now, so the text says so instead of asking for a
                    // click the operator cannot make from here (#1328).
                    t("common.rollbackMovedBody")
                  : current.watched
                    ? // The router is checking this one itself, so the long
                      // countdown is the uplink coming up and not a stall
                      // (#1330). Keep is still there for a link that is
                      // expected to stay down.
                      t("common.rollbackWatchedBody")
                    : t("common.rollbackKeepBody")}
            </p>
          </div>
        </div>

        {realAddress && !isPort && (
          <a
            href={address}
            target="_blank"
            rel="noreferrer"
            className="mt-3 inline-block break-all font-mono text-accent underline"
          >
            {realAddress}
          </a>
        )}

        {/* The countdown is the point of the window, so it gets a row of its
            own: seconds on the left, the router's reachability on the right,
            and the bar underneath showing how much time is left. */}
        <div className="mt-4">
          <div className="flex items-baseline justify-between gap-3">
            <span className="text-body font-semibold text-warn" style={{ fontVariantNumeric: "tabular-nums" }}>
              {t("common.rollbackCountdown", { seconds })}
            </span>
            <span className="inline-flex items-center gap-1.5 text-small font-medium text-ok">
              <ShieldCheck size={15} aria-hidden="true" />
              {t("common.rollbackReachable")}
            </span>
          </div>
          <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-surface-2"
            role="progressbar" aria-valuemin={0} aria-valuemax={windowSeconds} aria-valuenow={seconds}
            aria-label={t("common.rollbackCountdown", { seconds })}>
            <div
              className="h-full rounded-full bg-warn transition-[width] duration-1000 ease-linear"
              style={{ width: `${progress}%` }}
            />
          </div>
        </div>

        <div className="mt-5 flex flex-wrap items-center justify-end gap-2">
          {realAddress && !isPort && (
            <Button variant="secondary" onClick={() => { window.location.href = realAddress; }}>
              {t("common.openNew")}
            </Button>
          )}
          <Button variant="secondary" onClick={() => { void revertWindow(); }}>
            {t("common.revertNow")}
          </Button>
          <Button onClick={() => { void keepWindow(); }}>
            {t("common.keepChanges")}
          </Button>
        </div>
      </Modal>
    </>
  );
}
