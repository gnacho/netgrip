package modules

import "testing"

func TestBandFromFreq(t *testing.T) {
	cases := []struct {
		freq int
		want string
	}{
		{2412, "2g"},
		{2437, "2g"},
		{2472, "2g"},
		{5180, "5g"},
		{5500, "5g"},
		{5925, "6g"},
		{6115, "6g"},
		{0, ""},
		{900, ""},
		{2500, ""},
	}
	for _, tc := range cases {
		if got := bandFromFreq(tc.freq); got != tc.want {
			t.Errorf("bandFromFreq(%d) = %q, want %q", tc.freq, got, tc.want)
		}
	}
}

func TestUsteerWirelessByBand(t *testing.T) {
	prev := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prev })

	usteerNetworkFn = func() ([]UsteerAP, error) {
		return []UsteerAP{
			{Freq: 2437, Clients: []UsteerClient{{MAC: "AA:BB:CC:DD:EE:01", Signal: -60}}},
			{Freq: 5180, Clients: []UsteerClient{{MAC: "AA:BB:CC:DD:EE:02", Signal: -55}}},
			{Freq: 6115, Clients: []UsteerClient{{MAC: "AA:BB:CC:DD:EE:03", Signal: -50}}},
			// An AP whose frequency we cannot map contributes nothing rather
			// than a wrong band.
			{Freq: 0, Clients: []UsteerClient{{MAC: "AA:BB:CC:DD:EE:04", Signal: -70}}},
		}, nil
	}

	got := usteerWirelessByBand()
	want := map[string]string{
		"aa:bb:cc:dd:ee:01": "2g",
		"aa:bb:cc:dd:ee:02": "5g",
		"aa:bb:cc:dd:ee:03": "6g",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for mac, band := range want {
		if got[mac] != band {
			t.Errorf("%s = %q, want %q", mac, got[mac], band)
		}
	}
}

func TestUsteerWirelessByBandWithoutUsteer(t *testing.T) {
	prev := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prev })

	usteerNetworkFn = func() ([]UsteerAP, error) {
		return nil, errNoUsteer
	}
	if got := usteerWirelessByBand(); got != nil {
		t.Errorf("got %v, want nil when usteer is not there", got)
	}
}

// A nil error with no APs is a running usteer with nobody associated: an
// empty map, not nil, so the caller does not confuse it with "no source".
func TestUsteerWirelessByBandEmptyIsNotNil(t *testing.T) {
	prev := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prev })

	usteerNetworkFn = func() ([]UsteerAP, error) { return []UsteerAP{}, nil }
	if got := usteerWirelessByBand(); got == nil {
		t.Error("got nil, want an empty map")
	}
}

var errNoUsteer = errorString("usteer is not running on this router")

type errorString string

func (e errorString) Error() string { return string(e) }
