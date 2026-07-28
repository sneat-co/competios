package dal4matchups

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/matchupstest"
)

// TestProductionFirestoreAdapterCompatibility prevents the MatchUps adapter
// from upgrading DALgo beyond the version implemented by the production
// Firestore adapter. The storage-shape test below verifies public adapter
// behaviour without credentials or a running Firestore emulator.
func TestProductionFirestoreAdapterCompatibility(_ *testing.T) {
	_ = dalgo2firestore.NewDatabase
}

func TestFirestoreAdapterStorageShape(t *testing.T) {
	competition := testCompetition(t)
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := dalgo2firestore.PathFromKey(competitionKey(competition.ID)), "ext/matchups/competitions/dalgo-cup"; got != want {
		t.Fatalf("Firestore path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(
		competitionChunkKey(competition.ID, 0),
	), "ext/matchups/competitions/dalgo-cup/chunks/000000"; got != want {
		t.Fatalf("Firestore chunk path = %q, want %q", got, want)
	}
	if persisted.SchemaVersion != persistedCompetitionSchemaVersion ||
		persisted.ChunkCount != len(chunks) ||
		len(chunks) == 0 {
		t.Fatalf("invalid Firestore envelope: %+v", persisted)
	}
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedCompetitionChunkSize {
			t.Fatalf("chunk %d size = %d", index, len(chunk))
		}
	}
	envelopeType := reflect.TypeFor[persistedCompetitionRecord]()
	for _, field := range []struct {
		name string
		tag  string
	}{
		{name: "SchemaVersion", tag: "schemaVersion"},
		{name: "Encoding", tag: "encoding"},
		{name: "ChunkCount", tag: "chunkCount"},
		{name: "PayloadSize", tag: "payloadSize"},
		{name: "PayloadSHA256", tag: "payloadSHA256"},
		{name: "SourceDraftID", tag: "sourceDraftID,omitempty"},
	} {
		structField, ok := envelopeType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	chunkField, ok := reflect.TypeFor[persistedCompetitionChunk]().FieldByName("Data")
	if !ok || chunkField.Tag.Get("firestore") != "data" {
		t.Fatalf("Firestore chunk data tag = %q, want %q", chunkField.Tag.Get("firestore"), "data")
	}
}

func TestFirestoreAdapterDraftStorageShape(t *testing.T) {
	principal := matchups.DraftPrincipal{Subject: "draft-owner", SpaceID: "draft-space"}
	draftID := matchups.DraftID("draft-id")
	if got, want := dalgo2firestore.PathFromKey(draftKey(draftID)), "ext/matchups/drafts/"+hashedDraftStorageID("draft", string(draftID)); got != want {
		t.Fatalf("Firestore draft path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftSlotKey(principal, "chess-raiders")), "ext/matchups/draftSlots/"+hashedDraftStorageID("slot", principal.Subject, string(principal.SpaceID), "chess-raiders"); got != want {
		t.Fatalf("Firestore primary-slot path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftStartReceiptKey(principal, "chess-raiders", "command")), "ext/matchups/draftStartReceipts/"+hashedDraftStorageID("start-receipt", principal.Subject, string(principal.SpaceID), "chess-raiders", "command"); got != want {
		t.Fatalf("Firestore receipt path = %q, want %q", got, want)
	}
	if got, want := dalgo2firestore.PathFromKey(draftOwnerPageKey(principal, 3)), "ext/matchups/draftOwners/"+hashedDraftStorageID("owner", principal.Subject, string(principal.SpaceID))+"/pages/000003"; got != want {
		t.Fatalf("Firestore owner-page path = %q, want %q", got, want)
	}
	manifestType := reflect.TypeFor[persistedDraftRecord]()
	for _, field := range []struct{ name, tag string }{{"DraftID", "draftID"}, {"OwnerSubject", "ownerSubject"}, {"OwnerSpaceID", "ownerSpaceID"}, {"GameID", "gameID"}, {"OwnerPage", "ownerPage"}} {
		structField, ok := manifestType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore draft field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
	indexType := reflect.TypeFor[persistedDraftOwnerIndex]()
	for _, field := range []struct{ name, tag string }{{"SchemaVersion", "schemaVersion"}, {"PageCount", "pageCount"}, {"DraftCount", "draftCount"}, {"Revision", "revision"}} {
		structField, ok := indexType.FieldByName(field.name)
		if !ok || structField.Tag.Get("firestore") != field.tag {
			t.Fatalf("Firestore owner-index field %s tag = %q, want %q", field.name, structField.Tag.Get("firestore"), field.tag)
		}
	}
}

// TestFirestoreEmulatorRepositoryConformance runs the identical repository
// contract against the actual DALgo Firestore adapter when CI provides a
// Firebase/Firestore emulator. The emulator uses FIRESTORE_EMULATOR_HOST, so
// this test needs neither Google credentials nor a real cloud project.
//
// Local and default CI runs intentionally skip it when no emulator is
// provisioned. The credential-free storage-shape test above remains a focused
// guard for the adapter's public key-path and envelope boundary, but cannot
// prove Firestore transaction retries or commits on its own.
func TestFirestoreEmulatorRepositoryConformance(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not configured")
	}
	projectPrefix := os.Getenv("FIREBASE_PROJECT_ID")
	if projectPrefix == "" {
		projectPrefix = "matchups"
	}
	runID := fmt.Sprintf("%x", time.Now().UnixNano())
	if len(projectPrefix) > 8 {
		projectPrefix = projectPrefix[:8]
	}
	var clientNumber atomic.Uint32
	newClient := func() *firestore.Client {
		projectID := fmt.Sprintf("%s-%s-%02d", projectPrefix, runID, clientNumber.Add(1))
		client, err := firestore.NewClient(context.Background(), projectID)
		if err != nil {
			t.Fatalf("create Firestore emulator client for %q: %v", projectID, err)
		}
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Errorf("close Firestore emulator client for %q: %v", projectID, closeErr)
			}
		})
		return client
	}
	for _, violation := range matchupstest.CheckRepository(func() matchups.Repository {
		return New(dalgo2firestore.NewDatabase("matchups-firestore-emulator", newClient()))
	}) {
		t.Error(violation)
	}
	for _, violation := range matchupstest.CheckDraftRepository(func(hook func(string) error) matchups.DraftRepository {
		return NewWithDraftFailureHook(dalgo2firestore.NewDatabase("matchups-firestore-emulator", newClient()), hook)
	}) {
		t.Error(violation)
	}
	runPhysicalWriteRollbackConformance(t, func() dal.DB {
		return dalgo2firestore.NewDatabase("matchups-firestore-emulator", newClient())
	})
}
