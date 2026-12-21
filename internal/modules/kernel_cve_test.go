package modules

import "testing"

func TestParseKernelVersion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want [3]int
		ok   bool
	}{
		{"6.12.112", [3]int{6, 12, 112}, true},
		{"6.12.112-cachyos", [3]int{6, 12, 112}, true},
		{"6.12", [3]int{6, 12, 0}, true},
		{" 5.10.275\n", [3]int{5, 10, 275}, true},
		{"", [3]int{}, false},
		{"snapshot", [3]int{}, false},
	} {
		got, ok := parseKernelVersion(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseKernelVersion(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCVEFindingsFor(t *testing.T) {
	t.Run("vulnerable 6.12", func(t *testing.T) {
		probe := cveFindingsFor("6.12.112")
		if len(probe.Findings) != 1 {
			t.Fatalf("findings = %+v, want one", probe.Findings)
		}
		f := probe.Findings[0]
		if f.ID != "CVE-2026-139281" || f.FixedIn != "6.12.119" || !f.Updatable {
			t.Fatalf("finding = %+v", f)
		}
	})

	t.Run("fixed 6.12", func(t *testing.T) {
		if got := cveFindingsFor("6.12.119"); len(got.Findings) != 0 {
			t.Fatalf("findings = %+v, want none at the fixed version", got.Findings)
		}
		if got := cveFindingsFor("6.12.130"); len(got.Findings) != 0 {
			t.Fatalf("findings = %+v, want none above the fixed version", got.Findings)
		}
	})

	t.Run("other maintained branch", func(t *testing.T) {
		if got := cveFindingsFor("6.1.190"); len(got.Findings) != 1 || got.Findings[0].FixedIn != "6.1.193" {
			t.Fatalf("findings = %+v, want the 6.1 fix", got.Findings)
		}
	})

	t.Run("branch not in the table is unknown, not safe", func(t *testing.T) {
		probe := cveFindingsFor("4.14.300")
		if len(probe.Findings) != 1 || probe.Findings[0].Updatable {
			t.Fatalf("findings = %+v, want one non-updatable finding", probe.Findings)
		}
	})

	t.Run("unparseable kernel", func(t *testing.T) {
		if got := cveFindingsFor("weird"); len(got.Findings) != 0 || got.Kernel != "weird" {
			t.Fatalf("probe = %+v, want empty findings with the kernel kept", got)
		}
	})
}

// TestKernelCVEStateTellsClearFromUnknown is the hole #1426 found while
// building the card: an empty Findings list meant both "tracked and patched"
// and "nothing could be read from this kernel string", so a card driven by
// len(findings) would have rendered an unreadable kernel as safe. The rule
// written on KernelCVEFinding.Updatable - never "safe" when it cannot be told
// - has to hold for the whole answer too.
func TestKernelCVEStateTellsClearFromUnknown(t *testing.T) {
	cases := []struct {
		name   string
		kernel string
		state  string
	}{
		// 6.12.112 is before the 6.12.119 the table asks for: the measured
		// case on a live gateway running 25.12.6.
		{"exposed on a tracked branch", "6.12.112", KernelCVEExposed},
		{"patched on a tracked branch", "6.12.119", KernelCVEClear},
		{"past the fix", "6.12.122", KernelCVEClear},
		// A branch the table says nothing about: not safe, not exposed.
		{"branch not in the table", "6.14.3", KernelCVEUnknown},
		// The two that used to look exactly like "patched".
		{"unreadable version string", "unknown", KernelCVEUnknown},
		{"empty", "", KernelCVEUnknown},
		// A vendor suffix is not an obstacle: only the upstream numbers count.
		{"vendor suffix", "6.12.112-r1", KernelCVEExposed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := cveFindingsFor(tc.kernel)
			if probe.State != tc.state {
				t.Fatalf("kernel %q: state=%q, want %q (findings=%d)",
					tc.kernel, probe.State, tc.state, len(probe.Findings))
			}
			if probe.State == KernelCVEClear && len(probe.Findings) != 0 {
				t.Fatalf("clear with %d findings", len(probe.Findings))
			}
			if probe.State == KernelCVEExposed {
				if len(probe.Findings) == 0 {
					t.Fatal("exposed with no finding to show")
				}
				for _, f := range probe.Findings {
					if f.Updatable && f.FixedIn == "" {
						t.Fatalf("%s is actionable but names no fixed version", f.ID)
					}
				}
			}
		})
	}
}

// TestKernelCVEEmptyFindingsAreNotEnough pins the reason the field exists: two
// probes with the same empty Findings must not read the same.
func TestKernelCVEEmptyFindingsAreNotEnough(t *testing.T) {
	patched := cveFindingsFor("6.12.119")
	unreadable := cveFindingsFor("not-a-version")
	if len(patched.Findings) != 0 || len(unreadable.Findings) != 0 {
		t.Fatalf("both should have no findings: %d / %d", len(patched.Findings), len(unreadable.Findings))
	}
	if patched.State == unreadable.State {
		t.Fatalf("a patched kernel and an unreadable one report the same state: %q", patched.State)
	}
}
