import type { ComponentType } from "react";
import type { LucideIcon } from "lucide-react";
import { BadgeCheck, Cable, ChartColumn, CircleArrowUp, Crown, EyeOff, Fan, FolderSymlink, Gauge, GitCompareArrows, Globe, HardDrive, Languages, Layers, ListChecks, Network, PackageCheck, PlugZap, Radio, RefreshCw, Rows3, Save, Search, ShieldAlert, ShieldCheck, Stethoscope, Tag, Usb, Waypoints, Wifi, Wrench } from "lucide-react";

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

/** Node cards collapsing into rows, which is what the fleet list does now. */
function FleetRowsDemo() {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between text-caption">
        <span className="font-medium text-text">Fleet</span>
        <span className="font-mono text-faint">3 nodes</span>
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

/** The language list cycling through its fifteen entries, each written in its own
 *  language, which is the point: you pick yours without reading English. */
function LanguagesDemo() {
  const langs = ["English", "Deutsch", "Español", "Français", "Bahasa Indonesia", "Italiano", "Português", "Türkçe", "Tiếng Việt", "Русский", "中文", "日本語", "한국어", "हिन्दी", "বাংলা"];
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between text-caption">
        <span className="font-medium text-text">Language</span>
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
    id: "restrictions-apply",
    version: "0.93.0",
    icon: ShieldAlert,
    title: "Blocks that looked applied now work",
    body: "MAC lists per port and the block rules in Firewall did not stop your devices, and blocking a wired device did not cut its Internet. Saved deny lists start blocking, and saved allow lists wait for you to confirm them. For blocks from an earlier version, set the ones on wired devices again, and open and save the Firewall rules marked router only.",
    pr: 1699,
  },
  {
    id: "why-no-internet",
    version: "0.93.0",
    icon: Search,
    title: "Why does this device have no Internet?",
    body: "Open a device in Clients to see what blocks it or slows it down, until when, and where to change it. You can check another date and time too. If a rule locks you out, run netgrip unlock over SSH.",
    pr: 1690,
  },
  {
    id: "fifteen-languages",
    version: "0.93.0",
    icon: Languages,
    title: "The panel speaks fifteen languages",
    body: "The help, the wizard and the warnings are translated too, and only the language you use is downloaded. The switcher is in System and on the login screen. If something sounds wrong in yours, please open an issue.",
    pr: 1653,
    Demo: LanguagesDemo,
  },
  {
    id: "fleet-tokens",
    version: "0.93.0",
    icon: ShieldCheck,
    title: "The fleet no longer stores passwords",
    body: "The manager keeps a token for each member instead of its root password, and remembers its certificate. If you renew a certificate or reinstall a member, accept the new one in Fleet.",
    pr: 1726,
  },
  {
    id: "portal-really-on",
    version: "0.93.0",
    icon: Wifi,
    title: "The guest portal is on only when it works",
    body: "The panel checks that the portal answers before saying it is on. The access code now stays when you turn it off. If you turned it off with an earlier version, save the code again.",
    pr: 1808,
  },
  {
    id: "limits-follow",
    version: "0.93.0",
    icon: Gauge,
    title: "Limits and quotas follow the device",
    body: "A speed limit or a quota stays with its device when the address changes. Removing the last limit no longer leaves the LAN capped at 1 Gbit/s.",
    pr: 1835,
  },
  {
    id: "openvpn-expiry",
    version: "0.93.0",
    icon: BadgeCheck,
    title: "OpenVPN certificates last longer",
    body: "New certificates last ten years, and the card warns before one expires. It also fixes servers that could reject every client six months after being created.",
    pr: 1740,
  },
  {
    id: "vlan-keeps-lan",
    version: "0.92.4",
    icon: Network,
    title: "Creating the first VLAN no longer takes the LAN down",
    body: "On 0.92.3 and earlier, creating the first VLAN from the panel cut every other port off, and the panel said it had worked. Now the rest of the ports move to their own VLAN in the same change, and the previous configuration comes back if the LAN does not. You also cannot take out of the LAN the port you are connected through.",
    pr: 1539,
  },
  {
    id: "vpn-out",
    version: "0.92.4",
    icon: Globe,
    title: "The whole house out through a VPN",
    body: "Import a WireGuard file, switch it on, and every device goes out through the tunnel and only through it. If the VPN drops, devices have no Internet until it comes back or you switch it off. For a hotel login page, a button opens the direct way out for five minutes.",
    pr: 1513,
  },
  {
    id: "remote-tunnel",
    version: "0.92.4",
    icon: Globe,
    title: "The app away from home, without a VPN",
    body: "Connect the router to an FRP server of yours and paired phones reach it from anywhere, even without a public address. Encrypted from the phone to the router, and off by default. It is in System.",
    pr: 1548,
  },
  {
    id: "repeater-connects",
    version: "0.92.4",
    icon: Radio,
    title: "Extend Wi-Fi connects, and says why when it does not",
    body: "The page saved the network and said Connected, but the router never joined it. It joins now, and shows the real state: connecting, no Internet, waiting for a login, or switched off after failed attempts. Networks saved before this version have to be added again.",
    pr: 1509,
  },
  {
    id: "upload-limits",
    version: "0.92.4",
    icon: Gauge,
    title: "Upload limits give the speed they say",
    body: "An upload limit of 50 or 100 Mbit/s left the device at 3 to 5. Limits now hold in both directions. Only hardware acceleration skips the limit of a device, and the card warns when it is on.",
    pr: 1546,
  },
  {
    id: "usb-wan-lan",
    version: "0.92.4",
    icon: Usb,
    title: "Internet over USB reaches your devices",
    body: "With a USB adapter or a modem as the uplink, the router had Internet and the devices behind it did not. It works now, and unplugging and plugging back needs no restart.",
    pr: 1543,
  },
  {
    id: "first-problem",
    version: "0.92.4",
    icon: Stethoscope,
    title: "Diagnostics names the first problem",
    body: "One fault used to show as four failures. The first real cause is now a sentence at the top, and the rest say what they are caused by. It also tests real Internet access, recognises a login page, and warns when the uplink uses the same addresses as your LAN.",
    pr: 1510,
  },
  {
    id: "fleet-manager",
    version: "0.92.4",
    icon: Crown,
    title: "Choose which router manages the fleet",
    body: "Any node can manage the fleet, not only the gateway. Handing it over needs a code from the new one, and there is a way to take over when the old one is gone.",
    pr: 1495,
  },
  {
    id: "poe-openwrt",
    version: "0.92.4",
    icon: PlugZap,
    title: "PoE on more switches, and schedules that are saved",
    body: "PoE ports can be controlled through realtek-poe and the kernel drivers. PoE schedules, the watchdog and port notes were never saved on any device, and now they are.",
    pr: 1537,
  },
  {
    id: "wireguard-at-home",
    version: "0.92.4",
    icon: ShieldCheck,
    title: "The same WireGuard profile at home and outside",
    body: "On routers with PPPoE, a phone connected to the home Wi-Fi could not use its own WireGuard profile. Now it works in both places.",
    pr: 1515,
  },
  {
    id: "fleet-batch-update",
    version: "0.92.4",
    icon: Layers,
    title: "Updating fleet nodes works, and several at once",
    body: "Updating a node from Fleet never went through: the node wanted an explicit confirmation the fleet did not send, and the page marked it updated anyway. Now a node only counts as updated once it answers on the new version. With two or more behind, Update all does them one at a time and stops at the first that does not come back. This router is never in the batch: it is offered last, on its own updates page.",
    pr: 1480,
  },
  {
    id: "heal-verify",
    version: "0.92.4",
    icon: BadgeCheck,
    title: "The post-upgrade repair checks the signature first",
    body: "When a firmware upgrade drops NetGrip, the router reinstalls it on the next boot. That step installed the downloaded package without checking it. It now verifies the package against the release's signed checksum, with the same key the self-updater uses, and installs nothing if the check fails.",
    pr: 1479,
  },
  {
    id: "l2-switch-chip",
    version: "0.92.4",
    icon: Network,
    title: "L2 clients include devices the switch chip learned",
    body: "On switches with a hardware switch chip, devices whose traffic never reaches the router's CPU were missing from the L2 client list: the entries the chip learns by itself were discarded as local. They are listed now, on their ports. The table is also read once instead of once per port, which on a 52-port switch took about a minute.",
    pr: 1488,
  },
  {
    id: "mesh-wireless-clients",
    version: "0.92.3",
    icon: Wifi,
    title: "Phones on another access point are wireless again",
    body: "On a gateway with access points behind it, every station associated to one of those APs showed up as a cable device: usteer was only asked about this router's own radios. The panel now reads the whole mesh from usteer, counts only real associations (not a phone that merely probed an AP) and puts each station on one AP. On the house network that moved 32 devices from cable to Wi-Fi.",
    pr: 1468,
  },
  {
    id: "idle-wired",
    version: "0.92.3",
    icon: Cable,
    title: "Quiet wired devices stop vanishing",
    body: "A wired device that rarely talks to the router, a managed switch for example, dropped out of Clients five minutes after its last packet while it was still up. It now stays listed as long as the router still has a live neighbor entry for it on the LAN. DHCP leases are deliberately not used for this: they outlive switched-off devices by hours and would have listed them as connected.",
    pr: 1469,
  },
  {
    id: "clients-search",
    version: "0.92.3",
    icon: Search,
    title: "The MAC stays in view, and search finds it any way you paste it",
    body: "Giving a device a type used to hide its MAC from the row. Both are shown now. The search matches a MAC with colons, dashes, dots or no separators at all, in any case, and matches the device type by the name you see on screen, in your language. Two types were also renamed: Gateway is now Networks, and NAS is now Storage.",
    pr: 1470,
  },
  {
    id: "upgrade-health",
    version: "0.92.3",
    icon: Stethoscope,
    title: "A firmware upgrade is checked after the reboot",
    body: "An upgrade used to be marked applied before the router even rebooted, and nothing looked again. Now the router's state is recorded just before flashing and compared after it comes back: release, uplink, packages and services enabled at boot. An upgrade that leaves the router without internet, or loses NetGrip or a package on the way, says so instead of passing in silence.",
    pr: 1452,
  },
  {
    id: "asu-progress",
    version: "0.92.3",
    icon: ListChecks,
    title: "Waiting for a firmware build shows where you are",
    body: "While the upgrade server builds a custom image, the panel now shows your real position in its queue and then the build phase, with the time spent in each, instead of a spinner with no end in sight.",
    pr: 1453,
  },
  {
    id: "guest-wifi-fixes",
    version: "0.92.3",
    icon: Waypoints,
    title: "Guest Wi-Fi works on both bands and no longer blips the main network",
    body: "On some routers guest clients got an address but no internet, and the 2.4 GHz guest network got no address at all. Both are fixed, and existing setups are repaired the next time guest Wi-Fi is saved. Turning guest Wi-Fi on or off also stops disconnecting everyone on the main network for a moment.",
    pr: 1460,
  },
  {
    id: "fan-stuck",
    version: "0.92.2",
    icon: Fan,
    title: "A fan that stopped says so",
    body: "A router with a fan can cook quietly: the temperature climbs, the panel shows the number and nobody reads it in time. The overview now warns when the fan is reporting a fault or when something asks it to spin and the tachometer stays at zero, with a link to the thermal page. A fan deliberately idle at low temperature is not an alarm, and a board without a tachometer is not judged at all.",
    pr: 1447,
  },
  {
    id: "maintenance-hub",
    version: "0.92.2",
    icon: Wrench,
    title: "Four pages come back to the menu",
    body: "Processes, Startup, Terminal and Certificate were parked out of the sidebar eleven days ago until their interface was polished, and the polishing never came up again. They were finished, and they were being compiled, translated and tested for nobody: even pasting their address landed you on the overview. They are back, as tabs of a new Maintenance entry under System.",
    pr: 1450,
  },
  {
    id: "update-defaults",
    version: "0.92.2",
    icon: PackageCheck,
    title: "Swapping a default package no longer blocks updates",
    body: "Replacing a default package, say wpad-basic-mbedtls for wpad-openssl, made the update check end in \"Checks reveal errors\" with nothing to do about it. The missing defaults are now detected and passed to the builder as ignored, both for the check and for the install. An upgrade that fails also stops disappearing in silence: the error is kept and shown on the update card.",
    pr: 1449,
  },
  {
    id: "selfupdate-fresh",
    version: "0.92.1",
    icon: RefreshCw,
    title: "The update card keeps up",
    body: "Update from the nightly scheduler, from a shell or in another tab and the card in Settings went on offering the install, button and all, while the notice at the top of the panel had already gone quiet. The whole window now shares one answer, rechecks it when you come back to the tab and every 15 minutes, and only offers a version that is not the one running.",
    pr: 1441,
  },
  {
    id: "selfupdate-prerelease",
    version: "0.92.1",
    icon: CircleArrowUp,
    title: "A preview sees its own release",
    body: "A router on a preview was never offered the finished version: 0.92.0-preview5 read as plain 0.92.0, so the updater stayed quiet and this gateway had to be moved by hand over SSH. A preview now loses to the release it leads up to. The -r1 OpenWrt adds when it rebuilds a package is deliberately left alone, since every router installed from the feed carries one.",
    pr: 1444,
  },
  {
    id: "fleet-rows",
    version: "0.92.0",
    icon: Rows3,
    title: "The fleet fits on one screen",
    body: "Nodes are rows inside the fleet card instead of a full card each, which takes a node from 224 px down to 54 px and the page from 2142 px to 1678 px. Nothing the card showed is gone, and fleet actions, roaming, Wi-Fi matching and drift now start above the fold.",
    pr: 1428,
    Demo: FleetRowsDemo,
  },
  {
    id: "fleet-wifi-pick",
    version: "0.92.0",
    icon: ListChecks,
    title: "Pick the network to copy",
    body: "Matching Wi-Fi across the fleet no longer asks you to type the SSID. It lists one row per network this router broadcasts, with its radios, band and channel, and clicking one fills the target SSID and preselects the security that network already runs.",
    pr: 1436,
  },
  {
    id: "fleet-drift",
    version: "0.92.0",
    icon: GitCompareArrows,
    title: "Drift on every node",
    body: "The gateway reads network, DHCP and firewall drift from every member at once, not only from the router you are on, and gives you the changed files, a diff per node and a new baseline per node. A node that does not answer counts as unreachable, never as clean.",
    pr: 1410,
  },
  {
    id: "kernel-fix-release",
    version: "0.92.0",
    icon: ShieldAlert,
    title: "The advisory says what to install",
    body: "A kernel security notice used to say \"fixed in 6.12.119\" and leave you to work out what that meant. It now names the OpenWrt release that carries the fix for this board, and says so plainly when the newest release is still short of it.",
    pr: 1438,
  },
  {
    id: "topology-names",
    version: "0.92.0",
    icon: Waypoints,
    title: "Names for an access point's clients",
    body: "On the network map, clients of a node that holds no leases of its own read as MAC addresses: 16 of 49 on the fleet this was measured against. The gateway now fills in the name, address and device type it knows for each one, and a name you typed beats the hostname the device chose for itself.",
    pr: 1431,
  },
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
