import { useState } from "react";
import { HttpError } from "../../api";
import type { ActionPhase } from "../ui";

/**
 * Ciclo applying → checking → done/failed para acciones con rollback
 * (ModuleResult). Devuelve la respuesta para que el caller actualice estado.
 */
export function useActionCycle() {
  const [phase, setPhase] = useState<ActionPhase>();
  const [detail, setDetail] = useState<string>();
  // Stable problem code of a 4xx (the web translates it) and whether the
  // failure restored the previous config; a rejected write restores nothing
  // because it wrote nothing (#1675).
  const [problem, setProblem] = useState<string>();
  const [rolledBack, setRolledBack] = useState(false);

  const run = async <T extends { status: string; error?: string }>(
    fn: () => Promise<T>,
    verifyMs = 700,
  ): Promise<T | undefined> => {
    setPhase("applying");
    setDetail(undefined);
    setProblem(undefined);
    setRolledBack(false);
    try {
      const res = await fn();
      setPhase("checking");
      await new Promise((r) => setTimeout(r, verifyMs));
      if (res.status === "applied") {
        setPhase("done");
      } else {
        setPhase("failed");
        setDetail(res.error);
        setRolledBack(res.status === "rolled_back");
      }
      return res;
    } catch (e) {
      setPhase("failed");
      setDetail(e instanceof Error ? e.message : String(e));
      setProblem(e instanceof HttpError ? e.problem : undefined);
      return undefined;
    }
  };

  return {
    phase,
    detail,
    problem,
    rolledBack,
    busy: phase === "applying" || phase === "checking",
    run,
    clear: () => setPhase(undefined),
  };
}
