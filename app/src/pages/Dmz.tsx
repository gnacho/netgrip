import { DMZCard } from "../components/firewall/DMZCard";

/** DMZ (#828): one LAN device gets every inbound port. It is the exception to
 *  every firewall rule, so it lives on its own tab inside Seguridad instead of
 *  under the rules editor, where it read as one more rule. */
export function DmzPage() {
  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <DMZCard index={0} />
    </div>
  );
}
