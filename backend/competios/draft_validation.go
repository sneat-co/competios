package competios

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
)

// history replays the aggregate from its genesis and returns what each version
// of it looked like, the current one last. It fails unless every receipt
// records the exact effect of its command and the stored state is the result of
// them all. Nothing else decides what a Draft looked like, so a validated Draft
// and a reconstructed projection cannot disagree.
func (d *Draft) history() ([]DraftOutcomeSnapshot, error) {
	source := d.SourcePrincipal()
	if d == nil || ValidateDraftID(d.ID) != nil || ValidateDraftOwner(source) != nil ||
		d.GameID != chessRaidersGameID || validateDraftRulesetVersion(d.RulesetVersion) != nil || d.CreatedAt.IsZero() {
		return nil, ErrInvalidDraft
	}
	genesisOwner := DraftOwner{
		Kind:       d.Genesis.OwnerKind,
		Subject:    d.Genesis.OwnerSubject,
		SpaceID:    d.Genesis.OwnerSpaceID,
		ContextRef: d.Genesis.OwnerContextRef,
	}
	if d.Genesis.ID != d.ID || !genesisOwner.Equal(source) || d.Genesis.GameID != d.GameID ||
		d.Genesis.RulesetVersion != d.RulesetVersion || !d.Genesis.CreatedAt.Equal(d.CreatedAt) ||
		d.Genesis.DefaultContent != defaultChessRaidersDraftContent() ||
		(d.State == DraftStateExpired) == d.ExpiredAt.IsZero() {
		return nil, ErrInvalidDraft
	}
	current := d.outcomeSnapshot()
	current.setOwner(source)
	current.Content, current.State, current.CompetitionID = d.Genesis.DefaultContent, DraftStateActive, ""
	current.AggregateVersion, current.ContentRevision = 1, 1
	current.LastMutation, current.ExpiresAt = d.Genesis.CreatedAt, d.Genesis.CreatedAt.Add(draftExpiry)
	versions := []DraftOutcomeSnapshot{*current}

	commandIDs := slices.SortedFunc(maps.Keys(d.CommandReceipts), func(left, right string) int {
		return cmp.Compare(d.CommandReceipts[left].Outcome.AggregateVersion, d.CommandReceipts[right].Outcome.AggregateVersion)
	})
	for _, commandID := range commandIDs {
		receipt := d.CommandReceipts[commandID]
		next, valid := current.replay(source, receipt)
		if !valid || receipt.CommandID != commandID {
			return nil, ErrInvalidDraft
		}
		current, versions = next, append(versions, *next)
	}
	if d.OwnershipClaim != nil {
		next, valid := current.replayClaim(source, *d.OwnershipClaim)
		if !valid {
			return nil, ErrInvalidDraft
		}
		current, versions = next, append(versions, *next)
	} else if d.State == DraftStateExpired {
		if current.State != DraftStateActive || d.ExpiredAt.Before(current.ExpiresAt) {
			return nil, ErrInvalidDraft
		}
		// Expiry is not an edit, so the last mutation stays what it was.
		current = current.next(DraftStateExpired)
		versions = append(versions, *current)
	}
	if d.Content != current.Content || !d.LastMutation.Equal(current.LastMutation) ||
		!sameMutationOutcome(d.mutationOutcome(), current.mutationOutcome()) {
		return nil, ErrInvalidDraft
	}
	return versions, nil
}

// next returns the following version, unchanged but for its state.
func (s *DraftOutcomeSnapshot) next(state DraftState) *DraftOutcomeSnapshot {
	next := *s
	next.AggregateVersion++
	next.ContentRevision++
	next.State = state
	if state == DraftStateSubmitted {
		next.CompetitionID = DraftCompetitionID(s.DraftID)
	}
	return &next
}

// replay applies one recorded command and reports whether its receipt is valid.
func (s *DraftOutcomeSnapshot) replay(source DraftOwner, receipt DraftCommandReceipt) (*DraftOutcomeSnapshot, bool) {
	next, valid := s.next(s.State), false
	switch receipt.Action {
	case draftActionUpdate:
		patch, err := decodeCanonical[DraftPatch](receipt.CanonicalPayload)
		valid = err == nil && applyDraftPatch(&next.Content, patch) == nil
		next.ExpiresAt = receipt.ProcessedAt.Add(draftExpiry)
	case draftActionAbandon:
		next = s.next(DraftStateAbandoned)
		valid = isCanonicalEmptyPayload(receipt.CanonicalPayload)
	case draftActionSubmit:
		next = s.next(DraftStateSubmitted)
		valid = isCanonicalEmptyPayload(receipt.CanonicalPayload)
	case draftActionMakePrimary, draftActionRelinquishPrimary:
		payload, err := decodeCanonical[draftPrimaryPayload](receipt.CanonicalPayload)
		valid = err == nil && validPrimarySwitch(receipt.Action, s.DraftID, payload.OtherDraftID)
		next.ExpiresAt = receipt.ProcessedAt.Add(draftExpiry)
	}
	next.LastMutation = receipt.ProcessedAt
	fingerprint, _ := draftCommandFingerprintFromCanonical(source, receipt.Action, receipt.Target, receipt.ExpectedAggregateVersion, receipt.CanonicalPayload)
	return next, valid && ValidateDraftCommandID(receipt.CommandID) == nil &&
		receipt.Target == s.DraftID && receipt.ExpectedAggregateVersion == s.AggregateVersion && s.State == DraftStateActive &&
		!receipt.ProcessedAt.Before(s.LastMutation) && receipt.ProcessedAt.Before(s.ExpiresAt) &&
		receipt.Fingerprint == fingerprint &&
		!receipt.Outcome.Replayed && sameMutationOutcome(receipt.Outcome, next.mutationOutcome())
}

// validPrimarySwitch tells whether target can take over from, or yield to, the
// other Draft. Nobody has to be replaced, but a Draft yields to somebody.
func validPrimarySwitch(action string, target, other DraftID) bool {
	if other == "" {
		return action == draftActionMakePrimary
	}
	return ValidateDraftID(other) == nil && other != target
}

// decodeCanonical accepts only the exact encoding that the command itself
// produces: no unknown fields, no other order and no surplus space.
func decodeCanonical[T any](payload json.RawMessage) (T, error) {
	var value, none T
	err := json.Unmarshal(payload, &value)
	canonical, _ := json.Marshal(value)
	if err != nil || !bytes.Equal(canonical, payload) {
		return none, ErrInvalidDraft
	}
	return value, nil
}

func isCanonicalEmptyPayload(payload json.RawMessage) bool {
	return string(payload) == "{}"
}
