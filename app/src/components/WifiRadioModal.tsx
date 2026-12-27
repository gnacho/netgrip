import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Gauge, Globe, RadioTower, Waves } from "lucide-react";
import { api } from "../api";
import type { WirelessRadio } from "../types";
import { ActionBanner, Banner, Button, Field, Input, Modal, Pill } from "./ui";
import { useActionCycle } from "./wifi/action";
import { useRollbackConfirm } from "./rollback";
import { radioChoices } from "../lib/wifiRadioChoices";

/**
 * Ajustes de la radio (#246): canal, modo/ancho (htmode) y potencia (dBm) de un
 * radio wifi-device. El canal y el modo se eligen de una lista por banda; la
 * potencia es un número en dBm (vacío = dejar la actual). Guardar aplica vía
 * /api/wifi/radio con snapshot/rollback del backend.
 */
export function WifiRadioModal({ radio, onClose, onSaved }: {
  radio: WirelessRadio;
  onClose: () => void;
  onSaved: (updated: WirelessRadio) => void;
}) {
  const { t } = useTranslation();
  const { channels, htmodes, defaultHtmode, bandLabel: bandLabelKey } = radioChoices(radio.band);
  const [channel, setChannel] = useState(radio.channel || "auto");
  const [htmode, setHtmode] = useState(radio.htmode || defaultHtmode);
  const [txpower, setTxpower] = useState(radio.txpower > 0 ? String(radio.txpower) : "");
  const [country, setCountry] = useState(radio.country ?? "");
  const { phase, detail, busy, run } = useActionCycle();
  const rc = useRollbackConfirm();

  const bandLabel = t(bandLabelKey);

  const save = () => {
    void run(() => api.setWifiRadio({
      radio: radio.name,
      channel,
      htmode,
      txpower: txpower ? Number(txpower) : 0,
      country: country.trim() ? country.trim().toUpperCase() : undefined,
      confirm: true,
    })).then((res) => {
      if (res?.status !== "applied") return;
      if (res.confirm) {
        rc.arm(res.confirm);
        return;
      }
      onSaved(res.state);
      setTimeout(onClose, 900);
    });
  };

  return (
    <>
    <Modal
      open
      onClose={onClose}
      title={
        <span className="flex items-center gap-2 min-w-0">
          <span className="truncate">{t("wifi.radioTitle")}</span>
          <span className="shrink-0"><Pill tone="accent">{bandLabel}</Pill></span>
        </span>
      }
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>{t("common.cancel")}</Button>
          <Button onClick={save} loading={busy}>{t("access.save")}</Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <Field label={t("wifi.channel")} hint={t("wifi.radioHint")}>
          <Input icon={RadioTower} mono list="wg-channel" value={channel} onChange={(e) => setChannel(e.target.value)} />
          <datalist id="wg-channel">{channels.map((c) => <option key={c} value={c} />)}</datalist>
        </Field>

        <Field label={t("wifi.width")} hint={t("wifi.widthHint")}>
          <Input icon={Waves} mono list="wg-htmode" value={htmode} onChange={(e) => setHtmode(e.target.value)} />
          <datalist id="wg-htmode">{htmodes.map((h) => <option key={h} value={h} />)}</datalist>
        </Field>

        <Field label={t("wifi.power")} hint={t("wifi.powerHint")}>
          <Input icon={Gauge} mono type="number" value={txpower} onChange={(e) => setTxpower(e.target.value)} placeholder={t("wifi.auto")} />
        </Field>

        <Field label={t("wifi.country")} hint={t("wifi.countryHint")}>
          <Input icon={Globe} mono maxLength={2} value={country} onChange={(e) => setCountry(e.target.value)} placeholder="ES" />
        </Field>

        <Banner tone="warn">{t("wifi.radioWarn")}</Banner>

        {phase && (
          <ActionBanner
            phase={phase}
            text={phase === "done" ? t("wifi.savedOk") : phase === "failed" ? t("wifi.rollbackNote") : undefined}
            detail={detail}
          />
        )}
      </div>
    </Modal>
    </>
  );
}
