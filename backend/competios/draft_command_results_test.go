package competios

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDraftCreationReceiptJSONCompatibility(t *testing.T) {
	t.Parallel()
	draft, principal, now := draftTestFixture(t)
	command := StartOrResumeDraftCommand{
		CommandID:      "json-compatible-start",
		Principal:      principal,
		GameID:         draft.GameID,
		RulesetVersion: draft.RulesetVersion,
		DraftID:        draft.ID,
	}
	receipt, err := NewDraftCreationReceipt(command, DraftCreationActionStartOrResume, draft, now)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("additive-envelope", func(t *testing.T) {
		encoded, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		var decoded DraftCreationReceipt
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded, receipt) {
			t.Fatalf("decoded envelope = %+v, want %+v", decoded, receipt)
		}
	})

	t.Run("released-m1-receipt", func(t *testing.T) {
		encoded, err := json.Marshal(receipt.Receipt)
		if err != nil {
			t.Fatal(err)
		}
		var decoded DraftCreationReceipt
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Action != DraftCreationActionStartOrResume ||
			!reflect.DeepEqual(decoded.Receipt, receipt.Receipt) ||
			decoded.Snapshot != nil {
			t.Fatalf("decoded M1 receipt = %+v", decoded)
		}
	})

	t.Run("temporary-pre-compatibility-m2-shape", func(t *testing.T) {
		temporary := map[string]any{
			"commandID":        receipt.Receipt.CommandID,
			"action":           receipt.Action,
			"fingerprint":      receipt.Receipt.Fingerprint,
			"canonicalPayload": receipt.Receipt.CanonicalPayload,
			"processedAt":      receipt.Receipt.ProcessedAt,
			"outcome": map[string]any{
				"replayed":         receipt.Receipt.Outcome.Replayed,
				"draftID":          receipt.Receipt.Outcome.DraftID,
				"aggregateVersion": receipt.Receipt.Outcome.AggregateVersion,
				"contentRevision":  receipt.Receipt.Outcome.ContentRevision,
				"expiresAt":        receipt.Receipt.Outcome.ExpiresAt,
				"snapshot":         receipt.Snapshot,
			},
		}
		encoded, err := json.Marshal(temporary)
		if err != nil {
			t.Fatal(err)
		}
		var decoded DraftCreationReceipt
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded, receipt) {
			t.Fatalf("decoded temporary M2 receipt = %+v, want %+v", decoded, receipt)
		}
	})

	t.Run("invalid-json", func(t *testing.T) {
		var decoded DraftCreationReceipt
		if err := json.Unmarshal([]byte(`[`), &decoded); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	})
}
