package modules

import (
	"errors"
	"testing"
)

// A forward refused before anything is written carries the stable problem
// code the web translates, not only an English sentence (#1675).
func TestFwdConflictCarriesAProblemCode(t *testing.T) {
	const sameHost, otherHost = "192.168.1.10", "192.168.1.20"
	for _, tc := range []struct {
		name     string
		existing FwdRule
		editing  string
		target   string
		srcDport string
		destIP   string
		proto    string
		want     string
	}{
		{
			name:     "another host takes the same port and protocol",
			existing: FwdRule{Section: fwdSecA, SrcDport: "8080", DestIP: sameHost, Proto: "tcp"},
			target:   fwdSection("8080", otherHost), srcDport: "8080", destIP: otherHost, proto: "tcp",
			want: FwdConflictDuplicate,
		},
		{
			name:     "the other protocol to the same host",
			existing: FwdRule{Section: fwdSecA, SrcDport: "8080", DestIP: sameHost, Proto: "tcp"},
			target:   fwdSection("8080", sameHost), srcDport: "8080", destIP: sameHost, proto: "udp",
			want: FwdConflictSameHost,
		},
		{
			name:     "the section belongs to a rule of another port",
			existing: FwdRule{Section: fwdSecA, SrcDport: "9090", DestIP: otherHost, Proto: "tcp"},
			target:   fwdSecA, srcDport: "8080", destIP: sameHost, proto: "tcp",
			want: FwdConflictSectionInUse,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fwdConflict([]FwdRule{tc.existing}, tc.editing, tc.target, tc.srcDport, tc.destIP, tc.proto)
			var conflict *FwdConflictError
			if !errors.As(err, &conflict) {
				t.Fatalf("err = %v, want *FwdConflictError", err)
			}
			if conflict.Problem != tc.want {
				t.Fatalf("problem = %q, want %q", conflict.Problem, tc.want)
			}
			if conflict.Error() == "" || conflict.Error() == "a rule" {
				t.Fatalf("empty message for %s", tc.name)
			}
		})
	}
}
