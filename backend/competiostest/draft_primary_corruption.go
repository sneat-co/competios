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

func (f MissingPrimarySlotFixture) complete() bool {
	return f.Repository != nil && f.CorruptPrimarySlot != nil && f.ClearPrimarySlot != nil && f.ReadPrimarySlot != nil &&
		f.VerifyNoWriteTrace != nil
}

type MissingPrimarySlotFactory func() MissingPrimarySlotFixture

// CheckMissingPrimarySlotFailsClosed is shared by memory, DALgo-memory, and
// Firestore-emulator adapter tests.
func CheckMissingPrimarySlotFailsClosed(factory MissingPrimarySlotFactory) []error {
	if factory == nil || !factory().complete() {
		return []error{errors.New("incomplete missing-primary-slot fixture")}
	}
	return runChecks(func() MissingPrimarySlotFactory { return factory }, missingPrimarySlotChecks...)
}

var missingPrimarySlotChecks = []func(MissingPrimarySlotFactory) []error{
	checkCorruptPrimarySlots,
	checkDueCurrentPrimaryWinsOverHistoricalReplay,
	checkDueCurrentWinsWhenHistoricalTargetIsAlsoDue,
}

func checkCorruptPrimarySlots(factory MissingPrimarySlotFactory) (violations []error) {
	fixture := factory()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "missing-slot-owner", SpaceID: "missing-slot-space"}
	now := time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)
	additional := func(owner competios.DraftPrincipal, id string, at time.Time) competios.StartOrResumeDraftOutcome {
		return must(fixture.Repository.CreateAdditionalDraft(ctx, additionalDraftCommand(owner, id), at))
	}
	start := startCommand(principal, "missing-slot-start", "missing-slot-primary")
	must(fixture.Repository.StartOrResumeDraft(ctx, start, now))
	target := additional(principal, "missing-slot-additional", now.Add(time.Minute))
	switchCommand := competios.MakePrimaryDraftCommand{
		CommandID:                "missing-slot-switch",
		Principal:                principal,
		Target:                   target.DraftID,
		ExpectedAggregateVersion: target.AggregateVersion,
	}
	must(fixture.Repository.MakePrimaryDraft(ctx, switchCommand, now.Add(2*time.Minute)))
	closed := additional(principal, "missing-slot-closed", now.Add(3*time.Minute))
	must(fixture.Repository.AbandonDraft(ctx, competios.DraftAbandonCommand{
		CommandID:                "missing-slot-close",
		Principal:                principal,
		Target:                   closed.DraftID,
		ExpectedAggregateVersion: closed.AggregateVersion,
	}, now.Add(4*time.Minute)))
	foreign := additional(competios.DraftPrincipal{Subject: "missing-slot-foreign", SpaceID: principal.SpaceID}, "missing-slot-foreign", now.Add(4*time.Minute))

	observe := func(at time.Time) []any {
		return []any{
			must(fixture.Repository.ListDrafts(ctx, principal, at)),
			must(fixture.Repository.GetDraft(ctx, principal, start.DraftID, at)),
			must(fixture.Repository.GetDraft(ctx, principal, target.DraftID, at)),
		}
	}
	before := observe(now.Add(5 * time.Minute))
	expiresAt := must(fixture.Repository.GetDraft(ctx, principal, target.DraftID, now.Add(5*time.Minute))).ExpiresAt
	switchReplay := func(at time.Time) error {
		_, err := fixture.Repository.MakePrimaryDraft(ctx, switchCommand, at)
		return err
	}
	for _, slot := range []struct {
		name string
		id   competios.DraftID
	}{
		{"missing", "missing-slot-dangling"},
		{"foreign", foreign.DraftID},
		{"closed", closed.DraftID},
		{"absent", ""},
	} {
		// refuse corrupts the slot afresh, because arming it also starts the
		// write trace, and requires the call to change nothing.
		refuse := func(name string, call func() error) {
			var corrupted error
			if slot.id == "" {
				corrupted = fixture.ClearPrimarySlot(principal, "chess-raiders")
			} else {
				corrupted = fixture.CorruptPrimarySlot(principal, "chess-raiders", slot.id)
			}
			err := call()
			trace := fixture.VerifyNoWriteTrace()
			if corrupted != nil || !errors.Is(err, competios.ErrInvalidDraft) || trace != nil {
				violations = append(violations, fmt.Errorf("%s with %s primary slot = %v (corruption: %v, writes: %v), want ErrInvalidDraft and no write", name, slot.name, err, corrupted, trace))
			}
		}
		if slot.id != "" {
			refuse("get", func() error {
				_, err := fixture.Repository.GetPrimaryDraft(ctx, principal, "chess-raiders", now.Add(6*time.Minute))
				return err
			})
		}
		refuse("switch replay", func() error { return switchReplay(now.Add(6 * time.Minute)) })
		id, exists, err := fixture.ReadPrimarySlot(principal, "chess-raiders")
		if err != nil || exists != (slot.id != "") || id != slot.id {
			violations = append(violations, fmt.Errorf("%s slot after rejected switch = %q/%t, %v; want %q", slot.name, id, exists, err, slot.id))
		}
		if after := observe(now.Add(6 * time.Minute)); !reflect.DeepEqual(after, before) {
			violations = append(violations, fmt.Errorf("%s slot rejection mutated drafts: %+v, want %+v", slot.name, after, before))
		}
		refuse("due-target switch replay", func() error { return switchReplay(expiresAt) })
	}
	return violations
}

func additionalDraftCommand(principal competios.DraftPrincipal, id string) competios.CreateAdditionalDraftCommand {
	return competios.CreateAdditionalDraftCommand{
		CommandID: id, Principal: principal, GameID: "chess-raiders", RulesetVersion: "v1", DraftID: competios.DraftID(id),
	}
}

// switchedTwiceFixture has the primary moved from A to B and then to C.
type switchedTwiceFixture struct {
	MissingPrimarySlotFixture
	principal competios.DraftPrincipal
	now       time.Time
	b, c      competios.DraftID
	switchToB competios.MakePrimaryDraftCommand
}

func newSwitchedTwiceFixture(factory MissingPrimarySlotFactory, prefix string) switchedTwiceFixture {
	ctx := context.Background()
	f := switchedTwiceFixture{
		MissingPrimarySlotFixture: factory(),
		principal:                 competios.DraftPrincipal{Subject: prefix + "-owner", SpaceID: competios.SpaceID(prefix + "-space")},
		now:                       time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC),
	}
	must(f.Repository.StartOrResumeDraft(ctx, startCommand(f.principal, prefix+"-start", competios.DraftID(prefix+"-a")), f.now))
	additional := func(id string, at time.Time) competios.MakePrimaryDraftCommand {
		created := must(f.Repository.CreateAdditionalDraft(ctx, additionalDraftCommand(f.principal, prefix+"-"+id), at))
		command := competios.MakePrimaryDraftCommand{
			CommandID: prefix + "-switch-" + id, Principal: f.principal, Target: created.DraftID,
			ExpectedAggregateVersion: created.AggregateVersion,
		}
		must(f.Repository.MakePrimaryDraft(ctx, command, at.Add(time.Minute)))
		return command
	}
	f.switchToB = additional("b", f.now.Add(time.Minute))
	f.b, f.c = f.switchToB.Target, additional("c", f.now.Add(3*time.Minute)).Target
	return f
}

// checkDueCurrent replays the historical switch to B once C, the current
// primary, is due: that expires C, empties the slot and returns ErrDraftExpired.
func (f switchedTwiceFixture) checkDueCurrent() (replayAt time.Time, violations []error) {
	ctx := context.Background()
	replayAt = must(f.Repository.GetDraft(ctx, f.principal, f.c, f.now.Add(6*time.Minute))).ExpiresAt
	if _, err := f.Repository.MakePrimaryDraft(ctx, f.switchToB, replayAt); !errors.Is(err, competios.ErrDraftExpired) {
		violations = append(violations, fmt.Errorf("historical switch replay with due current primary error = %v, want ErrDraftExpired", err))
	}
	if _, exists, err := f.ReadPrimarySlot(f.principal, "chess-raiders"); err != nil || exists {
		violations = append(violations, fmt.Errorf("due current primary slot after replay exists=%t, err=%v; want false, nil", exists, err))
	}
	expired, err := f.Repository.GetDraft(ctx, f.principal, f.c, replayAt.Add(time.Second))
	if err != nil || expired.State != competios.DraftStateExpired {
		violations = append(violations, fmt.Errorf("due current draft after replay = %+v, %v; want expired", expired, err))
	}
	return replayAt, violations
}

func checkDueCurrentPrimaryWinsOverHistoricalReplay(factory MissingPrimarySlotFactory) []error {
	ctx := context.Background()
	f := newSwitchedTwiceFixture(factory, "due-current")
	title := "keep B active beyond C"
	b := must(f.Repository.GetDraft(ctx, f.principal, f.b, f.now.Add(5*time.Minute)))
	must(f.Repository.UpdateDraft(ctx, competios.DraftUpdateCommand{
		CommandID: "due-current-extend-b", Principal: f.principal, Target: f.b,
		ExpectedAggregateVersion: b.AggregateVersion, Patch: competios.DraftPatch{Title: &title},
	}, f.now.Add(5*time.Minute)))
	replayAt, violations := f.checkDueCurrent()
	if after, err := f.Repository.GetDraft(ctx, f.principal, f.b, replayAt.Add(time.Second)); err != nil || after.State != competios.DraftStateActive {
		violations = append(violations, fmt.Errorf("historical target B after due-current replay = %+v, %v; want active", after, err))
	}
	return violations
}

func checkDueCurrentWinsWhenHistoricalTargetIsAlsoDue(factory MissingPrimarySlotFactory) []error {
	f := newSwitchedTwiceFixture(factory, "both-due")
	replayAt, violations := f.checkDueCurrent()
	cleared := f.ClearPrimarySlot(f.principal, "chess-raiders")
	_, err := f.Repository.MakePrimaryDraft(context.Background(), f.switchToB, replayAt)
	trace := f.VerifyNoWriteTrace()
	if cleared != nil || !errors.Is(err, competios.ErrInvalidDraft) || trace != nil {
		violations = append(violations, fmt.Errorf("both-due historical target after current expiry = %v (clearing: %v, writes: %v), want ErrInvalidDraft and no write", err, cleared, trace))
	}
	return violations
}
