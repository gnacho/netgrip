import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Copy, Pause, Play, RefreshCw } from "lucide-react";
import { api } from "../../api";
import type { DeviceLogEntry } from "../../types";
import { Button, Input, Pill, SkeletonRows, useToast } from "../ui";
import { SegmentedControl } from "../ui/SegmentedControl";
import { copyText } from "../../lib/clipboard";

type LogKind = "syslog" | "kernel";

/**
 * Registro del sistema: el syslog del router (logread) o el del kernel
 * (dmesg), con búsqueda, filtro por nivel y seguimiento en vivo. Es la vista
 * más útil de un router cuando algo falla, así que vive en Diagnóstico Junto
 * a la salud y las pruebas.
 *
 * Lo que se descarga de aquí es una línea por evento; el filtro por nivel usa
 * la severidad de syslog (de emerg a debug), y las líneas sin nivel (las del
 * kernel) pasan siempre para no esconder nada que el filtro no apunte.
 */
const LEVELS = ["", "err", "warning", "notice", "info", "debug"] as const;

export function LogsView() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [kind, setKind] = useState<LogKind>("syslog");
  const [entries, setEntries] = useState<DeviceLogEntry[]>();
  const [total, setTotal] = useState(0);
  const [error, setError] = useState<string>();
  const [query, setQuery] = useState("");
  const [level, setLevel] = useState<string>("");
  const [follow, setFollow] = useState(true);
  const listRef = useRef<HTMLDivElement>(null);

  const load = useCallback(async () => {
    try {
      const r = await api.logs(kind, 400, query, level);
      setEntries(r.entries ?? []);
      setTotal(r.total ?? 0);
      setError(r.error);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, [kind, query, level]);

  // Refresco: al cambiar tipo/búsqueda/nivel, y cada 3s mientras "seguir"
  // esté activo. El seguimiento hace scroll al final para ver lo nuevo.
  useEffect(() => {
    void load();
    if (!follow) return;
    const id = setInterval(() => { void load(); }, 3000);
    return () => clearInterval(id);
  }, [load, follow]);

  useEffect(() => {
    if (follow && listRef.current) listRef.current.scrollTop = listRef.current.scrollHeight;
  }, [entries, follow]);

  const copyAll = async () => {
    const text = (entries ?? []).map((e) => `${e.ts} ${e.level} ${e.tag}: ${e.message}`).join("\n");
    if (await copyText(text)) push({ tone: "ok", text: t("logs.copied") });
  };

  const shown = useMemo(() => entries ?? [], [entries]);

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <SegmentedControl<LogKind>
          ariaLabel={t("logs.kindAria")}
          value={kind}
          onChange={(v) => setKind(v)}
          options={[
            { value: "syslog", label: t("logs.syslog") },
            { value: "kernel", label: t("logs.kernel") },
          ]}
        />
        <div className="ml-auto flex items-center gap-2">
          <Pill tone={follow ? "ok" : "muted"}>{follow ? t("logs.following") : t("logs.paused")}</Pill>
          <Button size="sm" variant="secondary" icon={follow ? Pause : Play} onClick={() => setFollow((v) => !v)}>
            {follow ? t("logs.pause") : t("logs.resume")}
          </Button>
          <Button size="sm" variant="secondary" icon={RefreshCw} onClick={() => void load()}>{t("logs.refresh")}</Button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-[14rem] flex-1">
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("logs.search")} aria-label={t("logs.search")} />
        </div>
        <select
          value={level}
          onChange={(e) => setLevel(e.target.value)}
          aria-label={t("logs.level")}
          className="h-[var(--input-h)] rounded-[10px] border border-border bg-surface px-2 text-small ring-focus"
        >
          {LEVELS.map((l) => (
            <option key={l || "all"} value={l}>{l ? t(`logs.level_${l}`) : t("logs.levelAll")}</option>
          ))}
        </select>
        <Button size="sm" variant="secondary" icon={Copy} onClick={() => void copyAll()}>{t("logs.copy")}</Button>
      </div>

      {!entries ? (
        <SkeletonRows rows={6} />
      ) : error ? (
        <p className="text-small text-danger">{error}</p>
      ) : (
        <div ref={listRef} className="max-h-[60vh] overflow-y-auto rounded-md border border-border/60 bg-surface-2 p-2 font-mono text-caption">
          {shown.length === 0 ? (
            <p className="p-2 text-muted">{t("logs.empty")}</p>
          ) : (
            shown.map((e, i) => (
              <div key={i} className="flex gap-2 whitespace-pre-wrap break-words py-0.5">
                {e.ts && <span className="shrink-0 text-faint">{e.ts}</span>}
                {e.level && e.level !== "kernel" && <LogLevel level={e.level} />}
                {e.tag && <span className="shrink-0 text-accent">{e.tag}</span>}
                <span className="min-w-0">{e.message}</span>
              </div>
            ))
          )}
        </div>
      )}

      <p className="text-caption text-muted">{t("logs.count", { shown: shown.length, total })}</p>
    </div>
  );
}

function LogLevel({ level }: { level: string }) {
  const tone = level === "err" || level === "crit" || level === "alert" || level === "emerg"
    ? "text-danger" : level === "warning" ? "text-warn" : "text-muted";
  return <span className={`shrink-0 ${tone}`}>{level}</span>;
}
