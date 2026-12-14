import { useTranslation } from "react-i18next";
import { LiveTrafficCard } from "../components/overview/cards";
import { SpeedtestCard } from "../components/overview/SpeedtestCard";
import { NlbwmonCard } from "../components/services/NlbwmonCard";
import { DpiPage } from "./Dpi";

/**
 * Tráfico: el panel de la línea, en una vista. Arriba el tráfico en directo
 * (misma gráfica que el Resumen, con selector de interfaz y ventanas de
 * tiempo), debajo el test de velocidad con su último resultado, el uso por
 * equipo (nlbwmon) y el tráfico por aplicación con sus estadísticas (DPI),
 * que viven aquí y no en Internet: describen lo que pasa por la línea, no
 * cómo sale a Internet. Es el "Live Monitor" del hub Tráfico y calidad; el
 * control de la cola (SQM y límites) vive en su propia pestaña, QoS.
 *
 * Todo lo de aquí ya existía repartido; esto lo junta donde se busca, sin
 * duplicar lógica: cada tarjeta es la misma que usa el Resumen.
 */
export function TrafficPage() {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <h1 className="sr-only">{t("nav.traffic")}</h1>
      <LiveTrafficCard />
      <SpeedtestCard index={1} />
      <NlbwmonCard index={2} />
      {/* El ancla se conserva: #/dpi abre esta pestaña y baja hasta aquí. */}
      <div id="page-dpi"><DpiPage /></div>
    </div>
  );
}
