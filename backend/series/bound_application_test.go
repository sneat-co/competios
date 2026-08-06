package series

import (
	"testing"
	"time"
)

func validBoundApplicationSeries() *Series {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	creator := CreatorID("creator")
	return &Series{
		SpaceID: "series-a", Slug: "series-a", Name: "Series A", Visibility: VisibilityPublic, ConfirmedCapacity: 8, Version: 1,
		Applications: map[CreatorID]CreatorApplication{creator: {
			CreatorID: creator, State: ApplicationApproved,
			Commitments: map[EditionID]Commitment{
				"season-1": {State: CommitmentConfirmed, EditionID: "season-1", RecipientID: creator, TermsVersion: "terms-v1", History: []CommitmentFact{
					{CommandID: "invite", ActorID: "organiser", From: CommitmentNone, To: CommitmentInvited, At: now},
					{CommandID: "accept", ActorID: string(creator), From: CommitmentInvited, To: CommitmentAccepted, At: now.Add(time.Minute)},
					{CommandID: "confirm", ActorID: string(creator), From: CommitmentAccepted, To: CommitmentConfirmed, At: now.Add(2 * time.Minute)},
				},
				},
			},
		}},
		Commands: map[CommandID]CommandReceipt{},
	}
}

func TestValidateBoundCreatorApplicationRequiresExactPersistedJoin(t *testing.T) {
	valid := validBoundApplicationSeries()
	bound, err := ValidateBoundCreatorApplication(valid, "creator", "season-1")
	if err != nil || bound.Application.CreatorID != "creator" || bound.Commitment.State != CommitmentConfirmed {
		t.Fatalf("valid bound application=%+v err=%v", bound, err)
	}
	missing, err := ValidateBoundCreatorApplication(valid, "creator", "season-2")
	if err != nil || missing.Commitment.State != CommitmentNone || missing.Commitment.EditionID != "season-2" || missing.Commitment.RecipientID != "" || missing.Commitment.TermsVersion != "" || len(missing.Commitment.History) != 0 {
		t.Fatalf("canonical missing commitment=%+v err=%v", missing.Commitment, err)
	}

	for name, corrupt := range map[string]func(*Series){
		"unknown application state": func(value *Series) {
			application := value.Applications["creator"]
			application.State = "mystery"
			value.Applications["creator"] = application
		},
		"other edition map key": func(value *Series) {
			application := value.Applications["creator"]
			commitment := application.Commitments["season-1"]
			application.Commitments["other"] = commitment
			value.Applications["creator"] = application
		},
		"wrong recipient": func(value *Series) {
			application := value.Applications["creator"]
			commitment := application.Commitments["season-1"]
			commitment.RecipientID = "other"
			application.Commitments["season-1"] = commitment
			value.Applications["creator"] = application
		},
		"unknown commitment state": func(value *Series) {
			application := value.Applications["creator"]
			commitment := application.Commitments["season-1"]
			commitment.State = "mystery"
			application.Commitments["season-1"] = commitment
			value.Applications["creator"] = application
		},
		"history edition binding": func(value *Series) {
			application := value.Applications["creator"]
			commitment := application.Commitments["season-1"]
			commitment.EditionID = "season-2"
			application.Commitments["season-1"] = commitment
			value.Applications["creator"] = application
		},
		"history transition": func(value *Series) {
			application := value.Applications["creator"]
			commitment := application.Commitments["season-1"]
			commitment.History[1].From = CommitmentNone
			application.Commitments["season-1"] = commitment
			value.Applications["creator"] = application
		},
		"terminal active commitment": func(value *Series) {
			application := value.Applications["creator"]
			application.State = ApplicationWithdrawn
			application.TerminalAt = time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
			value.Applications["creator"] = application
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := Clone(valid)
			if err != nil {
				t.Fatal(err)
			}
			corrupt(candidate)
			if _, err := ValidateBoundCreatorApplication(candidate, "creator", "season-1"); err == nil {
				t.Fatal("corrupt bound application was accepted")
			}
		})
	}
}

func TestCreatorProgrammeRecordIDIsSeriesScopedAndStable(t *testing.T) {
	first := CreatorProgrammeRecordID("series-a", "creator")
	if first == "" || first != CreatorProgrammeRecordID("series-a", "creator") {
		t.Fatalf("unstable creator programme record ID %q", first)
	}
	if first == CreatorProgrammeRecordID("series-b", "creator") || first == CreatorProgrammeRecordID("series-a", "other") {
		t.Fatal("creator programme record ID was not series scoped")
	}
	if CreatorProgrammeRecordID("", "creator") != "" || CreatorProgrammeRecordID("series-a", "") != "" {
		t.Fatal("empty source identifier produced a programme record")
	}
}
