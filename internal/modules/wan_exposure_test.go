package modules

import "testing"

func TestClassifyWanAddress(t *testing.T) {
	cases := []struct {
		name string
		addr string
		want string
	}{
		{"public", "203.0.113.45", ExposurePublic},
		{"cg nat lower bound", "100.64.0.1", ExposureCGNAT},
		{"cg nat upper bound", "100.127.255.254", ExposureCGNAT},
		{"one below the cg nat range is private", "100.63.0.1", ExposurePublic},
		{"one above the cg nat range is public", "100.128.0.1", ExposurePublic},
		{"rfc1918 10", "10.0.0.1", ExposurePrivate},
		{"rfc1918 172.16", "172.16.5.4", ExposurePrivate},
		{"rfc1918 172.31", "172.31.255.254", ExposurePrivate},
		{"172.15 is not private", "172.15.0.1", ExposurePublic},
		{"172.32 is not private", "172.32.0.1", ExposurePublic},
		{"rfc1918 192.168", "192.168.1.50", ExposurePrivate},
		{"carrier range is never private", "100.100.100.100", ExposureCGNAT},
		{"empty", "", ExposureUnknown},
		{"garbage", "not-an-ip", ExposureUnknown},
		{"ipv6 is not judged here", "2001:db8::1", ExposureUnknown},
		{"link local", "169.254.1.1", ExposureUnknown},
		{"loopback", "127.0.0.1", ExposureUnknown},
		{"surrounding spaces", "  203.0.113.45  ", ExposurePublic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyWanAddress(tc.addr); got != tc.want {
				t.Errorf("ClassifyWanAddress(%q) = %q, want %q", tc.addr, got, tc.want)
			}
		})
	}
}

func TestAssessExposure(t *testing.T) {
	cases := []struct {
		name       string
		wan        string
		public     string
		kind       string
		mismatch   bool
		inbound    bool
		ddnsUselss bool
	}{
		{
			name: "public address the internet agrees with: nothing is broken",
			wan:  "203.0.113.45", public: "203.0.113.45",
			kind: ExposurePublic,
		},
		{
			name: "provider translation: the mismatch is real and inbound is gone",
			wan:  "100.72.9.14", public: "203.0.113.45",
			kind: ExposureCGNAT, mismatch: true, inbound: true, ddnsUselss: true,
		},
		{
			name: "another router in front: same consequences, different cause",
			wan:  "192.168.1.50", public: "203.0.113.45",
			kind: ExposurePrivate, mismatch: true, inbound: true, ddnsUselss: true,
		},
		{
			name: "private without a public check still says inbound is blocked",
			wan:  "192.168.1.50",
			kind: ExposurePrivate, inbound: true, ddnsUselss: true,
		},
		{
			name: "public but the internet sees another address: the report does not name a cause",
			wan:  "203.0.113.45", public: "198.51.100.7",
			kind: ExposurePublic, mismatch: true, ddnsUselss: true,
		},
		{
			name: "no address at all",
			wan:  "",
			kind: ExposureUnknown,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessExposure(tc.wan, tc.public)
			if got.Kind != tc.kind {
				t.Errorf("Kind = %q, want %q", got.Kind, tc.kind)
			}
			if got.Mismatch != tc.mismatch {
				t.Errorf("Mismatch = %v, want %v", got.Mismatch, tc.mismatch)
			}
			if got.InboundBlocked != tc.inbound {
				t.Errorf("InboundBlocked = %v, want %v", got.InboundBlocked, tc.inbound)
			}
			if got.Ipv4DdnsUseless != tc.ddnsUselss {
				t.Errorf("Ipv4DdnsUseless = %v, want %v", got.Ipv4DdnsUseless, tc.ddnsUselss)
			}
			if got.Address != tc.wan {
				t.Errorf("Address = %q, want %q", got.Address, tc.wan)
			}
			if tc.public != "" && got.PublicAddress != tc.public {
				t.Errorf("PublicAddress = %q, want %q", got.PublicAddress, tc.public)
			}
		})
	}
}
