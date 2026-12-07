package modules

import "testing"

func TestParseRadarLog(t *testing.T) {
	const log = `Mon Dec  7 09:14:02 2026 kern.warn kernel: [12345.678] ath10k_pci 0000:01:00.0: DFS radar detected on 5260 MHz
Mon Dec  7 09:14:03 2026 daemon.notice hostapd: wlan1: DFS-RADAR-DETECTED freq=5260 chan=52
Mon Dec  7 10:20:11 2026 kern.warn kernel: [13000.100] ath11k c000000.wifi: radar detected on channel 100
Mon Dec  7 10:20:12 2026 kern.warn kernel: [13001.200] mt7915e 0000:02:00.0: radar detected on channel 116
Mon Dec  7 10:25:00 2026 daemon.info netgrip: nothing to see here
Mon Dec  7 10:30:00 2026 kern.info kernel: [13100.000] wlan0: connected to test
`
	got := parseRadarLog(log, 10)
	if len(got) != 4 {
		t.Fatalf("events = %d, want 4: %+v", len(got), got)
	}
	// Newest first: the last detection in the log comes out first.
	if got[0].Channel != 116 || got[0].FreqMHz != 0 {
		t.Errorf("first event = %+v, want channel 116 from mt76", got[0])
	}
	if got[1].Channel != 100 || got[1].Device != "c000000" {
		t.Errorf("second event = %+v, want channel 100 on c000000", got[1])
	}
	if got[2].Channel != 52 || got[2].FreqMHz != 5260 {
		t.Errorf("third event = %+v, want chan=52 freq=5260 from hostapd", got[2])
	}
	if got[3].FreqMHz != 5260 || got[3].Channel != 0 {
		t.Errorf("fourth event = %+v, want 5260 MHz from ath10k", got[3])
	}
	if got[3].Time != "Mon Dec  7 09:14:02 2026" {
		t.Errorf("time = %q, want the syslog timestamp", got[3].Time)
	}
}

func TestParseRadarLogLimitAndEmpty(t *testing.T) {
	if got := parseRadarLog("", 10); len(got) != 0 {
		t.Fatalf("empty log gave %d events", len(got))
	}
	log := ""
	for i := 0; i < 15; i++ {
		log += "radar detected on channel 52\n"
	}
	if got := parseRadarLog(log, 3); len(got) != 3 {
		t.Fatalf("limit ignored: got %d events", len(got))
	}
}
