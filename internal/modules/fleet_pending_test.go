package modules

import "testing"

func TestApplyFleetRosterKeepsPendingRevocations(t *testing.T) {
	fleetTokenWorld(t)
	queued := []FleetPendingRevocation{{Address: "192.168.1.50:8090", Token: "ngt_queued_token"}}
	if err := SaveFleetConfig(FleetConfig{
		ManagedBy: "gw",
		Nodes: []FleetNode{
			{ID: "gw", Name: "Gateway", Address: "192.168.1.1:8090", FleetToken: "ngt_read"},
		},
		PendingRevocations: queued,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFleetRoster(FleetRoster{
		ManagedBy: "gw",
		Nodes: []FleetRosterNode{
			{ID: "gw", Name: "Gateway", Address: "192.168.1.1:8090", FleetToken: "ngt_read"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.PendingRevocations) != 1 || cfg.PendingRevocations[0].Token != queued[0].Token {
		t.Fatalf("pending revocations after a roster = %+v, want %+v", cfg.PendingRevocations, queued)
	}
}

func TestHandoverKeepsPendingRevocationsOnBothSides(t *testing.T) {
	p := newHandoverPair(t)
	oldQueued := FleetPendingRevocation{Address: "192.168.1.50:8090", Token: "ngt_queued_old"}
	oldCfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	oldCfg.PendingRevocations = []FleetPendingRevocation{oldQueued}
	if err := SaveFleetConfig(oldCfg); err != nil {
		t.Fatal(err)
	}
	code := p.claim("")
	newQueued := FleetPendingRevocation{Address: "192.168.1.51:8090", Token: "ngt_queued_new"}
	p.asNew(func() {
		cfg, err := LoadFleetConfig()
		if err != nil {
			t.Fatal(err)
		}
		cfg.PendingRevocations = []FleetPendingRevocation{newQueued}
		if err := SaveFleetConfig(cfg); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	old, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(old.PendingRevocations) != 1 || old.PendingRevocations[0].Token != oldQueued.Token {
		t.Fatalf("old manager lost pending revocations: %+v", old.PendingRevocations)
	}
	nc := p.newConfig()
	if len(nc.PendingRevocations) != 1 || nc.PendingRevocations[0].Token != newQueued.Token {
		t.Fatalf("new manager lost pending revocations: %+v", nc.PendingRevocations)
	}
}

func TestTakeoverKeepsPendingRevocations(t *testing.T) {
	w := newTakeoverWorld(t)
	queued := FleetPendingRevocation{Address: "192.168.1.50:8090", Token: "ngt_queued_token"}
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.PendingRevocations = []FleetPendingRevocation{queued}
	if err := SaveFleetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	w.takeOver()
	got, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PendingRevocations) != 1 || got.PendingRevocations[0].Token != queued.Token {
		t.Fatalf("pending revocations after a takeover = %+v, want %+v", got.PendingRevocations, queued)
	}
}
