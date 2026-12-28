// Channels and widths the radio editor offers per band. The lists only
// suggest (the firmware validates): the field keeps whatever the radio has.
const CH_2G = ["auto", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"];
const CH_5G = ["auto", "36", "40", "44", "48", "52", "56", "60", "64", "100", "104",
  "108", "112", "116", "120", "124", "128", "132", "136", "140", "144", "149", "153", "157", "161", "165"];
// 6 GHz numbers its 20 MHz channels 1, 5, 9 ... 233.
const CH_6G = ["auto", ...Array.from({ length: 59 }, (_, i) => String(1 + 4 * i))];
const HT_2G = ["HT20", "HT40", "HE20", "HE40"];
const HT_5G = ["VHT20", "VHT40", "VHT80", "VHT160", "HE20", "HE40", "HE80", "HE160"];
const HT_6G = ["HE20", "HE40", "HE80", "HE160"];

export type RadioChoices = {
  channels: string[];
  htmodes: string[];
  /** The width a radio that reports no mode starts on. */
  defaultHtmode: string;
  /** i18n key of the band name. */
  bandLabel: string;
};

export function radioChoices(band: string): RadioChoices {
  if (band === "5g") {
    return { channels: CH_5G, htmodes: HT_5G, defaultHtmode: "HE80", bandLabel: "wifi.band5" };
  }
  if (band === "6g") {
    return { channels: CH_6G, htmodes: HT_6G, defaultHtmode: "HE80", bandLabel: "clients.band6g" };
  }
  if (band === "60g") {
    // 60 GHz has its own channels and modes this panel does not know, and
    // offering the 2.4 GHz list was simply wrong (#1671): the input keeps
    // whatever the radio has.
    return { channels: [], htmodes: [], defaultHtmode: "", bandLabel: "wifi.band60g" };
  }
  return { channels: CH_2G, htmodes: HT_2G, defaultHtmode: "HE20", bandLabel: "wifi.band24" };
}
