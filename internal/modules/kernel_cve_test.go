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
