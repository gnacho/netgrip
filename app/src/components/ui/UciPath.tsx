import { useState } from "react";
import { useTranslation } from "react-i18next";
import { copyText } from "../../lib/clipboard";

/**
 * UciPath (#1335) — la clave UCI real que escribe el control, en monospace
 * junto a su etiqueta.
 *
 * El panel enseñaba el nombre bonito de cada ajuste y nada más, así que para
 * comprobar un cambio por SSH había que adivinar dónde lo había escrito. Un
 * clic copia `uci get <clave>`, que es el comando con el que se verifica, no
 * solo la clave.
 *
 * Va dentro de un <label> en Field, de modo que el clic por defecto enfocaría
 * el input: de ahí el preventDefault.
 */
export function UciPath({ path }: { path: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      title={t("common.uciPathTitle", { path })}
      aria-label={t("common.uciPathTitle", { path })}
      onClick={async (e) => {
        e.preventDefault();
        e.stopPropagation();
        if (await copyText(`uci get ${path}`)) {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        }
      }}
      className="font-mono text-caption text-faint hover:text-muted transition-colors duration-[var(--dur-fast)] truncate max-w-[14rem]"
    >
      {copied ? t("common.copied") : path}
    </button>
  );
}
