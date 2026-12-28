import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import QRCode from "qrcode";
import { Copy, Smartphone, Trash2 } from "lucide-react";
import { api } from "../../api";
import type { PairLink, TokenInfo } from "../../types";
import { Button, Card, ConfirmDialog, Field, IconTile, Input, Modal, Pill, SegmentedControl, SkeletonRows, useToast } from "../ui";

/**
 * Moviles emparejados (#958). El panel ya sabia emitir tokens por API y por
 * CLI; esta tarjeta los enseña, crea uno y revoca.
 *
 * El enlace de emparejamiento lleva el token dentro: se muestra UNA vez, no se
 * puede volver a leer del router, y el QR es tan secreto como el enlace.
 */
export function PhonesCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [tokens, setTokens] = useState<TokenInfo[]>();
  const [loadError, setLoadError] = useState(false);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [role, setRole] = useState<"viewer" | "owner">("viewer");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<PairLink>();
  const [qr, setQr] = useState<string>();
  const [toRevoke, setToRevoke] = useState<TokenInfo>();
  const [revoking, setRevoking] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.tokens();
      setTokens(res.tokens ?? []);
      setLoadError(false);
    } catch {
      setLoadError(true);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  useEffect(() => {
    let cancelled = false;
    if (!created?.link) { setQr(undefined); return; }
    void QRCode.toDataURL(created.link, { width: 440, margin: 1, errorCorrectionLevel: "M" })
      .then((data) => { if (!cancelled) setQr(data); })
      .catch(() => { if (!cancelled) setQr(undefined); });
    return () => { cancelled = true; };
  }, [created?.link]);

  const close = () => {
    if (busy) return;
    setOpen(false);
    setName("");
    setRole("viewer");
    setError(undefined);
    setCreated(undefined);
    setQr(undefined);
  };

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    const clean = name.trim();
    if (!clean) { setError(t("phones.nameRequired")); return; }
    setBusy(true);
    setError(undefined);
    try {
      const link = await api.pairDevice(clean, role);
      setCreated(link);
      void load();
      push({ tone: "ok", text: t("phones.createdToast", { name: clean }) });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.loadError"));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async () => {
    if (!toRevoke) return;
    setRevoking(true);
    try {
      await api.deleteToken(toRevoke.name);
      push({ tone: "ok", text: t("phones.revokedToast", { name: toRevoke.name }) });
      setToRevoke(undefined);
      void load();
    } catch (err) {
      push({ tone: "danger", text: t("common.loadError"), detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setRevoking(false);
    }
  };

  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      push({ tone: "ok", text: t("phones.copied") });
    } catch {
      push({ tone: "danger", text: t("phones.copyFailed") });
    }
  };

  const personal = tokens?.filter((tok) => !tok.fleet) ?? [];
  const fleet = tokens?.filter((tok) => tok.fleet) ?? [];
  const count = personal.length;
  const tokenRow = (tok: TokenInfo) => (
    <li key={tok.name} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-sm font-medium">{tok.name}</span>
          <Pill tone={tok.role === "owner" ? "warn" : "muted"}>
            {tok.role === "owner" ? t("phones.roleOwner") : t("phones.roleViewer")}
          </Pill>
        </div>
        <p className="text-xs text-muted">
          {t("phones.createdOn", { date: new Date(tok.created * 1000).toLocaleDateString() })}
        </p>
      </div>
      <Button
        variant="ghost"
        size="sm"
        aria-label={t("phones.revoke", { name: tok.name })}
        onClick={() => setToRevoke(tok)}
      >
        <Trash2 size={16} />
      </Button>
    </li>
  );

  return (
    <>
      <Card
        index={index}
        title={t("phones.title")}
        icon={Smartphone}
        status={tokens ? <Pill tone={count > 0 ? "accent" : "muted"}>{t("phones.count", { count })}</Pill> : undefined}
        help="phones"
        action={
          <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>
            {t("phones.add")}
          </Button>
        }
      >
        <p className="mb-3 text-small text-muted">
          {t("phones.intro")}{" "}
          <a
            href="https://netgrip.cloudless.club/#android"
            target="_blank"
            rel="noreferrer"
            className="text-accent hover:text-accent-hover underline ring-focus"
          >
            {t("phones.webLink")}
          </a>
        </p>
        {loadError ? (
          <p className="text-sm text-danger">{t("common.loadError")}</p>
        ) : tokens === undefined ? (
          <SkeletonRows rows={2} />
        ) : tokens.length === 0 ? (
          <p className="text-sm text-muted">{t("phones.empty")}</p>
        ) : (
          <div className="flex flex-col gap-4">
            {count > 0 ? (
              <ul className="flex flex-col divide-y divide-border">{personal.map(tokenRow)}</ul>
            ) : (
              <p className="text-sm text-muted">{t("phones.empty")}</p>
            )}
            {fleet.length > 0 ? (
              <div>
                <p className="mb-1 text-sm font-medium">{t("phones.fleetTitle")}</p>
                <p className="mb-2 text-xs text-muted">{t("phones.fleetIntro")}</p>
                <ul className="flex flex-col divide-y divide-border">{fleet.map(tokenRow)}</ul>
              </div>
            ) : null}
          </div>
        )}
      </Card>

      <Modal open={open} onClose={close}>
        {created ? (
          <div className="flex flex-col gap-3">
            <div className="flex items-start gap-3">
              <IconTile icon={Smartphone} tone="accent" />
              <div className="min-w-0">
                <h2 className="text-base font-semibold">{t("phones.linkTitle", { name: created.name })}</h2>
                <p className="text-sm text-muted">{t("phones.linkOnce")}</p>
              </div>
            </div>
            {qr ? (
              <img src={qr} alt={t("phones.qrAlt")} className="mx-auto rounded-md border border-border bg-white p-2" width={220} height={220} />
            ) : null}
            <code className="block break-all rounded-md border border-border bg-surface-2 p-2 text-xs">{created.link}</code>
            {created.external_url ? (
              <p className="text-xs text-muted">
                {t("phones.externalHint")}{" "}
                <code className="break-all">{created.external_url}</code>
              </p>
            ) : null}
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" size="sm" onClick={() => void copy(created.link)}>
                <Copy size={15} /> {t("phones.copyLink")}
              </Button>
              <Button size="sm" onClick={close}>{t("common.close")}</Button>
            </div>
            <p className="text-xs text-muted">{t("phones.roleHint", { role: created.role === "owner" ? t("phones.roleOwner") : t("phones.roleViewer") })}</p>
          </div>
        ) : (
          <form onSubmit={create} className="flex flex-col gap-3">
            <div className="flex items-start gap-3">
              <IconTile icon={Smartphone} tone="accent" />
              <div className="min-w-0">
                <h2 className="text-base font-semibold">{t("phones.add")}</h2>
                <p className="text-sm text-muted">{t("phones.addHint")}</p>
                <a
                  href="https://github.com/gnacho/netgrip-mobile/releases/latest"
                  target="_blank"
                  rel="noreferrer"
                  className="mt-1 inline-block text-sm text-accent hover:text-accent-hover"
                >
                  {t("phones.addDownload")}
                </a>
              </div>
            </div>
            <Field label={t("phones.name")}>
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("phones.namePlaceholder")}
                maxLength={40}
                autoFocus
              />
            </Field>
            <Field label={t("phones.role")}>
              <SegmentedControl
                options={[
                  { value: "viewer", label: t("phones.roleViewer") },
                  { value: "owner", label: t("phones.roleOwner") },
                ]}
                value={role}
                onChange={(v) => setRole(v)}
                ariaLabel={t("phones.role")}
              />
            </Field>
            <p className="text-xs text-muted">
              {role === "owner" ? t("phones.roleOwnerHint") : t("phones.roleViewerHint")}
            </p>
            {error ? <p className="text-sm text-danger">{error}</p> : null}
            <div className="flex justify-end gap-2">
              <Button variant="secondary" type="button" onClick={close}>{t("common.cancel")}</Button>
              <Button type="submit" disabled={busy}>{t("phones.create")}</Button>
            </div>
          </form>
        )}
      </Modal>

      <ConfirmDialog
        open={toRevoke !== undefined}
        onClose={() => setToRevoke(undefined)}
        onConfirm={() => void revoke()}
        title={t("phones.revokeTitle", { name: toRevoke?.name ?? "" })}
        consequence={toRevoke?.fleet ? t("phones.fleetRevokeConsequence") : t("phones.revokeConsequence")}
        confirmLabel={t("phones.revokeConfirm")}
        busy={revoking}
      />
    </>
  );
}
