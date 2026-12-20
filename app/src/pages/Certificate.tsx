import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Download, FileLock2, ShieldCheck, Upload } from "lucide-react";
import { api } from "../api";
import type { AcmeProbe, TLSCertsProbe, TLSCertInfo } from "../types";
import { Banner, Button, Card, Field, HelpTip, Input, Pill, SegmentedControl, SkeletonRows, Toggle, useToast } from "../components/ui";

/** Certificado del panel (#1104). Dice qué par se sirve de verdad, si un
 *  navegador lo abre sin aviso, y acepta uno emitido fuera tras validarlo:
 *  cadena, clave y fechas, antes de pisar el que funciona. */
export function CertificatePage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<TLSCertsProbe>();
  const [certPEM, setCertPEM] = useState("");
  const [keyPEM, setKeyPEM] = useState("");
  const [busy, setBusy] = useState(false);
  const [acme, setAcme] = useState<AcmeProbe>();
  const [domain, setDomain] = useState("");
  const [email, setEmail] = useState("");
  const [staging, setStaging] = useState(false);
  const [method, setMethod] = useState<"webroot" | "dns">("webroot");
  const [dnsProvider, setDnsProvider] = useState("dns_cloudflare");
  const [credentials, setCredentials] = useState("");
  // pending is the domain being issued: while set, the page polls the acme
  // state and adopts the pair the moment the package writes it.
  const [pending, setPending] = useState<string>();
  const [pendingStarted, setPendingStarted] = useState(0);

  const load = useCallback(() => {
    api.tls().then(setProbe).catch(() => setProbe(undefined));
    api.acme().then(setAcme).catch(() => setAcme(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const doImport = async () => {
    setBusy(true);
    try {
      const res = await api.importTLS(certPEM, keyPEM);
      if (res.error) push({ tone: "danger", text: res.error });
      else {
        push({ tone: "ok", text: t("certificate.imported") });
        setCertPEM("");
        setKeyPEM("");
      }
      load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  // Poll while an issuance is in flight: the acme package runs it in the
  // background, so the only way to know is to look. Adopting is a separate
  // POST (a GET never changes what is served) and happens once.
  useEffect(() => {
    if (!pending) return;
    let stopped = false;
    const tick = async () => {
      if (stopped) return;
      if (Date.now() - pendingStarted > 3 * 60 * 1000) {
        setPending(undefined);
        push({ tone: "danger", text: t("certificate.acmeTimeout") });
        return;
      }
      try {
        const state = await api.acme();
        if (stopped) return;
        setAcme(state);
        const issued = state.certificates?.find((c) => c.domains?.[0] === pending && c.present);
        if (issued && !issued.panel_uses) {
          const res = await api.acmeAdopt(pending);
          if (res.error) push({ tone: "danger", text: res.error });
          else {
            push({ tone: "ok", text: t("certificate.acmeIssued") });
            setPending(undefined);
            load();
          }
        } else if (issued?.panel_uses) {
          setPending(undefined);
        }
      } catch {
        /* keep polling: a transient error is not the issuance failing */
      }
    };
    const id = setInterval(() => void tick(), 4000);
    void tick();
    return () => { stopped = true; clearInterval(id); };
  }, [pending, pendingStarted, push, t, load]);

  const doIssue = async () => {
    const name = domain.trim().toLowerCase();
    setBusy(true);
    try {
      const res = await api.acmeIssue({
        domain: name,
        email: email.trim(),
        staging,
        method,
        dns_provider: method === "dns" ? dnsProvider.trim() : undefined,
        credentials:
          method === "dns"
            ? credentials.split("\n").map((l) => l.trim()).filter(Boolean)
            : undefined,
      });
      if (res.error) {
        push({ tone: "danger", text: res.error });
        return;
      }
      setPending(name);
      setPendingStarted(Date.now());
      push({ tone: "info", text: t("certificate.acmeStarted") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const doRenew = async () => {
    setBusy(true);
    try {
      const res = await api.acmeRenew();
      if (res.error) push({ tone: "danger", text: res.error });
      else {
        push({ tone: "info", text: t("certificate.acmeRenewStarted") });
        setPending(undefined);
        load();
      }
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const doExport = async () => {
    try {
      const res = await api.exportTLS();
      if (!res.cert || !res.key) {
        push({ tone: "danger", text: t("certificate.exportFailed") });
        return;
      }
      download("netgrip-cert.pem", res.cert);
      download("netgrip-key.pem", res.key);
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    }
  };

  if (!probe) return <Card title={t("certificate.title")} icon={FileLock2}><SkeletonRows rows={4} /></Card>;

  return (
    <div className="flex flex-col gap-4">
      <Card title={t("certificate.title")} icon={FileLock2} iconTone="accent" help="certificate">
        <CertSummary info={probe.active} />
        <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-border/60 pt-4">
          <Button variant="secondary" onClick={() => void doExport()}>
            <Download size={16} /> {t("certificate.export")}
          </Button>
          <span className="text-small text-muted">{t("certificate.exportHint")}</span>
        </div>
      </Card>

      <Card title={t("certificate.importTitle")} icon={Upload} iconTone="muted">
        <p className="text-small text-muted">{t("certificate.importHint")}</p>
        <div className="mt-3 grid grid-cols-1 gap-3">
          <Field label={t("certificate.certPem")}>
            <textarea
              className="h-32 w-full rounded-md border border-border bg-background p-2 font-mono text-xs"
              spellCheck={false}
              value={certPEM}
              onChange={(e) => setCertPEM(e.target.value)}
              placeholder="-----BEGIN CERTIFICATE-----"
            />
          </Field>
          <Field label={t("certificate.keyPem")}>
            <textarea
              className="h-32 w-full rounded-md border border-border bg-background p-2 font-mono text-xs"
              spellCheck={false}
              value={keyPEM}
              onChange={(e) => setKeyPEM(e.target.value)}
              placeholder="-----BEGIN PRIVATE KEY-----"
            />
          </Field>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button disabled={busy || !certPEM.trim() || !keyPEM.trim()} loading={busy} onClick={() => void doImport()}>
            <ShieldCheck size={16} /> {t("certificate.import")}
          </Button>
          <span className="text-small text-muted">{t("certificate.importNote")}</span>
        </div>
      </Card>

      <Card title={t("certificate.acmeTitle")} icon={ShieldCheck} iconTone="muted">
        {!acme?.installed ? (
          <Banner tone="info">{t("certificate.acmeMissing")}</Banner>
        ) : (
          <div className="flex flex-col gap-4">
            {(acme.certificates?.length ?? 0) > 0 && (
              <ul className="divide-y divide-border/60">
                {acme.certificates.map((c) => (
                  <li key={c.section} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                    <span className="font-mono">{c.domains.join(", ")}</span>
                    {c.present ? (
                      <Pill tone={(c.days_left ?? 0) < 14 ? "warn" : "ok"}>
                        {t("certificate.daysLeft", { days: c.days_left ?? 0 })}
                      </Pill>
                    ) : (
                      <Pill tone="muted">{t("certificate.acmeNotIssued")}</Pill>
                    )}
                    {c.present && !c.trusted && <Pill tone="warn">{t("certificate.untrusted")}</Pill>}
                    {c.staging && <Pill tone="muted">staging</Pill>}
                    {c.panel_uses && <Pill tone="ok">{t("certificate.acmeInUse")}</Pill>}
                  </li>
                ))}
              </ul>
            )}
            {(acme.certificates?.length ?? 0) > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  disabled={busy || pending !== undefined}
                  loading={busy}
                  onClick={() => void doRenew()}
                >
                  {t("certificate.acmeRenew")}
                </Button>
                <span className="text-small text-muted">{t("certificate.acmeRenewHint")}</span>
              </div>
            )}
            <form
              className="grid grid-cols-1 gap-3 border-t border-border/60 pt-4 md:grid-cols-3"
              onSubmit={(e) => { e.preventDefault(); void doIssue(); }}
            >
              <Field label={t("certificate.acmeDomain")}>
                <Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="panel.example.org" />
              </Field>
              <Field label={t("certificate.acmeEmail")}>
                <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder={acme.email ?? "you@example.org"} />
              </Field>
              <div className="flex items-end gap-3">
                <label className="flex items-center gap-2 text-small text-muted">
                  <Toggle checked={staging} onChange={setStaging} label={t("certificate.acmeStaging")} />
                  {t("certificate.acmeStaging")}
                </label>
                <Button type="submit" disabled={busy || !domain.trim() || pending !== undefined} loading={busy}>
                  {pending ? t("certificate.acmeWorking") : t("certificate.acmeIssue")}
                </Button>
              </div>
              <div className="md:col-span-3">
                <SegmentedControl
                  value={method}
                  onChange={(v) => setMethod(v as "webroot" | "dns")}
                  options={[
                    { value: "webroot", label: t("certificate.acmeMethodWebroot") },
                    { value: "dns", label: t("certificate.acmeMethodDns") },
                  ]}
                />
              </div>
              {method === "dns" && (
                <>
                  <Field label={t("certificate.acmeProvider")}>
                    <Input value={dnsProvider} onChange={(e) => setDnsProvider(e.target.value)} placeholder="dns_cloudflare" />
                  </Field>
                  <div className="md:col-span-2">
                    <Field label={t("certificate.acmeCredentials")}>
                      <textarea
                        className="h-24 w-full rounded-md border border-border bg-background p-2 font-mono text-xs"
                        spellCheck={false}
                        value={credentials}
                        onChange={(e) => setCredentials(e.target.value)}
                        placeholder={'CF_Token="..."'}
                      />
                    </Field>
                  </div>
                </>
              )}
            </form>
            {/* Lo que cambia para quien usa el panel (la URL pasa a ser el
                nombre) se queda a la vista; el detalle de cada reto está en
                la ayuda (#1335). */}
            <p className="flex items-center gap-1 text-small text-muted">
              {t("certificate.acmeHint")}
              <HelpTip title={t("help.acme.title")} body={t("help.acme.body")} />
            </p>
            {(acme.log?.length ?? 0) > 0 && (
              <details className="mt-1">
                <summary className="cursor-pointer text-small text-muted">{t("certificate.acmeLogTitle")}</summary>
                <pre className="mt-2 max-h-48 overflow-auto rounded-md border border-border bg-background p-2 text-xs">
                  {acme.log!.join("\n")}
                </pre>
              </details>
            )}
          </div>
        )}
      </Card>
    </div>
  );
}

function download(name: string, text: string) {
  const blob = new Blob([text], { type: "application/x-pem-file" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

function CertSummary({ info }: { info: TLSCertInfo }) {
  const { t } = useTranslation();
  if (!info.present) {
    return <p className="text-small text-muted">{t("certificate.none")}</p>;
  }
  const daysLeft = info.days_left ?? 0;
  const tone = daysLeft <= 0 ? "danger" : daysLeft < 14 ? "warn" : "ok";
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Pill tone={info.trusted ? "ok" : "warn"}>
          {info.trusted ? t("certificate.trusted") : t("certificate.untrusted")}
        </Pill>
        {info.self_signed && <Pill tone="muted">{t("certificate.selfSigned")}</Pill>}
        <Pill tone={tone}>{t("certificate.daysLeft", { days: daysLeft })}</Pill>
        <span className="text-small text-muted">{t(`certificate.source_${info.source}`, { defaultValue: info.source })}</span>
      </div>
      {!info.trusted && info.trust_error && (
        <p className="text-small text-muted">{t("certificate.whyUntrusted", { reason: info.trust_error })}</p>
      )}
      <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-small sm:grid-cols-2">
        <Row label={t("certificate.subject")} value={info.subject ?? "-"} mono />
        <Row label={t("certificate.issuer")} value={info.issuer ?? "-"} mono />
        <Row label={t("certificate.names")} value={[...(info.dns_names ?? []), ...(info.ips ?? [])].join(", ") || "-"} mono />
        <Row label={t("certificate.validUntil")} value={info.not_after ? new Date(info.not_after * 1000).toLocaleString() : "-"} />
        <Row label={t("certificate.pathLabel")} value={info.path ?? "-"} mono />
        <Row label={t("certificate.fingerprint")} value={info.fingerprint ?? "-"} mono />
      </dl>
      {info.error && <Banner tone="danger">{info.error}</Banner>}
    </div>
  );
}

function Row({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex flex-col">
      <dt className="text-muted">{label}</dt>
      <dd className={mono ? "break-all font-mono text-xs" : ""}>{value}</dd>
    </div>
  );
}
