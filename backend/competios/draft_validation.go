package competios

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"time"
)

type reconstructedDraft struct {
	content          DraftContent
	state            DraftState
	competitionID    CompetitionID
	aggregateVersion int64
	contentRevision  int64
	lastMutation     time.Time
	expiresAt        time.Time
	expiredAt        time.Time
}

func validateDraftAggregate(d *Draft) error {
	source := d.SourcePrincipal()
	if d == nil || ValidateDraftID(d.ID) != nil ||
		ValidateDraftOwner(source) != nil ||
		d.GameID != chessRaidersGameID || validateDraftRulesetVersion(d.RulesetVersion) != nil ||
		d.AggregateVersion < 1 || d.ContentRevision < 1 ||
		d.CreatedAt.IsZero() || d.LastMutation.IsZero() || d.ExpiresAt.IsZero() {
		return ErrInvalidDraft
	}
	genesisOwner := DraftOwner{
		Kind:       d.Genesis.OwnerKind,
		Subject:    d.Genesis.OwnerSubject,
		SpaceID:    d.Genesis.OwnerSpaceID,
		ContextRef: d.Genesis.OwnerContextRef,
	}
	if d.Genesis.ID != d.ID || !genesisOwner.Equal(source) ||
		d.Genesis.GameID != d.GameID ||
		d.Genesis.RulesetVersion != d.RulesetVersion || !d.Genesis.CreatedAt.Equal(d.CreatedAt) ||
		d.Genesis.DefaultContent != defaultChessRaidersDraftContent() ||
		ValidateDraftID(d.Genesis.ID) != nil ||
		ValidateDraftOwner(genesisOwner) != nil ||
		d.Genesis.GameID != chessRaidersGameID || validateDraftRulesetVersion(d.Genesis.RulesetVersion) != nil ||
		d.Genesis.CreatedAt.IsZero() {
		return ErrInvalidDraft
	}

	reconstructed := reconstructedDraft{
		content:          defaultChessRaidersDraftContent(),
		state:            DraftStateActive,
		aggregateVersion: 1,
		contentRevision:  1,
		lastMutation:     d.CreatedAt,
		expiresAt:        d.CreatedAt.Add(draftExpiry),
	}

	receipts := make([]DraftCommandReceipt, 0, len(d.CommandReceipts))
	occupiedVersions := make(map[int64]struct{}, len(d.CommandReceipts))
	for commandID, receipt := range d.CommandReceipts {
		if ValidateDraftCommandID(commandID) != nil || receipt.CommandID != commandID ||
			!validCommandHash(receipt.Fingerprint) || receipt.Target != d.ID ||
			receipt.ExpectedAggregateVersion < 1 || len(receipt.CanonicalPayload) == 0 ||
			!json.Valid(receipt.CanonicalPayload) || receipt.ProcessedAt.IsZero() ||
			receipt.Outcome.Replayed || receipt.Outcome.DraftID != d.ID ||
			receipt.Outcome.AggregateVersion < 2 || receipt.Outcome.ContentRevision < 2 {
			return ErrInvalidDraft
		}
		if _, duplicate := occupiedVersions[receipt.Outcome.AggregateVersion]; duplicate {
			return ErrInvalidDraft
		}
		occupiedVersions[receipt.Outcome.AggregateVersion] = struct{}{}
		receipts = append(receipts, receipt)
	}
	sort.Slice(receipts, func(i, j int) bool {
		return receipts[i].Outcome.AggregateVersion < receipts[j].Outcome.AggregateVersion
	})

	for i := range receipts {
		receipt := receipts[i]
		if receipt.ExpectedAggregateVersion != reconstructed.aggregateVersion ||
			receipt.Outcome.AggregateVersion != reconstructed.aggregateVersion+1 ||
			receipt.Outcome.ContentRevision != reconstructed.contentRevision+1 ||
			receipt.ProcessedAt.Before(reconstructed.lastMutation) ||
			!receipt.ProcessedAt.Before(reconstructed.expiresAt) ||
			reconstructed.state != DraftStateActive {
			return ErrInvalidDraft
		}

		fingerprint, err := draftCommandFingerprintFromCanonical(
			source,
			receipt.Action,
			receipt.Target,
			receipt.ExpectedAggregateVersion,
			receipt.CanonicalPayload,
		)
		if err != nil || fingerprint != receipt.Fingerprint {
			return ErrInvalidDraft
		}

		switch receipt.Action {
		case draftActionUpdate:
			patch, err := decodeCanonicalDraftPatch(receipt.CanonicalPayload)
			if err != nil {
				return ErrInvalidDraft
			}
			content := reconstructed.content
			if err := applyDraftPatch(&content, patch); err != nil {
				return ErrInvalidDraft
			}
			reconstructed.content = content
			reconstructed.lastMutation = receipt.ProcessedAt
			reconstructed.expiresAt = receipt.ProcessedAt.Add(draftExpiry)
		case draftActionAbandon:
			if !isCanonicalEmptyPayload(receipt.CanonicalPayload) {
				return ErrInvalidDraft
			}
			reconstructed.state = DraftStateAbandoned
			reconstructed.lastMutation = receipt.ProcessedAt
		case draftActionSubmit:
			if !isCanonicalEmptyPayload(receipt.CanonicalPayload) {
				return ErrInvalidDraft
			}
			reconstructed.state = DraftStateSubmitted
			reconstructed.competitionID = DraftCompetitionID(d.ID)
			reconstructed.lastMutation = receipt.ProcessedAt
		case draftActionMakePrimary, draftActionRelinquishPrimary:
			var payload draftPrimaryPayload
			if err := json.Unmarshal(receipt.CanonicalPayload, &payload); err != nil ||
				(ValidateDraftID(payload.OtherDraftID) != nil && payload.OtherDraftID != "") ||
				payload.OtherDraftID == d.ID ||
				(receipt.Action == draftActionRelinquishPrimary && payload.OtherDraftID == "") {
				return ErrInvalidDraft
			}
			canonical, err := canonicalDraftPayload(payload)
			if err != nil || !bytes.Equal(canonical, receipt.CanonicalPayload) {
				return ErrInvalidDraft
			}
			reconstructed.lastMutation = receipt.ProcessedAt
			reconstructed.expiresAt = receipt.ProcessedAt.Add(draftExpiry)
		default:
			return ErrInvalidDraft
		}

		reconstructed.aggregateVersion++
		reconstructed.contentRevision++
		if receipt.Outcome.State != reconstructed.state ||
			receipt.Outcome.CompetitionID != reconstructed.competitionID ||
			receipt.Outcome.AggregateVersion != reconstructed.aggregateVersion ||
			receipt.Outcome.ContentRevision != reconstructed.contentRevision ||
			!receipt.Outcome.ExpiresAt.Equal(reconstructed.expiresAt) {
			return ErrInvalidDraft
		}
	}

	if d.OwnershipClaim != nil {
		if reconstructed.state != DraftStateActive ||
			validateDraftOwnershipClaim(
				d,
				d.OwnershipClaim,
				reconstructed.content,
				reconstructed.aggregateVersion,
				reconstructed.contentRevision,
				reconstructed.lastMutation,
				reconstructed.expiresAt,
			) != nil ||
			!d.ExpiredAt.IsZero() {
			return ErrInvalidDraft
		}
		reconstructed.state = DraftStateSubmitted
		reconstructed.competitionID = DraftCompetitionID(d.ID)
		reconstructed.aggregateVersion++
		reconstructed.contentRevision++
		reconstructed.lastMutation = d.OwnershipClaim.ClaimedAt
	} else if d.State == DraftStateExpired {
		if reconstructed.state != DraftStateActive || d.ExpiredAt.IsZero() ||
			d.ExpiredAt.Before(reconstructed.expiresAt) {
			return ErrInvalidDraft
		}
		reconstructed.state = DraftStateExpired
		reconstructed.aggregateVersion++
		reconstructed.contentRevision++
		reconstructed.expiredAt = d.ExpiredAt
	} else if !d.ExpiredAt.IsZero() {
		return ErrInvalidDraft
	}

	if d.Content != reconstructed.content ||
		d.State != reconstructed.state ||
		d.CompetitionID != reconstructed.competitionID ||
		d.AggregateVersion != reconstructed.aggregateVersion ||
		d.ContentRevision != reconstructed.contentRevision ||
		!d.LastMutation.Equal(reconstructed.lastMutation) ||
		!d.ExpiresAt.Equal(reconstructed.expiresAt) ||
		!d.ExpiredAt.Equal(reconstructed.expiredAt) {
		return ErrInvalidDraft
	}
	return nil
}

func decodeCanonicalDraftPatch(payload json.RawMessage) (DraftPatch, error) {
	var patch DraftPatch
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&patch); err != nil {
		return DraftPatch{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return DraftPatch{}, ErrInvalidDraft
	}
	canonical, err := canonicalDraftPayload(patch)
	if err != nil || !bytes.Equal(canonical, payload) {
		return DraftPatch{}, ErrInvalidDraft
	}
	return patch, nil
}

func isCanonicalEmptyPayload(payload json.RawMessage) bool {
	canonical, err := canonicalDraftPayload(struct{}{})
	return err == nil && bytes.Equal(canonical, payload)
}
