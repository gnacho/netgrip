import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldQuestion } from "lucide-react";
import { api } from "../../api";
import type { ClientRestriction, ClientRestrictions } from "../../types";
import { fmtKbps, fmtRouterTime } from "../../lib/restrictions";
import { Banner, Button, Input, Pill, SkeletonRows } from "../ui";

const TITLES: Record<ClientRestriction["type"], string> = {
  manual_block: "clients.restrict.manualBlock",
  parental: "clients.parentalTitle",
  wifi_schedule: "help.wifiSchedule.title",
  mac_acl: "tools.macAclTitle",
  quota: "clients.quotaTitle",
  client_limit: "clientLimits.title",
  port_limit: "ports.rateTitle",
};

const REASONS: Record<NonNullable<ClientRestriction["reason"]>, string> = {
  read_error: "clients.restrict.reason.readError",
  clock: "clients.restrict.reason.clock",
  usage: "clients.restrict.reason.usage",
  no_wan: "clients.restrict.reason.noWan",
  offload: "clients.restrict.reason.offload",
  address: "clients.restrict.reason.address",
  port: "clients.restrict.reason.port",
  network: "clients.restrict.reason.network",
};

/** The cards on the Ports page live behind its tabs. */
const PORTS_TAB: Partial<Record<ClientRestriction["type"], string>> = {
  port_limit: "traffic",
  client_limit: "ports",
  mac_acl: "profiles",
};

/** The answer costs the router several reads, so "now" is asked again at most
 *  this often, and only while somebody can see it. */
const REFRESH_MS = 60 * 1000;

/** What restricts this device now or at a chosen router time (#1685). */
export function RestrictionsSection({ mac, rules, onShowList, onShowQuota }: {
  mac: string;
  /** The rules this dialog edits: a change to any of them asks again. */
  rules: string;
  /** The manual block is a button of the list behind the dialog. */
  onShowList: () => void;
  /** The quota is edited further down in the same dialog. */
  onShowQuota: () => void;
}) {
  const { t } = useTranslation();
  const [at, setAt] = useState("");
  const [data, setData] = useState<ClientRestrictions>();
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const askedAt = useRef(0);

  // A different question must not show the previous answer while it loads.
  useEffect(() => { setData(undefined); }, [mac, at]);

  useEffect(() => {
    let live = true;
    askedAt.current = Date.now();
    setFailed(false);
    api.clientRestrictions(mac, at)
      .then((r) => { if (live) setData(r); })
      .catch(() => { if (live) { setData(undefined); setFailed(true); } });
    return () => { live = false; };
  }, [mac, at, attempt, rules]);

  useEffect(() => {
    if (at !== "") return;
    let timer: number | undefined;
    const schedule = () => {
      window.clearTimeout(timer);
      if (document.hidden) return;
      timer = window.setTimeout(() => setAttempt((n) => n + 1), Math.max(0, askedAt.current + REFRESH_MS - Date.now()));
    };
    schedule();
    document.addEventListener("visibilitychange", schedule);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", schedule);
    };
  }, [mac, at, attempt, rules]);

  const rows = data?.restrictions ?? [];
  const onlyUnknown = rows.length > 0 && rows.every((r) => r.status === "unknown");

  return (
    <section className="rounded-md border border-border/60 p-3 flex flex-col gap-3" aria-labelledby="client-restrictions">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h3 id="client-restrictions" className="inline-flex items-center gap-1.5 text-small font-medium">
          <ShieldQuestion size={14} className="text-muted" aria-hidden="true" />
          {t("clients.restrict.title")}
        </h3>
        <div className="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
          <div className="min-w-0 flex-1 sm:w-60 sm:flex-none">
            <Input type="datetime-local" aria-label={t("clients.restrict.when")} title={t("clients.restrict.when")}
              value={at || data?.at || ""} onChange={(e) => setAt(e.target.value)} />
          </div>
          <Button size="sm" variant="secondary" onClick={() => { setAt(""); setAttempt((n) => n + 1); }}>{t("clients.restrict.now")}</Button>
        </div>
      </div>

      <div aria-live="polite" aria-busy={!data && !failed} className="flex flex-col gap-2">
        {failed && (
          <Banner tone="danger" action={<Button size="sm" variant="secondary" onClick={() => setAttempt((n) => n + 1)}>{t("common.retry")}</Button>}>
            {t("clients.restrict.failed")}
          </Banner>
        )}
        {!data && !failed && <SkeletonRows rows={1} />}
        {data && !data.clock_ok && <Banner tone="warn">{t("clients.restrict.clockBad")}</Banner>}
        {data?.suspended && <Banner tone="warn">{t("clients.restrict.suspendedNote")}</Banner>}
        {data && rows.length === 0 && <p className="text-small">{t("clients.restrict.none")}</p>}
        {onlyUnknown && <p className="text-small">{t("clients.restrict.unsure")}</p>}
        {rows.length > 0 && (
          <ul className="flex flex-col divide-y divide-border/60">
            {rows.map((r, i) => (
              <RestrictionRow key={`${r.type}-${i}`} r={r} onShowList={onShowList} onShowQuota={onShowQuota} />
            ))}
          </ul>
        )}
        {data && (
          <p className="text-caption text-muted">
            {!data.now && <>{t("clients.restrict.otherTime")}{" "}</>}
            {t("clients.restrict.noneNote")}
          </p>
        )}
      </div>
    </section>
  );
}

function RestrictionRow({ r, onShowList, onShowQuota }: {
  r: ClientRestriction;
  onShowList: () => void;
  onShowQuota: () => void;
}) {
  const { t } = useTranslation();
  const link = "text-small text-accent hover:underline ring-focus rounded-sm text-left";
  const title = t(TITLES[r.type]);
  const tab = PORTS_TAB[r.type];
  const facts = [
    r.network,
    r.port,
    r.bands?.map((b) => t(b === "2g" ? "wifi.band24" : b === "5g" ? "wifi.band5" : "clients.band6g")).join(", "),
    r.down_kbps ? `↓ ${fmtKbps(r.down_kbps)}` : "",
    r.up_kbps ? `↑ ${fmtKbps(r.up_kbps)}` : "",
    r.paused ? t("clients.restrict.paused") : "",
    r.until ? t("clients.restrict.until", { when: fmtRouterTime(r.until) }) : "",
  ].filter(Boolean);

  return (
    <li className="flex items-start gap-3 py-2 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1">
        {r.page === "clients"
          ? <button type="button" className={link} onClick={r.type === "quota" ? onShowQuota : onShowList}>{title}</button>
          : <a className={link} href={`#/${r.page}${tab ? `?tab=${tab}` : ""}`}>{title}</a>}
        {facts.length > 0 && <p className="text-caption text-muted break-words">{facts.join(" · ")}</p>}
        {r.reason && <p className="text-caption text-muted">{t(REASONS[r.reason])}</p>}
      </div>
      {r.status === "unknown"
        ? <Pill tone="muted">{t("clients.restrict.unknown")}</Pill>
        : r.status === "suspended"
          ? <Pill tone="muted">{t("clients.restrict.suspended")}</Pill>
          : r.effect === "block"
            ? <Pill tone="danger">{t("clients.restrict.blocks")}</Pill>
            : <Pill tone="warn">{t("clients.restrict.slows")}</Pill>}
    </li>
  );
}
