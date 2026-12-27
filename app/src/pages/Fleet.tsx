import { useCallback, useEffect, useState, type CSSProperties } from "react";
import { useTranslation } from "react-i18next";
import { CloudOff, Download, ExternalLink, KeyRound, Lock, Network, Plus, RefreshCw, Router, Server, Trash2, Wifi } from "lucide-react";
import { api } from "../api";
import type { FleetNodeStatus, DiscoveredFleetPeer, FleetManagerRef } from "../types";
import {
  AdvancedDisclosure, Button, Card, ConfirmDialog, EmptyState, Field,
  IconTile, Modal, Pill, Skeleton, Toggle, useToast,
} from "../components/ui";
import { IlluFleet } from "../components/ui/illustrations";
import { UsteerCard } from "../components/fleet/UsteerCard";
import { fleetProblemKey } from "../lib/fleetProblem";
import { bareVersion, pendingUpdates, runFleetUpdateBatch, type FleetBatchRow, type FleetBatchState } from "../lib/fleetBatch";
import { FleetActions } from "../components/fleet/FleetActions";
import { FleetWifiCard } from "../components/fleet/FleetWifiCard";
import { FleetDriftCard } from "../components/fleet/FleetDriftCard";
import { FleetManagerCard } from "../components/fleet/FleetManagerCard";

/** Enlace sutil a NetPulse (fleet.md §5). Repo de la app hermana. */
const NETPULSE_URL = "https://github.com/gnacho/netpulse";

/** Rol/tipo deducido del nombre (fleet.md §2: "Punto de acceso", "Switch"). */
function roleKey(name: string): "roleAp" | "roleSwitch" | "roleDevice" {
  const n = name.toLowerCase();
  if (/(^|[-_])(ap|wap)([-_.]|$)|wifi|punto/.test(n)) return "roleAp";
  if (/switch|(^|[-_])sw([-_]|$)/.test(n)) return "roleSwitch";
  return "roleDevice";
}

/** Icono lucide por clase de equipo (design-rev2 §5): AP → Wifi, switch →
 *  Network, resto → Router. Siempre en IconTile tone teal (red). */
function roleIcon(name: string) {
  const role = roleKey(name);
  return role === "roleAp" ? Wifi : role === "roleSwitch" ? Network : Router;
}

/** address puede venir con o sin esquema; el panel vive en http(s)://address. */
function panelUrl(address: string): string {
  return /^https?:\/\//i.test(address) ? address : `http://${address}`;
}

/** Una comprobación no trae los datos de gestión (#1494): se conservan. */
function keepFlags(status: FleetNodeStatus, prev?: FleetNodeStatus): FleetNodeStatus {
  return prev ? { ...status, manager: prev.manager, needs_password: prev.needs_password } : status;
}

function mergeChecked(list: FleetNodeStatus[], prev?: FleetNodeStatus[]): FleetNodeStatus[] {
  return list.map((s) => keepFlags(s, prev?.find((n) => n.id === s.id)));
}

/** ID interno por defecto a partir del nombre (slug sin espacios). */
function slugify(name: string): string {
  return name.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
}

export function FleetPage() {
  const { t } = useTranslation();
  const toast = useToast();
  const [nodes, setNodes] = useState<FleetNodeStatus[]>();
  const [canManage, setCanManage] = useState(true);
  const [managedBy, setManagedBy] = useState("");
  const [manager, setManager] = useState<FleetManagerRef | null>();
  const [self, setSelf] = useState<FleetManagerRef>();
  const [supersededBy, setSupersededBy] = useState<FleetManagerRef>();
  const [discovered, setDiscovered] = useState<DiscoveredFleetPeer[]>();
  const [discoveryEnabled, setDiscoveryEnabled] = useState<boolean>(true);
  const [nodesError, setNodesError] = useState(false);
  const [discoveredError, setDiscoveredError] = useState(false);
  const [showAdd, setShowAdd] = useState(false);
  const [checkingAll, setCheckingAll] = useState(false);
  const [toRemove, setToRemove] = useState<FleetNodeStatus>();
  const [toUpdate, setToUpdate] = useState<FleetNodeStatus>();
  // Lote de actualización (#1477): la confirmación, las filas de progreso y,
  // al acabar, la versión que espera este router si tiene una pendiente.
  const [askBatch, setAskBatch] = useState<FleetNodeStatus[]>();
  const [batch, setBatch] = useState<FleetBatchRow[]>();
  const [batchRunning, setBatchRunning] = useState(false);
  const [gatewayLatest, setGatewayLatest] = useState("");
  const [toAdopt, setToAdopt] = useState<DiscoveredFleetPeer>();
  const [dialogBusy, setDialogBusy] = useState(false);
  const [discoveryLoading, setDiscoveryLoading] = useState(false);
  const [discoveryConfigLoaded, setDiscoveryConfigLoaded] = useState(false);

  const loadNodes = useCallback(async () => {
    setNodesError(false);
    try {
      const data = await api.fleet();
      setNodes(data.nodes ?? []);
      setCanManage(data.can_manage !== false);
      setManagedBy(data.managed_by ?? "");
      setManager(data.manager);
      setSelf(data.self);
      setSupersededBy(data.superseded_by);
      return data.nodes ?? [];
    } catch {
      setNodesError(true);
      return undefined;
    }
  }, []);

  const loadDiscovered = useCallback(async () => {
    setDiscoveredError(false);
    try {
      const data = await api.discoveredFleet();
      setDiscovered(data.peers ?? []);
    } catch {
      setDiscoveredError(true);
    }
  }, []);

  const loadDiscoveryConfig = useCallback(async () => {
    try {
      const cfg = await api.fleetDiscoveryConfig();
      setDiscoveryEnabled(cfg.enabled);
    } catch {
      // Si el endpoint no existe (version anterior del backend), mantener
      // el valor por defecto activado y marcar que no se pudo cargar config.
      setDiscoveryEnabled(true);
    } finally {
      setDiscoveryConfigLoaded(true);
    }
  }, []);

  // Tras reiniciar el panel la caché de estado viene vacía: sin esto la
  // flota entera decía "Sin respuesta" hasta pulsar Comprobar todos (#760).
  const load = useCallback(async () => {
    const [list] = await Promise.all([loadNodes(), loadDiscovered(), loadDiscoveryConfig()]);
    const neverChecked = list && list.length > 0 && list.every((n) => !n.reachable && !n.error && !n.current_version);
    if (neverChecked) {
      setCheckingAll(true);
      try {
        const data = await api.checkAllFleet();
        setNodes((prev) => mergeChecked(data.nodes ?? [], prev));
      } catch {
        /* se queda el estado vacío y el botón permite reintentar */
      } finally {
        setCheckingAll(false);
      }
    }
  }, [loadNodes, loadDiscovered, loadDiscoveryConfig]);

  useEffect(() => { void load(); }, [load]);

  const checkAll = async () => {
    setCheckingAll(true);
    try {
      const data = await api.checkAllFleet();
      setNodes((prev) => mergeChecked(data.nodes ?? [], prev));
    } catch {
      // el próximo "Comprobar todos" lo reintenta
    } finally {
      setCheckingAll(false);
    }
  };

  const checkedOne = (status: FleetNodeStatus) => {
    setNodes((prev) => prev?.map((n) => (n.id === status.id ? keepFlags(status, n) : n)));
  };

  const doRemove = async () => {
    if (!toRemove) return;
    setDialogBusy(true);
    try {
      await api.deleteFleetNode(toRemove.id);
      setNodes((prev) => prev?.filter((n) => n.id !== toRemove.id));
      toast.push({ tone: "ok", text: t("fleet.removedOk", { name: toRemove.name }) });
      setToRemove(undefined);
    } catch (e) {
      toast.push({ tone: "danger", text: t("common.loadError"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setDialogBusy(false);
    }
  };

  // Un nodo o varios van por el mismo camino: "hecho" es verlo volver con la
  // versión nueva, no que acepte la petición (#1477).
  const startBatch = async (list: FleetNodeStatus[]) => {
    setToUpdate(undefined);
    setAskBatch(undefined);
    setGatewayLatest("");
    setBatchRunning(true);
    try {
      const rows = await runFleetUpdateBatch(list, {
        trigger: (id) => api.updateFleetNode(id),
        check: async (id) => {
          const status = await api.checkFleetNode(id);
          checkedOne(status);
          return status;
        },
        sleep: (ms) => new Promise((resolve) => window.setTimeout(resolve, ms)),
        now: () => Date.now(),
        onRows: setBatch,
      });
      if (rows.every((r) => r.state === "done")) {
        try {
          const self = await api.selfUpdateCheck();
          if (self.available) setGatewayLatest(bareVersion(self.latest));
        } catch {
          /* sin dato del gateway no se ofrece nada */
        }
      }
    } finally {
      setBatchRunning(false);
    }
  };

  const pending = nodes ? pendingUpdates(nodes) : [];

  const toggleDiscovery = async (enabled: boolean) => {
    setDiscoveryLoading(true);
    try {
      await api.setFleetDiscoveryConfig(enabled);
      setDiscoveryEnabled(enabled);
      toast.push({ tone: "ok", text: enabled ? t("fleet.discoveryEnabled") : t("fleet.discoveryDisabled") });
    } catch (e) {
      toast.push({ tone: "danger", text: t("common.loadError"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setDiscoveryLoading(false);
    }
  };

  const loadingNodes = nodes === undefined && !nodesError;
  const nodesEmpty = !loadingNodes && !nodesError && (nodes?.length ?? 0) === 0;

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      {/* ════ 1. Descubrimiento en la LAN (primera opción) ════ */}
      {discoveryConfigLoaded && (
        <Card index={0} icon={Wifi} iconTone="accent">
          <div className="flex items-center gap-3">
            <Toggle
              checked={discoveryEnabled}
              busy={discoveryLoading}
              onChange={toggleDiscovery}
              label={t("fleet.discoveryEnabled")}
            />
            <p className="text-body font-medium">{t("fleet.discoveryEnabled")}</p>
          </div>
        </Card>
      )}

      {/* ════ 2. Equipos ya configurados ════ */}
      <Card
        index={1}
        icon={Server}
        iconTone="teal"
        title={t("fleet.headerTitle")}
        help="fleet"
        action={
          <div className="flex flex-wrap gap-2">
            <Button
              variant="secondary" size="sm" icon={RefreshCw}
              loading={checkingAll} disabled={loadingNodes || nodes?.length === 0}
              onClick={checkAll}
            >
              {checkingAll ? t("fleet.checking") : t("fleet.checkAll")}
            </Button>
            {canManage && pending.length >= 2 && (
              <Button
                variant="secondary" size="sm" icon={Download}
                disabled={batchRunning || checkingAll}
                onClick={() => setAskBatch(pending)}
              >
                {t("fleet.batchButton", { n: pending.length })}
              </Button>
            )}
            {canManage && (
              <Button size="sm" icon={Plus} onClick={() => setShowAdd(true)}>
                {t("fleet.addNode")}
              </Button>
            )}
          </div>
        }
      >
        {!canManage && (
          <p className="mb-3 rounded-md border border-border bg-surface-2 px-3 py-2 text-caption text-muted">
            {supersededBy
              ? t("fleet.readOnlyNote", { gateway: supersededBy.name || supersededBy.id })
              : manager
              ? t("fleet.readOnlyNote", { gateway: manager.name || managedBy })
              : t("fleet.noManagerNote")}
          </p>
        )}

        {nodesError ? (
          <EmptyState
            small
            illustration={<CloudOff size={24} />}
            title={t("common.loadError")}
            action={<Button variant="secondary" size="sm" onClick={loadNodes}>{t("common.retry")}</Button>}
          />
        ) : loadingNodes ? (
          <div className="flex flex-col gap-[var(--card-gap)] mt-4">
            <Skeleton className="h-32" />
            <Skeleton className="h-32" />
          </div>
        ) : nodesEmpty ? (
          <EmptyState
            illustration={<IlluFleet size={140} />}
            title={t("fleet.emptyTitle")}
            body={t("fleet.emptyBody")}
            action={canManage ? <Button icon={Plus} onClick={() => setShowAdd(true)}>{t("fleet.addFirst")}</Button> : undefined}
          />
        ) : null}

        {/* Un equipo es una FILA, no una tarjeta (#1427): la lista de nodos
            vive dentro de esta misma tarjeta, igual que en FleetDriftCard. */}
        {!loadingNodes && !nodesError && nodes && nodes.length > 0 && (
          <ul className="mt-1 flex flex-col divide-y divide-border">
            {nodes.map((node, i) => (
              <NodeRow
                key={node.id}
                node={node}
                index={i}
                checkingAll={checkingAll}
                onChecked={checkedOne}
                onAskUpdate={() => setToUpdate(node)}
                onAskRemove={() => setToRemove(node)}
                onTaken={() => { void loadNodes(); }}
                canManage={canManage}
              />
            ))}
          </ul>
        )}
      </Card>

      {!loadingNodes && !nodesError && (
        <FleetManagerCard
          manager={manager}
          self={self}
          canManage={canManage}
          nodes={nodes ?? []}
          supersededBy={supersededBy}
          onChanged={() => { void loadNodes(); }}
        />
      )}

      <FleetActions canManage={canManage} />

      {/* ════ 3. Roaming + igualar Wi-Fi ════ */}
      <UsteerCard index={1} canManage={canManage} />
      <FleetWifiCard index={1} canManage={canManage} />
      <FleetDriftCard index={1} canManage={canManage} />

      {/* ════ 4. Equipos descubiertos no adoptados (al final, en chips) ════ */}
      {discoveryEnabled && canManage && !loadingNodes && !nodesError && discoveredError && (
        <Card index={1} icon={Wifi} iconTone="accent" title={t("fleet.discoveredTitle")}>
          <EmptyState
            small
            illustration={<CloudOff size={24} />}
            title={t("common.loadError")}
            action={<Button variant="secondary" size="sm" onClick={loadDiscovered}>{t("common.retry")}</Button>}
          />
        </Card>
      )}
      {discoveryEnabled && canManage && !loadingNodes && !nodesError && !discoveredError && discovered && discovered.length > 0 && (
        <Card index={1} icon={Wifi} iconTone="accent" title={t("fleet.discoveredTitle")}>
          <p className="text-small text-muted mb-3">{t("fleet.discoveredIntro")}</p>
          <div className="flex flex-wrap gap-2">
            {discovered.map((peer) => {
              const Icon = roleIcon(peer.name);
              return (
                <article
                  key={peer.id}
                  className="inline-flex items-center gap-2 rounded-full border border-border bg-surface pl-3 pr-2 py-1.5 shadow-card"
                >
                  <Icon size={16} className="text-accent shrink-0" aria-hidden="true" />
                  <div className="min-w-0">
                    <p className="text-small font-medium truncate max-w-[180px]">{peer.name}</p>
                    <p className="text-caption text-muted"><span className="pii">{peer.address}:{peer.port}</span> · v{peer.version}</p>
                  </div>
                  <Button size="sm" icon={Plus} onClick={() => setToAdopt(peer)}>
                    {t("fleet.adopt")}
                  </Button>
                </article>
              );
            })}
          </div>
        </Card>
      )}

      {/* ════ Enlace sutil a NetPulse (fleet.md §5) ════ */}
      <p className="text-center text-small text-muted">
        {t("fleet.netpulseHint")}{" "}
        <a href={NETPULSE_URL} target="_blank" rel="noopener noreferrer"
          className="text-accent hover:text-accent-hover ring-focus rounded-sm">
          {t("fleet.netpulseLink")} →
        </a>
      </p>

      <AddNodeModal
        open={showAdd}
        onClose={() => setShowAdd(false)}
        onAdded={(name) => {
          setShowAdd(false);
          toast.push({ tone: "ok", text: t("fleet.addedOk", { name }) });
          void loadNodes();
        }}
      />

      <AdoptNodeModal
        peer={toAdopt}
        open={!!toAdopt}
        onClose={() => setToAdopt(undefined)}
        onAdopted={(name) => {
          setToAdopt(undefined);
          toast.push({ tone: "ok", text: t("fleet.adoptedOk", { name }) });
          void loadNodes();
          void loadDiscovered();
        }}
      />

      <ConfirmDialog
        open={!!toUpdate}
        onClose={() => setToUpdate(undefined)}
        onConfirm={() => { if (toUpdate) void startBatch([toUpdate]); }}
        title={t("fleet.updateTitle", { name: toUpdate?.name ?? "" })}
        consequence={t("fleet.updateConsequence", { name: toUpdate?.name ?? "" })}
        confirmLabel={t("fleet.updateConfirm")}
      />
      <ConfirmDialog
        open={!!askBatch}
        onClose={() => setAskBatch(undefined)}
        onConfirm={() => { if (askBatch) void startBatch(askBatch); }}
        title={t("fleet.batchTitle", { n: askBatch?.length ?? 0 })}
        consequence={t("fleet.batchConsequence", { names: (askBatch ?? []).map((n) => n.name).join(", ") })}
        confirmLabel={t("fleet.batchConfirm")}
      />
      <FleetBatchModal
        rows={batch}
        running={batchRunning}
        gatewayLatest={gatewayLatest}
        onClose={() => { setBatch(undefined); setGatewayLatest(""); }}
      />
      <ConfirmDialog
        open={!!toRemove}
        onClose={() => setToRemove(undefined)}
        onConfirm={doRemove}
        title={t("fleet.removeTitle", { name: toRemove?.name ?? "" })}
        consequence={t("fleet.removeConsequence")}
        confirmLabel={t("fleet.removeConfirm")}
        busy={dialogBusy}
      />
    </div>
  );
}

/* ══════════════ Progreso del lote de actualización (#1477) ══════════════ */

const BATCH_TONE: Record<FleetBatchState, "ok" | "warn" | "danger" | "muted"> = {
  pending: "muted", updating: "warn", waiting: "warn", done: "ok", failed: "danger", skipped: "muted",
};

// Claves literales y no `fleet.batchState.${state}`: las pruebas de i18n
// buscan cada clave escrita en el código.
const BATCH_LABEL: Record<FleetBatchState, string> = {
  pending: "fleet.batchState.pending",
  updating: "fleet.batchState.updating",
  waiting: "fleet.batchState.waiting",
  done: "fleet.batchState.done",
  failed: "fleet.batchState.failed",
  skipped: "fleet.batchState.skipped",
};

function FleetBatchModal({ rows, running, gatewayLatest, onClose }: {
  rows?: FleetBatchRow[];
  running: boolean;
  gatewayLatest: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  // Mientras corre no se cierra: cerrar no pararía nada y dejaría de verse.
  const close = () => { if (!running) onClose(); };
  return (
    <Modal
      open={!!rows}
      onClose={close}
      title={t("fleet.batchProgressTitle")}
      footer={
        <Button variant="secondary" onClick={close} disabled={running}>
          {t("common.close")}
        </Button>
      }
    >
      {running && <p className="mb-3 text-small text-muted">{t("fleet.batchKeepOpen")}</p>}
      <ul className="flex flex-col divide-y divide-border">
        {(rows ?? []).map((row) => (
          <li key={row.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
            <span className="min-w-0 flex-1 truncate text-body font-medium">{row.name}</span>
            <span className="font-mono text-caption text-muted">v{row.from} → v{row.to}</span>
            <Pill tone={BATCH_TONE[row.state]} live={row.state === "updating" || row.state === "waiting"}>
              {t(BATCH_LABEL[row.state])}
            </Pill>
            {row.error && <p className="basis-full text-caption text-danger break-words">{row.error}</p>}
          </li>
        ))}
      </ul>
      {!running && gatewayLatest && (
        <div className="mt-4 rounded-md border border-border bg-surface-2 px-3 py-2">
          <p className="text-small">{t("fleet.batchGateway", { version: `v${gatewayLatest}` })}</p>
          <Button
            size="sm" icon={Download} className="mt-2"
            onClick={() => { onClose(); window.location.hash = "#/system?tab=updates"; }}
          >
            {t("fleet.batchGatewayButton")}
          </Button>
        </div>
      )}
    </Modal>
  );
}

/* ══════════════ Fila de equipo (#1427) ══════════════ */

function NodeRow({ node, index, checkingAll, onChecked, onAskUpdate, onAskRemove, onTaken, canManage }: {
  node: FleetNodeStatus;
  index: number;
  checkingAll: boolean;
  onChecked: (n: FleetNodeStatus) => void;
  onAskUpdate: () => void;
  onAskRemove: () => void;
  onTaken: () => void;
  canManage: boolean;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [checking, setChecking] = useState(false);
  const [updatingAddress, setUpdatingAddress] = useState(false);
  const [accepting, setAccepting] = useState(false);
  const [takeOpen, setTakeOpen] = useState(false);
  const [takePassword, setTakePassword] = useState("");
  const [taking, setTaking] = useState(false);

  const closeTake = () => { setTakeOpen(false); setTakePassword(""); };

  // La contraseña del propio miembro es su consentimiento para seguir a este
  // gestor (#1494): se comprueba en el miembro antes de guardarla.
  const take = async () => {
    setTaking(true);
    try {
      await api.authorizeFleetNode(node.id, node.address, takePassword);
      closeTake();
      push({ tone: "ok", text: t("fleet.manager.takeMemberOk", { name: node.name }) });
      onTaken();
    } catch (e) {
      push({
        tone: "danger",
        text: t("fleet.manager.takeMemberError", { name: node.name }),
        detail: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setTaking(false);
    }
  };

  const pulsing = checking || checkingAll;
  const open = () => window.open(panelUrl(node.address), "_blank", "noopener,noreferrer");

  const check = async () => {
    setChecking(true);
    try {
      onChecked(await api.checkFleetNode(node.id));
    } catch (e) {
      onChecked({ ...node, reachable: false, error: e instanceof Error ? e.message : String(e) });
    } finally {
      setChecking(false);
    }
  };

  const updateAddress = async () => {
    if (!node.suggested_address) return;
    setUpdatingAddress(true);
    try {
      await api.setFleetAddress(node.id, node.suggested_address);
      push({ tone: "ok", text: t("fleet.addressUpdatedOk", { name: node.name }) });
      try {
        onChecked(await api.checkFleetNode(node.id));
      } catch (e) {
        onChecked({
          ...node,
          address: node.suggested_address,
          suggested_address: undefined,
          problem: undefined,
          reachable: false,
          error: e instanceof Error ? e.message : String(e),
        });
      }
    } catch (e) {
      push({
        tone: "danger",
        text: t("fleet.addressUpdateFailed", { name: node.name }),
        detail: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setUpdatingAddress(false);
    }
  };

  const acceptCertificate = async () => {
    if (!node.new_fingerprint) return;
    setAccepting(true);
    try {
      await api.acceptFleetCertificate(node.id, node.new_fingerprint);
      push({ tone: "ok", text: t("fleet.certificateAcceptedOk", { name: node.name }) });
      await check();
    } catch (e) {
      push({
        tone: "danger",
        text: t("fleet.certificateAcceptFailed", { name: node.name }),
        detail: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setAccepting(false);
    }
  };

  const dotTone = pulsing ? "bg-faint animate-pulse-dot" : node.reachable ? "bg-ok" : "bg-danger";

  // El nombre va en cada acción: con varias filas, "Comprobar" a secas no
  // dice a qué equipo apunta cuando se navega con lector de pantalla.
  const forNode = (label: string) => `${label}: ${node.name}`;

  return (
    <li
      style={{ "--i": Math.min(index, 7), animationDelay: `${index * 70}ms` } as CSSProperties}
      className="animate-fade-up flex flex-wrap items-center gap-x-3 gap-y-2 py-3 first:pt-1 last:pb-0"
    >
      <span className="relative shrink-0">
        <IconTile icon={roleIcon(node.name)} tone="teal" />
        <span
          aria-hidden="true"
          className={`absolute -bottom-0.5 -right-0.5 h-2.5 w-2.5 rounded-full ring-2 ring-surface transition-colors duration-200 ${dotTone}`}
        />
      </span>

      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="text-body font-medium truncate">{node.name}</span>
          {pulsing ? (
            <Pill tone="muted">{t("fleet.checking")}</Pill>
          ) : node.reachable ? (
            <Pill tone="ok">{t("fleet.online")}</Pill>
          ) : (
            <span title={node.error}>
              <Pill tone="danger">{t("fleet.offline")}</Pill>
            </span>
          )}
          {node.update_available && !pulsing && (
            <Pill tone="warn">{t("fleet.updatePill", { version: `v${node.latest_version}` })}</Pill>
          )}
          {node.manager && <Pill tone="muted">{t("fleet.manager.pill")}</Pill>}
          {node.needs_password && (
            <span title={t("fleet.manager.needsPasswordHint")}>
              <Pill tone="warn">{t("fleet.manager.needsPassword")}</Pill>
            </span>
          )}
        </div>
        <p className="flex flex-wrap items-center gap-x-1.5 text-caption text-muted">
          <span>{t(`fleet.${roleKey(node.name)}`)}</span>
          <span aria-hidden="true">·</span>
          <button
            type="button"
            onClick={open}
            className="font-mono text-accent hover:text-accent-hover ring-focus rounded-sm cursor-pointer"
          >
            {node.address}
          </button>
          <span aria-hidden="true">·</span>
          <span className="font-mono">
            {node.reachable && node.current_version ? `v${node.current_version}` : "—"}
          </span>
        </p>
      </div>

      {/* Acciones en iconos: el texto va como nombre accesible, no como ancho.
          44px de alto en móvil, como antes (fleet.md §6). */}
      <div className="flex shrink-0 items-center gap-1 max-sm:basis-full max-sm:justify-end">
        <Button variant="secondary" size="sm" icon={ExternalLink} onClick={open}
          title={t("fleet.openPanel")} className="max-sm:h-11">
          <span className="sr-only">{forNode(t("fleet.openPanel"))}</span>
        </Button>
        <Button variant="ghost" size="sm" icon={RefreshCw} loading={checking} onClick={check}
          title={t("fleet.check")} className="max-sm:h-11">
          <span className="sr-only">{forNode(t("fleet.check"))}</span>
        </Button>
        {canManage && node.update_available && (
          <Button variant="ghost" size="sm" icon={Download} onClick={onAskUpdate}
            title={t("fleet.update")} className="max-sm:h-11">
            <span className="sr-only">{forNode(t("fleet.update"))}</span>
          </Button>
        )}
        {canManage && node.needs_password && (
          <Button variant="ghost" size="sm" icon={KeyRound} onClick={() => setTakeOpen(true)}
            title={t("fleet.manager.takeMember")} className="max-sm:h-11">
            <span className="sr-only">{forNode(t("fleet.manager.takeMember"))}</span>
          </Button>
        )}
        {canManage && (
          <Button variant="ghost" size="sm" icon={Trash2} onClick={onAskRemove}
            title={t("fleet.remove")} className="max-sm:h-11">
            <span className="sr-only">{t("fleet.removeTitle", { name: node.name })}</span>
          </Button>
        )}
      </div>

      {!pulsing && !node.reachable && (
        <div className="basis-full rounded-md bg-danger-soft px-3 py-2">
          <p className="text-caption text-danger">
            {t(fleetProblemKey(node.problem), {
              name: node.name || node.address,
              address: node.address,
              suggested: node.suggested_address ?? "",
            })}
          </p>
          {node.suggested_address && canManage && (
            <Button
              size="sm"
              variant="secondary"
              className="mt-2"
              loading={updatingAddress}
              onClick={() => void updateAddress()}
            >
              {t("fleet.useSuggestedAddress")}
            </Button>
          )}
          {node.new_fingerprint && (
            <p className="mt-2 text-caption text-muted">
              {t("fleet.newFingerprint")}
              <span className="block break-all font-mono text-text">{node.new_fingerprint}</span>
            </p>
          )}
          {node.new_fingerprint && canManage && (
            <Button
              size="sm"
              variant="secondary"
              className="mt-2"
              loading={accepting}
              onClick={() => void acceptCertificate()}
            >
              {t("fleet.acceptCertificate")}
            </Button>
          )}
        </div>
      )}

      <Modal
        open={takeOpen}
        onClose={closeTake}
        title={t("fleet.manager.takeMemberTitle", { name: node.name })}
        footer={
          <>
            <Button variant="ghost" onClick={closeTake}>{t("common.cancel")}</Button>
            <Button loading={taking} disabled={!takePassword.trim()} onClick={() => void take()}>
              {t("fleet.manager.takeMemberConfirm")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-small text-muted">{t("fleet.manager.takeMemberIntro", { name: node.name })}</p>
          <Field
            label={t("fleet.manager.takeMemberLabel")}
            icon={Lock}
            inputProps={{
              type: "password",
              value: takePassword,
              onChange: (e) => setTakePassword(e.target.value),
              autoComplete: "off",
            }}
          />
        </div>
      </Modal>

      {node.error && !pulsing && (
        <AdvancedDisclosure label={t("fleet.technicalDetail")} className="basis-full">
          <pre className="max-h-32 overflow-auto rounded-sm bg-surface-2 border border-border p-2 font-mono text-caption whitespace-pre-wrap">
            {node.error}
          </pre>
        </AdvancedDisclosure>
      )}
    </li>
  );
}

/* ══════════════ Añadir equipo (fleet.md §3) ══════════════ */

function AddNodeModal({ open, onClose, onAdded }: {
  open: boolean;
  onClose: () => void;
  onAdded: (name: string) => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [id, setId] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [fail, setFail] = useState<string>();

  const reset = () => {
    setName(""); setAddress(""); setId(""); setPassword(""); setFail(undefined); setBusy(false);
  };

  const close = () => { reset(); onClose(); };

  const submit = async () => {
    setBusy(true);
    setFail(undefined);
    try {
      await api.addFleetNode({ id: id.trim() || slugify(name), name: name.trim(), address: address.trim(), password });
      reset();
      onAdded(name.trim());
    } catch (e) {
      // Validación llana (fleet.md §3) + detalle crudo para el admin técnico.
      setFail(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const valid = name.trim().length > 0 && address.trim().length > 0;

  return (
    <Modal
      open={open}
      onClose={close}
      title={t("fleet.addTitle")}
      footer={
        <>
          <Button variant="ghost" onClick={close}>{t("common.cancel")}</Button>
          <Button onClick={submit} disabled={!valid} loading={busy}>
            {busy ? t("fleet.addChecking") : t("fleet.add")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <Field
          label={t("fleet.nameLabel")}
          inputProps={{
            value: name,
            onChange: (e) => setName(e.target.value),
            placeholder: t("fleet.namePlaceholder"),
            autoFocus: true,
          }}
        />
        <Field
          label={t("fleet.addressLabel")}
          hint={t("fleet.addressHint")}
          mono
          inputProps={{
            value: address,
            onChange: (e) => setAddress(e.target.value),
            placeholder: "https://192.168.8.2",
          }}
        />
        <AdvancedDisclosure label={t("common.advanced")}>
          <div className="flex flex-col gap-3 pt-1">
            <Field
              label={t("fleet.nodeIdLabel")}
              hint={t("fleet.nodeIdHint")}
              mono
              inputProps={{
                value: id,
                onChange: (e) => setId(e.target.value),
                placeholder: slugify(name) || t("fleet.namePlaceholder"),
              }}
            />
            <Field
              label={t("fleet.passwordLabel")}
              hint={t("fleet.passwordHint")}
              icon={Lock}
              inputProps={{
                type: "password",
                value: password,
                onChange: (e) => setPassword(e.target.value),
              }}
            />
          </div>
        </AdvancedDisclosure>

        {fail && (
          <div className="rounded-md bg-danger-soft px-3.5 py-3 animate-banner-in" role="alert">
            <p className="text-small text-danger">{t("fleet.addError")}</p>
            <AdvancedDisclosure label={t("fleet.technicalDetail")} className="mt-1">
              <pre className="max-h-32 overflow-auto rounded-sm bg-surface/60 border border-border p-2 font-mono text-caption whitespace-pre-wrap">
                {fail}
              </pre>
            </AdvancedDisclosure>
          </div>
        )}
      </div>
    </Modal>
  );
}

/* ══════════════ Adoptar equipo descubierto (autodiscover #178) ══════════════ */

function AdoptNodeModal({ peer, open, onClose, onAdopted }: {
  peer?: DiscoveredFleetPeer;
  open: boolean;
  onClose: () => void;
  onAdopted: (name: string) => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [fail, setFail] = useState<string>();

  useEffect(() => {
    if (peer) {
      setName(peer.name || "");
      setAddress(peer.address ? `${peer.address}:${peer.port || 8090}` : "");
      setPassword("");
      setFail(undefined);
      setBusy(false);
    }
  }, [peer]);

  const reset = () => {
    setName(""); setAddress(""); setPassword(""); setFail(undefined); setBusy(false);
  };

  const close = () => { reset(); onClose(); };

  const submit = async () => {
    if (!peer) return;
    setBusy(true);
    setFail(undefined);
    try {
      await api.adoptFleetPeer({ id: peer.id, name: name.trim(), address: address.trim(), password });
      reset();
      onAdopted(name.trim());
    } catch (e) {
      setFail(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const valid = name.trim().length > 0 && address.trim().length > 0 && password.length > 0;

  return (
    <Modal
      open={open}
      onClose={close}
      title={t("fleet.adoptTitle", { name: peer?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={close}>{t("common.cancel")}</Button>
          <Button onClick={submit} disabled={!valid} loading={busy}>
            {busy ? t("fleet.adoptChecking") : t("fleet.adopt")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <p className="text-small text-muted">{t("fleet.adoptIntro", { name: peer?.name ?? "" })}</p>
        <Field
          label={t("fleet.nameLabel")}
          inputProps={{
            value: name,
            onChange: (e) => setName(e.target.value),
            placeholder: t("fleet.namePlaceholder"),
          }}
        />
        <Field
          label={t("fleet.addressLabel")}
          hint={t("fleet.addressHint")}
          mono
          inputProps={{
            value: address,
            onChange: (e) => setAddress(e.target.value),
            placeholder: "https://192.168.8.2",
          }}
        />
        <Field
          label={t("fleet.passwordLabel")}
          hint={t("fleet.passwordHint")}
          icon={Lock}
          inputProps={{
            type: "password",
            value: password,
            onChange: (e) => setPassword(e.target.value),
          }}
        />
        {fail && (
          <div className="rounded-md bg-danger-soft px-3.5 py-3 animate-banner-in" role="alert">
            <p className="text-small text-danger">{t("fleet.adoptError")}</p>
            <AdvancedDisclosure label={t("fleet.technicalDetail")} className="mt-1">
              <pre className="max-h-32 overflow-auto rounded-sm bg-surface/60 border border-border p-2 font-mono text-caption whitespace-pre-wrap">
                {fail}
              </pre>
            </AdvancedDisclosure>
          </div>
        )}
      </div>
    </Modal>
  );
}
