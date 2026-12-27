import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Server } from "lucide-react";
import { api } from "../../api";
import type { MQTTInfo } from "../../types";
import { Button, Field, SettingRow, StatusDot, useToast } from "../ui";

const STATUS_POLL_MS = 10_000;

/**
 * Contenido del bloque MQTT dentro de "Avisos e integraciones" (#499).
 * Sin Card propia: la envuelve CollapsibleSection. `onStatus` avisa al
 * padre tras cargar y tras guardar para la pill de la cabecera; el
 * sondeo de estado (10 s) solo corre con la sección abierta (`active`).
 */
export function MQTTSettings({ active = true, onStatus }: {
  active?: boolean;
  onStatus?: (enabled: boolean, connected: boolean) => void;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [state, setState] = useState<MQTTInfo>();
  const [host, setHost] = useState("");
  const [port, setPort] = useState(1883);
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [nodeId, setNodeId] = useState("");
  const [intervalSec, setIntervalSec] = useState(60);
  const [enabled, setEnabled] = useState(false);
  const [tls, setTls] = useState(false);
  const [tlsInsecure, setTlsInsecure] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);

  const report = (s: MQTTInfo | undefined) => onStatus?.(!!s?.enabled, !!s?.connected);

  // Whether the form says something the saved configuration does not, derived
  // rather than tracked: nothing has to remember being edited, and undoing an
  // edit by hand counts as clean again. `state` is the last answer from the
  // router, so an external change makes the form dirty for one tick and then
  // the comparison is against the new values.
  const dirty = !!state && (
    enabled !== state.enabled || tls !== state.tls || tlsInsecure !== state.tls_insecure
    || host !== state.host || port !== state.port || user !== state.user
    || nodeId !== state.node_id || intervalSec !== state.interval || pass !== ""
  );
  // The poll runs from an interval created once, so it cannot read `dirty`
  // from the closure it was made in.
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;

  const fill = (s: MQTTInfo) => {
    setHost(s.host);
    setPort(s.port);
    setUser(s.user);
    setNodeId(s.node_id);
    setIntervalSec(s.interval);
    setEnabled(s.enabled);
    setTls(s.tls);
    setTlsInsecure(s.tls_insecure);
  };

  /**
   * The status poll used to overwrite the switches with the saved values on
   * every tick, so a switch turned on and left for ten seconds went back and
   * "Save" then sent the old value (#1796). The text fields were only kept by
   * a guess - refilled while they still held their initial value - which also
   * meant a host cleared on purpose came back, and a port typed as 1883 was
   * treated as untouched.
   *
   * So the form follows the router only while it has nothing of the user's in
   * it. That keeps the other direction working: a NetPulse server can push
   * broker settings to the router (`applyMQTTConfigureOp`), and an open card
   * that never looked again would show values that are no longer there.
   */
  const refresh = () => {
    api.mqtt().then((s) => {
      setState(s);
      if (!dirtyRef.current) fill(s);
      report(s);
    }).catch(() => {});
  };

  useEffect(() => {
    // Carga inicial SIEMPRE: la pill de estado de la cabecera necesita el
    // estado aunque la sección esté plegada. El sondeo (10 s) solo corre
    // con la sección abierta (`active`).
    refresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!active) return;
    const poll = window.setInterval(refresh, STATUS_POLL_MS);
    return () => window.clearInterval(poll);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active]);

  const save = async () => {
    setSaving(true);
    try {
      const s = await api.setMqtt({ enabled, host, port, user, pass, nodeId, interval: intervalSec, tls, tlsInsecure });
      setState(s);
      // From the answer, not from what was sent: the router normalises some of
      // it (the port it picks for TLS, for one), and a form left differing from
      // the saved configuration would read as edited and stop following it.
      fill(s);
      setPass("");
      report(s);
      push({ tone: "ok", text: t("mqtt.saved") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setSaving(false);
    }
  };

  // test comprueba los valores del formulario contra el broker sin
  // guardarlos (#409).
  const test = async () => {
    setTesting(true);
    try {
      const r = await api.testMqtt({ enabled, host, port, user, pass, nodeId, interval: intervalSec, tls, tlsInsecure });
      push(r.ok
        ? { tone: "ok", text: t("mqtt.testOk") }
        : { tone: "danger", text: r.error || t("mqtt.testFail") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setTesting(false);
    }
  };

  // TLS swaps the conventional port when it is still the default: 8883 for
  // TLS, 1883 for plain. Another port is left untouched.
  const toggleTLS = (on: boolean) => {
    setTls(on);
    if (on) {
      setPort((p) => (p === 1883 ? 8883 : p));
      return;
    }
    setTlsInsecure(false);
    setPort((p) => (p === 8883 ? 1883 : p));
  };

  const dotTone = !state?.enabled ? "muted" : state.connected ? "ok" : "danger";
  const statusText = !state?.enabled
    ? t("mqtt.idle")
    : state.connected
      ? t("mqtt.connected")
      : t("mqtt.disconnected");

  return (
    <>
      <SettingRow
        title={t("mqtt.enabled")}
        description={t("mqtt.description")}
        checked={enabled}
        onChange={setEnabled}
      />

      <SettingRow
        title={t("mqtt.tls")}
        description={t("mqtt.tlsHint")}
        checked={tls}
        onChange={toggleTLS}
      />

      {tls && (
        <SettingRow
          title={t("mqtt.tlsInsecure")}
          description={t("mqtt.tlsInsecureHint")}
          checked={tlsInsecure}
          onChange={setTlsInsecure}
        />
      )}

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-1">
        <Field
          label={t("mqtt.host")}
          icon={Server}
          inputProps={{
            mono: true, value: host, placeholder: "192.168.1.244",
            onChange: (e) => setHost(e.target.value),
          }}
        />
        <Field
          label={t("mqtt.port")}
          inputProps={{
            type: "number", mono: true, value: port,
            onChange: (e) => setPort(Number(e.target.value)),
          }}
        />
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
        <Field
          label={t("mqtt.user")}
          inputProps={{
            mono: true, value: user, autoComplete: "off",
            onChange: (e) => setUser(e.target.value),
          }}
        />
        <Field
          label={t("mqtt.pass")}
          hint={state?.configured ? t("mqtt.passSet") : undefined}
          inputProps={{
            type: "password", mono: true, value: pass, autoComplete: "new-password",
            placeholder: state?.configured ? "········" : "",
            onChange: (e) => setPass(e.target.value),
          }}
        />
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
        <Field
          label={t("mqtt.nodeId")}
          hint={t("mqtt.nodeIdHint")}
          inputProps={{
            mono: true, value: nodeId, placeholder: "rt3",
            onChange: (e) => setNodeId(e.target.value),
          }}
        />
        <Field
          label={t("mqtt.interval")}
          inputProps={{
            type: "number", mono: true, value: intervalSec,
            onChange: (e) => setIntervalSec(Number(e.target.value)),
          }}
        />
      </div>

      <div className="flex items-center gap-2 mt-3 min-w-0">
        <StatusDot tone={dotTone} live={!!state?.connected} label={statusText} />
        <span className="text-small truncate">{statusText}</span>
      </div>
      {state?.last_error && (
        <p className="text-caption text-danger mt-2 truncate" title={state.last_error}>
          {state.last_error}
        </p>
      )}

      <div className="flex gap-2 mt-3">
        <Button
          size="sm"
          onClick={save}
          loading={saving}
          disabled={!host || (enabled && !state?.configured && !pass)}
        >
          {t("mqtt.save")}
        </Button>
        <Button size="sm" variant="secondary" onClick={test} loading={testing} disabled={!host}>
          {t("mqtt.test")}
        </Button>
      </div>
    </>
  );
}
