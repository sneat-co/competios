package competios

import (
	"testing"
	"time"
)

func TestParticipantKindConstants(t *testing.T) {
	t.Parallel()
	t.Run("person", func(t *testing.T) {
		if ParticipantKindPerson != "person" {
			t.Errorf("ParticipantKindPerson = %q, want %q", ParticipantKindPerson, "person")
		}
	})
	t.Run("team", func(t *testing.T) {
		if ParticipantKindTeam != "team" {
			t.Errorf("ParticipantKindTeam = %q, want %q", ParticipantKindTeam, "team")
		}
	})
	t.Run("provider-entity", func(t *testing.T) {
		if ParticipantKindProviderEntity != "provider-entity" {
			t.Errorf("ParticipantKindProviderEntity = %q, want %q", ParticipantKindProviderEntity, "provider-entity")
		}
	})
}

func TestParticipantKindIsOneOf3(t *testing.T) {
	t.Parallel()
	kinds := []ParticipantKind{
		ParticipantKindPerson,
		ParticipantKindTeam,
		ParticipantKindProviderEntity,
	}
	seen := make(map[ParticipantKind]struct{}, len(kinds))
	for _, k := range kinds {
		if _, dup := seen[k]; dup {
			t.Errorf("duplicate ParticipantKind wire value %q", k)
		}
		seen[k] = struct{}{}
	}
}

func TestDisclosureStatusConstants(t *testing.T) {
	t.Parallel()
	for _, s := range []DisclosureStatus{
		DisclosureStatusPending,
		DisclosureStatusVerified,
		DisclosureStatusFailed,
		DisclosureStatusWaivedByAdjudication,
	} {
		if s == "" {
			t.Errorf("DisclosureStatus constant must not be empty string")
		}
	}
}

func TestFrozenEntrySnapshotFields(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	s := FrozenEntrySnapshot{
		EntryID:          "entry-1",
		ParticipantID:    "participant-1",
		Kind:             ParticipantKindProviderEntity,
		FrozenVersionID:  "version-1",
		ArtifactDigest:   "sha256:abc123",
		ProviderReceipt:  "receipt-opaque",
		DisclosureStatus: DisclosureStatusPending,
		FrozenAt:         now,
	}
	if s.EntryID != "entry-1" {
		t.Errorf("FrozenEntrySnapshot.EntryID = %q", s.EntryID)
	}
	if s.DisclosureStatus != DisclosureStatusPending {
		t.Errorf("FrozenEntrySnapshot.DisclosureStatus = %q, want pending", s.DisclosureStatus)
	}
	if s.FrozenAt != now {
		t.Errorf("FrozenEntrySnapshot.FrozenAt mismatch")
	}
}

func TestVersionSelectionEntryFields(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	v := VersionSelectionEntry{
		CommandID:  "cmd-1",
		VersionID:  "version-1",
		SelectedAt: now,
	}
	if v.CommandID != "cmd-1" {
		t.Errorf("VersionSelectionEntry.CommandID = %q", v.CommandID)
	}
	if v.VersionID != "version-1" {
		t.Errorf("VersionSelectionEntry.VersionID = %q", v.VersionID)
	}
}

func TestParticipantFields(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	p := Participant{
		ID:              "participant-1",
		Kind:            ParticipantKindProviderEntity,
		OwnerPrincipal:  "user:alice",
		ProviderRef:     "chess-raiders:bot-42",
		DisplayName:     "AliceBot",
		ModerationState: "approved",
		CreatedAt:       now,
	}
	if p.Kind != ParticipantKindProviderEntity {
		t.Errorf("Participant.Kind = %q, want provider-entity", p.Kind)
	}
	if p.ProviderRef != "chess-raiders:bot-42" {
		t.Errorf("Participant.ProviderRef = %q", p.ProviderRef)
	}
}

func TestParticipantVersionFields(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	v := ParticipantVersion{
		ID:                 "version-1",
		ParticipantID:      "participant-1",
		ProviderVersionRef: "chess-raiders:v42",
		ArtifactDigest:     "sha256:abc123",
		ManifestSchemaID:   "chess-raiders-bot-manifest-v1",
		ProvenanceReceipt:  "receipt-opaque",
		CreatedAt:          now,
	}
	if v.ArtifactDigest != "sha256:abc123" {
		t.Errorf("ParticipantVersion.ArtifactDigest = %q", v.ArtifactDigest)
	}
	if v.ManifestSchemaID != "chess-raiders-bot-manifest-v1" {
		t.Errorf("ParticipantVersion.ManifestSchemaID = %q", v.ManifestSchemaID)
	}
}

func TestNewCompetitionAcceptsProviderEntity(t *testing.T) {
	t.Parallel()
	// provider-entity competitions use provider-executed policy (no roster).
	comp, err := NewCompetition(NewCompetitionInput{
		ID:               "bots-cup-s1",
		Name:             "Bots Cup Season 1",
		OwnerSpaceID:     "space-1",
		GameID:           "chess-raiders",
		RulesetVersion:   "standard-v1",
		ParticipantKind:  ParticipantKindProviderEntity,
		Visibility:       VisibilityPublic,
		EnrollmentPolicy: EnrollmentPolicyOpen,
		Format:           Format{Kind: FormatKindFixedKnockout, KnockoutRounds: 2},
		CreatedAt:        testNow,
	})
	if err != nil {
		t.Fatalf("NewCompetition(provider-entity) error = %v", err)
	}
	if comp.ParticipantKind != ParticipantKindProviderEntity {
		t.Errorf("ParticipantKind = %q, want provider-entity", comp.ParticipantKind)
	}
}

func TestEntryVersionSelectionHistory(t *testing.T) {
	t.Parallel()
	// Verify the new Entry fields are structurally correct and round-trip cleanly.
	now := testNow
	e := Entry{
		ID:            "entry-1",
		ParticipantID: "participant-1",
		Kind:          ParticipantKindProviderEntity,
		Acceptance: EntryAcceptance{
			ActorUserID: "user-1",
			ActorRole:   "self",
			EvidenceID:  "evidence-1",
			AcceptedAt:  now,
		},
		VersionSelections: []VersionSelectionEntry{
			{CommandID: "select-1", VersionID: "v1", SelectedAt: now},
			{CommandID: "select-2", VersionID: "v2", SelectedAt: now.Add(time.Hour)},
		},
	}
	if len(e.VersionSelections) != 2 {
		t.Fatalf("len(VersionSelections) = %d, want 2", len(e.VersionSelections))
	}
	if e.VersionSelections[1].VersionID != "v2" {
		t.Errorf("VersionSelections[1].VersionID = %q, want v2", e.VersionSelections[1].VersionID)
	}
	if e.FrozenSnapshot != nil {
		t.Errorf("FrozenSnapshot should be nil before freeze")
	}
}
