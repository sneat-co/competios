package competios

import (
	"context"
	"encoding/json"
	"time"
)

// DraftCreationAction identifies the durable creation command that owns a
// result. It deliberately lives outside the released M1 DraftStartReceipt so
// start/resume and "create another" remain distinguishable without changing
// the M1 receipt layout.
type DraftCreationAction string

const (
	DraftCreationActionStartOrResume DraftCreationAction = draftStartOrResumeAction
	DraftCreationActionAdditional    DraftCreationAction = draftCreateAdditionalAction
)

// DraftCreationReceipt is the additive durable envelope for a creation
// command. Receipt retains the exact released M1 wire shape; Action and
// Snapshot are M2 data kept out of that public struct.
type DraftCreationReceipt struct {
	Action   DraftCreationAction   `json:"action"`
	Receipt  DraftStartReceipt     `json:"receipt"`
	Snapshot *DraftOutcomeSnapshot `json:"snapshot,omitempty"`
}

// DraftMutationResult is an additive, command-keyed historical projection.
// It is stored separately from DraftCommandReceipt so published M1 outcome
// structs remain positional-literal compatible.
type DraftMutationResult struct {
	CommandID           string                      `json:"commandID"`
	Action              string                      `json:"action"`
	Outcome             DraftMutationOutcome        `json:"outcome"`
	Snapshot            *DraftOutcomeSnapshot       `json:"snapshot,omitempty"`
	CompetitionSnapshot *CompetitionOutcomeSnapshot `json:"competitionSnapshot,omitempty"`
}

// DraftCommandResultReader is an additive, physically read-only internal
// capability. It returns a command's pinned result without projecting draft
// lifecycle or invoking a response hook. The application uses it for exact
// replay responses; callers that implement only M1 remain source-compatible.
type DraftCommandResultReader interface {
	GetDraftCreationReceipt(context.Context, DraftPrincipal, string, DraftCreationAction, string) (DraftCreationReceipt, error)
	GetDraftMutationResult(context.Context, DraftPrincipal, DraftID, string) (DraftMutationResult, error)
}

func CloneDraftCreationReceipt(receipt DraftCreationReceipt) DraftCreationReceipt {
	return DraftCreationReceipt{
		Action: receipt.Action,
		Receipt: DraftStartReceipt{
			CommandID:        receipt.Receipt.CommandID,
			Fingerprint:      receipt.Receipt.Fingerprint,
			CanonicalPayload: append(json.RawMessage(nil), receipt.Receipt.CanonicalPayload...),
			Outcome:          CloneStartOrResumeDraftOutcome(receipt.Receipt.Outcome),
			ProcessedAt:      receipt.Receipt.ProcessedAt,
		},
		Snapshot: CloneDraftOutcomeSnapshot(receipt.Snapshot),
	}
}

func CloneDraftMutationResult(result DraftMutationResult) DraftMutationResult {
	return DraftMutationResult{
		CommandID:           result.CommandID,
		Action:              result.Action,
		Outcome:             CloneDraftMutationOutcome(result.Outcome),
		Snapshot:            CloneDraftOutcomeSnapshot(result.Snapshot),
		CompetitionSnapshot: CloneCompetitionOutcomeSnapshot(result.CompetitionSnapshot),
	}
}

// UnmarshalJSON accepts both the new additive envelope and the temporary M2
// pre-compatibility shape where action and snapshot were embedded directly in
// the released M1 receipt/outcome. Origin/main M1 records have neither field
// and default safely to start/resume with a reconstructible nil snapshot.
func (receipt *DraftCreationReceipt) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, ok := fields["receipt"]; ok {
		var envelope struct {
			Action   DraftCreationAction   `json:"action"`
			Receipt  DraftStartReceipt     `json:"receipt"`
			Snapshot *DraftOutcomeSnapshot `json:"snapshot"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			return err
		}
		receipt.Action, receipt.Receipt, receipt.Snapshot = envelope.Action, envelope.Receipt, CloneDraftOutcomeSnapshot(envelope.Snapshot)
		return nil
	}
	var legacy struct {
		CommandID        string              `json:"commandID"`
		Action           DraftCreationAction `json:"action"`
		Fingerprint      string              `json:"fingerprint"`
		CanonicalPayload json.RawMessage     `json:"canonicalPayload"`
		Outcome          struct {
			Replayed         bool                  `json:"replayed"`
			DraftID          DraftID               `json:"draftID"`
			AggregateVersion int64                 `json:"aggregateVersion"`
			ContentRevision  int64                 `json:"contentRevision"`
			ExpiresAt        time.Time             `json:"expiresAt"`
			Snapshot         *DraftOutcomeSnapshot `json:"snapshot"`
		} `json:"outcome"`
		ProcessedAt time.Time `json:"processedAt"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return err
	}
	receipt.Action = legacy.Action
	if receipt.Action == "" {
		receipt.Action = DraftCreationActionStartOrResume
	}
	receipt.Receipt = DraftStartReceipt{
		CommandID:        legacy.CommandID,
		Fingerprint:      legacy.Fingerprint,
		CanonicalPayload: append(json.RawMessage(nil), legacy.CanonicalPayload...),
		Outcome: StartOrResumeDraftOutcome{
			Replayed:         legacy.Outcome.Replayed,
			DraftID:          legacy.Outcome.DraftID,
			AggregateVersion: legacy.Outcome.AggregateVersion,
			ContentRevision:  legacy.Outcome.ContentRevision,
			ExpiresAt:        legacy.Outcome.ExpiresAt,
		},
		ProcessedAt: legacy.ProcessedAt,
	}
	receipt.Snapshot = CloneDraftOutcomeSnapshot(legacy.Outcome.Snapshot)
	return nil
}
