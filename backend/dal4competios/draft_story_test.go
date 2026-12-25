package dal4competios

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
)

const storyGame = "chess-raiders"

var (
	storyOwner     = competios.DraftPrincipal{Subject: "story-owner", SpaceID: "story-space"}
	storyPrincipal = competios.AuthenticatedDraftOwner(storyOwner)
	storyGuest     = competios.DraftOwner{Kind: competios.DraftOwnerProvisional, Subject: "story-guest", ContextRef: "story-context"}
)

// draftStory issues draft commands with a fixed clock and collects what differs
// from the expectation.
type draftStory struct {
	*Repository
	now      time.Time
	failures []error
}

func newDraftStory(db dal.DB) *draftStory {
	return &draftStory{Repository: New(db), now: storeSuiteTime}
}

func (s *draftStory) want(step string, err, want error) {
	if !errors.Is(err, want) || want == nil && err != nil {
		s.failures = append(s.failures, fmt.Errorf("%s: error = %v, want %v", step, err, want))
	}
}

func (s *draftStory) start(id string) competios.StartOrResumeDraftCommand {
	return competios.StartOrResumeDraftCommand{CommandID: "start-" + id, Principal: storyOwner, GameID: storyGame, RulesetVersion: "v1", DraftID: competios.DraftID("story-draft-" + id)}
}

func (s *draftStory) add(id string) competios.CreateAdditionalDraftCommand {
	return competios.CreateAdditionalDraftCommand{CommandID: "add-" + id, Principal: storyOwner, GameID: storyGame, RulesetVersion: "v1", DraftID: competios.DraftID("story-draft-" + id)}
}

func (s *draftStory) promote(id string, version int64) competios.MakePrimaryDraftCommand {
	return competios.MakePrimaryDraftCommand{CommandID: "promote-" + id, Principal: storyOwner, Target: competios.DraftID("story-draft-" + id), ExpectedAggregateVersion: version}
}

func (s *draftStory) update(id string, version int64) competios.DraftUpdateCommand {
	title := "Title of " + id
	return competios.DraftUpdateCommand{CommandID: "update-" + id, Principal: storyOwner, Target: competios.DraftID("story-draft-" + id), ExpectedAggregateVersion: version, Patch: competios.DraftPatch{Title: &title}}
}

func (s *draftStory) abandon(id string, version int64) competios.DraftAbandonCommand {
	return competios.DraftAbandonCommand{CommandID: "abandon-" + id, Principal: storyOwner, Target: competios.DraftID("story-draft-" + id), ExpectedAggregateVersion: version}
}

func (s *draftStory) submit(id string, version int64) competios.DraftSubmitCommand {
	return competios.DraftSubmitCommand{CommandID: "submit-" + id, Principal: storyOwner, Target: competios.DraftID("story-draft-" + id), ExpectedAggregateVersion: version}
}

// do runs a command and checks its error and whether it was a replay.
func (s *draftStory) do(command any, replayed bool, want error) {
	ctx := context.Background()
	var err error
	var got bool
	switch command := command.(type) {
	case competios.StartOrResumeDraftCommand:
		outcome, failure := s.StartOrResumeDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.CreateAdditionalDraftCommand:
		outcome, failure := s.CreateAdditionalDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.MakePrimaryDraftCommand:
		outcome, failure := s.MakePrimaryDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.DraftUpdateCommand:
		outcome, failure := s.UpdateDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.DraftAbandonCommand:
		outcome, failure := s.AbandonDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.DraftSubmitCommand:
		outcome, failure := s.SubmitDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	case competios.DraftClaimAndSubmitCommand:
		outcome, failure := s.ClaimAndSubmitDraft(ctx, command, s.now)
		got, err = outcome.Replayed, failure
	}
	s.want(fmt.Sprintf("%+v", command), err, want)
	if got != replayed {
		s.failures = append(s.failures, fmt.Errorf("%+v: replayed = %t", command, got))
	}
}

// expire moves the clock to when every draft written so far is due.
func (s *draftStory) expire() { s.now = s.now.AddDate(1, 0, 0) }

// change writes to the database behind the repository's back.
func (s *draftStory) change(write func(context.Context, dal.ReadwriteTransaction) error) {
	db := s.DB
	if probing, ok := db.(probingDB); ok {
		db = probing.DB
	}
	s.want("change", db.RunReadwriteTransaction(context.Background(), write), nil)
}

func (s *draftStory) delete(keys ...*record.Key) {
	s.change(func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		for _, key := range keys {
			if err := tx.Delete(ctx, key); err != nil {
				return err
			}
		}
		return nil
	})
}

// forget removes the ledger, as it is for commands of an older version.
func (s *draftStory) forget(commandIDs ...string) {
	keys := []*record.Key{draftScopedCommandNamespaceKey(storyPrincipal, storyGame)}
	for _, id := range commandIDs {
		keys = append(keys, draftScopedCommandKey(storyPrincipal, storyGame, id))
	}
	s.delete(keys...)
}

// read runs every query about a draft and its creation.
func (s *draftStory) read(id string, action competios.DraftCreationAction, creation, mutation string) {
	ctx := context.Background()
	draftID := competios.DraftID("story-draft-" + id)
	draft, err := s.GetDraft(ctx, storyOwner, draftID, s.now)
	s.want("get", err, nil)
	pin, err := s.GetDraftRulesetPin(ctx, storyOwner, draftID)
	s.want("ruleset pin", err, nil)
	receipt, err := s.GetDraftCreationReceipt(ctx, storyOwner, storyGame, action, creation)
	s.want("creation receipt", err, nil)
	result, err := s.GetDraftMutationResult(ctx, storyOwner, draftID, mutation)
	s.want("mutation result", err, nil)
	if draft != nil && (draft.ID != draftID || pin != draft.RulesetVersion || receipt.Receipt.Outcome.DraftID != draftID || result.Outcome.DraftID != draftID) {
		s.failures = append(s.failures, fmt.Errorf("read %s = %+v, %q, %+v, %+v", id, draft, pin, receipt, result))
	}
}

func (s *draftStory) primary(id string, want error) {
	draft, err := s.GetPrimaryDraft(context.Background(), storyOwner, storyGame, s.now)
	s.want("primary", err, want)
	if want == nil && draft != nil && draft.ID != competios.DraftID("story-draft-"+id) {
		s.failures = append(s.failures, fmt.Errorf("primary draft = %s, want %s", draft.ID, id))
	}
}

func (s *draftStory) list(count int) {
	drafts, err := s.ListDrafts(context.Background(), storyOwner, s.now)
	s.want("list", err, nil)
	if err == nil && len(drafts) != count {
		s.failures = append(s.failures, fmt.Errorf("listed %d drafts, want %d", len(drafts), count))
	}
}

// claim starts a guest's draft and returns the command that claims it.
func (s *draftStory) claim(id string) competios.DraftClaimAndSubmitCommand {
	draftID := competios.DraftID("story-draft-" + id)
	_, err := s.StartOrResumeProvisionalDraft(context.Background(), competios.ProvisionalStartOrResumeDraftCommand{
		CommandID: "start-" + id, Principal: storyGuest, GameID: storyGame, RulesetVersion: "v1", DraftID: draftID,
	}, s.now)
	s.want("guest start", err, nil)
	return competios.DraftClaimAndSubmitCommand{CommandID: "claim-" + id, Source: storyGuest, Target: storyPrincipal, DraftID: draftID, ExpectedAggregateVersion: 1}
}

// draftStories lead a draft through its whole life, through expiry at each
// step, through a claim, and through replays that no ledger records.
var draftStories = map[string]func(*draftStory){
	"life": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.do(s.start("a"), true, nil)
		resume := s.start("a")
		resume.CommandID = "resume-a"
		s.do(resume, false, nil)
		s.do(s.add("b"), false, nil)
		s.do(s.add("b"), true, nil)
		s.do(s.promote("b", 1), false, nil)
		s.do(s.promote("b", 1), true, nil)
		s.primary("b", nil)
		s.do(s.update("b", 2), false, nil)
		s.do(s.update("b", 2), true, nil)
		s.read("b", competios.DraftCreationActionAdditional, "add-b", "update-b")
		s.do(s.submit("b", 3), false, nil)
		s.do(s.submit("b", 3), true, nil)
		s.primary("", competios.ErrDraftNotFound)
		s.do(s.promote("a", 2), false, nil)
		s.do(s.abandon("a", 3), false, nil)
		s.do(s.abandon("a", 3), true, nil)
		again := s.promote("a", 4)
		again.CommandID = "promote-a-again"
		s.do(again, false, competios.ErrDraftClosed)
		s.list(2)
	},
	"legacy": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.do(s.add("b"), false, nil)
		s.do(s.promote("b", 1), false, nil)
		s.do(s.update("b", 2), false, nil)
		s.do(s.submit("a", 2), false, nil)
		all := []string{"start-a", "add-b", "promote-b", "update-b", "submit-a"}
		for _, command := range []any{s.start("a"), s.add("b"), s.promote("b", 1), s.update("b", 2), s.submit("a", 2)} {
			s.forget(all...)
			s.do(command, true, nil)
		}
	},
	"claim": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		claim := s.claim("g")
		s.do(claim, false, nil)
		s.do(claim, true, nil)
	},
	"claim across owner pages": func(s *draftStory) {
		claim := s.claim("g")
		for index := range maxDraftsPerOwnerPage {
			_, err := s.CreateAdditionalProvisionalDraft(context.Background(), competios.ProvisionalCreateAdditionalDraftCommand{
				CommandID: fmt.Sprintf("add-%02d", index), Principal: storyGuest, GameID: storyGame, RulesetVersion: "v1",
				DraftID: competios.DraftID(fmt.Sprintf("story-draft-page-%02d", index)),
			}, s.now)
			s.want("guest addition", err, nil)
		}
		s.do(claim, false, nil)
	},
	"claim by a new owner": func(s *draftStory) { s.do(s.claim("g"), false, nil) },
	"late claim": func(s *draftStory) {
		claim := s.claim("g")
		s.expire()
		s.do(claim, false, competios.ErrDraftExpired)
		s.do(claim, false, competios.ErrDraftExpired)
	},
	"late start": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.expire()
		s.do(s.start("b"), false, nil)
		s.do(s.start("a"), false, competios.ErrDraftExpired)
		s.primary("b", nil)
	},
	"late replay": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.expire()
		s.do(s.start("a"), false, competios.ErrDraftExpired)
		s.do(s.start("a"), false, competios.ErrDraftExpired)
	},
	"late addition replay": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.do(s.add("b"), false, nil)
		s.expire()
		s.do(s.add("b"), false, competios.ErrDraftExpired)
	},
	"late update": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.expire()
		s.do(s.update("a", 1), false, competios.ErrDraftExpired)
		s.do(s.update("a", 1), false, competios.ErrDraftExpired)
	},
	"late submission": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.expire()
		s.do(s.submit("a", 1), false, competios.ErrDraftExpired)
	},
	"late reads": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.do(s.add("b"), false, nil)
		s.expire()
		s.primary("", competios.ErrDraftNotFound)
		s.list(2)
	},
	"late get": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.expire()
		draft, err := s.GetDraft(context.Background(), storyOwner, "story-draft-a", s.now)
		s.want("get", err, nil)
		if err == nil && draft.State != competios.DraftStateExpired {
			s.failures = append(s.failures, fmt.Errorf("state = %s, want expired", draft.State))
		}
	},
	"late target": func(s *draftStory) {
		s.do(s.add("b"), false, nil)
		s.expire()
		s.do(s.promote("b", 1), false, competios.ErrDraftExpired)
		s.do(s.promote("b", 1), false, competios.ErrDraftExpired)
	},
	"late previous primary": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.now = s.now.AddDate(0, 0, 20)
		s.do(s.add("b"), false, nil)
		s.now = s.now.AddDate(0, 0, 20)
		s.do(s.promote("b", 1), false, nil)
		s.do(s.promote("b", 1), true, nil)
	},
	"late primary at a replayed switch": func(s *draftStory) {
		s.do(s.start("a"), false, nil)
		s.do(s.add("b"), false, nil)
		s.do(s.promote("b", 1), false, nil)
		s.expire()
		s.do(s.promote("b", 1), false, competios.ErrDraftExpired)
		s.do(s.promote("b", 1), false, competios.ErrDraftExpired)
	},
	"late target of an overtaken switch": func(s *draftStory) {
		s.do(s.add("b"), false, nil)
		s.do(s.add("c"), false, nil)
		s.do(s.promote("b", 1), false, nil)
		s.do(s.promote("c", 1), false, nil)
		s.now = s.now.AddDate(0, 0, 20)
		s.do(s.update("c", 2), false, nil)
		s.now = s.now.AddDate(0, 0, 20)
		s.do(s.promote("b", 1), false, competios.ErrDraftExpired)
	},
}

func init() {
	for name, story := range draftStories {
		storeSuites["draft "+name] = func(newDB func() dal.DB) []error {
			s := newDraftStory(newDB())
			story(s)
			return s.failures
		}
	}
}
