import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Crown, KeyRound, Lock, TriangleAlert } from "lucide-react";
import { api, RateLimitedError } from "../../api";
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
 *
 * Si el gestor no responde, la toma forzada pide el nombre del gestor
 * tecleado; cada miembro se toma después con su propia contraseña. Un gestor
 * que vuelve y ve su flota en otras manos queda en solo lectura hasta que su
 * owner lo pasa a miembro: nunca se degrada solo.
 */
export function FleetManagerCard({ index = 1, manager, self, canManage, nodes, supersededBy, onChanged }: {
  index?: number;
  manager?: FleetManagerRef | null;
  self?: FleetManagerRef;
  canManage: boolean;
  nodes: FleetNodeStatus[];
  supersededBy?: FleetManagerRef;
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
  const [askTakeover, setAskTakeover] = useState(false);
  const [takeoverClaim, setTakeoverClaim] = useState<FleetClaim>();
  const [typed, setTyped] = useState("");
  const [askLeave, setAskLeave] = useState(false);

  const selfName = self?.name || t("fleet.manager.thisNode");
  const target = nodes.find((n) => n.id === targetId);
  const isMember = !canManage && !supersededBy && !!manager && manager.id !== self?.id;
  // El sondeo del servidor manda; esto solo decide si se ofrece el botón.
  const managerNode = manager ? nodes.find((n) => n.id === manager.id) : undefined;
  const managerDown = isMember && !!managerNode && !managerNode.reachable;
  const managerName = manager?.name || manager?.id || "";
  const typedOk = !!manager && !!typed.trim() && [manager.id, manager.name]
    .some((v) => v && v.trim().toLowerCase() === typed.trim().toLowerCase());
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

  const startTakeover = async () => {
    setAskTakeover(false);
    setBusy(true);
    try {
      setTakeoverClaim(await api.fleetClaim(manager?.address ?? ""));
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.takeoverError"), detail: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const closeTakeover = () => { setTakeoverClaim(undefined); setTyped(""); };

  const doTakeover = async () => {
    if (!takeoverClaim) return;
    setBusy(true);
    try {
      await api.fleetTakeover(takeoverClaim.code, typed.trim());
      closeTakeover();
      push({ tone: "ok", text: t("fleet.manager.takeoverOk") });
      onChanged();
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.takeoverError"), detail: errText(e) });
    } finally {
      setBusy(false);
    }
  };

  const doLeave = async () => {
    setAskLeave(false);
    setBusy(true);
    try {
      const res = await api.fleetLeave();
      push({ tone: "ok", text: t(res.status === "member" ? "fleet.manager.leftMember" : "fleet.manager.leftDetached") });
      onChanged();
    } catch (e) {
      push({ tone: "danger", text: t("fleet.manager.leaveError"), detail: errText(e) });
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
      // The handover checks this router's root password, so it is throttled
      // like the login (#1754). "rate limited" is what the error carries and
      // it is neither a sentence nor translated.
      const detail = e instanceof RateLimitedError
        ? t("login.errorThrottled", { seconds: e.retryAfter })
        : errText(e);
      push({ tone: "danger", text: t("fleet.manager.handoverError"), detail });
    } finally {
      setBusy(false);
    }
  };

  const status = supersededBy
    ? t("fleet.manager.superseded", { name: supersededBy.name || supersededBy.id })
    : canManage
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
      action={supersededBy ? (
        <Button size="sm" variant="secondary" loading={busy} onClick={() => setAskLeave(true)}>
          {t("fleet.manager.leaveSuperseded")}
        </Button>
      ) : canManage ? (
        <Button size="sm" variant="secondary" loading={busy} onClick={() => setHandoverOpen(true)}>
          {t("fleet.manager.handover")}
        </Button>
      ) : (
        <Button size="sm" variant="secondary" loading={busy} onClick={() => setAskClaim(true)}>
          {t("fleet.manager.claim")}
        </Button>
      )}
    >
      {supersededBy ? (
        <p className="flex items-start gap-2 rounded-md bg-warn-soft px-3 py-2 text-small text-warn">
          <TriangleAlert size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
          <span>{status}</span>
        </p>
      ) : (
        <p className="text-small text-muted">{status}</p>
      )}

      {managerDown && (
        <div className="mt-3 rounded-md bg-danger-soft px-3 py-2">
          <p className="text-caption text-danger">{t("fleet.manager.unreachable", { name: managerName })}</p>
          <Button size="sm" variant="danger" className="mt-2" loading={busy} onClick={() => setAskTakeover(true)}>
            {t("fleet.manager.takeover")}
          </Button>
        </div>
      )}

      {isMember && (
        <div className="mt-3 flex justify-end">
          <Button size="sm" variant="ghost" loading={busy} onClick={() => setAskLeave(true)}>
            {t("fleet.manager.leave")}
          </Button>
        </div>
      )}

      <ConfirmDialog
        open={askTakeover}
        onClose={() => setAskTakeover(false)}
        onConfirm={startTakeover}
        title={t("fleet.manager.takeoverAskTitle", { from: managerName })}
        consequence={t("fleet.manager.takeoverAskConsequence", { from: managerName, to: selfName })}
        confirmLabel={t("fleet.manager.takeoverAskConfirm")}
        busy={busy}
      />

      <Modal
        open={!!takeoverClaim}
        onClose={closeTakeover}
        title={t("fleet.manager.takeoverTitle")}
        footer={
          <>
            <Button variant="ghost" onClick={closeTakeover}>{t("common.cancel")}</Button>
            <Button variant="danger" loading={busy} disabled={!typedOk} onClick={doTakeover}>
              {t("fleet.manager.takeoverConfirm")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-small text-muted">
            {t("fleet.manager.takeoverAskConsequence", { from: managerName, to: selfName })}
          </p>
          <Field
            label={t("fleet.manager.takeoverTypeLabel", { name: managerName })}
            hint={t("fleet.manager.takeoverTypeHint")}
            inputProps={{
              value: typed,
              onChange: (e) => setTyped(e.target.value),
              autoComplete: "off",
              spellCheck: false,
            }}
          />
        </div>
      </Modal>

      <ConfirmDialog
        open={askLeave}
        onClose={() => setAskLeave(false)}
        onConfirm={doLeave}
        title={supersededBy
          ? t("fleet.manager.leaveSupersededTitle", { name: selfName })
          : t("fleet.manager.leaveTitle", { name: selfName })}
        consequence={supersededBy
          ? t("fleet.manager.leaveSupersededConsequence", { name: selfName, manager: supersededBy.name || supersededBy.id })
          : t("fleet.manager.leaveConsequence", { name: selfName })}
        confirmLabel={supersededBy ? t("fleet.manager.leaveSuperseded") : t("fleet.manager.leaveConfirm")}
        busy={busy}
      />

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
