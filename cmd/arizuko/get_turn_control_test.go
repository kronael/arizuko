package main

import (
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store/turns"
)

func TestGetTurnControl(t *testing.T) {
	_, stores := openInstance(t)
	st := stores[resreg.SubsystemRoutd]
	breaker := turns.TurnControlState{Phase: "open", Episode: "outage", Reason: "rate_limit", NextProbeAt: time.Now().Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), st, nil, breaker); err != nil || !ok {
		t.Fatalf("open breaker: %v %v", ok, err)
	}
	frag, err := fragment(st, resreg.Lookup(resources.TurnControlName))
	if err != nil {
		t.Fatal(err)
	}
	out, err := resreg.EmitYAML(frag)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"turn_control:", "cause: rate_limit", "next_attempt_at:"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("yaml lacks %q:\n%s", want, out)
		}
	}
}

func TestApplyRefusesComputedResource(t *testing.T) {
	_, err := parseDocs("rows.yml", []byte("turn_control: []\n"))
	if err == nil || !strings.Contains(err.Error(), "no owner store") {
		t.Fatalf("err = %v", err)
	}
}
