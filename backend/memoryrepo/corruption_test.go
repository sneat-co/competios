package memoryrepo

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
)

const storyGame = "chess-raiders"

// draftStory is a repository whose owner has used every kind of draft command:
// "first" was submitted, "second" was updated and made primary, "guest" was
// claimed from a provisional owner, and "chat" is still provisional.
type draftStory struct {
	*Repository
	principal   competios.DraftPrincipal
	owner       competios.DraftOwner
	guest       competios.DraftOwner
	slot        draftSlotKey
	now         time.Time
	start       competios.StartOrResumeDraftCommand
	additional  competios.CreateAdditionalDraftCommand
	update      competios.DraftUpdateCommand
	switched    competios.MakePrimaryDraftCommand
	submit      competios.DraftSubmitCommand
	claim       competios.DraftClaimAndSubmitCommand
	competition competios.CompetitionID
}

func (s *draftStory) key(commandID string) draftReceiptKey {
	return draftReceiptKey{slot: s.slot, commandID: commandID}
}

func newDraftStory(t *testing.T) *draftStory {
	t.Helper()
	ctx := context.Background()
	principal := competios.DraftPrincipal{Subject: "story-owner", SpaceID: "story-space"}
	story := &draftStory{Repository: New(), principal: principal, owner: competios.AuthenticatedDraftOwner(principal),
		guest: competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "story-guest", ContextRef: "story-chat"},
		now:   time.Date(2026, time.July, 29, 12, 0, 0, 0, time.UTC)}
	story.slot = draftSlot(story.owner, storyGame)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	story.start = competios.StartOrResumeDraftCommand{CommandID: "start", Principal: principal, GameID: storyGame, RulesetVersion: "v1", DraftID: "first"}
	_, err := story.StartOrResumeDraft(ctx, story.start, story.now)
	check(err)
	story.additional = competios.CreateAdditionalDraftCommand{CommandID: "additional", Principal: principal, GameID: storyGame, RulesetVersion: "v1", DraftID: "second"}
	_, err = story.CreateAdditionalDraft(ctx, story.additional, story.now)
	check(err)
	title := "Second"
	story.update = competios.DraftUpdateCommand{CommandID: "update", Principal: principal, Target: "second", ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
	_, err = story.UpdateDraft(ctx, story.update, story.now)
	check(err)
	story.switched = competios.MakePrimaryDraftCommand{CommandID: "switch", Principal: principal, Target: "second", ExpectedAggregateVersion: 2}
	_, err = story.MakePrimaryDraft(ctx, story.switched, story.now)
	check(err)
	story.submit = competios.DraftSubmitCommand{CommandID: "submit", Principal: principal, Target: "first", ExpectedAggregateVersion: 2}
	submitted, err := story.SubmitDraft(ctx, story.submit, story.now)
	check(err)
	story.competition = submitted.CompetitionID
	for commandID, id := range map[string]competios.DraftID{"guest-start": "guest", "chat-start": "chat"} {
		guest := story.guest
		if id == "chat" {
			guest.ContextRef = "story-other-chat"
		}
		_, err = story.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{
			CommandID: commandID, Principal: guest, GameID: storyGame, RulesetVersion: "v1", DraftID: id}, story.now)
		check(err)
	}
	story.claim = competios.DraftClaimAndSubmitCommand{CommandID: "claim", Source: story.guest, Target: story.owner, DraftID: "guest", ExpectedAggregateVersion: 1}
	_, err = story.ClaimAndSubmitDraft(ctx, story.claim, story.now)
	check(err)
	return story
}

// addThird creates one more active draft, which is not primary.
func (s *draftStory) addThird(t *testing.T) {
	t.Helper()
	command := s.additional
	command.CommandID, command.DraftID = "additional-third", "third"
	if _, err := s.CreateAdditionalDraft(context.Background(), command, s.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func switchThird(command *competios.MakePrimaryDraftCommand) {
	command.CommandID, command.Target, command.ExpectedAggregateVersion = "switch-third", "third", 1
}

// unencodable is a time that JSON cannot represent, so no copy of an aggregate
// that holds it can be made.
var unencodable = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

func TestCommittedDraftStateIsValidatedAsAWhole(t *testing.T) {
	t.Parallel()
	edit := func(receipts map[draftReceiptKey]competios.DraftCreationReceipt, key draftReceiptKey, change func(*competios.DraftCreationReceipt)) {
		receipt := receipts[key]
		change(&receipt)
		receipts[key] = receipt
	}
	for name, test := range map[string]struct {
		want    error
		corrupt func(*draftStory, *repositoryState)
	}{
		"missing competition": {competios.ErrInvalidCompetition, func(s *draftStory, state *repositoryState) { state.competitions[s.competition] = nil }},
		"competition without its source": {competios.ErrInvalidCompetition, func(s *draftStory, state *repositoryState) {
			delete(state.competitionSourceDrafts, s.competition)
		}},
		"missing draft": {competios.ErrInvalidDraft, func(_ *draftStory, state *repositoryState) { state.drafts["other"] = nil }},
		"submitted draft without its competition": {competios.ErrInvalidCompetition, func(s *draftStory, state *repositoryState) {
			delete(state.competitions, s.competition)
			delete(state.competitionSourceDrafts, s.competition)
		}},
		"closed draft in the primary slot": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) { state.primaryDrafts[s.slot] = "first" }},
		"creation receipt of another draft": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			edit(state.startReceipts, s.key("start"), func(receipt *competios.DraftCreationReceipt) { receipt.Receipt.Outcome.DraftID = "other" })
		}},
		"creation receipt from the future": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			edit(state.startReceipts, s.key("start"), func(receipt *competios.DraftCreationReceipt) { receipt.Receipt.Outcome.AggregateVersion = 99 })
		}},
		"primary switch of a provisional owner": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			state.primarySwitchReceipts[draftReceiptKey{slot: draftSlot(s.guest, storyGame), commandID: "switch"}] = state.primarySwitchReceipts[s.key("switch")]
		}},
		"primary switch under another command": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			state.primarySwitchReceipts[s.key("another")] = state.primarySwitchReceipts[s.key("switch")]
		}},
		"mutation result of a missing draft": {competios.ErrInvalidDraft, func(_ *draftStory, state *repositoryState) {
			state.mutationResults[draftMutationResultKey{draftID: "missing", commandID: "update"}] = state.mutationResults[draftMutationResultKey{draftID: "second", commandID: "update"}]
		}},
		"namespace of another owner": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			state.scopedCommandNamespaces[draftSlotKey{subject: "other", spaceID: "other", gameID: storyGame}] = state.scopedCommandNamespaces[s.slot]
		}},
		"legacy summary outside its namespace": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			state.legacyScopedCommands[s.key("legacy")] = legacyScopedCommandSummary{scope: state.scopedCommands[s.key("update")]}
		}},
		"ledger entry under another command": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			state.scopedCommands[s.key("another")] = state.scopedCommands[s.key("update")]
		}},
		"ledger entry without a receipt": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			command := state.scopedCommands[s.key("update")]
			command.CommandID, command.Target = "ghost", "missing"
			state.scopedCommands[s.key("ghost")] = command
		}},
		"ledger entry of another action": {competios.ErrInvalidDraft, func(s *draftStory, state *repositoryState) {
			command := state.scopedCommands[s.key("claim")]
			command.Action = "draft.submit"
			state.scopedCommands[s.key("claim")] = command
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			story := newDraftStory(t)
			if err := validateState(story.state); err != nil {
				t.Fatalf("intact state = %v", err)
			}
			test.corrupt(story, &story.state)
			if err := validateState(story.state); !errors.Is(err, test.want) {
				t.Errorf("validateState() = %v, want %v", err, test.want)
			}
		})
	}
}

// Every operation refuses state that it cannot trust, names the reason and
// leaves the store as it was.
func TestDraftOperationsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	draftOf := func(id competios.DraftID, change func(*competios.Draft)) func(*draftStory) {
		return func(s *draftStory) { change(s.state.drafts[id]) }
	}
	intact := func(*draftStory) {}
	unreadable := func(draft *competios.Draft) { draft.GameID = "" }
	unencodableCompetition := func(s *draftStory) { s.state.competitions[s.competition].CreatedAt = unencodable }
	unencodableDraft := draftOf("chat", func(draft *competios.Draft) { draft.LastMutation = unencodable })
	unsealed := func(s *draftStory) {
		delete(s.state.scopedCommandNamespaces, s.slot)
		for key := range s.state.scopedCommands {
			delete(s.state.scopedCommands, key)
		}
	}
	forgotten := func(commandID string) func(*draftStory) {
		return func(s *draftStory) { delete(s.state.startReceipts, s.key(commandID)) }
	}
	tamperedStart := func(s *draftStory) {
		receipt := s.state.startReceipts[s.key("start")]
		receipt.Receipt.Outcome.AggregateVersion = 99
		s.state.startReceipts[s.key("start")] = receipt
		s.state.startReceipts[s.key("additional")] = receipt
	}
	type call = func(*draftStory) error
	start := func(change func(*competios.StartOrResumeDraftCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.start
			change(&command)
			_, err := s.StartOrResumeDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	additional := func(change func(*competios.CreateAdditionalDraftCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.additional
			change(&command)
			_, err := s.CreateAdditionalDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	update := func(change func(*competios.DraftUpdateCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.update
			change(&command)
			_, err := s.UpdateDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	submit := func(change func(*competios.DraftSubmitCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.submit
			change(&command)
			_, err := s.SubmitDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	claim := func(change func(*competios.DraftClaimAndSubmitCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.claim
			change(&command)
			_, err := s.ClaimAndSubmitDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	makePrimary := func(change func(*competios.MakePrimaryDraftCommand), at time.Duration) call {
		return func(s *draftStory) error {
			command := s.switched
			change(&command)
			_, err := s.MakePrimaryDraft(ctx, command, s.now.Add(at))
			return err
		}
	}
	sameStart := func(*competios.StartOrResumeDraftCommand) {}
	newStart := func(command *competios.StartOrResumeDraftCommand) {
		command.CommandID, command.DraftID = "start-new", "new"
	}
	sameAdditional := func(*competios.CreateAdditionalDraftCommand) {}
	newAdditional := func(command *competios.CreateAdditionalDraftCommand) {
		command.CommandID, command.DraftID = "additional-new", "new"
	}
	sameUpdate := func(*competios.DraftUpdateCommand) {}
	newUpdate := func(command *competios.DraftUpdateCommand) {
		command.CommandID, command.ExpectedAggregateVersion = "update-new", 3
	}
	submitSecond := func(command *competios.DraftSubmitCommand) {
		command.CommandID, command.Target, command.ExpectedAggregateVersion = "submit-second", "second", 3
	}
	claimChat := func(command *competios.DraftClaimAndSubmitCommand) {
		command.CommandID, command.DraftID, command.Source.ContextRef = "claim-chat", "chat", "story-other-chat"
	}
	storedResult := func(id competios.DraftID, commandID string) func(*draftStory) {
		return func(s *draftStory) {
			s.state.mutationResults[draftMutationResultKey{draftID: id, commandID: commandID}] = competios.DraftMutationResult{CommandID: commandID}
		}
	}
	occupied := func(id competios.DraftID) func(*draftStory) {
		return func(s *draftStory) {
			competition := s.state.competitions[s.competition]
			s.state.competitions[competios.DraftCompetitionID(id)] = competition
		}
	}
	const never = 1000 * 24 * time.Hour
	for _, test := range []struct {
		name    string
		prepare func(*draftStory)
		call    call
		want    error
	}{
		{"start: no time", intact, func(s *draftStory) error { _, err := s.StartOrResumeDraft(ctx, s.start, time.Time{}); return err }, competios.ErrInvalidDraftCommand},
		{"start: tampered receipt", tamperedStart, start(sameStart, 0), competios.ErrInvalidDraft},
		{"start: before its draft changed", intact, start(sameStart, -time.Hour), competios.ErrInvalidDraftCommand},
		{"start: primary slot of a closed draft", func(s *draftStory) { s.state.primaryDrafts[s.slot] = "first" }, start(newStart, 0), competios.ErrInvalidDraft},
		{"start: before the primary changed", intact, start(newStart, -time.Hour), competios.ErrInvalidDraftCommand},
		{"start: ledger entry without a receipt", forgotten("start"), start(sameStart, 0), competios.ErrInvalidDraft},
		{"start: identity in use", func(s *draftStory) { delete(s.state.primaryDrafts, s.slot) },
			start(func(command *competios.StartOrResumeDraftCommand) { command.CommandID = "start-new" }, 0), competios.ErrInvalidDraft},
		{"start: command of another action", func(s *draftStory) { delete(s.state.primaryDrafts, s.slot) },
			start(func(command *competios.StartOrResumeDraftCommand) {
				command.CommandID, command.DraftID = "update", "new"
			}, 0), competios.ErrCommandConflict},
		{"start: unencodable draft", unencodableDraft, start(sameStart, 0), nil},
		{"start: unencodable competition", unencodableCompetition, start(sameStart, 0), nil},

		{"additional: no time", intact, func(s *draftStory) error {
			_, err := s.CreateAdditionalDraft(ctx, s.additional, time.Time{})
			return err
		}, competios.ErrInvalidDraftCommand},
		{"additional: tampered receipt", tamperedStart, additional(sameAdditional, 0), competios.ErrInvalidDraft},
		{"additional: ledger entry without a receipt", func(s *draftStory) {
			forgotten("additional")(s)
			delete(s.state.drafts, "second")
			delete(s.state.primaryDrafts, s.slot)
		},
			additional(sameAdditional, 0), competios.ErrInvalidDraft},
		{"additional: identity in use", intact, additional(func(command *competios.CreateAdditionalDraftCommand) { command.CommandID = "additional-new" }, 0), competios.ErrInvalidDraft},
		{"additional: unreadable sibling", func(s *draftStory) {
			unsealed(s)
			unreadable(s.state.drafts["second"])
			s.state.drafts["second"].GameID = storyGame
			s.state.drafts["second"].RulesetVersion = ""
		},
			additional(newAdditional, 0), competios.ErrInvalidDraft},

		{"primary: no game", intact, func(s *draftStory) error { _, err := s.GetPrimaryDraft(ctx, s.principal, "", s.now); return err }, competios.ErrInvalidDraftCommand},
		{"get: no draft", intact, func(s *draftStory) error { _, err := s.GetDraft(ctx, s.principal, "", s.now); return err }, competios.ErrInvalidDraftCommand},
		{"list: no owner", intact, func(s *draftStory) error {
			_, err := s.ListDrafts(ctx, competios.DraftPrincipal{}, s.now)
			return err
		}, competios.ErrInvalidDraftCommand},
		{"list: unreadable draft", draftOf("chat", unreadable), func(s *draftStory) error { _, err := s.ListDrafts(ctx, s.principal, s.now); return err }, competios.ErrInvalidDraft},
		{"ruleset: unreadable draft", draftOf("second", unreadable), func(s *draftStory) error { _, err := s.GetDraftRulesetPin(ctx, s.principal, "second"); return err }, competios.ErrInvalidDraft},
		{"receipt: no command", intact, func(s *draftStory) error {
			_, err := s.GetDraftCreationReceipt(ctx, s.principal, storyGame, competios.DraftCreationActionStartOrResume, "")
			return err
		}, competios.ErrInvalidDraftCommand},
		{"receipt: another action", intact, func(s *draftStory) error {
			_, err := s.GetDraftCreationReceipt(ctx, s.principal, storyGame, competios.DraftCreationActionAdditional, "start")
			return err
		}, competios.ErrDraftNotFound},
		{"receipt: missing draft", func(s *draftStory) { delete(s.state.drafts, "first") }, func(s *draftStory) error {
			_, err := s.GetDraftCreationReceipt(ctx, s.principal, storyGame, competios.DraftCreationActionStartOrResume, "start")
			return err
		}, competios.ErrInvalidDraft},
		{"receipt: tampered", tamperedStart, func(s *draftStory) error {
			_, err := s.GetDraftCreationReceipt(ctx, s.principal, storyGame, competios.DraftCreationActionStartOrResume, "start")
			return err
		}, competios.ErrInvalidDraft},
		{"result: no command", intact, func(s *draftStory) error {
			_, err := s.GetDraftMutationResult(ctx, s.principal, "second", "")
			return err
		}, competios.ErrInvalidDraftCommand},
		{"result: unknown command", intact, func(s *draftStory) error {
			_, err := s.GetDraftMutationResult(ctx, s.principal, "second", "unknown")
			return err
		}, competios.ErrDraftNotFound},

		{"update: no time", intact, func(s *draftStory) error { _, err := s.UpdateDraft(ctx, s.update, time.Time{}); return err }, competios.ErrInvalidDraftCommand},
		{"update: expired", draftOf("second", func(draft *competios.Draft) { draft.ExpireIfDue(draft.ExpiresAt) }), update(newUpdate, 0), competios.ErrDraftExpired},
		{"update: receipt lost", draftOf("second", func(draft *competios.Draft) { delete(draft.CommandReceipts, "update") }), update(sameUpdate, 0), nil},
		{"update: tampered result", storedResult("second", "update"), update(sameUpdate, 0), competios.ErrInvalidDraft},
		{"update: result without a receipt", storedResult("second", "update-new"), update(newUpdate, 0), competios.ErrInvalidDraft},
		{"update: legacy summary without a namespace", func(s *draftStory) {
			unsealed(s)
			s.state.legacyScopedCommands[s.key("legacy")] = legacyScopedCommandSummary{}
		}, update(newUpdate, 0), competios.ErrInvalidDraft},

		{"update: superseded version", intact, update(func(command *competios.DraftUpdateCommand) { command.CommandID = "update-new" }, 0), competios.ErrDraftStaleVersion},
		{"update: ledger entry without a receipt", func(s *draftStory) {
			command := s.update
			newUpdate(&command)
			s.state.scopedCommands[s.key(command.CommandID)], _ = competios.DraftUpdateScope(command, storyGame)
		}, update(newUpdate, 0), competios.ErrInvalidDraft},

		{"submit: no time", intact, func(s *draftStory) error { _, err := s.SubmitDraft(ctx, s.submit, time.Time{}); return err }, competios.ErrInvalidDraftCommand},
		{"submit: superseded version", intact, submit(func(command *competios.DraftSubmitCommand) {
			submitSecond(command)
			command.ExpectedAggregateVersion = 1
		}, 0), competios.ErrDraftStaleVersion},
		{"submit: tampered result", storedResult("first", "submit"), submit(func(*competios.DraftSubmitCommand) {}, 0), competios.ErrInvalidDraft},
		{"submit: competition identity in use", occupied("second"), submit(submitSecond, 0), competios.ErrCompetitionAlreadyExists},
		{"submit: result without a receipt", storedResult("second", "submit-second"), submit(submitSecond, 0), competios.ErrInvalidDraft},

		{"claim: no time", intact, func(s *draftStory) error {
			_, err := s.ClaimAndSubmitDraft(ctx, s.claim, time.Time{})
			return err
		}, competios.ErrInvalidDraftCommand},
		{"claim: expired", intact, claim(claimChat, never), competios.ErrDraftExpired},
		{"claim: by another owner", intact, claim(func(command *competios.DraftClaimAndSubmitCommand) { command.Target.Subject = "someone-else" }, 0), competios.ErrDraftNotFound},
		{"claim: another command", intact, claim(func(command *competios.DraftClaimAndSubmitCommand) { command.CommandID = "claim-again" }, 0), competios.ErrCommandConflict},
		{"claim: corrupt primary of the claimant", func(s *draftStory) { s.state.primaryDrafts[s.slot] = "missing" }, claim(claimChat, 0), competios.ErrInvalidDraft},
		{"claim: superseded version", intact, claim(func(command *competios.DraftClaimAndSubmitCommand) {
			claimChat(command)
			command.ExpectedAggregateVersion = 9
		}, 0), competios.ErrDraftStaleVersion},

		{"switch: no time", intact, func(s *draftStory) error { _, err := s.MakePrimaryDraft(ctx, s.switched, time.Time{}); return err }, competios.ErrInvalidDraftCommand},
		{"switch: another owner's draft", intact, makePrimary(func(command *competios.MakePrimaryDraftCommand) { command.Target = "chat" }, 0), competios.ErrDraftNotFound},
		{"switch: corrupt primary slot", func(s *draftStory) {
			s.addThird(t)
			s.state.primaryDrafts[s.slot] = "missing"
		}, makePrimary(switchThird, 0), competios.ErrInvalidDraft},
		{"switch: new command in the ledger", func(s *draftStory) {
			s.addThird(t)
			command := s.switched
			switchThird(&command)
			s.state.scopedCommands[s.key(command.CommandID)], _ = competios.DraftMakePrimaryScope(command, storyGame, "second")
		}, makePrimary(switchThird, 0), competios.ErrInvalidDraft},
		{"switch: ledger entry without a receipt", func(s *draftStory) {
			delete(s.state.primarySwitchReceipts, s.key("switch"))
			delete(s.state.primaryDrafts, s.slot)
		}, makePrimary(func(*competios.MakePrimaryDraftCommand) {}, 0), nil},
		{"switch: ledger entry of another command", func(s *draftStory) {
			command := s.state.scopedCommands[s.key("switch")]
			command.Fingerprint = s.state.scopedCommands[s.key("update")].Fingerprint
			s.state.scopedCommands[s.key("switch")] = command
		}, makePrimary(func(*competios.MakePrimaryDraftCommand) {}, 0), competios.ErrCommandConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			story := newDraftStory(t)
			test.prepare(story)
			before, unclonable := cloneState(story.state)
			err := test.call(story)
			if err == nil || test.want != nil && !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
			after, _ := cloneState(story.state)
			if expiry := errors.Is(err, competios.ErrDraftExpired); !expiry && unclonable == nil && !reflect.DeepEqual(after, before) {
				t.Error("a refused command changed the state")
			}
		})
	}
}

func TestExpiredPrimaryYieldsToTheNewOne(t *testing.T) {
	t.Parallel()
	story := newDraftStory(t)
	story.addThird(t)
	command := story.switched
	switchThird(&command)
	outcome, err := story.MakePrimaryDraft(context.Background(), command, story.state.drafts["second"].ExpiresAt)
	if err != nil || outcome.DraftID != "third" {
		t.Fatalf("switch = (%+v, %v)", outcome, err)
	}
	if story.state.primaryDrafts[story.slot] != "third" || story.state.drafts["second"].State != competios.DraftStateExpired {
		t.Errorf("primary = %q, previous state = %q", story.state.primaryDrafts[story.slot], story.state.drafts["second"].State)
	}
}

// Before the shared command ledger existed, two drafts could hold receipts of
// different commands under one ID. Sealing the namespace keeps such an ID
// refused for good, and keeps every other old command replayable.
func TestSealingSummarisesOldReceipts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	story := newDraftStory(t)
	story.addThird(t)
	title := "Third"
	clash := competios.DraftUpdateCommand{CommandID: "update", Principal: story.principal, Target: "third", ExpectedAggregateVersion: 1, Patch: competios.DraftPatch{Title: &title}}
	if _, err := story.state.drafts["third"].Update(clash, story.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	delete(story.state.scopedCommandNamespaces, story.slot)
	for key := range story.state.scopedCommands {
		if key.slot == story.slot {
			delete(story.state.scopedCommands, key)
		}
	}
	next := clash
	next.CommandID, next.ExpectedAggregateVersion = "update-next", 2
	if _, err := story.UpdateDraft(ctx, next, story.now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if summary := story.state.legacyScopedCommands[story.key("update")]; !summary.conflicting {
		t.Errorf("clashing summary = %+v", summary)
	}
	if _, err := story.UpdateDraft(ctx, clash, story.now.Add(3*time.Hour)); !errors.Is(err, competios.ErrCommandConflict) {
		t.Errorf("clashing command = %v, want ErrCommandConflict", err)
	}

	// The submission was summarised too, so its replay is recorded in the ledger
	// instead of being applied again.
	outcome, err := story.SubmitDraft(ctx, story.submit, story.now.Add(3*time.Hour))
	if err != nil || !outcome.Replayed || outcome.CompetitionID != story.competition {
		t.Errorf("replay of a summarised command = (%+v, %v)", outcome, err)
	}
	if _, recorded := story.state.scopedCommands[story.key("submit")]; !recorded {
		t.Error("the replay did not move the command to the ledger")
	}
}

func TestProvisionalOperationsNeedAProvisionalOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	story := newDraftStory(t)
	for name, test := range map[string]struct {
		call func() error
		want error
	}{
		"start": {func() error {
			_, err := story.StartOrResumeProvisionalDraft(ctx, competios.ProvisionalStartOrResumeDraftCommand{CommandID: "p", Principal: story.owner, GameID: storyGame, RulesetVersion: "v1", DraftID: "p"}, story.now)
			return err
		}, competios.ErrInvalidDraftCommand},
		"additional": {func() error {
			_, err := story.CreateAdditionalProvisionalDraft(ctx, competios.ProvisionalCreateAdditionalDraftCommand{CommandID: "p", Principal: story.owner, GameID: storyGame, RulesetVersion: "v1", DraftID: "p"}, story.now)
			return err
		}, competios.ErrInvalidDraftCommand},
		"primary": {func() error {
			_, err := story.GetProvisionalPrimaryDraft(ctx, story.owner, storyGame, story.now)
			return err
		}, competios.ErrDraftNotFound},
		"ruleset": {func() error { _, err := story.GetProvisionalDraftRulesetPin(ctx, story.owner, "second"); return err }, competios.ErrDraftNotFound},
		"receipt": {func() error {
			_, err := story.GetProvisionalDraftCreationReceipt(ctx, story.owner, storyGame, competios.DraftCreationActionStartOrResume, "start")
			return err
		}, competios.ErrDraftNotFound},
		"result": {func() error {
			_, err := story.GetProvisionalDraftMutationResult(ctx, story.owner, "second", "update")
			return err
		}, competios.ErrDraftNotFound},
		"get":  {func() error { _, err := story.GetProvisionalDraft(ctx, story.owner, "second", story.now); return err }, competios.ErrDraftNotFound},
		"list": {func() error { _, err := story.ListProvisionalDrafts(ctx, story.owner, story.now); return err }, competios.ErrDraftNotFound},
		"update": {func() error {
			_, err := story.UpdateProvisionalDraft(ctx, competios.ProvisionalDraftUpdateCommand{Principal: story.owner, Target: "second"}, story.now)
			return err
		}, competios.ErrDraftNotFound},
		"abandon": {func() error {
			_, err := story.AbandonProvisionalDraft(ctx, competios.ProvisionalDraftAbandonCommand{Principal: story.owner, Target: "second"}, story.now)
			return err
		}, competios.ErrDraftNotFound},
	} {
		if err := test.call(); !errors.Is(err, test.want) {
			t.Errorf("%s by an authenticated owner = %v, want %v", name, err, test.want)
		}
	}
}
