package competiostest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

type conformingSchedulingPort struct {
	hashes map[string][32]byte
	ids    map[string]string
}

func (p *conformingSchedulingPort) CreateSchedulingRequest(
	_ context.Context,
	commandID string,
	competitionID competios.CompetitionID,
	contest competios.Contest,
	windowStartsAt time.Time,
	windowEndsAt time.Time,
	deadlineAt time.Time,
) (string, error) {
	payload, err := json.Marshal([]any{
		commandID,
		competitionID,
		contest.ID,
		windowStartsAt,
		windowEndsAt,
		deadlineAt,
	})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	if p.hashes == nil {
		p.hashes = make(map[string][32]byte)
		p.ids = make(map[string]string)
	}
	if previous, ok := p.hashes[commandID]; ok {
		if previous != hash {
			return "", competios.ErrCommandConflict
		}
		return p.ids[commandID], nil
	}
	id := fmt.Sprintf("schedule-%d", len(p.hashes)+1)
	p.hashes[commandID] = hash
	p.ids[commandID] = id
	return id, nil
}

func (*conformingSchedulingPort) AuthorizeScheduleConfirmation(
	_ context.Context,
	_ string,
	_ competios.CompetitionID,
	contest competios.Contest,
	startsAt time.Time,
) error {
	if contest.Scheduling.RequestID == "" ||
		startsAt.Before(contest.Scheduling.WindowStartsAt) ||
		startsAt.After(contest.Scheduling.WindowEndsAt) {
		return errors.New("invalid confirmation")
	}
	return nil
}

type invalidSchedulingPort struct{ calls int }

func (p *invalidSchedulingPort) CreateSchedulingRequest(
	context.Context,
	string,
	competios.CompetitionID,
	competios.Contest,
	time.Time,
	time.Time,
	time.Time,
) (string, error) {
	p.calls++
	return fmt.Sprintf("schedule-%d", p.calls), nil
}

func (*invalidSchedulingPort) AuthorizeScheduleConfirmation(
	context.Context,
	string,
	competios.CompetitionID,
	competios.Contest,
	time.Time,
) error {
	return nil
}

func TestSchedulingPortConformanceAcceptsValidAndRejectsInvalid(t *testing.T) {
	if violations := CheckSchedulingPort(func() competios.SchedulingPort {
		return &conformingSchedulingPort{}
	}); len(violations) != 0 {
		t.Fatalf("conforming scheduling port violations: %v", violations)
	}
	if violations := CheckSchedulingPort(func() competios.SchedulingPort {
		return &invalidSchedulingPort{}
	}); len(violations) < 2 {
		t.Fatalf("invalid scheduling port violations = %v, want at least 2", violations)
	}
}

type strictRulesetValidator struct{}

func (strictRulesetValidator) ValidateCompetition(
	_ context.Context,
	ruleset competios.RulesetRef,
) error {
	if ruleset.GameID == "" || ruleset.RulesetVersion == "" {
		return errors.New("invalid ruleset")
	}
	return nil
}

func (strictRulesetValidator) ValidateEntry(
	_ context.Context,
	ruleset competios.RulesetRef,
	entry competios.Entry,
) error {
	if entry.ID == "" || entry.ParticipantID == "" || entry.Kind != ruleset.ParticipantKind {
		return errors.New("invalid entry")
	}
	return nil
}

func (strictRulesetValidator) ValidateLineups(
	_ context.Context,
	_ competios.RulesetRef,
	contest competios.Contest,
	lineups []competios.LineupSnapshot,
) error {
	if len(lineups) != len(contest.Slots) {
		return errors.New("invalid lineups")
	}
	for i, lineup := range lineups {
		if lineup.EntryID != contest.Slots[i].EntryID ||
			len(lineup.Members) == 0 ||
			lineup.Members[0].UserID == "" {
			return errors.New("invalid lineup")
		}
	}
	return nil
}

func (strictRulesetValidator) ValidateResult(
	_ context.Context,
	_ competios.RulesetRef,
	contest competios.Contest,
	result competios.OrderedResult,
) error {
	if len(result.Placements) != len(contest.Slots) {
		return errors.New("invalid placements")
	}
	expected := make(map[competios.EntryID]struct{}, len(contest.Slots))
	for _, slot := range contest.Slots {
		expected[slot.EntryID] = struct{}{}
	}
	previousRank := 0
	for _, placement := range result.Placements {
		if placement.Rank <= previousRank {
			return errors.New("invalid ordering")
		}
		previousRank = placement.Rank
		if _, ok := expected[placement.EntryID]; !ok {
			return errors.New("unknown participant")
		}
		delete(expected, placement.EntryID)
	}
	if len(expected) != 0 {
		return errors.New("missing participant")
	}
	return nil
}

type invalidRulesetValidator struct{}

func (invalidRulesetValidator) ValidateCompetition(context.Context, competios.RulesetRef) error {
	return nil
}

func (invalidRulesetValidator) ValidateEntry(
	context.Context,
	competios.RulesetRef,
	competios.Entry,
) error {
	return nil
}

func (invalidRulesetValidator) ValidateLineups(
	context.Context,
	competios.RulesetRef,
	competios.Contest,
	[]competios.LineupSnapshot,
) error {
	return nil
}

func (invalidRulesetValidator) ValidateResult(
	context.Context,
	competios.RulesetRef,
	competios.Contest,
	competios.OrderedResult,
) error {
	return nil
}

func TestRulesetValidatorConformanceAcceptsValidAndRejectsInvalid(t *testing.T) {
	if violations := CheckRulesetValidator(func() competios.RulesetValidator {
		return strictRulesetValidator{}
	}); len(violations) != 0 {
		t.Fatalf("strict ruleset validator violations: %v", violations)
	}
	if violations := CheckRulesetValidator(func() competios.RulesetValidator {
		return invalidRulesetValidator{}
	}); len(violations) < 4 {
		t.Fatalf("invalid ruleset validator violations = %v, want at least 4", violations)
	}
}
