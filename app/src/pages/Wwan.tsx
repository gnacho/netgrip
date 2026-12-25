import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { Usb } from "lucide-react";
import { api } from "../api";
import { usePolling } from "../hooks/usePolling";
import type { WwanProbe } from "../types";
import { Banner, Button, Card, EmptyState, Field, Input, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";

/** WAN por USB (#1102). Un móvil compartiendo datos o un adaptador USB
 *  Ethernet: la interfaz ya existe en el sistema, aquí solo se le da una
 *  sección de red DHCP y se mete en la zona wan. Los módems qmi/mbim se
 *  listan con lo que necesitan en vez de medio configurarse. */
export function WwanPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<WwanProbe>();
  const [busy, setBusy] = useState<string>();
  const [modem, setModem] = useState<string>();
  const [apn, setApn] = useState("");
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [roaming, setRoaming] = useState(false);
  const [serial, setSerial] = useState<string>();
  const [serialApn, setSerialApn] = useState("");
  const [serialPin, setSerialPin] = useState("");

  const load = useCallback(() => {
    return api.wwan().then(setProbe).catch(() => undefined);
  }, []);
  // Plugging or unplugging has to show without reloading the page.
  usePolling(load, 5000);

  const saveModem = async (iface: string) => {
    setBusy(`modem-${iface}`);
    try {
      const proto = probe?.interfaces.find((x) => x.name === iface)?.proto ?? "qmi";
      const res = await api.wwanModem({
        iface,
        apn: apn.trim(),
        username: user.trim(),
        password: pass,
        protocol: proto,
        allow_roaming: proto === "mbim" ? roaming : undefined,
      });
      if (res.error) push({ tone: "danger", text: res.error });
      else {
        push({ tone: "ok", text: t("wwan.modemSaved") });
        setModem(undefined);
        setApn("");
        setUser("");
        setPass("");
        setRoaming(false);
      }
      if (res.state) setProbe(res.state);
      else void load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(undefined);
    }
  };

  const saveSerial = async (device: string) => {
    setBusy(`serial-${device}`);
    try {
      const res = await api.wwanModem({ iface: "", apn: serialApn.trim(), serial: device, protocol: "3g", pincode: serialPin.trim() });
      if (res.error) push({ tone: "danger", text: res.error });
      else {
        push({ tone: "ok", text: t("wwan.serialSaved") });
        setSerial(undefined);
        setSerialApn("");
        setSerialPin("");
      }
      if (res.state) setProbe(res.state);
      else void load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(undefined);
    }
  };

  const run = async (key: string, fn: () => Promise<{ state?: WwanProbe; error?: string }>) => {
    setBusy(key);
    try {
      const res = await fn();
      if (res.error) push({ tone: "danger", text: res.error });
      if (res.state) setProbe(res.state);
      else void load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(undefined);
    }
  };

  if (!probe) return <Card title={t("wwan.title")} icon={Usb}><SkeletonRows rows={3} /></Card>;

  return (
    <Card title={t("wwan.title")} icon={Usb} iconTone="accent" help="wwan">
      {probe.interfaces.length === 0 ? (
        <EmptyState
          small
          illustration={<Usb size={40} />}
          title={t("wwan.noneTitle")}
          body={t("wwan.noneBody")}
        />
      ) : (
        <div className="flex flex-col gap-3">
          <Banner tone="info">{t("wwan.hint")}</Banner>
          <ul className="divide-y divide-border/60">
            {probe.interfaces.map((i) => (
              <li key={i.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5 text-small">
                <span className="font-mono font-medium">{i.name}</span>
                {i.driver && <span className="text-muted">{i.driver}</span>}
                <Pill tone={i.up ? "ok" : "muted"}>{i.missing ? t("wwan.unplugged") : i.up ? t("wwan.up") : t("wwan.down")}</Pill>
                {i.section && <Pill tone="accent">{t("wwan.usedAs", { section: i.section })}</Pill>}
                {i.modem && <Pill tone="warn">{t("wwan.modem", { proto: i.proto })}</Pill>}
                <span className="ml-auto flex items-center gap-2">
                  {i.section && i.managed && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy !== undefined}
                      loading={busy === `del-${i.section}`}
                      onClick={() => void run(`del-${i.section}`, () => api.wwanDelete(i.section!))}
                    >
                      {t("wwan.remove")}
                    </Button>
                  )}
                  {!i.section && !i.modem && (
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={busy !== undefined}
                      loading={busy === `add-${i.name}`}
                      onClick={() => void run(`add-${i.name}`, () => api.wwanCreate(i.name))}
                    >
                      {t("wwan.use")}
                    </Button>
                  )}
                  {!i.section && i.modem && ((i.proto === "qmi" && probe.qmi) || (i.proto === "mbim" && probe.mbim)) && probe.control_devices?.length ? (
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={busy !== undefined}
                      onClick={() => setModem(modem === i.name ? undefined : i.name)}
                    >
                      {t("wwan.modemConfigure")}
                    </Button>
                  ) : null}
                  {!i.section && i.modem && ((i.proto === "qmi" && (!probe.qmi || !probe.control_devices?.length)) || (i.proto === "mbim" && (!probe.mbim || !probe.control_devices?.length)) || (i.proto !== "qmi" && i.proto !== "mbim")) && (
                    <span className="text-muted">
                      {i.proto === "qmi"
                        ? t("wwan.modemNeedsUqmi")
                        : i.proto === "mbim"
                          ? t("wwan.modemNeedsUmbim")
                          : t("wwan.modemNeeds", { proto: i.proto })}
                      {!probe.control_devices?.length && (i.proto === "qmi" || i.proto === "mbim") && ` - ${t("wwan.modemNoControl")}`}
                    </span>
                  )}
                </span>
                {modem === i.name && (
                  <form
                    className="mt-2 grid w-full grid-cols-1 gap-2 border-t border-border/60 pt-2 md:grid-cols-4"
                    onSubmit={(e) => { e.preventDefault(); void saveModem(i.name); }}
                  >
                    <Field label={t("wwan.apn")}>
                      <Input value={apn} onChange={(e) => setApn(e.target.value)} placeholder="internet.provider" />
                    </Field>
                    <Field label={t("wwan.apnUser")}>
                      <Input value={user} onChange={(e) => setUser(e.target.value)} />
                    </Field>
                    <Field label={t("wwan.apnPass")}>
                      <Input type="password" value={pass} onChange={(e) => setPass(e.target.value)} />
                    </Field>
                    <div className="flex items-end gap-3">
                      {i.proto === "mbim" && (
                        <label className="flex items-center gap-2 text-small text-muted">
                          <Toggle checked={roaming} onChange={setRoaming} label={t("wwan.roaming")} />
                          {t("wwan.roaming")}
                        </label>
                      )}
                      <Button type="submit" disabled={busy !== undefined || !apn.trim()} loading={busy === `modem-${i.name}`}>
                        {t("wwan.modemSave")}
                      </Button>
                    </div>
                  </form>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      <div className="mt-4 border-t border-border/60 pt-4">
        <p className="text-small font-medium">{t("wwan.serialTitle")}</p>
        {probe.serial_interface ? (
          <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-small">
            <span className="font-mono">{probe.serial_interface.section}</span>
            <span className="text-muted">{probe.serial_interface.device}</span>
            <span className="text-muted">APN {probe.serial_interface.apn}</span>
            {probe.serial_interface.managed && (
              <Button
                size="sm"
                variant="ghost"
                disabled={busy !== undefined}
                onClick={() => void run(`serial-del`, () => api.wwanDelete(probe.serial_interface!.section))}
              >
                {t("wwan.remove")}
              </Button>
            )}
          </div>
        ) : !probe.ppp ? (
          <p className="mt-1 text-small text-muted">{t("wwan.serialNeedsComgt")}</p>
        ) : (probe.serials?.length ?? 0) === 0 ? (
          <p className="mt-1 text-small text-muted">{t("wwan.serialNone")}</p>
        ) : (
          <ul className="mt-2 divide-y divide-border/60">
            {probe.serials!.map((dev) => (
              <li key={dev} className="py-2 text-small">
                <div className="flex flex-wrap items-center gap-3">
                  <span className="font-mono">{dev}</span>
                  <Button size="sm" variant="secondary" disabled={busy !== undefined}
                    onClick={() => setSerial(serial === dev ? undefined : dev)}>
                    {t("wwan.serialConfigure")}
                  </Button>
                </div>
                {serial === dev && (
                  <form className="mt-2 grid grid-cols-1 gap-2 md:grid-cols-3"
                    onSubmit={(e) => { e.preventDefault(); void saveSerial(dev); }}>
                    <Field label={t("wwan.apn")}>
                      <Input value={serialApn} onChange={(e) => setSerialApn(e.target.value)} placeholder="internet.provider" />
                    </Field>
                    <Field label={t("wwan.serialPin")}>
                      <Input value={serialPin} onChange={(e) => setSerialPin(e.target.value)} placeholder="1234" />
                    </Field>
                    <div className="flex items-end">
                      <Button type="submit" disabled={busy !== undefined || !serialApn.trim()} loading={busy === `serial-${dev}`}>
                        {t("wwan.modemSave")}
                      </Button>
                    </div>
                  </form>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}
