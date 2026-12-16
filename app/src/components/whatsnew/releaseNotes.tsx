import type { ComponentType } from "react";
import type { LucideIcon } from "lucide-react";
import { ChartColumn, EyeOff, FolderSymlink, HardDrive, Network, Save, ShieldCheck, Stethoscope, Tag, Wifi } from "lucide-react";

/**
 * In-app release notes (#996), modelled on NetPulse's What's new: one card
 * per change, with a small animated demo where it helps. The copy is English
 * on purpose: release notes are written in English and are not translated.
 */
export interface ReleaseNote {
  id: string;
  /** Version the change landed in, without the leading v. */
  version: string;
  icon: LucideIcon;
  title: string;
  body: string;
  /** Pull request that shipped it. */
  pr?: number;
  Demo?: ComponentType;
}

/** Small port strip that lights up one port at a time. */
function VlanDemo() {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between text-caption">
        <span className="font-medium text-text">VLAN 20</span>
        <span className="font-mono text-faint">192.168.20.1/24</span>
      </div>
      <div className="flex gap-1.5">
        {[0, 1, 2, 3].map((i) => (
          <span
            key={i}
            className="h-6 flex-1 rounded-md border border-border bg-surface-2"
            style={{ animation: `whatsnew-port 4s ${i * 0.35}s infinite` }}
          />
        ))}
      </div>
      <div className="flex justify-between text-caption text-faint">
        <span>access</span>
        <span>link</span>
      </div>
    </div>
  );
}

/** Three daily copies where the oldest fades out as a new one arrives. */
function SnapshotDemo() {
  return (
    <div className="flex items-end gap-2">
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="flex flex-1 flex-col items-center gap-1">
          <span
            className="h-10 w-full rounded-md border border-border bg-surface-2"
            style={{
              animation: i === 0
                ? "whatsnew-fade 6s 0s infinite"
                : `whatsnew-fade 6s ${(i - 1) * 0.6}s infinite`,
            }}
          />
          <span className="text-caption text-faint">{i === 0 ? "oldest" : `D-${3 - i}`}</span>
        </div>
      ))}
    </div>
  );
}

/** Address and MAC where one is blurred: the privacy toggle's whole point. */
function PrivacyDemo() {
  return (
    <div className="flex flex-col gap-1">
      <span className="font-mono text-small text-text">aa:bb:cc:dd:ee:ff</span>
      <span className="font-mono text-small text-text" style={{ filter: "blur(5px)" }}>
        aa:bb:cc:dd:ee:ff
      </span>
    </div>
  );
}

export const RELEASE_NOTES: ReleaseNote[] = [
  {
    id: "history-windows",
    version: "0.91.0",
    icon: ChartColumn,
    title: "A week and a month of history",
    body: "The traffic chart now answers 7 days and 30 days from two coarser rings folded from the same samples, so the history still fits a router's flash. 1h and 24h work as before, with live as its own button.",
    pr: 1284,
  },
  {
    id: "privacy-mode",
    version: "0.91.0",
    icon: EyeOff,
    title: "Blurred screenshots",
    body: "A toggle in the header blurs addresses, names and SSIDs across the panel for screenshots, off by default and remembered per browser. It blurs for display only: the values stay in the API.",
    pr: 1279,
    Demo: PrivacyDemo,
  },
  {
    id: "update-guard",
    version: "0.91.0",
    icon: ShieldCheck,
    title: "An update that can come back",
    body: "The version is confirmed after the restart and recorded as not taken when it does not come back; a detached watchdog restores the previous binary once if the panel never answers.",
    pr: 1277,
  },
  {
    id: "doctor-fix",
    version: "0.91.0",
    icon: Stethoscope,
    title: "The doctor says what fixes it",
    body: "netgrip doctor now prints what each missing package enables and the exact command for the router's own package manager, instead of a list of bare names.",
    pr: 1276,
  },
  {
    id: "quiet-flash",
    version: "0.91.0",
    icon: HardDrive,
    title: "Less writing on the flash",
    body: "The history ring lives in RAM and reaches the overlay every 30 minutes and once on a clean stop, written atomically, instead of rewriting the whole file every five minutes.",
    pr: 1273,
  },
  {
    id: "vlan-networks",
    version: "0.87.0",
    icon: Network,
    title: "VLANs are networks now",
    body: "Create a VLAN in Ports and the panel builds the whole thing: the switch membership, a static interface, its DHCP server and a firewall zone. Pick ports as access or link, and roll back in one click if anything fails.",
    pr: 957,
    Demo: VlanDemo,
  },
  {
    id: "wizard-sharing",
    version: "0.87.0",
    icon: FolderSymlink,
    title: "The wizard finishes sharing",
    body: "The storage step installed Samba and DLNA and left them off. It now turns both on and lets you choose the folders from the mounted disks.",
    pr: 955,
  },
  {
    id: "fleet-usteer",
    version: "0.87.0",
    icon: Wifi,
    title: "Steering across the fleet",
    body: "Check every node for 802.11k/v/r, mobility domains and peers, then apply the usteer settings from one place, with a snapshot and rollback per node. Batch reboot, shared SQM, an offline monitor and email alerts came along.",
    pr: 969,
  },
  {
    id: "client-name",
    version: "0.87.0",
    icon: Tag,
    title: "One name per client",
    body: "Rename a client from any node and the name is stored on the gateway as its DHCP reservation, so it reads the same everywhere. An access point lists its own clients with those names.",
    pr: 994,
  },
  {
    id: "daily-snapshot",
    version: "0.87.0",
    icon: Save,
    title: "A configuration copy a day",
    body: "The router takes a snapshot every day on its own and keeps the last three. The drift notice now takes you to the copies, not to Diagnostics.",
    pr: 983,
    Demo: SnapshotDemo,
  },
];

export const NOTE_VERSIONS: string[] = [...new Set(RELEASE_NOTES.map((n) => n.version))];
