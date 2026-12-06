package onboarding

import (
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"maps"
	"testing"
	"time"
)

func TestOnboardingSenderPersistsAndArchives(t *testing.T) {
	s := storetest.OpenMem(t)
	const chat = "discord:dm/456"
	const sender = "discord:user/123"
	if _, err := InsertOnboarding(s, chat, ""); err == nil {
		t.Fatal("empty sender accepted")
	}
	if _, err := InsertOnboarding(s, chat, sender); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOnboarding(s, chat, "github:alice"); err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(admissionItem(t, s, chat).Attrs)
	delete(before, objstore.IndexRevision)
	if _, err := InsertOnboarding(s, chat, "discord:user/other"); err != nil {
		t.Fatal(err)
	}
	if after := withoutIndexRevision(admissionItem(t, s, chat).Attrs); !maps.Equal(before, after) {
		t.Fatalf("repeat miss changed sender or verdict: %v -> %v", before, after)
	}
	rows, err := ListOnboarding(s, "")
	if err != nil || len(rows) != 1 || rows[0].Sender != sender {
		t.Fatalf("onboarding rows = %v, %v", rows, err)
	}
	archive, err := ExportOnboarding(t.Context(), s)
	if err != nil || len(archive) != 1 || archive[0].Sender != sender {
		t.Fatalf("onboarding archive = %v, %v", archive, err)
	}
	restored := storetest.OpenMem(t)
	if _, err := ImportOnboarding(t.Context(), restored, archive); err != nil {
		t.Fatal(err)
	}
	if got := withoutIndexRevision(admissionItem(t, restored, chat).Attrs); !maps.Equal(before, got) {
		t.Fatalf("restored onboarding = %v, want %v", got, before)
	}
}

func TestInsertOnboardingSenderPreservesVerdicts(t *testing.T) {
	for _, status := range []string{schema.StatusAwaitingMessage, schema.StatusQueued, schema.StatusApproved, statusRefused} {
		t.Run(status, func(t *testing.T) {
			s := storetest.OpenMem(t)
			row := OnboardingRow{
				JID: "discord:dm/456", Status: status, UserSub: "github:alice", Gate: "*",
				Created: schema.OnbodTS(time.Now()), PromptedAt: schema.OnbodTS(time.Now()),
				QueuedAt: schema.OnbodTS(time.Now()), AdmittedAt: schema.OnbodTS(time.Now()),
			}
			if _, err := ImportOnboarding(t.Context(), s, []OnboardingRow{row}); err != nil {
				t.Fatal(err)
			}
			want := withoutIndexRevision(admissionItem(t, s, row.JID).Attrs)
			want[schema.AttrOnbSender] = "discord:user/123"
			if status == schema.StatusAwaitingMessage {
				delete(want, schema.AttrOnbPromptedAt)
			}
			if _, err := InsertOnboarding(s, row.JID, "discord:user/123"); err != nil {
				t.Fatal(err)
			}
			if _, err := InsertOnboarding(s, row.JID, "discord:user/other"); err != nil {
				t.Fatal(err)
			}
			if got := withoutIndexRevision(admissionItem(t, s, row.JID).Attrs); !maps.Equal(got, want) {
				t.Fatalf("backfilled onboarding = %v, want %v", got, want)
			}
		})
	}
}

func TestInsertOnboardingResolvesSenderAndRearmsGreeting(t *testing.T) {
	s := storetest.OpenMem(t)
	row := OnboardingRow{
		JID: "discord:dm/456", Status: schema.StatusAwaitingMessage,
		Created: schema.OnbodTS(time.Now()), PromptedAt: schema.OnbodTS(time.Now()),
	}
	if _, err := ImportOnboarding(t.Context(), s, []OnboardingRow{row}); err != nil {
		t.Fatal(err)
	}
	if _, err := InsertOnboarding(s, row.JID, "discord:user/123"); err != nil {
		t.Fatal(err)
	}
	got := admissionItem(t, s, row.JID).Attrs
	if _, prompted := got[schema.AttrOnbPromptedAt]; prompted || got[schema.AttrOnbSender] != "discord:user/123" {
		t.Fatalf("resolved admission = %v", got)
	}
}

func withoutIndexRevision(attrs map[string]string) map[string]string {
	attrs = maps.Clone(attrs)
	delete(attrs, objstore.IndexRevision)
	return attrs
}
