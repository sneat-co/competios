package competios

import (
	"errors"
	"testing"
	"time"
)

func TestEventRosterSupersessionRejectsCorruptIdentityAndCycles(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	policy := EventRosterPolicy{Roles: []EventRosterRolePolicy{{Role: "one", ExactCount: 1}, {Role: "two", ExactCount: 1}}}
	old, err := NewEventRosterSnapshot("old", "target", "party", "slot", policy, []EventRosterMember{{UserID: "creator", Role: "one", CreatorProgrammeRecordID: "record"}, {UserID: "champion", Role: "two", QualificationRelationID: "relation-old"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	old.EntryID = "entry"
	valid := old
	valid.ID = "new"
	valid.SupersedesID = old.ID
	valid.CorrectionReason = "source corrected"
	valid.CorrectionCommandID = "correct"
	valid.CorrectionActorID = "organiser"
	valid.AuthorityEvidenceID = "authority"
	valid.CorrectedAt = now.Add(time.Minute)
	valid.Members[1] = EventRosterMember{UserID: "replacement", Role: "two", QualificationRelationID: "relation-new"}
	if err := (EventRosterBook{Snapshots: []EventRosterSnapshot{old, valid}}).Validate("target"); err != nil {
		t.Fatalf("valid append-only replacement = %v", err)
	}
	for name, corrupt := range map[string]EventRosterSnapshot{
		"entry": func() EventRosterSnapshot { value := valid; value.EntryID = "other-entry"; return value }(),
		"lock-time": func() EventRosterSnapshot {
			value := valid
			value.LockedAt = value.LockedAt.Add(time.Second)
			return value
		}(),
		"policy": func() EventRosterSnapshot { value := valid; value.Policy.Roles[0].ExactCount = 2; return value }(),
	} {
		t.Run(name, func(t *testing.T) {
			if err := (EventRosterBook{Snapshots: []EventRosterSnapshot{old, corrupt}}).Validate("target"); !errors.Is(err, ErrInvalidEventRoster) {
				t.Fatalf("corrupt %s = %v", name, err)
			}
		})
	}
	cycleA, cycleB := valid, valid
	cycleA.ID, cycleA.SupersedesID = "cycle-a", "cycle-b"
	cycleB.ID, cycleB.SupersedesID = "cycle-b", "cycle-a"
	if err := (EventRosterBook{Snapshots: []EventRosterSnapshot{cycleA, cycleB}}).Validate("target"); !errors.Is(err, ErrInvalidEventRoster) {
		t.Fatalf("cycle = %v", err)
	}
}

func TestEventRosterSnapshotReadersDoNotExposeMutableHistory(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	policy := EventRosterPolicy{Roles: []EventRosterRolePolicy{{Role: "one", ExactCount: 1}, {Role: "two", ExactCount: 1}}}
	snapshot, err := NewEventRosterSnapshot("roster", "target", "party", "slot", policy, []EventRosterMember{{UserID: "creator", Role: "one", CreatorProgrammeRecordID: "record"}, {UserID: "champion", Role: "two", QualificationRelationID: "relation"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	book := EventRosterBook{Snapshots: []EventRosterSnapshot{snapshot}}
	byID := book.Snapshot(snapshot.ID)
	effective := book.EffectiveSnapshot(snapshot.ID)
	if byID == nil || effective == nil {
		t.Fatal("missing stored snapshot")
	}
	byID.Members[0].UserID = "mutated-id-reader"
	byID.Policy.Roles[0].Role = "mutated-id-policy"
	effective.Members[1].UserID = "mutated-effective-reader"
	effective.Policy.Roles[1].Role = "mutated-effective-policy"
	stored := book.Snapshots[0]
	if stored.Members[0].UserID != "creator" || stored.Members[1].UserID != "champion" || stored.Policy.Roles[0].Role != "one" || stored.Policy.Roles[1].Role != "two" {
		t.Fatalf("reader mutation leaked into immutable history: %+v", stored)
	}
}
