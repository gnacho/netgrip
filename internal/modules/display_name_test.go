package modules

import (
	"errors"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

func TestNormalizeDisplayName(t *testing.T) {
	cases := []struct {
		in, want string
		err      error
	}{
		{"  Salón  ", "Salón", nil},
		{"Desván AP 2", "Desván AP 2", nil},
		{"", "", nil},
		{"   ", "", nil},
		{strings.Repeat("ñ", 48), strings.Repeat("ñ", 48), nil},
		{strings.Repeat("ñ", 49), "", ErrDisplayNameTooLong},
		{"two\nlines", "", ErrDisplayNameInvalid},
		{"tab\there", "", ErrDisplayNameInvalid},
		{"a;reboot", "", ErrDisplayNameInvalid},
		{"a`id`", "", ErrDisplayNameInvalid},
		{"bad\xffutf8", "", ErrDisplayNameInvalid},
	}
	for _, c := range cases {
		got, err := NormalizeDisplayName(c.in)
		if !errors.Is(err, c.err) || got != c.want {
			t.Errorf("NormalizeDisplayName(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
		}
	}
}

// Characters are counted, not bytes: 48 accented letters are 96 bytes and
// still a valid name.
func TestDisplayNameLimitCountsRunes(t *testing.T) {
	if _, err := NormalizeDisplayName(strings.Repeat("é", DisplayNameMaxRunes)); err != nil {
		t.Fatalf("48 runes refused: %v", err)
	}
}

func TestEffectiveDisplayNameFallsBackToHostname(t *testing.T) {
	fakeUci(t, nil)
	if name, custom := EffectiveDisplayName("AX9000"); name != "AX9000" || custom {
		t.Fatalf("no option: got %q custom=%v, want the hostname", name, custom)
	}
	fakeUci(t, map[string]string{displayNameUCI: "Salón"})
	if name, custom := EffectiveDisplayName("AX9000"); name != "Salón" || !custom {
		t.Fatalf("option set: got %q custom=%v, want the stored label", name, custom)
	}
}

func TestSetDisplayNameOps(t *testing.T) {
	var got [][]executor.Op
	SetDisplayNameWriteForTest(t, func(ops []executor.Op) error {
		got = append(got, ops)
		return nil
	})

	fakeUci(t, nil)
	if err := SetDisplayName("  Salón "); err != nil {
		t.Fatal(err)
	}
	// Resetting with nothing stored writes nothing.
	if err := SetDisplayName(""); err != nil {
		t.Fatal(err)
	}
	fakeUci(t, map[string]string{displayNameUCI: "Salón"})
	if err := SetDisplayName(" "); err != nil {
		t.Fatal(err)
	}
	if err := SetDisplayName("x\x00"); !errors.Is(err, ErrDisplayNameInvalid) {
		t.Fatalf("control char: err = %v", err)
	}

	if len(got) != 2 {
		t.Fatalf("writes = %v, want a set and a delete", got)
	}
	if op := got[0][0]; op.Kind != "uci_set" || op.Args[0] != displayNameUCI || op.Args[1] != "Salón" {
		t.Errorf("set op = %+v", op)
	}
	if op := got[1][0]; op.Kind != "uci_delete" || op.Args[0] != displayNameUCI {
		t.Errorf("reset op = %+v", op)
	}
	for _, ops := range got {
		for _, op := range ops {
			if err := executor.Validate(op); err != nil {
				t.Errorf("executor refuses %+v: %v", op, err)
			}
		}
	}
}
