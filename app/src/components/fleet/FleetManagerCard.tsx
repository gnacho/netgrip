import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Crown, KeyRound, Lock } from "lucide-react";
import { api } from "../../api";
import type { FleetClaim, FleetManagerRef, FleetNodeStatus } from "../../types";
import { AdvancedDisclosure, Button, Card, ConfirmDialog, Field, Modal, Select, useToast } from "../ui";

/** Texto de error de una llamada, para el detalle del toast. */
function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/**
 * Gestor de la flota (#1494): quién gestiona, hacerse gestor desde otro nodo
 * y ceder la gestión desde el gestor. El traspaso pide confirmación en los
 * dos equipos: el nuevo genera un código y el actual lo introduce.
 */
export function FleetManagerCard({ index = 1, manager, self, canManage, nodes, onChanged }: {
  index?: number;
  manager?: FleetManagerRef | null;
  self?: FleetManagerRef;
  canManage: boolean;
  nodes: FleetNodeStatus[];
  onChanged: () => void;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [askClaim, setAskClaim] = useState(false);
  const [claim, setClaim] = useState<FleetClaim>();
  const [busy, setBusy] = useState(false);
  const [handoverOpen, setHandoverOpen] = useState(false);
  const [targetId, setTargetId] = useState("");
  const [address, setAddress] = useState("");
  const [code, setCode] = useState("");
  const [selfPassword, setSelfPassword] = useState("");
  const [askHandover, setAskHandover] = useState(false);

  const selfName = self?.name || t("fleet.manager.thisNode");
  const target = nodes.find((n) => n.id === targetId);
  const targetName = target?.name || address.trim();

  const doClaim = async () => {
    setAskClaim(false);
    setBusy(true);
    try {
      setClaim(await api.fleetClaim(manager?.address ?? ""));
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.claimError"), detail: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const doConfirm = async () => {
    if (!claim) return;
    setBusy(true);
    try {
      await api.fleetClaimConfirm(claim.code);
      setClaim(undefined);
      push({ tone: "ok", text: t("fleet.manager.nowManager") });
      onChanged();
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.claimError"), detail: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const closeHandover = () => {
    setHandoverOpen(false);
    setTargetId(""); setAddress(""); setCode(""); setSelfPassword("");
  };

  const doHandover = async () => {
    setAskHandover(false);
    setBusy(true);
    try {
      const res = await api.fleetHandover({
        to_address: address.trim(),
        to_id: targetId || undefined,
        code: code.trim(),
        self_password: selfPassword || undefined,
      });
      closeHandover();
      push({ tone: "ok", text: t("fleet.manager.handedOver", { name: res.manager.name || targetName }) });
      onChanged();
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.handoverError"), detail: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const status = canManage
    ? t("fleet.manager.isSelf")
    : manager
      ? t("fleet.manager.isOther", { name: manager.name, address: manager.address })
      : t("fleet.manager.none");

  return (
    <Card
      index={index}
      icon={Crown}
      iconTone="accent"
      title={t("fleet.manager.title")}
      action={canManage ? (
        <Button size="sm" variant="secondary" loading={busy} onClick={() => setHandoverOpen(true)}>
          {t("fleet.manager.handover")}
        </Button>
      ) : (
        <Button size="sm" variant="secondary" loading={busy} onClick={() => setAskClaim(true)}>
          {t("fleet.manager.claim")}
        </Button>
      )}
    >
      <p className="text-small text-muted">{status}</p>

      <ConfirmDialog
        open={askClaim}
        onClose={() => setAskClaim(false)}
        onConfirm={doClaim}
        title={t("fleet.manager.claimTitle", { name: selfName })}
        consequence={manager
          ? t("fleet.manager.claimConsequence", { from: manager.name, to: selfName })
          : t("fleet.manager.claimFreshConsequence", { name: selfName })}
        confirmLabel={t("fleet.manager.claimConfirm")}
      />

      <Modal
        open={!!claim}
        onClose={() => setClaim(undefined)}
        title={t("fleet.manager.codeTitle")}
        footer={
          <>
            <Button variant="ghost" onClick={() => setClaim(undefined)}>{t("common.close")}</Button>
            {claim && !claim.from_address && (
              <Button loading={busy} onClick={doConfirm}>{t("fleet.manager.confirmFresh")}</Button>
            )}
          </>
        }
      >
        {claim && (
          <div className="flex flex-col gap-3">
            <p className="select-all break-all rounded-md border border-border bg-surface-2 px-3 py-2 text-center font-mono text-body">
              {claim.code}
            </p>
            <p className="text-small text-muted">
              {claim.from_address
                ? t("fleet.manager.codeHandoverSteps", {
                  manager: manager?.name || claim.from_address,
                  address: self?.address || "",
                })
                : t("fleet.manager.codeFreshSteps")}
            </p>
            <p className="text-caption text-muted">{t("fleet.manager.codeExpires", { minutes: Math.round(claim.expires_in / 60) })}</p>
          </div>
        )}
      </Modal>

      <Modal
        open={handoverOpen}
        onClose={closeHandover}
        title={t("fleet.manager.handoverTitle")}
        footer={
          <>
            <Button variant="ghost" onClick={closeHandover}>{t("common.cancel")}</Button>
            <Button
              loading={busy}
              disabled={!address.trim() || !code.trim()}
              onClick={() => setAskHandover(true)}
            >
              {t("fleet.manager.handoverNext")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-small text-muted">{t("fleet.manager.handoverIntro")}</p>
          {nodes.length > 0 && (
            <Field label={t("fleet.manager.targetLabel")}>
              <Select
                className="w-full"
                value={targetId}
                onChange={(e) => {
                  setTargetId(e.target.value);
                  const node = nodes.find((n) => n.id === e.target.value);
                  if (node) setAddress(node.address);
                }}
              >
                <option value="">{t("fleet.manager.targetOther")}</option>
                {nodes.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}
              </Select>
            </Field>
          )}
          <Field
            label={t("fleet.addressLabel")}
            mono
            inputProps={{
              value: address,
              onChange: (e) => setAddress(e.target.value),
              placeholder: "192.168.1.2:8090",
            }}
          />
          <Field
            label={t("fleet.manager.codeLabel")}
            hint={t("fleet.manager.codeHint")}
            mono
            icon={KeyRound}
            inputProps={{
              value: code,
              onChange: (e) => setCode(e.target.value),
              autoComplete: "off",
              spellCheck: false,
            }}
          />
          <AdvancedDisclosure label={t("common.advanced")}>
            <div className="pt-1">
              <Field
                label={t("fleet.manager.selfPasswordLabel")}
                hint={t("fleet.manager.selfPasswordHint")}
                icon={Lock}
                inputProps={{
                  type: "password",
                  value: selfPassword,
                  onChange: (e) => setSelfPassword(e.target.value),
                  autoComplete: "current-password",
                }}
              />
            </div>
          </AdvancedDisclosure>
        </div>
      </Modal>

      <ConfirmDialog
        open={askHandover}
        onClose={() => setAskHandover(false)}
        onConfirm={doHandover}
        title={t("fleet.manager.handoverConfirmTitle", { to: targetName })}
        consequence={t("fleet.manager.handoverConsequence", { from: selfName, to: targetName })}
        confirmLabel={t("fleet.manager.handoverConfirm")}
        busy={busy}
      />
    </Card>
  );
}
