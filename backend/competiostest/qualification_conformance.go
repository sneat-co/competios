package competiostest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// QualificationLedger is the narrow behaviour every qualification adapter
// must preserve. It is deliberately game-agnostic and can exercise a fake.
type QualificationLedger interface {
	AssignQualifiedChampion(context.Context, competios.QualificationCommand, time.Time) (competios.QualificationOutcome, error)
}

type QualificationLedgerFactory func() QualificationLedger

func CheckQualificationLedger(factory QualificationLedgerFactory) []error {
	return runChecks(factory, checkQualificationLedger)
}

func checkQualificationLedger(ledger QualificationLedger) []error {
	ctx := context.Background()
	command := QualificationFixture("qualification-conformance")
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	first, err := ledger.AssignQualifiedChampion(ctx, command, now)
	if err != nil {
		return []error{fmt.Errorf("first qualification: %w", err)}
	}
	var violations []error
	if first.Replayed || first.Relation.ID != command.RelationID || first.Relation.Evidence.SourceResultID == "" {
		violations = append(violations, fmt.Errorf("first qualification outcome = %+v", first))
	}
	replay, err := ledger.AssignQualifiedChampion(ctx, command, now.Add(time.Minute))
	if err != nil {
		violations = append(violations, fmt.Errorf("qualification replay: %w", err))
	} else if !replay.Replayed || replay.Relation != first.Relation {
		violations = append(violations, fmt.Errorf("qualification replay outcome = %+v", replay))
	}
	conflict := command
	conflict.ChampionUserID = "another-champion"
	if _, err := ledger.AssignQualifiedChampion(ctx, conflict, now); !errors.Is(err, competios.ErrCommandConflict) {
		violations = append(violations, fmt.Errorf("conflicting qualification error = %v, want ErrCommandConflict", err))
	}
	return violations
}

func QualificationFixture(commandID string) competios.QualificationCommand {
	return competios.QualificationCommand{
		CommandID: commandID, RelationID: competios.QualificationRelationID("relation-" + commandID),
		TargetCompetitionID: "event", CreatorProgrammeRecordID: "creator-record",
		CreatorUserID: "creator", ChampionUserID: "champion", RuleVersion: "v1",
		ActorUserID: "organiser", AuthorityEvidenceID: "authority-proof",
		Evidence: competios.QualificationEvidence{Kind: competios.QualificationSourceCreated, SourceCompetitionID: "qualifier", SourceResultID: "result", SourceResultRevision: 1},
	}
}
