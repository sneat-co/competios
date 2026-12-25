package competios

import (
	"errors"
	"testing"
)

func TestDraftScopedCommandNamespaceCanonicalizesOwnerHistory(t *testing.T) {
	t.Parallel()
	principal := DraftPrincipal{Subject: "creator-1", SpaceID: "space-1"}
	namespace, err := NewDraftScopedCommandNamespace(principal, chessRaidersGameID, []DraftID{"draft-z", "draft-a", "draft-m"})
	if err != nil {
		t.Fatalf("seal command namespace: %v", err)
	}
	if got, want := namespace.LegacyDraftIDs, []DraftID{"draft-a", "draft-m", "draft-z"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("canonical legacy order = %v, want %v", got, want)
	}
	if !namespace.Matches(principal, chessRaidersGameID) || namespace.Matches(principal, "other-game") || namespace.Matches(DraftPrincipal{Subject: "other", SpaceID: principal.SpaceID}, chessRaidersGameID) {
		t.Fatalf("namespace matching did not bind exact owner/game: %#v", namespace)
	}
	clone := CloneDraftScopedCommandNamespace(namespace)
	clone.LegacyDraftIDs[0] = "changed-draft"
	if namespace.LegacyDraftIDs[0] != "draft-a" {
		t.Fatalf("namespace clone aliased sealed legacy history: %#v", namespace)
	}

	provisional := DraftOwner{Kind: DraftOwnerProvisional, Subject: "telegram-owner", ContextRef: "chat-1"}
	provisionalNamespace, err := NewDraftScopedCommandNamespaceForOwner(provisional, chessRaidersGameID, nil)
	if err != nil || !provisionalNamespace.MatchesOwner(provisional, chessRaidersGameID) {
		t.Fatalf("provisional namespace = %#v, %v", provisionalNamespace, err)
	}
	for _, mutate := range []func(*DraftScopedCommandNamespace){
		func(value *DraftScopedCommandNamespace) { value.SchemaVersion++ },
		func(value *DraftScopedCommandNamespace) { value.GameID = "other-game" },
		func(value *DraftScopedCommandNamespace) { value.LegacyDraftIDs = []DraftID{"draft-a", "draft-a"} },
	} {
		invalid := namespace
		invalid.LegacyDraftIDs = append([]DraftID(nil), namespace.LegacyDraftIDs...)
		mutate(&invalid)
		if err := invalid.Validate(); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("invalid sealed namespace accepted: %#v / %v", invalid, err)
		}
	}
}

func TestDraftScopesBindEachMutationAndRejectCrossContextReuse(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	title := "Scoped Chess Raiders Cup"
	start := StartOrResumeDraftCommand{CommandID: "scope-start", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: draft.ID}
	additional := CreateAdditionalDraftCommand{CommandID: "scope-additional", Principal: principal, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: "draft-additional"}
	update := DraftUpdateCommand{CommandID: "scope-update", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion, Patch: DraftPatch{Title: &title}}
	abandon := DraftAbandonCommand{CommandID: "scope-abandon", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion}
	submit := DraftSubmitCommand{CommandID: "scope-submit", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion}
	primary := MakePrimaryDraftCommand{CommandID: "scope-primary", Principal: principal, Target: draft.ID, ExpectedAggregateVersion: draft.AggregateVersion}

	tests := []struct {
		name   string
		build  func() (DraftScopedCommand, error)
		action string
		target DraftID
	}{
		{name: "start", build: func() (DraftScopedCommand, error) { return DraftStartOrResumeScope(start) }, action: draftStartOrResumeAction, target: draft.ID},
		{name: "additional", build: func() (DraftScopedCommand, error) { return DraftCreateAdditionalScope(additional) }, action: draftCreateAdditionalAction, target: additional.DraftID},
		{name: "make-primary", build: func() (DraftScopedCommand, error) {
			return DraftMakePrimaryScope(primary, draft.GameID, "draft-previous")
		}, action: draftActionMakePrimary, target: draft.ID},
		{name: "update", build: func() (DraftScopedCommand, error) { return DraftUpdateScope(update, draft.GameID) }, action: draftActionUpdate, target: draft.ID},
		{name: "abandon", build: func() (DraftScopedCommand, error) { return DraftAbandonScope(abandon, draft.GameID) }, action: draftActionAbandon, target: draft.ID},
		{name: "submit", build: func() (DraftScopedCommand, error) { return DraftSubmitScope(submit, draft.GameID) }, action: draftActionSubmit, target: draft.ID},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scope, err := test.build()
			if err != nil {
				t.Fatalf("build scope: %v", err)
			}
			if scope.Action != test.action || scope.Target != test.target || scope.GameID != draft.GameID || scope.Fingerprint == "" || scope.Validate() != nil {
				t.Fatalf("scoped command = %#v", scope)
			}
			if !scope.Matches(scope) {
				t.Fatalf("scoped command did not match itself: %#v", scope)
			}
			changed := scope
			changed.Fingerprint = "different"
			if scope.Matches(changed) {
				t.Fatalf("scoped command matched a changed payload: %#v", scope)
			}
		})
	}

	changedVersion := update
	changedVersion.ExpectedAggregateVersion++
	first, err := DraftUpdateScope(update, draft.GameID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := DraftUpdateScope(changedVersion, draft.GameID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint == second.Fingerprint {
		t.Fatalf("scope fingerprint ignored aggregate version: %#v / %#v", first, second)
	}

	for _, build := range []func() (DraftScopedCommand, error){
		func() (DraftScopedCommand, error) {
			return DraftStartOrResumeScope(StartOrResumeDraftCommand{CommandID: start.CommandID, Principal: principal, GameID: "other-game", RulesetVersion: start.RulesetVersion, DraftID: start.DraftID})
		},
		func() (DraftScopedCommand, error) { return DraftMakePrimaryScope(primary, draft.GameID, draft.ID) },
		func() (DraftScopedCommand, error) { return DraftUpdateScope(update, "other-game") },
		func() (DraftScopedCommand, error) {
			return DraftAbandonScope(DraftAbandonCommand{CommandID: abandon.CommandID, Principal: DraftPrincipal{}, Target: abandon.Target, ExpectedAggregateVersion: abandon.ExpectedAggregateVersion}, draft.GameID)
		},
	} {
		if _, err := build(); !errors.Is(err, ErrInvalidDraftCommand) {
			t.Fatalf("cross-context or invalid scope = %v, want invalid draft command", err)
		}
	}

	provisional := DraftOwner{Kind: DraftOwnerProvisional, Subject: "telegram-owner", ContextRef: "chat-1"}
	provisionalStart := ProvisionalStartOrResumeDraftCommand{CommandID: "scope-provisional-start", Principal: provisional, GameID: draft.GameID, RulesetVersion: draft.RulesetVersion, DraftID: "provisional-draft"}
	provisionalUpdate := ProvisionalDraftUpdateCommand{CommandID: "scope-provisional-update", Principal: provisional, Target: provisionalStart.DraftID, ExpectedAggregateVersion: 1, Patch: DraftPatch{Title: &title}}
	provisionalAbandon := ProvisionalDraftAbandonCommand{CommandID: "scope-provisional-abandon", Principal: provisional, Target: provisionalStart.DraftID, ExpectedAggregateVersion: 1}
	for _, build := range []func() (DraftScopedCommand, error){
		func() (DraftScopedCommand, error) { return ProvisionalDraftStartOrResumeScope(provisionalStart) },
		func() (DraftScopedCommand, error) { return DraftOwnerStartOrResumeScope(provisionalStart) },
		func() (DraftScopedCommand, error) {
			return ProvisionalDraftUpdateScope(provisionalUpdate, draft.GameID)
		},
		func() (DraftScopedCommand, error) { return DraftOwnerUpdateScope(provisionalUpdate, draft.GameID) },
		func() (DraftScopedCommand, error) {
			return ProvisionalDraftAbandonScope(provisionalAbandon, draft.GameID)
		},
		func() (DraftScopedCommand, error) { return DraftOwnerAbandonScope(provisionalAbandon, draft.GameID) },
	} {
		if scope, err := build(); err != nil || scope.Validate() != nil {
			t.Fatalf("valid provisional scope = %#v, %v", scope, err)
		}
	}
	if _, err := ProvisionalDraftUpdateScope(DraftOwnerUpdateCommand{CommandID: "wrong-owner", Principal: AuthenticatedDraftOwner(principal), Target: draft.ID, ExpectedAggregateVersion: 1, Patch: DraftPatch{Title: &title}}, draft.GameID); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Fatalf("authenticated owner accepted by provisional update: %v", err)
	}
	if _, err := ProvisionalDraftAbandonScope(DraftOwnerAbandonCommand{CommandID: "wrong-owner-abandon", Principal: AuthenticatedDraftOwner(principal), Target: draft.ID, ExpectedAggregateVersion: 1}, draft.GameID); !errors.Is(err, ErrInvalidDraftCommand) {
		t.Fatalf("authenticated owner accepted by provisional abandon: %v", err)
	}

	creation, err := NewDraftCreationReceipt(start, DraftCreationActionStartOrResume, draft, now)
	if err != nil {
		t.Fatal(err)
	}
	startScope, err := DraftScopeFromStartReceipt(draft.GameID, creation.Receipt)
	if err != nil || !startScope.Matches(firstScope(t, start)) {
		t.Fatalf("start receipt scope = %#v, %v", startScope, err)
	}
	additionalCreation, err := NewDraftCreationReceipt(StartOrResumeDraftCommand(additional), DraftCreationActionAdditional, draft, now)
	if err != nil {
		t.Fatal(err)
	}
	additionalScope, err := DraftScopeFromCreationReceipt(draft.GameID, additionalCreation)
	if err != nil || additionalScope.Action != draftCreateAdditionalAction || additionalScope.Target != additional.DraftID {
		t.Fatalf("additional receipt scope = %#v, %v", additionalScope, err)
	}

	if _, err := draft.Update(update, now); err != nil {
		t.Fatal(err)
	}
	aggregateScope, err := DraftScopeFromAggregateReceipt(draft.GameID, draft.CommandReceipts[update.CommandID])
	if err != nil || !aggregateScope.Matches(first) {
		t.Fatalf("aggregate receipt scope = %#v, %v", aggregateScope, err)
	}
	if _, err := DraftScopeFromAggregateReceipt(draft.GameID, DraftCommandReceipt{Action: draftActionRelinquishPrimary}); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("relinquish receipt scope = %v, want draft not found", err)
	}
}

func firstScope(t *testing.T, command StartOrResumeDraftCommand) DraftScopedCommand {
	t.Helper()
	scope, err := DraftStartOrResumeScope(command)
	if err != nil {
		t.Fatal(err)
	}
	return scope
}
