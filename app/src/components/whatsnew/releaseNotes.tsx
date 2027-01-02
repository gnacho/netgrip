import type { ComponentType } from "react";
import type { LucideIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { BadgeCheck, Bell, Cable, ChartColumn, CircleArrowUp, Crown, EyeOff, Fan, FolderSymlink, Gauge, GitCompareArrows, Globe, HardDrive, Languages, Layers, ListChecks, Network, PackageCheck, PlugZap, Radio, RefreshCw, Rows3, Save, Search, ShieldAlert, ShieldCheck, Smartphone, Sparkles, Stethoscope, Tag, Undo2, Usb, Waypoints, Wifi, Wrench } from "lucide-react";

/**
 * In-app release notes (#996), modelled on NetPulse's What's new: one card
 * per change, with a small animated demo where it helps. The title and body
 * of each card live in the language catalogs under whatsNew.notes, keyed by
 * id (#1874): one more language means one more entry in all fifteen catalogs.
 */
export interface ReleaseNote {
  id: string;
  /** Version the change landed in, without the leading v. */
  version: string;
  icon: LucideIcon;
  /** Pull request that shipped it. */
  pr?: number;
  Demo?: ComponentType;
}

/** Node cards collapsing into rows, which is what the fleet list does now. */
function FleetRowsDemo() {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between text-caption">
        <span className="font-medium text-text">{t("nav.fleet")}</span>
        <span className="font-mono text-faint">{t("whatsNew.demo.nodes")}</span>
      </div>
      <div className="flex flex-col gap-1.5">
        {[0, 1, 2].map((i) => (
          <span
            key={i}
            className="h-8 w-full rounded-md border border-border bg-surface-2"
            style={{ animation: `whatsnew-collapse 5s ${i * 0.3}s infinite` }}
          />
        ))}
      </div>
    </div>
  );
}

/** Small port strip that lights up one port at a time. */
function VlanDemo() {
  const { t } = useTranslation();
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
        <span>{t("whatsNew.demo.access")}</span>
        <span>{t("whatsNew.demo.link")}</span>
      </div>
    </div>
  );
}

/** Three daily copies where the oldest fades out as a new one arrives. */
function SnapshotDemo() {
  const { t } = useTranslation();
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
          <span className="text-caption text-faint">{i === 0 ? t("whatsNew.demo.oldest") : `D-${3 - i}`}</span>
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

/** The language list cycling through its fifteen entries, each written in its own
 *  language, which is the point: you pick yours without reading English. */
function LanguagesDemo() {
  const { t } = useTranslation();
  const langs = ["English", "Deutsch", "Español", "Français", "Bahasa Indonesia", "Italiano", "Português", "Türkçe", "Tiếng Việt", "Русский", "中文", "日本語", "한국어", "हिन्दी", "বাংলা"];
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between text-caption">
        <span className="font-medium text-text">{t("options.language")}</span>
        <span className="font-mono text-faint">15</span>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {langs.map((name, i) => (
          <span
            key={name}
            className="rounded-md border border-border bg-surface-2 px-2 py-1 text-caption text-muted"
            style={{ animation: `whatsnew-langs 6s ${i * 0.3}s infinite` }}
          >
            {name}
          </span>
        ))}
      </div>
    </div>
  );
}

export const RELEASE_NOTES: ReleaseNote[] = [
  {
    id: "upgrade-keeps-pairing",
    version: "0.93.2",
    icon: Smartphone,
    pr: 1939,
  },
  {
    id: "update-space",
    version: "0.93.2",
    icon: HardDrive,
    pr: 1934,
  },
  {
    id: "undo-reported",
    version: "0.93.1",
    icon: Undo2,
    pr: 1909,
  },
  {
    id: "update-rescue",
    version: "0.93.1",
    icon: CircleArrowUp,
    pr: 1894,
  },
  {
    id: "compare-live",
    version: "0.93.1",
    icon: GitCompareArrows,
    pr: 1905,
  },
  {
    id: "new-icon",
    version: "0.93.1",
    icon: Sparkles,
    pr: 1906,
  },
  {
    id: "restrictions-apply",
    version: "0.93.0",
    icon: ShieldAlert,
    pr: 1699,
  },
  {
    id: "why-no-internet",
    version: "0.93.0",
    icon: Search,
    pr: 1690,
  },
  {
    id: "fifteen-languages",
    version: "0.93.0",
    icon: Languages,
    pr: 1653,
    Demo: LanguagesDemo,
  },
  {
    id: "fleet-tokens",
    version: "0.93.0",
    icon: ShieldCheck,
    pr: 1726,
  },
  {
    id: "portal-really-on",
    version: "0.93.0",
    icon: Wifi,
    pr: 1808,
  },
  {
    id: "limits-follow",
    version: "0.93.0",
    icon: Gauge,
    pr: 1835,
  },
  {
    id: "openvpn-expiry",
    version: "0.93.0",
    icon: BadgeCheck,
    pr: 1740,
  },
  {
    id: "app-notifications",
    version: "0.93.0",
    icon: Bell,
    pr: 1638,
  },
  {
    id: "headscale-login",
    version: "0.93.0",
    icon: Waypoints,
    pr: 1552,
  },
  {
    id: "vlan-keeps-lan",
    version: "0.92.4",
    icon: Network,
    pr: 1539,
  },
  {
    id: "vpn-out",
    version: "0.92.4",
    icon: Globe,
    pr: 1513,
  },
  {
    id: "remote-tunnel",
    version: "0.92.4",
    icon: Globe,
    pr: 1548,
  },
  {
    id: "repeater-connects",
    version: "0.92.4",
    icon: Radio,
    pr: 1509,
  },
  {
    id: "upload-limits",
    version: "0.92.4",
    icon: Gauge,
    pr: 1546,
  },
  {
    id: "usb-wan-lan",
    version: "0.92.4",
    icon: Usb,
    pr: 1543,
  },
  {
    id: "first-problem",
    version: "0.92.4",
    icon: Stethoscope,
    pr: 1510,
  },
  {
    id: "fleet-manager",
    version: "0.92.4",
    icon: Crown,
    pr: 1495,
  },
  {
    id: "poe-openwrt",
    version: "0.92.4",
    icon: PlugZap,
    pr: 1537,
  },
  {
    id: "wireguard-at-home",
    version: "0.92.4",
    icon: ShieldCheck,
    pr: 1515,
  },
  {
    id: "fleet-batch-update",
    version: "0.92.4",
    icon: Layers,
    pr: 1480,
  },
  {
    id: "heal-verify",
    version: "0.92.4",
    icon: BadgeCheck,
    pr: 1479,
  },
  {
    id: "l2-switch-chip",
    version: "0.92.4",
    icon: Network,
    pr: 1488,
  },
  {
    id: "mesh-wireless-clients",
    version: "0.92.3",
    icon: Wifi,
    pr: 1468,
  },
  {
    id: "idle-wired",
    version: "0.92.3",
    icon: Cable,
    pr: 1469,
  },
  {
    id: "clients-search",
    version: "0.92.3",
    icon: Search,
    pr: 1470,
  },
  {
    id: "upgrade-health",
    version: "0.92.3",
    icon: Stethoscope,
    pr: 1452,
  },
  {
    id: "asu-progress",
    version: "0.92.3",
    icon: ListChecks,
    pr: 1453,
  },
  {
    id: "guest-wifi-fixes",
    version: "0.92.3",
    icon: Waypoints,
    pr: 1460,
  },
  {
    id: "fan-stuck",
    version: "0.92.2",
    icon: Fan,
    pr: 1447,
  },
  {
    id: "maintenance-hub",
    version: "0.92.2",
    icon: Wrench,
    pr: 1450,
  },
  {
    id: "update-defaults",
    version: "0.92.2",
    icon: PackageCheck,
    pr: 1449,
  },
  {
    id: "selfupdate-fresh",
    version: "0.92.1",
    icon: RefreshCw,
    pr: 1441,
  },
  {
    id: "selfupdate-prerelease",
    version: "0.92.1",
    icon: CircleArrowUp,
    pr: 1444,
  },
  {
    id: "fleet-rows",
    version: "0.92.0",
    icon: Rows3,
    pr: 1428,
    Demo: FleetRowsDemo,
  },
  {
    id: "fleet-wifi-pick",
    version: "0.92.0",
    icon: ListChecks,
    pr: 1436,
  },
  {
    id: "fleet-drift",
    version: "0.92.0",
    icon: GitCompareArrows,
    pr: 1410,
  },
  {
    id: "kernel-fix-release",
    version: "0.92.0",
    icon: ShieldAlert,
    pr: 1438,
  },
  {
    id: "topology-names",
    version: "0.92.0",
    icon: Waypoints,
    pr: 1431,
  },
  {
    id: "history-windows",
    version: "0.91.0",
    icon: ChartColumn,
    pr: 1284,
  },
  {
    id: "privacy-mode",
    version: "0.91.0",
    icon: EyeOff,
    pr: 1279,
    Demo: PrivacyDemo,
  },
  {
    id: "update-guard",
    version: "0.91.0",
    icon: ShieldCheck,
    pr: 1277,
  },
  {
    id: "doctor-fix",
    version: "0.91.0",
    icon: Stethoscope,
    pr: 1276,
  },
  {
    id: "quiet-flash",
    version: "0.91.0",
    icon: HardDrive,
    pr: 1273,
  },
  {
    id: "vlan-networks",
    version: "0.87.0",
    icon: Network,
    pr: 957,
    Demo: VlanDemo,
  },
  {
    id: "wizard-sharing",
    version: "0.87.0",
    icon: FolderSymlink,
    pr: 955,
  },
  {
    id: "fleet-usteer",
    version: "0.87.0",
    icon: Wifi,
    pr: 969,
  },
  {
    id: "client-name",
    version: "0.87.0",
    icon: Tag,
    pr: 994,
  },
  {
    id: "daily-snapshot",
    version: "0.87.0",
    icon: Save,
    pr: 983,
    Demo: SnapshotDemo,
  },
];

export const NOTE_VERSIONS: string[] = [...new Set(RELEASE_NOTES.map((n) => n.version))];
