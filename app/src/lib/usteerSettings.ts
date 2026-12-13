import type { UsteerProfile, UsteerSettings } from "../types";

/**
 * Turns a node's read-only profile into the payload the apply endpoint wants.
 * Used both by the per-node "match this router" button on the status card
 * and by the alert bell's "match all" action, so both send the same thing.
 */
export function settingsFromProfile(profile: UsteerProfile): UsteerSettings {
  return {
    aggressiveness: profile.aggressiveness,
    band_steering_threshold: profile.band_steering_threshold,
    band_steering_interval: profile.band_steering_interval,
    band_steering_min_snr: profile.band_steering_min_snr,
    signal_diff_threshold: profile.signal_diff_threshold,
    roam_scan_snr: profile.roam_scan_snr,
    ssid_list: profile.ssid_list,
    aggressiveness_mac_list: profile.aggressiveness_mac_list,
  };
}
