import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { initI18n } from "./i18n";
import "./index.css";
import { ErrorBoundary } from "./components/ErrorBoundary";
import App from "./App";

// Un chunk perezoso que ya no existe (panel actualizado con la pestaña
// abierta) rechaza la importación dinámica; recargar una vez trae el
// index.html nuevo (se sirve sin caché) y con él los chunks vigentes.
// La marca de sesión evita un bucle si el fallo persiste.
window.addEventListener("vite:preloadError", () => {
  if (sessionStorage.getItem("netgrip:preload-reload")) return;
  sessionStorage.setItem("netgrip:preload-reload", "1");
  window.location.reload();
});

const mount = () =>
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <ErrorBoundary>
        <App />
      </ErrorBoundary>
    </StrictMode>,
  );

// iOS does not fully honour touch-action for pinch zoom in an installed app.
// gesturestart is Safari-only; browser tabs keep their zoom.
document.addEventListener("gesturestart", (e) => {
  if (window.matchMedia("(display-mode: standalone)").matches) e.preventDefault();
});

// The active language is fetched before mounting (#1312). Rendering first
// would paint a screen of raw keys and then replace it. initI18n handles a
// failed fetch itself and still initialises i18next, so the panel comes up
// either way.
void initI18n().then(mount);
