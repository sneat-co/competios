package competiostest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

// MissingPrimarySlotFixture gives adapter tests the minimum corruption access
// needed to prove that a dangling primary slot is rejected without repair.
// Production repositories do not implement this testing surface.
type MissingPrimarySlotFixture struct {
	Repository         competios.MultiDraftRepository
	CorruptPrimarySlot func(competios.DraftPrincipal, string, competios.DraftID) error
	ClearPrimarySlot   func(competios.DraftPrincipal, string) error
	ReadPrimarySlot    func(competios.DraftPrincipal, string) (competios.DraftID, bool, error)
	VerifyNoWriteTrace func() error
}

type MissingPrimarySlotFactory func() MissingPrimarySlotFixture

// CheckMissingPrimarySlotFailsClosed is shared by memory, DALgo-memory, and
// Firestore-emulator adapter tests.
func CheckMissingPrimarySlotFailsClosed(factory MissingPrimarySlotFactory) []error {
	if factory == nil {
		return []error{errors.New("nil missing-primary-slot fixture factory")}
	}
	fixture := factory()
	if fixture.Repository == nil || fixture.CorruptPrimarySlot == nil || fixture.ClearPrimarySlot == nil || fixture.ReadPrimarySlot == nil ||
		fixture.VerifyNoWriteTrace == nil {
		return []error{errors.New("incomplete missing-primary-slot fixture")}
	}
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "missing-slot-owner", SpaceID: "missing-slot-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := startCommand(principal, "missing-slot-start", "missing-slot-primary")
	if _, err := fixture.Repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed missing-slot primary: %w", err)}
	}
	additionalCommand := competios.CreateAdditionalDraftCommand{
		CommandID:      "missing-slot-additional",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "missing-slot-additional",
	}
	additional, err := fixture.Repository.CreateAdditionalDraft(ctx, additionalCommand, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed missing-slot target: %w", err)}
	}
	switchCommand := competios.MakePrimaryDraftCommand{
		CommandID:                "missing-slot-switch",
		Principal:                principal,
		Target:                   additionalCommand.DraftID,
		ExpectedAggregateVersion: additional.AggregateVersion,
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("seed missing-slot switch: %w", err)}
	}
	closedCommand := competios.CreateAdditionalDraftCommand{
		CommandID:      "missing-slot-closed",
		Principal:      principal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "missing-slot-closed",
	}
	closed, err := fixture.Repository.CreateAdditionalDraft(ctx, closedCommand, now.Add(3*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed closed missing-slot target: %w", err)}
	}
	if _, err := fixture.Repository.AbandonDraft(ctx, competios.DraftAbandonCommand{
		CommandID:                "missing-slot-close",
		Principal:                principal,
		Target:                   closed.DraftID,
		ExpectedAggregateVersion: closed.AggregateVersion,
	}, now.Add(4*time.Minute)); err != nil {
		return []error{fmt.Errorf("close missing-slot target: %w", err)}
	}
	foreignPrincipal := competios.DraftPrincipal{Subject: "missing-slot-foreign", SpaceID: principal.SpaceID}
	foreignCommand := competios.CreateAdditionalDraftCommand{
		CommandID:      "missing-slot-foreign",
		Principal:      foreignPrincipal,
		GameID:         "chess-raiders",
		RulesetVersion: "v1",
		DraftID:        "missing-slot-foreign",
	}
	if _, err := fixture.Repository.CreateAdditionalDraft(ctx, foreignCommand, now.Add(4*time.Minute)); err != nil {
		return []error{fmt.Errorf("seed foreign missing-slot target: %w", err)}
	}
	beforeList, err := fixture.Repository.ListDrafts(ctx, principal, now.Add(5*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("list drafts before missing-slot corruption: %w", err)}
	}
	beforePrimary, err := fixture.Repository.GetDraft(ctx, principal, start.DraftID, now.Add(5*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read old primary before missing-slot corruption: %w", err)}
	}
	beforeTarget, err := fixture.Repository.GetDraft(ctx, principal, additionalCommand.DraftID, now.Add(5*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read target before missing-slot corruption: %w", err)}
	}
	var violations []error
	for _, corruption := range []struct {
		name string
		id   competios.DraftID
	}{
		{name: "missing", id: "missing-slot-dangling"},
		{name: "foreign", id: foreignCommand.DraftID},
		{name: "closed", id: closedCommand.DraftID},
	} {
		if err := fixture.CorruptPrimarySlot(principal, "chess-raiders", corruption.id); err != nil {
			violations = append(violations, fmt.Errorf("corrupt %s primary slot: %w", corruption.name, err))
			continue
		}
		if _, err := fixture.Repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(6*time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
			violations = append(violations, fmt.Errorf("get %s primary slot error = %v, want ErrInvalidDraft", corruption.name, err))
		}
		if err := fixture.VerifyNoWriteTrace(); err != nil {
			violations = append(violations, fmt.Errorf("get %s slot: %w", corruption.name, err))
		}
		if err := fixture.CorruptPrimarySlot(principal, "chess-raiders", corruption.id); err != nil {
			violations = append(violations, fmt.Errorf("re-arm %s primary slot: %w", corruption.name, err))
			continue
		}
		if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, now.Add(6*time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
			violations = append(violations, fmt.Errorf("switch replay with %s primary slot error = %v, want ErrInvalidDraft", corruption.name, err))
		}
		if err := fixture.VerifyNoWriteTrace(); err != nil {
			violations = append(violations, fmt.Errorf("%s slot: %w", corruption.name, err))
		}
		slotID, exists, err := fixture.ReadPrimarySlot(principal, "chess-raiders")
		if err != nil || !exists || slotID != corruption.id {
			violations = append(violations, fmt.Errorf("%s slot after rejected switch = %q/%t, %v; want %q/true", corruption.name, slotID, exists, err, corruption.id))
		}
		afterList, listErr := fixture.Repository.ListDrafts(ctx, principal, now.Add(6*time.Minute))
		afterPrimary, primaryErr := fixture.Repository.GetDraft(ctx, principal, start.DraftID, now.Add(6*time.Minute))
		afterTarget, targetErr := fixture.Repository.GetDraft(ctx, principal, additionalCommand.DraftID, now.Add(6*time.Minute))
		if listErr != nil || primaryErr != nil || targetErr != nil ||
			!reflect.DeepEqual(afterList, beforeList) ||
			!reflect.DeepEqual(afterPrimary, beforePrimary) ||
			!reflect.DeepEqual(afterTarget, beforeTarget) {
			violations = append(violations, fmt.Errorf(
				"%s slot rejection mutated drafts: list=%v primary=%v target=%v",
				corruption.name,
				listErr,
				primaryErr,
				targetErr,
			))
		}
		if err := fixture.CorruptPrimarySlot(principal, "chess-raiders", corruption.id); err != nil {
			violations = append(violations, fmt.Errorf("re-arm %s primary slot for due target: %w", corruption.name, err))
			continue
		}
		if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, beforeTarget.ExpiresAt); !errors.Is(err, competios.ErrInvalidDraft) {
			violations = append(violations, fmt.Errorf("due-target switch replay with %s primary slot error = %v, want ErrInvalidDraft", corruption.name, err))
		}
		if err := fixture.VerifyNoWriteTrace(); err != nil {
			violations = append(violations, fmt.Errorf("due-target %s slot: %w", corruption.name, err))
		}
	}
	if err := fixture.ClearPrimarySlot(principal, "chess-raiders"); err != nil {
		violations = append(violations, fmt.Errorf("clear primary slot: %w", err))
		return violations
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, now.Add(7*time.Minute)); !errors.Is(err, competios.ErrInvalidDraft) {
		violations = append(violations, fmt.Errorf("switch replay with absent current primary slot error = %v, want ErrInvalidDraft", err))
	}
	if err := fixture.VerifyNoWriteTrace(); err != nil {
		violations = append(violations, fmt.Errorf("absent slot: %w", err))
	}
	if _, exists, err := fixture.ReadPrimarySlot(principal, "chess-raiders"); err != nil || exists {
		violations = append(violations, fmt.Errorf("absent slot after rejected replay exists=%t, err=%v; want false, nil", exists, err))
	}
	if err := fixture.ClearPrimarySlot(principal, "chess-raiders"); err != nil {
		violations = append(violations, fmt.Errorf("re-arm absent primary slot for due target: %w", err))
		return violations
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, beforeTarget.ExpiresAt); !errors.Is(err, competios.ErrInvalidDraft) {
		violations = append(violations, fmt.Errorf("due-target switch replay with absent current primary slot error = %v, want ErrInvalidDraft", err))
	}
	if err := fixture.VerifyNoWriteTrace(); err != nil {
		violations = append(violations, fmt.Errorf("due-target absent slot: %w", err))
	}
	violations = append(violations, checkDueCurrentPrimaryWinsOverHistoricalReplay(factory)...)
	violations = append(violations, checkDueCurrentWinsWhenHistoricalTargetIsAlsoDue(factory)...)
	return violations
}

func checkDueCurrentPrimaryWinsOverHistoricalReplay(factory MissingPrimarySlotFactory) []error {
	fixture := factory()
	if fixture.Repository == nil || fixture.ReadPrimarySlot == nil {
		return []error{errors.New("incomplete due-current-primary fixture")}
	}
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "due-current-owner", SpaceID: "due-current-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	start := startCommand(principal, "due-current-start", "due-current-a")
	if _, err := fixture.Repository.StartOrResumeDraft(ctx, start, now); err != nil {
		return []error{fmt.Errorf("seed due-current primary: %w", err)}
	}
	bCommand := competios.CreateAdditionalDraftCommand{
		CommandID: "due-current-b-create", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "due-current-b",
	}
	b, err := fixture.Repository.CreateAdditionalDraft(ctx, bCommand, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed due-current B: %w", err)}
	}
	switchToB := competios.MakePrimaryDraftCommand{
		CommandID: "due-current-switch-b", Principal: principal, Target: b.DraftID,
		ExpectedAggregateVersion: b.AggregateVersion,
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchToB, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch due-current A to B: %w", err)}
	}
	cCommand := competios.CreateAdditionalDraftCommand{
		CommandID: "due-current-c-create", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "due-current-c",
	}
	c, err := fixture.Repository.CreateAdditionalDraft(ctx, cCommand, now.Add(3*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed due-current C: %w", err)}
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{
		CommandID: "due-current-switch-c", Principal: principal, Target: c.DraftID,
		ExpectedAggregateVersion: c.AggregateVersion,
	}, now.Add(4*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch due-current B to C: %w", err)}
	}
	title := "keep B active beyond C"
	bAfterSwitch, err := fixture.Repository.GetDraft(ctx, principal, b.DraftID, now.Add(5*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read due-current B: %w", err)}
	}
	if _, err := fixture.Repository.UpdateDraft(ctx, competios.DraftUpdateCommand{
		CommandID: "due-current-extend-b", Principal: principal, Target: b.DraftID,
		ExpectedAggregateVersion: bAfterSwitch.AggregateVersion, Patch: competios.DraftPatch{Title: &title},
	}, now.Add(5*time.Minute)); err != nil {
		return []error{fmt.Errorf("extend due-current B: %w", err)}
	}
	current, err := fixture.Repository.GetDraft(ctx, principal, c.DraftID, now.Add(6*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read due-current C: %w", err)}
	}
	replayAt := current.ExpiresAt
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchToB, replayAt); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("historical switch replay with due current primary error = %v, want ErrDraftExpired", err)}
	}
	if _, exists, err := fixture.ReadPrimarySlot(principal, "chess-raiders"); err != nil || exists {
		return []error{fmt.Errorf("due current primary slot after replay exists=%t, err=%v; want false, nil", exists, err)}
	}
	expired, err := fixture.Repository.GetDraft(ctx, principal, c.DraftID, replayAt.Add(time.Second))
	if err != nil || expired.State != competios.DraftStateExpired {
		return []error{fmt.Errorf("due current draft after replay = %+v, %v; want expired", expired, err)}
	}
	if bAfter, err := fixture.Repository.GetDraft(ctx, principal, b.DraftID, replayAt.Add(time.Second)); err != nil || bAfter.State != competios.DraftStateActive {
		return []error{fmt.Errorf("historical target B after due-current replay = %+v, %v; want active", bAfter, err)}
	}
	return nil
}

func checkDueCurrentWinsWhenHistoricalTargetIsAlsoDue(factory MissingPrimarySlotFactory) []error {
	fixture := factory()
	if fixture.Repository == nil || fixture.ReadPrimarySlot == nil || fixture.VerifyNoWriteTrace == nil {
		return []error{errors.New("incomplete both-due-primary fixture")}
	}
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "both-due-owner", SpaceID: "both-due-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	if _, err := fixture.Repository.StartOrResumeDraft(ctx, startCommand(principal, "both-due-start", "both-due-a"), now); err != nil {
		return []error{fmt.Errorf("seed both-due primary: %w", err)}
	}
	bCommand := competios.CreateAdditionalDraftCommand{
		CommandID: "both-due-b-create", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "both-due-b",
	}
	b, err := fixture.Repository.CreateAdditionalDraft(ctx, bCommand, now.Add(time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed both-due B: %w", err)}
	}
	switchToB := competios.MakePrimaryDraftCommand{
		CommandID: "both-due-switch-b", Principal: principal, Target: b.DraftID,
		ExpectedAggregateVersion: b.AggregateVersion,
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchToB, now.Add(2*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch both-due A to B: %w", err)}
	}
	cCommand := competios.CreateAdditionalDraftCommand{
		CommandID: "both-due-c-create", Principal: principal, GameID: "chess-raiders",
		RulesetVersion: "v1", DraftID: "both-due-c",
	}
	c, err := fixture.Repository.CreateAdditionalDraft(ctx, cCommand, now.Add(3*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("seed both-due C: %w", err)}
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, competios.MakePrimaryDraftCommand{
		CommandID: "both-due-switch-c", Principal: principal, Target: c.DraftID,
		ExpectedAggregateVersion: c.AggregateVersion,
	}, now.Add(4*time.Minute)); err != nil {
		return []error{fmt.Errorf("switch both-due B to C: %w", err)}
	}
	current, err := fixture.Repository.GetDraft(ctx, principal, c.DraftID, now.Add(5*time.Minute))
	if err != nil {
		return []error{fmt.Errorf("read both-due C: %w", err)}
	}
	replayAt := current.ExpiresAt
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchToB, replayAt); !errors.Is(err, competios.ErrDraftExpired) {
		return []error{fmt.Errorf("both-due historical switch replay error = %v, want ErrDraftExpired", err)}
	}
	if _, exists, err := fixture.ReadPrimarySlot(principal, "chess-raiders"); err != nil || exists {
		return []error{fmt.Errorf("both-due current slot after replay exists=%t, err=%v; want false, nil", exists, err)}
	}
	expiredCurrent, err := fixture.Repository.GetDraft(ctx, principal, c.DraftID, replayAt.Add(time.Second))
	if err != nil || expiredCurrent.State != competios.DraftStateExpired {
		return []error{fmt.Errorf("both-due current C after replay = %+v, %v; want expired", expiredCurrent, err)}
	}
	if err := fixture.ClearPrimarySlot(principal, "chess-raiders"); err != nil {
		return []error{fmt.Errorf("re-arm absent slot after both-due replay: %w", err)}
	}
	if _, err := fixture.Repository.MakePrimaryDraft(ctx, switchToB, replayAt); !errors.Is(err, competios.ErrInvalidDraft) {
		return []error{fmt.Errorf("both-due historical target after current expiry error = %v, want ErrInvalidDraft", err)}
	}
	if err := fixture.VerifyNoWriteTrace(); err != nil {
		return []error{fmt.Errorf("both-due historical target was mutated before absent-slot rejection: %w", err)}
	}
	return nil
}
