package resources

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/onboarding"
)

func TestApplyGateWakesDeferredAdmission(t *testing.T) {
	raw := openMem(t)
	s := store.NewOver(raw)
	if err := onboarding.PutGate(s, "*", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := onboarding.InsertOnboarding(s, "chat", "sender"); err != nil {
		t.Fatal(err)
	}
	if err := onboarding.QueueOnboarding(s, "chat", "user", "*"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	work, err := onboarding.DueAdmissionGates(t.Context(), s, now)
	if err != nil || len(work) != 1 {
		t.Fatalf("initial work: %v %v", work, err)
	}
	if ids, err := onboarding.AdmitGate(t.Context(), s, work[0], now); err != nil || len(ids) != 0 {
		t.Fatalf("closed quota: %v %v", ids, err)
	}
	if work, err := onboarding.DueAdmissionGates(t.Context(), s, now); err != nil || len(work) != 0 {
		t.Fatalf("not deferred: %v %v", work, err)
	}
	backend := resreg.On(raw)
	if _, err := resreg.Apply(t.Context(), backend, resreg.SubsystemOnbod, onbodChecksum(t, raw), false, map[string]any{
		OnboardingGatesName: []OnboardingGatesRow{{Gate: "*", LimitPerDay: 1, Enabled: 1}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	work, err = onboarding.DueAdmissionGates(t.Context(), s, now)
	if err != nil || len(work) != 1 {
		t.Fatalf("apply failed to wake gate: %v %v", work, err)
	}
	if ids, err := onboarding.AdmitGate(t.Context(), s, work[0], now); err != nil || len(ids) != 1 || ids[0] != "chat" {
		t.Fatalf("admission: %v %v", ids, err)
	}
	if _, err := resreg.Apply(t.Context(), backend, resreg.SubsystemOnbod, onbodChecksum(t, raw), false, map[string]any{
		OnboardingGatesName: []OnboardingGatesRow{},
	}, nil); err != nil {
		t.Fatal(err)
	}
	work, err = onboarding.DueAdmissionGates(t.Context(), s, now)
	if err != nil || len(work) != 1 {
		t.Fatalf("delete failed to wake gate: %v %v", work, err)
	}
	if _, err := onboarding.AdmitGate(t.Context(), s, work[0], now); err != nil {
		t.Fatal(err)
	}
	if work, err := onboarding.DueAdmissionGates(t.Context(), s, now); err != nil || len(work) != 0 {
		t.Fatalf("deleted gate work remains: %v %v", work, err)
	}
}
