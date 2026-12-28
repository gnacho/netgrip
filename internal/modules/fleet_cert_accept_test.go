package modules

import (
	"errors"
	"strings"
	"testing"
)

func TestAcceptFleetCertificate(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.set(func() { m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"} })
	p := newTLSPanel(t, m.server.Config.Handler)
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+p.host()+`","password":"ngt_owner"}`)
	wantOperable(t, "ap")
	p.swap(t)
	shown := p.fingerprint()
	wantCertificateChanged(t, "ap", shown)

	for _, bad := range []string{"", "AB:CD", strings.Repeat("zz", 32)} {
		if err := AcceptFleetCertificate("ap", bad); !errors.Is(err, ErrFleetFingerprint) {
			t.Fatalf("accept %q = %v", bad, err)
		}
	}
	if err := AcceptFleetCertificate("nobody", shown); !errors.Is(err, ErrFleetNodeNotFound) {
		t.Fatalf("unknown member = %v", err)
	}
	wantCertificateChanged(t, "ap", shown)

	// What is accepted is the certificate the owner saw, not whichever one
	// answers by then.
	p.swap(t)
	if err := AcceptFleetCertificate("ap", shown); err != nil {
		t.Fatal(err)
	}
	wantCertificateChanged(t, "ap", p.fingerprint())
	if got := p.credentials(); len(got) != 0 {
		t.Fatalf("a certificate nobody accepted was sent %q", got)
	}

	plainHex := strings.ToLower(strings.ReplaceAll(p.fingerprint(), ":", ""))
	if err := AcceptFleetCertificate("ap", plainHex); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "ap", p.fingerprint())
	if nodes, _ := ListFleet(); nodes[0].Problem != "" {
		t.Fatalf("the old problem is still listed: %+v", nodes[0])
	}
	wantOperable(t, "ap")
}

// Typing a member's password again follows the same rule, and a login that
// works leaves the fingerprint in place.
func TestAuthorizeFleetNodeKeepsTheCertificate(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	p := newTLSPanel(t, m.server.Config.Handler)
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+p.host()+`"}`)
	// Stored together with the credential, not on the login after it.
	if _, _, _, err := storeFleetNodeCredentials("ap", "", "root-secret"); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "ap", p.fingerprint())
	if err := AuthorizeFleetNode("ap", "", "root-secret"); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "ap", p.fingerprint())
	if err := AuthorizeFleetNode("ap", "", "root-secret"); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "ap", p.fingerprint())

	p.swap(t)
	if err := AuthorizeFleetNode("ap", "", "root-secret"); FleetErrorProblem(err) != "certificate_changed" {
		t.Fatalf("authorize = %v, want certificate_changed", err)
	}
	if got := p.credentials(); len(got) != 0 {
		t.Fatalf("the other certificate was sent %q", got)
	}
}

func TestLeavingAsSupersededManagerForgetsCertificates(t *testing.T) {
	path := fleetTokenWorld(t)
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"127.0.0.1:2","password":"ngt_owner","cert_sha256":"`+fingerprint([]byte("x"))+`"}`)
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SupersededBy = "gw2"
	if err := SaveFleetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := LeaveFleet(); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "ap", nil)
}

// A certificate accepted while the fleet is being handed over would be lost:
// the new manager starts from the members as they were when the handover
// began (#1760). It waits out the handover like every other member change.
func TestAcceptingACertificateCannotHappenDuringAHandover(t *testing.T) {
	path := fleetTokenWorld(t)
	known := fingerprint([]byte("old"))
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"127.0.0.1:2","password":"ngt_owner","cert_sha256":"`+known+`"}`)
	shown := fingerprint([]byte("new"))
	fleetMembersMu.Lock()
	err := AcceptFleetCertificate("ap", shown)
	fleetMembersMu.Unlock()
	if !errors.Is(err, ErrFleetHandoverBusy) {
		t.Fatalf("accept during a handover = %v, want it refused", err)
	}
	wantFingerprint(t, "ap", known)
	if err := AcceptFleetCertificate("ap", shown); err != nil {
		t.Fatalf("accept after the handover: %v", err)
	}
	wantFingerprint(t, "ap", shown)
}
