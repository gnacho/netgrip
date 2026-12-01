import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Banner, HelpTip, Toggle } from "../ui";
import { IlluDisk } from "../ui/illustrations";
import type { StorageProbe } from "../../types";
import { StepFooter, StepShell } from "./common";
import { api } from "../../api";

/**
 * #934: el wizard instalaba Samba y DLNA en el grupo de almacenamiento y los
 * dejaba apagados y sin compartir nada. Este paso los enciende y elige las
 * carpetas con el mismo código que la página Almacenamiento.
 */
export function SharingStep({ probe, onDone, onSkip, onBack }: {
  probe: StorageProbe;
  onDone: () => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  // Solo los que este paso sabe configurar. La página puede listar otros
  // (nfs en datos antiguos) y el backend no los acepta.
  const managed = new Set(["samba", "samba4", "minidlna"]);
  const services = probe.services.filter((s) => s.installed && managed.has(s.name));
  const mounts = probe.devices
    .map((d) => d.mount_point)
    .filter((m): m is string => !!m);

  const [enabled, setEnabled] = useState<Record<string, boolean>>(
    () => Object.fromEntries(services.map((s) => [s.name, true])),
  );
  const [paths, setPaths] = useState<string[]>(() => {
    const configured = [...new Set(services.flatMap((s) => s.paths ?? []))];
    return configured.length > 0 ? configured : mounts;
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [fails, setFails] = useState(0);

  const togglePath = (path: string) =>
    setPaths((cur) => (cur.includes(path) ? cur.filter((p) => p !== path) : [...cur, path]));

  const save = async () => {
    setBusy(true);
    setError(undefined);
    try {
      for (const svc of services) {
        const on = enabled[svc.name] ?? false;
        await api.setStorageService(svc.name, on ? "enable" : "disable");
        if (on && paths.length > 0) await api.setStoragePaths(svc.name, paths);
      }
      onDone();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setFails((f) => f + 1);
    } finally {
      setBusy(false);
    }
  };

  return (
    <StepShell
      illustration={<IlluDisk size={96} />}
      title={t("wizard.sharing.title")}
      body={t("wizard.sharing.body")}
      footer={
        <>
          {error && (
            <div className="mt-4">
              <Banner tone="danger">{error}</Banner>
            </div>
          )}
          <StepFooter
            onBack={onBack}
            onNext={save}
            busy={busy}
            nextLabel={t("wizard.sharing.save")}
            onSkip={onSkip}
            fails={fails}
          />
        </>
      }
    >
      <div className="rounded-lg border border-border bg-surface divide-y divide-border/60">
        {services.map((svc) => {
          const key = svc.name === "minidlna" ? "minidlna" : "samba";
          const label = t(`storage.service.${key}.label`);
          return (
            <div key={svc.name} className="flex items-center gap-3 p-4">
              <div className="flex flex-1 items-center gap-1.5 min-w-0">
                <p className="text-body font-medium truncate">{label}</p>
                <HelpTip
                  title={key === "minidlna" ? "DLNA" : "Samba"}
                  body={t(`storage.service.${key}.desc`)}
                />
              </div>
              <Toggle
                checked={enabled[svc.name] ?? false}
                busy={busy}
                onChange={(on) => setEnabled((cur) => ({ ...cur, [svc.name]: on }))}
                label={label}
              />
            </div>
          );
        })}
      </div>

      {mounts.length === 0 ? (
        <p className="mt-4 text-small text-muted">{t("wizard.sharing.noDisk")}</p>
      ) : (
        <div className="mt-5">
          <p className="text-small font-medium text-text">{t("wizard.sharing.folders")}</p>
          <div className="mt-2 flex flex-col gap-1.5">
            {mounts.map((m) => (
              <label key={m} className="flex items-center gap-2 text-body">
                <input
                  type="checkbox"
                  className="accent-accent"
                  checked={paths.includes(m)}
                  onChange={() => togglePath(m)}
                />
                <span className="font-mono text-small">{m}</span>
              </label>
            ))}
          </div>
        </div>
      )}
    </StepShell>
  );
}
