import { useCallback, useEffect, useState } from "react";
import { api, isDemo, setUnauthorizedHandler } from "./api";
import { Login } from "./pages/Login";
import { Shell } from "./components/Shell";
import { GlobalConfirmRibbon } from "./components/rollback";
import { WhatsNewHost } from "./components/whatsnew/WhatsNewDialog";
import { Wizard } from "./pages/Wizard";

export default function App() {
  const [authed, setAuthed] = useState(false);
  const [checking, setChecking] = useState(true);
  const [wizardDone, setWizardDone] = useState(true);

  const checkSession = useCallback(async () => {
    // Modo demo §9: saltar login directamente al shell.
    // Con `?wizard=1` se fuerza el asistente de primera configuración,
    // para poder previsualizarlo sin un router recién flasheado.
    if (isDemo()) {
      setAuthed(true);
      setWizardDone(!new URLSearchParams(window.location.search).has("wizard"));
      setChecking(false);
      return;
    }
    try {
      await api.me();
      setAuthed(true);
      try {
        const ws = await api.wizardState();
        setWizardDone(ws.completed);
      } catch {
        setWizardDone(true);
      }
    } catch {
      // not authed
    } finally {
      setChecking(false);
    }
  }, []);

  useEffect(() => { void checkSession(); }, [checkSession]);

  // Sesión muerta en caliente (#380): un 401 en cualquier llamada
  // autenticada devuelve la app al login en vez de dejar la página
  // cargando para siempre.
  useEffect(() => {
    setUnauthorizedHandler(() => setAuthed(false));
    return () => setUnauthorizedHandler(null);
  }, []);

  if (checking) {
    return <main className="min-h-screen" />;
  }
  if (!authed) {
    return (
      <>
        <GlobalConfirmRibbon />
        <Login onSuccess={async () => {
          setAuthed(true);
          try {
            const ws = await api.wizardState();
            setWizardDone(ws.completed);
          } catch {
            setWizardDone(true);
          }
        }} />
      </>
    );
  }
  if (!wizardDone) {
    return (
      <>
        <GlobalConfirmRibbon />
        <Wizard onDone={() => setWizardDone(true)} />
      </>
    );
  }
  return (
    <>
      <GlobalConfirmRibbon />
      <WhatsNewHost />
      <Shell
        onLogout={async () => {
          await api.logout().catch(() => {});
          setAuthed(false);
        }}
      />
    </>
  );
}
