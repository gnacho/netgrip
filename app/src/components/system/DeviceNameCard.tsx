import { useEffect, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { RotateCcw, Save, Tag } from "lucide-react";
import { api } from "../../api";
import type { Board } from "../../types";
import { Button, Card, Field, Input, useToast } from "../ui";

const MAX_CHARS = 48;

/**
 * Nombre visible del router (#1496): una etiqueta libre guardada en la
 * configuración de NetGrip, la misma que ven las apps y la flota. El hostname
 * del sistema no se toca (sin espacios ni acentos, y moverlo cambia DNS y
 * mDNS).
 */
export function DeviceNameCard({ board, onBoardChange, index = 0 }: {
  board: Board | undefined;
  onBoardChange?: (b: Board) => void;
  index?: number;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const current = board?.display_name_custom ? (board.display_name ?? "") : "";
  const [value, setValue] = useState(current);
  const [busy, setBusy] = useState<"save" | "reset" | null>(null);

  useEffect(() => { setValue(current); }, [current]);

  const tooLong = [...value.trim()].length > MAX_CHARS;

  const apply = async (name: string, kind: "save" | "reset") => {
    if (!board) return;
    setBusy(kind);
    try {
      const res = await api.setDisplayName(name);
      onBoardChange?.({ ...board, ...res });
      setValue(res.display_name_custom ? res.display_name : "");
      push({ tone: "ok", text: kind === "reset" ? t("deviceName.resetDone") : t("deviceName.saved") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : t("action.failed") });
    } finally {
      setBusy(null);
    }
  };

  const save = (e: FormEvent) => {
    e.preventDefault();
    if (tooLong) return;
    void apply(value, "save");
  };

  if (!board) return <Card index={index}><div className="skeleton h-16" /></Card>;

  return (
    <Card index={index} title={t("deviceName.title")} icon={Tag}>
      <form onSubmit={save} className="flex flex-col gap-3">
        <p className="text-caption text-muted">{t("deviceName.help")}</p>
        <Field
          label={t("deviceName.label")}
          error={tooLong ? t("deviceName.tooLong", { max: MAX_CHARS }) : undefined}
          hint={t("deviceName.hint", { hostname: board.hostname, model: board.model })}
        >
          <Input
            value={value}
            onChange={(e) => setValue(e.target.value)}
            placeholder={board.hostname}
            maxLength={MAX_CHARS * 2}
            error={tooLong}
            className="pii"
          />
        </Field>
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" icon={Save} loading={busy === "save"}
            disabled={busy !== null || tooLong || value.trim() === current}>
            {t("deviceName.save")}
          </Button>
          {board.display_name_custom && (
            <Button type="button" variant="secondary" icon={RotateCcw} loading={busy === "reset"}
              disabled={busy !== null} onClick={() => void apply("", "reset")}>
              {t("deviceName.reset")}
            </Button>
          )}
        </div>
      </form>
    </Card>
  );
}
