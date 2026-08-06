package competiostest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

func TestQualificationLedgerConformanceExercisesReplayAndConflictContract(t *testing.T) {
	if violations := CheckQualificationLedger(func() QualificationLedger { return &conformingQualificationLedger{} }); len(violations) != 0 {
		t.Fatalf("qualification conformance violations = %v", violations)
	}
	fixture := QualificationFixture("fixture")
	if fixture.CommandID != "fixture" || fixture.RelationID == "" || fixture.Evidence.Validate() != nil {
		t.Fatalf("qualification fixture = %+v", fixture)
	}
}

func TestQualificationLedgerConformanceReportsFirstWriteFailure(t *testing.T) {
	violations := CheckQualificationLedger(func() QualificationLedger { return failingQualificationLedger{} })
	if len(violations) != 1 || violations[0] == nil {
		t.Fatalf("first-write failure violations = %v", violations)
	}
}

func TestQualificationLedgerConformanceDetectsBrokenReplayMarker(t *testing.T) {
	violations := CheckQualificationLedger(func() QualificationLedger { return &brokenReplayQualificationLedger{} })
	if len(violations) != 1 || violations[0] == nil {
		t.Fatalf("broken replay violations = %v", violations)
	}
}

type conformingQualificationLedger struct {
	command *competios.QualificationCommand
	outcome competios.QualificationOutcome
}

type failingQualificationLedger struct{}

func (failingQualificationLedger) AssignQualifiedChampion(context.Context, competios.QualificationCommand, time.Time) (competios.QualificationOutcome, error) {
	return competios.QualificationOutcome{}, errors.New("authoritative write unavailable")
}

type brokenReplayQualificationLedger struct {
	conformingQualificationLedger
	calls int
}

func (l *brokenReplayQualificationLedger) AssignQualifiedChampion(ctx context.Context, command competios.QualificationCommand, now time.Time) (competios.QualificationOutcome, error) {
	l.calls++
	outcome, err := l.conformingQualificationLedger.AssignQualifiedChampion(ctx, command, now)
	if l.calls == 2 && err == nil {
		outcome.Replayed = false
	}
	return outcome, err
}

func (l *conformingQualificationLedger) AssignQualifiedChampion(_ context.Context, command competios.QualificationCommand, now time.Time) (competios.QualificationOutcome, error) {
	if l.command != nil {
		if command != *l.command {
			return competios.QualificationOutcome{}, competios.ErrCommandConflict
		}
		replay := l.outcome
		replay.Replayed = true
		return replay, nil
	}
	if command.CommandID == "" {
		return competios.QualificationOutcome{}, errors.New("missing command")
	}
	copy := command
	l.command = &copy
	l.outcome = competios.QualificationOutcome{Relation: competios.QualificationRelation{ID: command.RelationID, TargetCompetitionID: command.TargetCompetitionID, CreatorProgrammeRecordID: command.CreatorProgrammeRecordID, CreatorUserID: command.CreatorUserID, ChampionUserID: command.ChampionUserID, Evidence: command.Evidence, RuleVersion: command.RuleVersion, ActorUserID: command.ActorUserID, AuthorityEvidenceID: command.AuthorityEvidenceID, CreatedAt: now}}
	return l.outcome, nil
}
