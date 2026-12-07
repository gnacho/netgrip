package modules

import "testing"

func TestNormalizeBanipCountries(t *testing.T) {
	got, err := normalizeBanipCountries([]string{" ru ", "IR", "ru", "", "CN"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"CN", "IR", "RU"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("normalized = %v, want %v", got, want)
	}

	for _, bad := range []string{"R", "RUS", "R1", "r u", "*"} {
		if _, err := normalizeBanipCountries([]string{bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if got, err := normalizeBanipCountries(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty list = %v, %v; want empty and no error", got, err)
	}
}

func TestBanipCountryOps(t *testing.T) {
	ops := banipCountryOps([]string{"CN", "RU"})
	if len(ops) != 5 {
		t.Fatalf("ops = %+v, want delete, two adds, commit and reload", ops)
	}
	if ops[0].Kind != "uci_delete" || ops[0].Args[0] != "banip.global.ban_country" {
		t.Fatalf("first op = %+v, want the list reset", ops[0])
	}
	if ops[1].Kind != "uci_add_list" || ops[1].Args[1] != "CN" {
		t.Fatalf("second op = %+v", ops[1])
	}
	if ops[2].Kind != "uci_add_list" || ops[2].Args[1] != "RU" {
		t.Fatalf("third op = %+v", ops[2])
	}
	if ops[3].Kind != "uci_commit" || ops[3].Args[0] != "banip" {
		t.Fatalf("fourth op = %+v", ops[3])
	}
	if ops[4].Kind != "initd" || ops[4].Args[0] != "banip" || ops[4].Args[1] != "reload" {
		t.Fatalf("fifth op = %+v", ops[4])
	}

	empty := banipCountryOps(nil)
	if len(empty) != 3 || empty[0].Kind != "uci_delete" {
		t.Fatalf("empty list ops = %+v, want the delete, commit and reload", empty)
	}
}
