import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldCheck } from "lucide-react";
import { api } from "../../api";
import type { AuditEntry, EmailSettings } from "../../types";
import { Button, Card, Field, Input, Pill, SegmentedControl, SkeletonRows, Toggle, useToast } from "../ui";

/**
 * Actividad (#964): quien cambio que, con el token que lo hizo. Solo la ve el
 * propietario; el router rechaza la lectura a un token viewer.
 */
export function AuditCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const [entries, setEntries] = useState<AuditEntry[]>();
  const [error, setError] = useState(false);

  const load = useCallback(async () => {
    setError(false);
    try {
      const res = await api.audit(50);
      setEntries(res.entries ?? []);
    } catch {
      setError(true);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  return (
    <Card
      index={index}
      title={t("audit.title")}
      icon={ShieldCheck}
      help={t("audit.help")}
      collapsible
      action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retry")}</Button>}
    >
      {error ? (
        <p className="text-sm text-danger">{t("audit.ownerOnly")}</p>
      ) : entries === undefined ? (
        <SkeletonRows rows={3} />
      ) : entries.length === 0 ? (
        <p className="text-sm text-muted">{t("audit.empty")}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border">
          {entries.slice(0, 20).map((entry) => (
            <li key={`${entry.time}-${entry.path}-${entry.status}`} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0">
              <span className="w-14 shrink-0 text-xs tabular-nums text-muted">
                {new Date(entry.time * 1000).toLocaleTimeString()}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <Pill tone={entry.subject === "owner" ? "muted" : "accent"}>{entry.subject}</Pill>
                  <code className="truncate text-xs">{entry.method} {entry.path}</code>
                </div>
                {entry.ip ? <p className="pii text-xs text-muted">{entry.ip}</p> : null}
              </div>
              <Pill tone={entry.status < 400 ? "ok" : entry.status < 500 ? "warn" : "danger"}>{entry.status}</Pill>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

/**
 * Avisos por email (#963). La contrasena es de escritura unica: el router dice
 * si hay una guardada y nunca la devuelve.
 */
export function EmailSettings({ onStatus }: { onStatus?: (enabled: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const { push } = useToast();
  const [cfg, setCfg] = useState<EmailSettings>();
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const load = useCallback(async () => {
    try {
      const loaded = await api.email();
      setCfg(loaded);
      onStatus?.(loaded.enabled);
    } catch {
      setError(t("common.loadError"));
    }
  }, [t, onStatus]);

  useEffect(() => { void load(); }, [load]);

  const patch = (next: Partial<EmailSettings>) => setCfg((prev) => (prev ? { ...prev, ...next } : prev));

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!cfg) return;
    setBusy(true);
    setError(undefined);
    try {
      const saved = await api.setEmail({ ...cfg, password });
      setCfg(saved);
      onStatus?.(saved.enabled);
      setPassword("");
      push({ tone: "ok", text: t("email.saved") });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      setBusy(false);
    }
  };

  const test = async () => {
    setBusy(true);
    setError(undefined);
    // A mail server that accepts and stays silent held the button for the
    // backend's whole 60 s without saying why; stop waiting at 20 s and say
    // so (#1680).
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 20000);
    try {
      await api.testEmail(i18n.language, ctrl.signal);
      push({ tone: "ok", text: t("email.sent") });
    } catch (err) {
      setError(ctrl.signal.aborted ? t("email.testTimeout") : err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      clearTimeout(timer);
      setBusy(false);
    }
  };

  if (!cfg) return <SkeletonRows rows={3} />;

  return (
        <form onSubmit={save} className="flex flex-col gap-3">
          <p className="text-caption text-muted">{t("email.help")}</p>
          <div className="flex items-center justify-between">
            <span className="text-sm">{t("email.enabled")}</span>
            <Toggle checked={cfg.enabled} onChange={(v) => patch({ enabled: v })} label={t("email.enabled")} />
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("email.host")}>
              <Input value={cfg.host} onChange={(e) => patch({ host: e.target.value })} placeholder="smtp.example.com" />
            </Field>
            <Field label={t("email.port")}>
              <Input
                value={String(cfg.port || "")}
                onChange={(e) => patch({ port: Number(e.target.value.replace(/\D/g, "")) })}
                inputMode="numeric"
                placeholder="587"
              />
            </Field>
          </div>
          <Field label={t("email.security")}>
            <SegmentedControl
              options={[
                { value: "starttls", label: "STARTTLS" },
                { value: "tls", label: "TLS" },
                { value: "none", label: t("email.securityNone") },
              ]}
              value={(cfg.security as "starttls" | "tls" | "none") || "starttls"}
              onChange={(v) => patch({ security: v })}
              ariaLabel={t("email.security")}
            />
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("email.user")}>
              <Input value={cfg.user} onChange={(e) => patch({ user: e.target.value })} placeholder="usuario" />
            </Field>
            <Field label={t("email.password")}>
              <Input
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder={cfg.has_password ? t("email.passwordStored") : ""}
                autoComplete="new-password"
              />
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("email.from")}>
              <Input value={cfg.from} onChange={(e) => patch({ from: e.target.value })} placeholder="router@example.com" />
            </Field>
            <Field label={t("email.to")}>
              <Input value={cfg.to} onChange={(e) => patch({ to: e.target.value })} placeholder="yo@example.com" />
            </Field>
          </div>
          {error ? <p className="text-sm text-danger break-words">{error}</p> : null}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="secondary" type="button" onClick={() => void test()} disabled={busy || !cfg.host || !cfg.to}>
              {t("email.test")}
            </Button>
            <Button type="submit" disabled={busy}>{t("common.save")}</Button>
          </div>
        </form>
  );
}
