import { useTranslation } from "react-i18next";
import { LiveTrafficCard } from "../components/overview/cards";
import { SpeedtestCard } from "../components/overview/SpeedtestCard";
import { NlbwmonCard } from "../components/services/NlbwmonCard";

/**
 * Tráfico: el panel de la línea, en una vista. Arriba el tráfico en directo
 * (misma gráfica que el Resumen, con selector de interfaz y ventanas de
 * tiempo), debajo el test de velocidad con su último resultado y el uso por
 * equipo (nlbwmon). Es el "Live Monitor" del hub Tráfico y calidad; el control
 * de la cola (SQM y límites) vive en su propia pestaña, QoS.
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
    </div>
  );
}
