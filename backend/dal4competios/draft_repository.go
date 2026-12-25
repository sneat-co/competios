package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// These limits keep every Firestore document substantially below 1 MiB and
// every transaction below the provider's 500-write limit. Owner history is a
// deliberately bounded, checked index: exceeding it fails the creating
// command rather than silently truncating ListDrafts.
const (
	draftsCollection                       = "drafts"
	draftSlotsCollection                   = "draftSlots"
	draftStartReceiptsCollection           = "draftStartReceipts"
	draftPrimarySwitchReceiptsCollection   = "draftPrimarySwitchReceipts"
	draftMutationResultsCollection         = "draftMutationResults"
	draftScopedCommandsCollection          = "draftScopedCommands"
	draftScopedCommandNamespacesCollection = "draftScopedCommandNamespaces"
	draftScopedCommandNamespacePages       = "legacyDraftPages"
	draftOwnersCollection                  = "draftOwners"
	draftOwnerPagesCollection              = "pages"
	draftPayloadSchemaVersion              = 1
	draftOwnerSchemaVersion                = 1
	persistedDraftChunkSize                = 192 * 1024
	maxPersistedDraftChunks                = 8
	maxDraftJSONBytes                      = 2 * 1024 * 1024
	maxDraftsPerOwnerPage                  = 24
	// This is a persistence resource-safety bound, not the old one-page
	// migration/product limit. One million historical drafts still spans 4,096
	// immutable namespace pages, while corrupted counts cannot drive
	// unbounded allocation or iteration.
	maxPersistedDraftsPerOwner      = 1 << 20
	maxOwnerListRetries             = 4
	draftAdapterTransactionAttempts = 5
	maxDraftTransactionBatches      = 5
	beforeCommit                    = "before-commit"
	responseAfterCommit             = "response-after-commit"
)

// Failure point names identify the exact physical transactional operation.
// Indexed chunk points stay stable across retries and make conformance able to
// fail after an earlier staged write instead of only at logical boundaries.
func beforeWrite(recordKind, operation string) string {
	return "before-write:" + recordKind + ":" + operation
}

func beforeIndexedWrite(recordKind, operation string, index int) string {
	return fmt.Sprintf("before-write:%s:%s:%06d", recordKind, operation, index)
}

func draftManifestSetPoint() string       { return beforeWrite("draft-manifest", "set") }
func draftChunkSetPoint(index int) string { return beforeIndexedWrite("draft-chunk", "set", index) }
func draftChunkDeletePoint(index int) string {
	return beforeIndexedWrite("draft-chunk", "delete", index)
}
func draftSlotSetPoint() string            { return beforeWrite("primary-slot", "set") }
func draftSlotDeletePoint() string         { return beforeWrite("primary-slot", "delete") }
func draftReceiptManifestSetPoint() string { return beforeWrite("start-receipt-manifest", "set") }
func draftReceiptChunkSetPoint(index int) string {
	return beforeIndexedWrite("start-receipt-chunk", "set", index)
}
func draftPrimarySwitchReceiptManifestSetPoint() string {
	return beforeWrite("primary-switch-receipt-manifest", "set")
}
func draftPrimarySwitchReceiptChunkSetPoint(index int) string {
	return beforeIndexedWrite("primary-switch-receipt-chunk", "set", index)
}
func draftMutationResultManifestSetPoint() string {
	return beforeWrite("mutation-result-manifest", "set")
}
func draftMutationResultChunkSetPoint(index int) string {
	return beforeIndexedWrite("mutation-result-chunk", "set", index)
}
func draftScopedCommandNamespaceSetPoint() string {
	return beforeWrite("scoped-command-namespace", "set")
}
func draftScopedCommandNamespacePageSetPoint(index int) string {
	return beforeIndexedWrite("scoped-command-namespace-page", "set", index)
}
func draftScopedCommandSetPoint() string           { return beforeWrite("scoped-command", "set") }
func submittedCompetitionManifestSetPoint() string { return beforeWrite("competition-manifest", "set") }
func submittedCompetitionChunkSetPoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "set", index)
}
func competitionChunkDeletePoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "delete", index)
}
func draftOwnerPageManifestSetPoint() string { return beforeWrite("owner-page-manifest", "set") }
func draftOwnerPageChunkSetPoint(index int) string {
	return beforeIndexedWrite("owner-page-chunk", "set", index)
}
func draftOwnerIndexSetPoint() string        { return beforeWrite("owner-index", "set") }
func competitionManifestInsertPoint() string { return beforeWrite("competition-manifest", "insert") }
func competitionChunkInsertPoint(index int) string {
	return beforeIndexedWrite("competition-chunk", "insert", index)
}

type persistedDraftPayload = chunkedPayload

type persistedDraftChunk = persistedChunk

// Every hashed storage key repeats its natural-key fields. This makes a hash
// collision or a copied/corrupt document fail closed before it is acted on.
type persistedDraftRecord struct {
	persistedDraftPayload
	DraftID         competios.DraftID        `json:"draftID" firestore:"draftID"`
	OwnerKind       competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	OwnerSubject    string                   `json:"ownerSubject" firestore:"ownerSubject"`
	OwnerSpaceID    competios.SpaceID        `json:"ownerSpaceID" firestore:"ownerSpaceID"`
	OwnerContextRef string                   `json:"ownerContextRef,omitempty" firestore:"ownerContextRef,omitempty"`
	GameID          string                   `json:"gameID" firestore:"gameID"`
	OwnerPage       int                      `json:"ownerPage" firestore:"ownerPage"`
}

type persistedDraftSlot struct {
	OwnerKind  competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                   `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                   `json:"gameID" firestore:"gameID"`
	DraftID    competios.DraftID        `json:"draftID" firestore:"draftID"`
}

type persistedDraftStartReceipt struct {
	persistedDraftPayload
	OwnerKind  competios.DraftOwnerKind        `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                          `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID               `json:"spaceID" firestore:"spaceID"`
	ContextRef string                          `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                          `json:"gameID" firestore:"gameID"`
	CommandID  string                          `json:"commandID" firestore:"commandID"`
	Action     competios.DraftCreationAction   `json:"action,omitempty" firestore:"action,omitempty"`
	Snapshot   *competios.DraftOutcomeSnapshot `json:"snapshot,omitempty" firestore:"snapshot,omitempty"`
}

type persistedDraftPrimarySwitchReceipt struct {
	persistedDraftPayload
	OwnerKind  competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                   `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                   `json:"gameID" firestore:"gameID"`
	CommandID  string                   `json:"commandID" firestore:"commandID"`
}

type persistedDraftMutationResult struct {
	persistedDraftPayload
	OwnerKind  competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                   `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	DraftID    competios.DraftID        `json:"draftID" firestore:"draftID"`
	CommandID  string                   `json:"commandID" firestore:"commandID"`
}

type persistedDraftScopedCommand struct {
	OwnerKind  competios.DraftOwnerKind     `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                       `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID            `json:"spaceID" firestore:"spaceID"`
	ContextRef string                       `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                       `json:"gameID" firestore:"gameID"`
	CommandID  string                       `json:"commandID" firestore:"commandID"`
	Command    competios.DraftScopedCommand `json:"command" firestore:"command"`
}

// persistedDraftScopedCommandNamespace is the immutable migration manifest.
// Its complete pre-ledger ID set and exact legacy-command directory live in
// digest-bound child records so an existing owner can cross the former
// single-document boundary without making every later command scan history.
type persistedDraftScopedCommandNamespace struct {
	SchemaVersion              int                      `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind                  competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject                    string                   `json:"subject" firestore:"subject"`
	SpaceID                    competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef                 string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID                     string                   `json:"gameID" firestore:"gameID"`
	LegacyDigest               string                   `json:"legacyDigest" firestore:"legacyDigest"`
	LegacyDraftCount           int                      `json:"legacyDraftCount" firestore:"legacyDraftCount"`
	PageCount                  int                      `json:"pageCount" firestore:"pageCount"`
	LegacyCommandCount         int                      `json:"legacyCommandCount" firestore:"legacyCommandCount"`
	LegacyCommandBucketDigests []string                 `json:"legacyCommandBucketDigests" firestore:"legacyCommandBucketDigests"`
	LegacyCommandIndexDigest   string                   `json:"legacyCommandIndexDigest" firestore:"legacyCommandIndexDigest"`
	OwnerRevision              int64                    `json:"ownerRevision" firestore:"ownerRevision"`
	OwnerDraftCount            int64                    `json:"ownerDraftCount" firestore:"ownerDraftCount"`
}

type persistedDraftScopedCommandNamespacePage struct {
	SchemaVersion   int                      `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind       competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject         string                   `json:"subject" firestore:"subject"`
	SpaceID         competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef      string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID          string                   `json:"gameID" firestore:"gameID"`
	NamespaceDigest string                   `json:"namespaceDigest" firestore:"namespaceDigest"`
	PageNumber      int                      `json:"pageNumber" firestore:"pageNumber"`
	LegacyDraftIDs  []competios.DraftID      `json:"legacyDraftIDs" firestore:"legacyDraftIDs"`
}

type persistedDraftOwnerIndex struct {
	SchemaVersion int                      `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind     competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject       string                   `json:"subject" firestore:"subject"`
	SpaceID       competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef    string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	PageCount     int                      `json:"pageCount" firestore:"pageCount"`
	DraftCount    int64                    `json:"draftCount" firestore:"draftCount"`
	Revision      int64                    `json:"revision" firestore:"revision"`
}

type persistedDraftOwnerPage struct {
	persistedDraftPayload
	OwnerKind  competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                   `json:"subject" firestore:"subject"`
	SpaceID    competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	PageNumber int                      `json:"pageNumber" firestore:"pageNumber"`
}

type persistedDraftRecordEntry = record.DataWithID[string, *persistedDraftRecord]
type persistedDraftSlotEntry = record.DataWithID[string, *persistedDraftSlot]
type persistedDraftStartReceiptEntry = record.DataWithID[string, *persistedDraftStartReceipt]
type persistedDraftPrimarySwitchReceiptEntry = record.DataWithID[string, *persistedDraftPrimarySwitchReceipt]
type persistedDraftMutationResultEntry = record.DataWithID[string, *persistedDraftMutationResult]
type persistedDraftScopedCommandEntry = record.DataWithID[string, *persistedDraftScopedCommand]
type persistedDraftScopedCommandNamespaceEntry = record.DataWithID[string, *persistedDraftScopedCommandNamespace]
type persistedDraftScopedCommandNamespacePageEntry = record.DataWithID[string, *persistedDraftScopedCommandNamespacePage]
type persistedDraftOwnerIndexEntry = record.DataWithID[string, *persistedDraftOwnerIndex]
type persistedDraftOwnerPageEntry = record.DataWithID[string, *persistedDraftOwnerPage]

type draftScopedCommandNamespaceSnapshot struct {
	Namespace                  competios.DraftScopedCommandNamespace
	Digest                     string
	LegacyDraftCount           int
	LegacyDraftPageCount       int
	LegacyCommandCount         int
	LegacyCommandBucketDigests []string
	LegacyCommandIndexDigest   string
	OwnerRevision              int64
	OwnerDraftCount            int64
	HasOwnerIndex              bool
	Active                     bool
	LegacyCommands             map[string]draftScopedCommandLegacySummary
}

type draftScopedCommandNamespacePreflightRequired struct {
	Principal competios.DraftOwner
	GameID    string
}

func (e *draftScopedCommandNamespacePreflightRequired) Error() string {
	return "draft scoped-command namespace preflight required"
}

type draftScopedCommandNamespaceSnapshotContextKey struct{}

func hashedDraftStorageID(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func normalizedPersistedDraftOwnerKind(principal competios.DraftOwner) competios.DraftOwnerKind {
	if principal.IsProvisional() {
		return competios.DraftOwnerProvisional
	}
	return ""
}

func persistedDraftPrincipalMatches(
	ownerKind competios.DraftOwnerKind,
	subject string,
	spaceID competios.SpaceID,
	contextRef string,
	principal competios.DraftOwner,
) bool {
	return ownerKind == normalizedPersistedDraftOwnerKind(principal) &&
		subject == principal.Subject && spaceID == principal.SpaceID &&
		contextRef == principal.ContextRef
}

func hashedDraftPrincipalStorageID(namespace string, principal competios.DraftOwner, tail ...string) string {
	parts := []string{namespace}
	if principal.IsProvisional() {
		parts = append(parts, string(competios.DraftOwnerProvisional))
	}
	parts = append(parts, principal.Subject, string(principal.SpaceID))
	if principal.IsProvisional() {
		parts = append(parts, principal.ContextRef)
	}
	parts = append(parts, tail...)
	return hashedDraftStorageID(parts...)
}

func draftKey(draftID competios.DraftID) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftsCollection, hashedDraftStorageID("draft", string(draftID)))
}

func draftChildKey(draftID competios.DraftID, collection string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftKey(draftID), collection, fmt.Sprintf("%06d", index))
}

func draftSlotKey(principal competios.DraftOwner, gameID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftSlotsCollection,
		hashedDraftPrincipalStorageID("slot", principal, gameID))
}

func draftStartReceiptKey(principal competios.DraftOwner, gameID, commandID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftStartReceiptsCollection,
		hashedDraftPrincipalStorageID("start-receipt", principal, gameID, commandID))
}

func draftStartReceiptChunkKey(principal competios.DraftOwner, gameID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftStartReceiptKey(principal, gameID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftPrimarySwitchReceiptKey(principal competios.DraftOwner, gameID, commandID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftPrimarySwitchReceiptsCollection,
		hashedDraftPrincipalStorageID("primary-switch-receipt", principal, gameID, commandID))
}

func draftPrimarySwitchReceiptChunkKey(principal competios.DraftOwner, gameID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftPrimarySwitchReceiptKey(principal, gameID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftMutationResultKey(principal competios.DraftOwner, draftID competios.DraftID, commandID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftMutationResultsCollection,
		hashedDraftPrincipalStorageID("mutation-result", principal, string(draftID), commandID))
}

func draftMutationResultChunkKey(principal competios.DraftOwner, draftID competios.DraftID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftMutationResultKey(principal, draftID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftScopedCommandKey(principal competios.DraftOwner, gameID, commandID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftScopedCommandsCollection,
		hashedDraftPrincipalStorageID("scoped-command", principal, gameID, commandID))
}

func draftScopedCommandNamespaceKey(principal competios.DraftOwner, gameID string) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftScopedCommandNamespacesCollection,
		hashedDraftPrincipalStorageID("scoped-command-namespace", principal, gameID))
}

func draftScopedCommandNamespacePageKey(principal competios.DraftOwner, gameID, digest string, pageNumber int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftScopedCommandNamespaceKey(principal, gameID),
		draftScopedCommandNamespacePages,
		fmt.Sprintf("%s-%06d", digest, pageNumber),
	)
}

func draftOwnerIndexKey(principal competios.DraftOwner) *record.Key {
	parent := extensionKey()
	return record.NewKeyWithParentAndID(parent, draftOwnersCollection,
		hashedDraftPrincipalStorageID("owner", principal))
}

func draftOwnerPageKey(principal competios.DraftOwner, pageNumber int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerIndexKey(principal),
		draftOwnerPagesCollection,
		fmt.Sprintf("%06d", pageNumber),
	)
}

func draftOwnerPageChunkKey(principal competios.DraftOwner, pageNumber, index int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerPageKey(principal, pageNumber),
		chunksCollection,
		fmt.Sprintf("%06d", index),
	)
}

func newPersistedDraftEntry(id competios.DraftID) persistedDraftRecordEntry {
	return record.NewDataWithID(string(id), draftKey(id), new(persistedDraftRecord))
}

func newPersistedDraftSlotEntry(principal competios.DraftOwner, gameID string) persistedDraftSlotEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("slot", principal, gameID), draftSlotKey(principal, gameID), new(persistedDraftSlot))
}

func newPersistedDraftStartReceiptEntry(principal competios.DraftOwner, gameID, commandID string) persistedDraftStartReceiptEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("start-receipt", principal, gameID, commandID), draftStartReceiptKey(principal, gameID, commandID), new(persistedDraftStartReceipt))
}

func newPersistedDraftPrimarySwitchReceiptEntry(principal competios.DraftOwner, gameID, commandID string) persistedDraftPrimarySwitchReceiptEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("primary-switch-receipt", principal, gameID, commandID), draftPrimarySwitchReceiptKey(principal, gameID, commandID), new(persistedDraftPrimarySwitchReceipt))
}

func newPersistedDraftMutationResultEntry(principal competios.DraftOwner, draftID competios.DraftID, commandID string) persistedDraftMutationResultEntry {
	return record.NewDataWithID(
		hashedDraftPrincipalStorageID("mutation-result", principal, string(draftID), commandID),
		draftMutationResultKey(principal, draftID, commandID),
		new(persistedDraftMutationResult),
	)
}

func newPersistedDraftScopedCommandEntry(principal competios.DraftOwner, gameID, commandID string) persistedDraftScopedCommandEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("scoped-command", principal, gameID, commandID), draftScopedCommandKey(principal, gameID, commandID), new(persistedDraftScopedCommand))
}

func newPersistedDraftScopedCommandNamespaceEntry(principal competios.DraftOwner, gameID string) persistedDraftScopedCommandNamespaceEntry {
	return record.NewDataWithID(
		hashedDraftPrincipalStorageID("scoped-command-namespace", principal, gameID),
		draftScopedCommandNamespaceKey(principal, gameID),
		new(persistedDraftScopedCommandNamespace),
	)
}

func newPersistedDraftScopedCommandNamespacePageEntry(principal competios.DraftOwner, gameID, digest string, pageNumber int) persistedDraftScopedCommandNamespacePageEntry {
	return record.NewDataWithID(
		fmt.Sprintf("%s-%06d", digest, pageNumber),
		draftScopedCommandNamespacePageKey(principal, gameID, digest, pageNumber),
		new(persistedDraftScopedCommandNamespacePage),
	)
}

func newPersistedDraftOwnerIndexEntry(principal competios.DraftOwner) persistedDraftOwnerIndexEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("owner", principal), draftOwnerIndexKey(principal), new(persistedDraftOwnerIndex))
}

func newPersistedDraftOwnerPageEntry(principal competios.DraftOwner, pageNumber int) persistedDraftOwnerPageEntry {
	return record.NewDataWithID(
		fmt.Sprintf("%06d", pageNumber),
		draftOwnerPageKey(principal, pageNumber),
		new(persistedDraftOwnerPage),
	)
}

func draftFormat(maxJSONBytes int) chunkedFormat {
	return chunkedFormat{
		schemaVersion: draftPayloadSchemaVersion, chunkSize: persistedDraftChunkSize,
		maxChunks: maxPersistedDraftChunks, maxJSONBytes: maxJSONBytes,
	}
}

func encodeDraftPayload(value any, maxJSONBytes int) (persistedDraftPayload, [][]byte, error) {
	manifest, chunks, err := draftFormat(maxJSONBytes).seal(value)
	if err != nil {
		return persistedDraftPayload{}, nil, competios.ErrInvalidDraft
	}
	return manifest, chunks, nil
}

func decodeDraftPayload(manifest persistedDraftPayload, chunks [][]byte, maxJSONBytes int, target any) error {
	if draftFormat(maxJSONBytes).open(manifest, chunks, target) != nil {
		return competios.ErrInvalidDraft
	}
	return nil
}

func getDraftChunks(ctx context.Context, getter recordGetter, parent func(int) *record.Key, count int) ([][]byte, error) {
	if count < 1 || count > maxPersistedDraftChunks {
		return nil, competios.ErrInvalidDraft
	}
	chunks, err := loadChunks(ctx, getter, parent, count)
	if record.IsNotFound(err) {
		return nil, competios.ErrInvalidDraft
	}
	return chunks, err
}

func loadDraft(ctx context.Context, getter recordGetter, id competios.DraftID) (*competios.Draft, persistedDraftRecord, error) {
	if err := competios.ValidateDraftID(id); err != nil {
		return nil, persistedDraftRecord{}, err
	}
	entry := newPersistedDraftEntry(id)
	if err := getRequired(ctx, getter, entry.Record, competios.ErrDraftNotFound); err != nil {
		return nil, persistedDraftRecord{}, err
	}
	persisted := *entry.Data
	if persisted.DraftID != id || persisted.OwnerPage < 0 {
		return nil, persistedDraftRecord{}, competios.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftChildKey(id, chunksCollection, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftRecord{}, err
	}
	var draft competios.Draft
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, maxDraftJSONBytes, &draft); err != nil ||
		draft.Validate() != nil {
		return nil, persistedDraftRecord{}, competios.ErrInvalidDraft
	}
	effectiveOwner := draft.EffectivePrincipal()
	if draft.ID != id ||
		effectiveOwner.Subject != persisted.OwnerSubject ||
		effectiveOwner.SpaceID != persisted.OwnerSpaceID ||
		effectiveOwner.ContextRef != persisted.OwnerContextRef ||
		normalizedPersistedDraftOwnerKind(effectiveOwner) != persisted.OwnerKind ||
		draft.GameID != persisted.GameID {
		return nil, persistedDraftRecord{}, competios.ErrInvalidDraft
	}
	return &draft, persisted, nil
}

func loadDraftSlot(ctx context.Context, getter recordGetter, principal competios.DraftOwner, gameID string) (*persistedDraftSlot, error) {
	entry := newPersistedDraftSlotEntry(principal, gameID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if !persistedDraftPrincipalMatches(entry.Data.OwnerKind, entry.Data.Subject, entry.Data.SpaceID, entry.Data.ContextRef, principal) ||
		entry.Data.GameID != gameID || competios.ValidateDraftID(entry.Data.DraftID) != nil {
		return nil, competios.ErrInvalidDraft
	}
	return entry.Data, nil
}

func loadDraftStartReceipt(ctx context.Context, getter recordGetter, principal competios.DraftOwner, gameID, commandID string) (*competios.DraftCreationReceipt, persistedDraftStartReceipt, error) {
	entry := newPersistedDraftStartReceiptEntry(principal, gameID, commandID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftStartReceipt{}, nil
		}
		return nil, persistedDraftStartReceipt{}, err
	}
	persisted := *entry.Data
	if !persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.GameID != gameID || persisted.CommandID != commandID {
		return nil, persistedDraftStartReceipt{}, competios.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftStartReceiptChunkKey(principal, gameID, commandID, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftStartReceipt{}, err
	}
	// New records retain the exact flat M1 payload so an old reader can decode
	// a normal-start receipt during a rollback. M2-only action/snapshot data is
	// additive manifest metadata, ignored by the old struct. Keep accepting the
	// temporary nested M2 payload written by pre-publication branch builds.
	action := persisted.Action
	if action == "" {
		action = competios.DraftCreationActionStartOrResume
	}
	var flat competios.DraftStartReceipt
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &flat); err == nil {
		receipt := competios.DraftCreationReceipt{
			Action:   action,
			Receipt:  flat,
			Snapshot: competios.CloneDraftOutcomeSnapshot(persisted.Snapshot),
		}
		if competios.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) == nil {
			return &receipt, persisted, nil
		}
	}
	var receipt competios.DraftCreationReceipt
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &receipt); err != nil ||
		competios.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) != nil ||
		persisted.Action != "" && persisted.Action != receipt.Action ||
		persisted.Snapshot != nil && !reflect.DeepEqual(persisted.Snapshot, receipt.Snapshot) {
		return nil, persistedDraftStartReceipt{}, competios.ErrInvalidDraft
	}
	return &receipt, persisted, nil
}

func loadDraftMutationResult(ctx context.Context, getter recordGetter, principal competios.DraftOwner, draftID competios.DraftID, commandID string) (*competios.DraftMutationResult, persistedDraftMutationResult, error) {
	entry := newPersistedDraftMutationResultEntry(principal, draftID, commandID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftMutationResult{}, nil
		}
		return nil, persistedDraftMutationResult{}, err
	}
	persisted := *entry.Data
	if !persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.DraftID != draftID || persisted.CommandID != commandID {
		return nil, persistedDraftMutationResult{}, competios.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftMutationResultChunkKey(principal, draftID, commandID, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftMutationResult{}, err
	}
	var result competios.DraftMutationResult
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &result); err != nil {
		return nil, persistedDraftMutationResult{}, competios.ErrInvalidDraft
	}
	return &result, persisted, nil
}

// validateStoredDraftMutationResult keeps the public retry path fail-closed
// when an additive projection was persisted. Nil is the valid legacy case:
// the pure reader reconstructs it from aggregate history without backfilling.
func validateStoredDraftMutationResult(draft *competios.Draft, result *competios.DraftMutationResult) error {
	if result != nil && competios.ValidateDraftMutationResult(draft, *result) != nil {
		return competios.ErrInvalidDraft
	}
	return nil
}

func loadDraftPrimarySwitchReceipt(ctx context.Context, getter recordGetter, principal competios.DraftOwner, gameID, commandID string) (*competios.DraftPrimarySwitchReceipt, persistedDraftPrimarySwitchReceipt, error) {
	entry := newPersistedDraftPrimarySwitchReceiptEntry(principal, gameID, commandID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftPrimarySwitchReceipt{}, nil
		}
		return nil, persistedDraftPrimarySwitchReceipt{}, err
	}
	persisted := *entry.Data
	if !persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.GameID != gameID || persisted.CommandID != commandID {
		return nil, persistedDraftPrimarySwitchReceipt{}, competios.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftPrimarySwitchReceiptChunkKey(principal, gameID, commandID, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, err
	}
	var receipt competios.DraftPrimarySwitchReceipt
	authenticated, authErr := principal.AuthenticatedPrincipal()
	if authErr != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, competios.ErrInvalidDraft
	}
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &receipt); err != nil ||
		competios.ValidateStoredDraftPrimarySwitchReceipt(authenticated, receipt) != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, competios.ErrInvalidDraft
	}
	return &receipt, persisted, nil
}

func loadDraftScopedCommand(ctx context.Context, getter recordGetter, principal competios.DraftOwner, gameID, commandID string) (*competios.DraftScopedCommand, error) {
	entry := newPersistedDraftScopedCommandEntry(principal, gameID, commandID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	persisted := entry.Data
	if !persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.GameID != gameID || persisted.CommandID != commandID ||
		persisted.Command.CommandID != commandID || persisted.Command.GameID != gameID ||
		persisted.Command.Validate() != nil {
		return nil, competios.ErrInvalidDraft
	}
	command := persisted.Command
	return &command, nil
}

func loadDraftScopedCommandNamespace(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	gameID string,
) (*competios.DraftScopedCommandNamespace, error) {
	persisted, err := loadDraftScopedCommandNamespaceManifest(ctx, getter, principal, gameID)
	if err != nil || persisted == nil {
		return nil, err
	}
	legacyDraftIDs := make([]competios.DraftID, 0, persisted.LegacyDraftCount)
	for pageNumber := 0; pageNumber < persisted.PageCount; pageNumber++ {
		pageEntry := newPersistedDraftScopedCommandNamespacePageEntry(principal, gameID, persisted.LegacyDigest, pageNumber)
		if err := getRequired(ctx, getter, pageEntry.Record, competios.ErrInvalidDraft); err != nil {
			return nil, err
		}
		page := pageEntry.Data
		expectedCount := draftScopedCommandNamespacePageEntryCount(persisted.LegacyDraftCount, pageNumber)
		if page.SchemaVersion != persisted.SchemaVersion ||
			!persistedDraftPrincipalMatches(page.OwnerKind, page.Subject, page.SpaceID, page.ContextRef, principal) ||
			page.GameID != gameID || page.NamespaceDigest != persisted.LegacyDigest ||
			page.PageNumber != pageNumber || len(page.LegacyDraftIDs) != expectedCount {
			return nil, competios.ErrInvalidDraft
		}
		legacyDraftIDs = append(legacyDraftIDs, page.LegacyDraftIDs...)
	}
	namespace := competios.DraftScopedCommandNamespace{
		SchemaVersion:  persisted.SchemaVersion,
		OwnerKind:      persisted.OwnerKind,
		Subject:        persisted.Subject,
		SpaceID:        persisted.SpaceID,
		ContextRef:     persisted.ContextRef,
		GameID:         persisted.GameID,
		LegacyDraftIDs: legacyDraftIDs,
	}
	if namespace.Validate() != nil || !namespace.MatchesOwner(principal, gameID) ||
		draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs) != persisted.LegacyDigest {
		return nil, competios.ErrInvalidDraft
	}
	return &namespace, nil
}

func loadDraftScopedCommandNamespaceManifest(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	gameID string,
) (*persistedDraftScopedCommandNamespace, error) {
	entry := newPersistedDraftScopedCommandNamespaceEntry(principal, gameID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	persisted := *entry.Data
	if persisted.SchemaVersion != competios.DraftScopedCommandNamespaceSchemaVersion ||
		!persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.GameID != gameID || !validDraftScopedCommandNamespaceDigest(persisted.LegacyDigest) ||
		persisted.LegacyDraftCount < 0 || persisted.LegacyDraftCount > maxPersistedDraftsPerOwner ||
		!validDraftScopedCommandLegacyBucketDigests(
			persisted.LegacyCommandBucketDigests,
			persisted.LegacyCommandCount,
		) ||
		persisted.LegacyCommandIndexDigest != draftScopedCommandLegacyIndexDigest(
			principal,
			gameID,
			persisted.LegacyDigest,
			persisted.LegacyCommandCount,
			persisted.LegacyCommandBucketDigests,
		) ||
		persisted.OwnerRevision < 0 || persisted.OwnerDraftCount < 0 ||
		persisted.PageCount != draftScopedCommandNamespacePageCount(persisted.LegacyDraftCount) {
		return nil, competios.ErrInvalidDraft
	}
	return &persisted, nil
}

func draftScopedCommandNamespaceDigest(ids []competios.DraftID) string {
	hash := sha256.New()
	for _, id := range ids {
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(id))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func validDraftScopedCommandNamespaceDigest(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(digest)
	return err == nil && len(decoded) == sha256.Size
}

func draftScopedCommandNamespacePageCount(legacyDraftCount int) int {
	if legacyDraftCount <= 0 {
		return 0
	}
	return 1 + (legacyDraftCount-1)/competios.DraftScopedCommandNamespacePageSize
}

func draftScopedCommandNamespacePageEntryCount(legacyDraftCount, pageNumber int) int {
	pageCount := draftScopedCommandNamespacePageCount(legacyDraftCount)
	if pageNumber < 0 || pageNumber >= pageCount {
		return 0
	}
	if pageNumber < pageCount-1 {
		return competios.DraftScopedCommandNamespacePageSize
	}
	return legacyDraftCount - pageNumber*competios.DraftScopedCommandNamespacePageSize
}

// findDraftScopedCommand is the common principal/Space/game command
// namespace. Direct-ledger replays are self-contained. A command not present
// there uses a digest-verified historical snapshot prepared outside the user
// transaction. Once active, its exact bucket directory loads at most one
// bounded legacy-command page, keeping the authoritative transaction size
// independent of owner history.
//
// recorded distinguishes the authoritative new ledger from a matching legacy
// receipt. Only the latter needs the one-time lazy ledger reservation on
// replay.
func findDraftScopedCommand(ctx context.Context, getter recordGetter, principal competios.DraftOwner, scope competios.DraftScopedCommand) (recorded, known bool, err error) {
	if scope.Validate() != nil {
		return false, false, competios.ErrInvalidDraft
	}
	existing, err := loadDraftScopedCommand(ctx, getter, principal, scope.GameID, scope.CommandID)
	if err != nil {
		return false, false, err
	}
	if existing != nil {
		if !existing.Matches(scope) {
			return true, true, competios.ErrCommandConflict
		}
		return true, true, nil
	}
	matched := false
	if receipt, _, err := loadDraftStartReceipt(ctx, getter, principal, scope.GameID, scope.CommandID); err != nil {
		return false, false, err
	} else if receipt != nil {
		legacy, err := competios.DraftScopeFromCreationReceipt(scope.GameID, *receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, false, competios.ErrCommandConflict
		}
		matched = true
	}
	if receipt, _, err := loadDraftPrimarySwitchReceipt(ctx, getter, principal, scope.GameID, scope.CommandID); err != nil {
		return false, false, err
	} else if receipt != nil {
		legacy, err := competios.DraftScopeFromPrimarySwitchReceipt(scope.GameID, *receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, false, competios.ErrCommandConflict
		}
		matched = true
	}
	snapshot := draftScopedCommandNamespaceSnapshotFromContext(ctx, principal, scope.GameID)
	if snapshot == nil {
		return false, false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
	}
	manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, getter, principal, scope.GameID)
	if err != nil {
		return false, false, err
	}
	if manifest == nil {
		if snapshot.Active {
			return false, false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
		}
		if err := validateDraftScopedCommandNamespaceOwnerSnapshot(ctx, getter, snapshot); err != nil {
			return false, false, err
		}
	} else if !draftScopedCommandNamespaceManifestMatchesSnapshot(manifest, snapshot) {
		if !snapshot.Active {
			// Another command sealed the namespace after this unsealed
			// preflight. Refresh from the immutable active manifest instead of
			// treating a legitimate concurrent winner as corruption.
			return false, false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
		}
		return false, false, competios.ErrInvalidDraft
	}
	if snapshot.Active {
		legacy, err := loadDraftScopedCommandLegacySummary(ctx, getter, principal, manifest, scope.CommandID)
		if err != nil {
			return false, false, err
		}
		if legacy != nil {
			if legacy.Conflicting || !legacy.Scope.Matches(scope) {
				return false, false, competios.ErrCommandConflict
			}
			matched = true
		}
	} else if legacy, exists := snapshot.LegacyCommands[scope.CommandID]; exists {
		if legacy.Conflicting || !legacy.Scope.Matches(scope) {
			return false, false, competios.ErrCommandConflict
		}
		matched = true
	}
	return false, matched, nil
}

// prepareDraftScopedCommandNamespace returns only an already staged immutable
// snapshot. Its pages were written independently before this transaction; the
// successful command atomically activates just the constant-size manifest.
func prepareDraftScopedCommandNamespace(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	gameID string,
) (*competios.DraftScopedCommandNamespace, error) {
	existing, err := loadDraftScopedCommandNamespaceManifest(ctx, getter, principal, gameID)
	if err != nil || existing != nil {
		return nil, err
	}
	snapshot := draftScopedCommandNamespaceSnapshotFromContext(ctx, principal, gameID)
	if snapshot == nil || snapshot.Active {
		return nil, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: gameID}
	}
	if err := validateDraftScopedCommandNamespaceOwnerSnapshot(ctx, getter, snapshot); err != nil {
		return nil, err
	}
	namespace := competios.CloneDraftScopedCommandNamespace(snapshot.Namespace)
	return &namespace, nil
}

func draftScopedCommandNamespaceSnapshotFromContext(
	ctx context.Context,
	principal competios.DraftOwner,
	gameID string,
) *draftScopedCommandNamespaceSnapshot {
	snapshot, _ := ctx.Value(draftScopedCommandNamespaceSnapshotContextKey{}).(*draftScopedCommandNamespaceSnapshot)
	if snapshot == nil || !snapshot.Namespace.MatchesOwner(principal, gameID) ||
		snapshot.Namespace.Validate() != nil || !validDraftScopedCommandNamespaceDigest(snapshot.Digest) ||
		snapshot.LegacyDraftCount < 0 || snapshot.LegacyDraftCount > maxPersistedDraftsPerOwner ||
		snapshot.LegacyDraftPageCount != draftScopedCommandNamespacePageCount(snapshot.LegacyDraftCount) ||
		!validDraftScopedCommandLegacyBucketDigests(
			snapshot.LegacyCommandBucketDigests,
			snapshot.LegacyCommandCount,
		) ||
		snapshot.LegacyCommandIndexDigest != draftScopedCommandLegacyIndexDigest(
			principal,
			gameID,
			snapshot.Digest,
			snapshot.LegacyCommandCount,
			snapshot.LegacyCommandBucketDigests,
		) ||
		!snapshot.Active && (len(snapshot.Namespace.LegacyDraftIDs) != snapshot.LegacyDraftCount ||
			draftScopedCommandNamespaceDigest(snapshot.Namespace.LegacyDraftIDs) != snapshot.Digest) ||
		snapshot.Active && len(snapshot.Namespace.LegacyDraftIDs) != 0 {
		return nil
	}
	return snapshot
}

func validateDraftScopedCommandNamespaceOwnerSnapshot(
	ctx context.Context,
	getter recordGetter,
	snapshot *draftScopedCommandNamespaceSnapshot,
) error {
	index, found, err := loadDraftOwnerIndex(ctx, getter, competios.DraftOwner{
		Kind:       snapshot.Namespace.OwnerKind,
		Subject:    snapshot.Namespace.Subject,
		SpaceID:    snapshot.Namespace.SpaceID,
		ContextRef: snapshot.Namespace.ContextRef,
	})
	if err != nil {
		return err
	}
	if found != snapshot.HasOwnerIndex ||
		found && (index.Revision != snapshot.OwnerRevision || index.DraftCount != snapshot.OwnerDraftCount) {
		return &draftScopedCommandNamespacePreflightRequired{
			Principal: competios.DraftOwner{Kind: snapshot.Namespace.OwnerKind, Subject: snapshot.Namespace.Subject, SpaceID: snapshot.Namespace.SpaceID, ContextRef: snapshot.Namespace.ContextRef},
			GameID:    snapshot.Namespace.GameID,
		}
	}
	return nil
}

func draftScopedCommandNamespaceManifestMatchesSnapshot(
	manifest *persistedDraftScopedCommandNamespace,
	snapshot *draftScopedCommandNamespaceSnapshot,
) bool {
	return manifest != nil && snapshot != nil &&
		manifest.LegacyDigest == snapshot.Digest &&
		manifest.LegacyDraftCount == snapshot.LegacyDraftCount &&
		manifest.PageCount == snapshot.LegacyDraftPageCount &&
		manifest.LegacyCommandCount == snapshot.LegacyCommandCount &&
		reflect.DeepEqual(manifest.LegacyCommandBucketDigests, snapshot.LegacyCommandBucketDigests) &&
		manifest.LegacyCommandIndexDigest == snapshot.LegacyCommandIndexDigest &&
		manifest.OwnerRevision == snapshot.OwnerRevision &&
		manifest.OwnerDraftCount == snapshot.OwnerDraftCount
}

func (r *Repository) loadDraftScopedCommandLegacySnapshot(
	ctx context.Context,
	principal competios.DraftOwner,
	gameID string,
) (
	persistedDraftOwnerIndex,
	bool,
	[]competios.DraftID,
	map[string]draftScopedCommandLegacySummary,
	error,
) {
	index, hasIndex, err := loadDraftOwnerIndex(ctx, r.DB, principal)
	if err != nil {
		return persistedDraftOwnerIndex{}, false, nil, nil, err
	}
	if !hasIndex {
		return persistedDraftOwnerIndex{}, false, nil, map[string]draftScopedCommandLegacySummary{}, nil
	}
	if index.DraftCount > competios.MaxSynchronousLegacyScopedCommandDrafts {
		return persistedDraftOwnerIndex{}, false, nil, nil, competios.ErrDraftMigrationRequired
	}
	legacyDraftIDs := make([]competios.DraftID, 0, min(int(index.DraftCount), maxPersistedDraftsPerOwner))
	legacyCommands := make(map[string]draftScopedCommandLegacySummary)
	for pageNumber := 0; pageNumber < index.PageCount; pageNumber++ {
		var pageDrafts []*competios.Draft
		err := r.runReadonly(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
			ids, _, found, loadErr := loadDraftOwnerPage(txCtx, tx, principal, pageNumber)
			if loadErr != nil {
				return loadErr
			}
			if !found || len(ids) != ownerPageExpectedCount(index, pageNumber) {
				return competios.ErrInvalidDraft
			}
			pageDrafts = make([]*competios.Draft, 0, len(ids))
			for _, id := range ids {
				draft, persisted, loadErr := loadDraft(txCtx, tx, id)
				if loadErr != nil {
					return loadErr
				}
				if !ownsDraft(principal, draft) || persisted.OwnerPage != pageNumber {
					return competios.ErrInvalidDraft
				}
				pageDrafts = append(pageDrafts, draft)
			}
			return nil
		})
		if err != nil {
			return persistedDraftOwnerIndex{}, false, nil, nil, err
		}
		for _, draft := range pageDrafts {
			if draft.GameID != gameID {
				continue
			}
			legacyDraftIDs = append(legacyDraftIDs, draft.ID)
			if err := addDraftScopedCommandLegacyCommands(gameID, draft, legacyCommands); err != nil {
				return persistedDraftOwnerIndex{}, false, nil, nil, err
			}
		}
	}
	return index, true, legacyDraftIDs, legacyCommands, nil
}

func loadDraftOwnerIndex(ctx context.Context, getter recordGetter, principal competios.DraftOwner) (persistedDraftOwnerIndex, bool, error) {
	entry := newPersistedDraftOwnerIndexEntry(principal)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return persistedDraftOwnerIndex{}, false, nil
		}
		return persistedDraftOwnerIndex{}, false, err
	}
	persisted := *entry.Data
	if persisted.SchemaVersion != draftOwnerSchemaVersion ||
		!persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.PageCount < 1 ||
		persisted.DraftCount < 1 ||
		persisted.DraftCount > maxPersistedDraftsPerOwner ||
		persisted.Revision < 1 ||
		persisted.PageCount != ownerPageCount(persisted.DraftCount) {
		return persistedDraftOwnerIndex{}, false, competios.ErrInvalidDraft
	}
	return persisted, true, nil
}

func ownerPageCount(draftCount int64) int {
	if draftCount <= 0 {
		return 0
	}
	return int(1 + (draftCount-1)/int64(maxDraftsPerOwnerPage))
}

func loadDraftOwnerPage(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	pageNumber int,
) ([]competios.DraftID, persistedDraftOwnerPage, bool, error) {
	if pageNumber < 0 {
		return nil, persistedDraftOwnerPage{}, false, competios.ErrInvalidDraft
	}
	entry := newPersistedDraftOwnerPageEntry(principal, pageNumber)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftOwnerPage{}, false, nil
		}
		return nil, persistedDraftOwnerPage{}, false, err
	}
	persisted := *entry.Data
	if !persistedDraftPrincipalMatches(persisted.OwnerKind, persisted.Subject, persisted.SpaceID, persisted.ContextRef, principal) ||
		persisted.PageNumber != pageNumber {
		return nil, persistedDraftOwnerPage{}, false, competios.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftOwnerPageChunkKey(principal, pageNumber, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftOwnerPage{}, false, err
	}
	var ids []competios.DraftID
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &ids); err != nil ||
		len(ids) < 1 ||
		len(ids) > maxDraftsPerOwnerPage {
		return nil, persistedDraftOwnerPage{}, false, competios.ErrInvalidDraft
	}
	seen := make(map[competios.DraftID]struct{}, len(ids))
	for _, id := range ids {
		if competios.ValidateDraftID(id) != nil {
			return nil, persistedDraftOwnerPage{}, false, competios.ErrInvalidDraft
		}
		if _, exists := seen[id]; exists {
			return nil, persistedDraftOwnerPage{}, false, competios.ErrInvalidDraft
		}
		seen[id] = struct{}{}
	}
	return ids, persisted, true, nil
}

func (r *Repository) failDraft(point string) error {
	if r.draftFailureHook == nil {
		return nil
	}
	return r.draftFailureHook(point)
}

func (r *Repository) finishDraftCommit() error { return r.failDraft(beforeCommit) }

// runDraftReadwriteTransaction gives the adapter a bounded batch of attempts
// so Firestore can apply its contention-aware jitter, then absorbs any
// remaining retryable contention in a second bounded layer. Five batches of
// five retain the previous total-attempt ceiling while avoiding a thundering
// herd of single-attempt transactions around hot primary/namespace records.
func (r *Repository) runDraftReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker) error {
	contentionBatches := 0
	namespacePreflights := 0
	var namespaceSnapshot *draftScopedCommandNamespaceSnapshot
	for {
		err := r.runReadwrite(
			ctx,
			func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				if namespaceSnapshot != nil {
					txCtx = context.WithValue(txCtx, draftScopedCommandNamespaceSnapshotContextKey{}, namespaceSnapshot)
				}
				return worker(txCtx, tx)
			},
			dal.TxWithAttempts(draftAdapterTransactionAttempts),
		)
		var preflight *draftScopedCommandNamespacePreflightRequired
		if errors.As(err, &preflight) {
			namespacePreflights++
			if namespacePreflights > maxDraftTransactionBatches {
				return competios.ErrInvalidDraft
			}
			namespaceSnapshot, err = r.stageDraftScopedCommandNamespaceSnapshot(ctx, preflight.Principal, preflight.GameID)
			if err != nil {
				return fmt.Errorf("stage draft scoped-command namespace: %w", err)
			}
			continue
		}
		if err == nil || !isRetryableDraftContention(err) {
			return err
		}
		contentionBatches++
		if contentionBatches >= maxDraftTransactionBatches {
			return err
		}
		delay := time.Duration(contentionBatches) * 5 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (r *Repository) stageDraftScopedCommandNamespaceSnapshot(
	ctx context.Context,
	principal competios.DraftOwner,
	gameID string,
) (*draftScopedCommandNamespaceSnapshot, error) {
	if r == nil || r.DB == nil || competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" {
		return nil, competios.ErrInvalidDraft
	}
	manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, r.DB, principal, gameID)
	if err != nil {
		return nil, err
	}
	if manifest != nil {
		return &draftScopedCommandNamespaceSnapshot{
			Namespace: competios.DraftScopedCommandNamespace{
				SchemaVersion: manifest.SchemaVersion,
				OwnerKind:     manifest.OwnerKind,
				Subject:       manifest.Subject,
				SpaceID:       manifest.SpaceID,
				ContextRef:    manifest.ContextRef,
				GameID:        manifest.GameID,
			},
			Digest:                     manifest.LegacyDigest,
			LegacyDraftCount:           manifest.LegacyDraftCount,
			LegacyDraftPageCount:       manifest.PageCount,
			LegacyCommandCount:         manifest.LegacyCommandCount,
			LegacyCommandBucketDigests: append([]string(nil), manifest.LegacyCommandBucketDigests...),
			LegacyCommandIndexDigest:   manifest.LegacyCommandIndexDigest,
			OwnerRevision:              manifest.OwnerRevision,
			OwnerDraftCount:            manifest.OwnerDraftCount,
			HasOwnerIndex:              manifest.OwnerRevision > 0,
			Active:                     true,
		}, nil
	}
	ownerIndex, hasOwner, ids, legacyCommands, err := r.loadDraftScopedCommandLegacySnapshot(ctx, principal, gameID)
	if err != nil {
		return nil, err
	}
	namespace, err := competios.NewDraftScopedCommandNamespaceForOwner(principal, gameID, ids)
	if err != nil {
		return nil, err
	}
	snapshot := &draftScopedCommandNamespaceSnapshot{
		Namespace:            namespace,
		Digest:               draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs),
		LegacyDraftCount:     len(namespace.LegacyDraftIDs),
		LegacyDraftPageCount: draftScopedCommandNamespacePageCount(len(namespace.LegacyDraftIDs)),
		HasOwnerIndex:        hasOwner,
		Active:               false,
		LegacyCommands:       legacyCommands,
	}
	if hasOwner {
		snapshot.OwnerRevision = ownerIndex.Revision
		snapshot.OwnerDraftCount = ownerIndex.DraftCount
	}
	if err := r.stageDraftScopedCommandNamespacePages(ctx, snapshot); err != nil {
		return nil, err
	}
	if err := r.stageDraftScopedCommandLegacyIndex(ctx, snapshot); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func addDraftScopedCommandLegacyCommands(
	gameID string,
	draft *competios.Draft,
	commands map[string]draftScopedCommandLegacySummary,
) error {
	if draft == nil || draft.GameID != gameID || draft.Validate() != nil || commands == nil {
		return competios.ErrInvalidDraft
	}
	for commandID, receipt := range draft.CommandReceipts {
		if receipt.Action == "draft.relinquish-primary" {
			continue
		}
		scope, err := competios.DraftScopeFromAggregateReceipt(gameID, receipt)
		if err != nil || scope.CommandID != commandID {
			return competios.ErrInvalidDraft
		}
		if existing, found := commands[commandID]; found {
			if !existing.Scope.Matches(scope) {
				existing.Conflicting = true
				commands[commandID] = existing
			}
			continue
		}
		if len(commands) >= maxPersistedLegacyScopedCommands {
			return competios.ErrInvalidDraft
		}
		commands[commandID] = draftScopedCommandLegacySummary{Scope: scope}
	}
	return nil
}

func (r *Repository) stageDraftScopedCommandNamespacePages(
	ctx context.Context,
	snapshot *draftScopedCommandNamespaceSnapshot,
) error {
	if snapshot == nil || snapshot.Active || snapshot.Namespace.Validate() != nil ||
		len(snapshot.Namespace.LegacyDraftIDs) > maxPersistedDraftsPerOwner ||
		len(snapshot.Namespace.LegacyDraftIDs) != snapshot.LegacyDraftCount ||
		snapshot.LegacyDraftPageCount != draftScopedCommandNamespacePageCount(snapshot.LegacyDraftCount) ||
		draftScopedCommandNamespaceDigest(snapshot.Namespace.LegacyDraftIDs) != snapshot.Digest {
		return competios.ErrInvalidDraft
	}
	principal := competios.DraftOwner{Kind: snapshot.Namespace.OwnerKind, Subject: snapshot.Namespace.Subject, SpaceID: snapshot.Namespace.SpaceID, ContextRef: snapshot.Namespace.ContextRef}
	pageCount := draftScopedCommandNamespacePageCount(len(snapshot.Namespace.LegacyDraftIDs))
	for pageNumber := 0; pageNumber < pageCount; pageNumber++ {
		start := pageNumber * competios.DraftScopedCommandNamespacePageSize
		end := start + draftScopedCommandNamespacePageEntryCount(len(snapshot.Namespace.LegacyDraftIDs), pageNumber)
		expected := persistedDraftScopedCommandNamespacePage{
			SchemaVersion:   snapshot.Namespace.SchemaVersion,
			OwnerKind:       normalizedPersistedDraftOwnerKind(principal),
			Subject:         snapshot.Namespace.Subject,
			SpaceID:         snapshot.Namespace.SpaceID,
			ContextRef:      snapshot.Namespace.ContextRef,
			GameID:          snapshot.Namespace.GameID,
			NamespaceDigest: snapshot.Digest,
			PageNumber:      pageNumber,
			LegacyDraftIDs:  append(make([]competios.DraftID, 0, end-start), snapshot.Namespace.LegacyDraftIDs[start:end]...),
		}
		err := r.runReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			entry := newPersistedDraftScopedCommandNamespacePageEntry(principal, snapshot.Namespace.GameID, snapshot.Digest, pageNumber)
			if err := tx.Get(txCtx, entry.Record); err == nil {
				if !reflect.DeepEqual(*entry.Data, expected) {
					return competios.ErrInvalidDraft
				}
				return nil
			} else if !record.IsNotFound(err) {
				return err
			}
			if err := r.failDraft(draftScopedCommandNamespacePageSetPoint(pageNumber)); err != nil {
				return err
			}
			*entry.Data = expected
			return tx.Set(txCtx, entry.Record)
		}, dal.TxWithAttempts(draftAdapterTransactionAttempts))
		if err != nil {
			return err
		}
	}
	return nil
}

func isRetryableDraftContention(err error) bool {
	return status.Code(err) == codes.Aborted
}

// finishDraftResponse runs the uncertain-response hook after the database has
// confirmed commit. A simulated lost response takes precedence over a semantic
// post-commit error; a retry then observes the already-committed state.
func (r *Repository) finishDraftResponse(postCommitErr error) error {
	if err := r.failDraft(responseAfterCommit); err != nil {
		return err
	}
	return postCommitErr
}

func writeDraft(ctx context.Context, tx dal.ReadwriteTransaction, draft *competios.Draft, previous persistedDraftRecord, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(draft, maxDraftJSONBytes)
	if err != nil {
		return err
	}
	entry := newPersistedDraftEntry(draft.ID)
	owner := draft.EffectivePrincipal()
	entry.Data.persistedDraftPayload = manifest
	entry.Data.DraftID, entry.Data.OwnerKind = draft.ID, normalizedPersistedDraftOwnerKind(owner)
	entry.Data.OwnerSubject, entry.Data.OwnerSpaceID, entry.Data.OwnerContextRef = owner.Subject, owner.SpaceID, owner.ContextRef
	entry.Data.GameID = draft.GameID
	entry.Data.OwnerPage = previous.OwnerPage
	if err := hook(draftManifestSetPoint()); err != nil {
		return err
	}
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	return chunkWrite{
		key: func(index int) *record.Key { return draftChildKey(draft.ID, chunksCollection, index) }, chunks: chunks, previous: previous.ChunkCount,
		hook: hook, setPoint: draftChunkSetPoint, deletePoint: draftChunkDeletePoint,
	}.set(ctx, tx)
}

func writeDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, gameID string, id competios.DraftID, hook func(string) error) error {
	if err := hook(draftSlotSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftSlotEntry(principal, gameID)
	*entry.Data = persistedDraftSlot{
		OwnerKind: normalizedPersistedDraftOwnerKind(principal),
		Subject:   principal.Subject, SpaceID: principal.SpaceID, ContextRef: principal.ContextRef,
		GameID: gameID, DraftID: id,
	}
	return tx.Set(ctx, entry.Record)
}

func deleteDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, gameID string, hook func(string) error) error {
	if err := hook(draftSlotDeletePoint()); err != nil {
		return err
	}
	return tx.Delete(ctx, draftSlotKey(principal, gameID))
}

func writeDraftStartReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, gameID string, receipt competios.DraftCreationReceipt, hook func(string) error) error {
	if competios.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) != nil {
		return competios.ErrInvalidDraft
	}
	// Preserve the released M1 payload shape. M2 metadata lives in additive
	// manifest fields so origin/main readers ignore it while M2 can still return
	// the exact historical presentation snapshot.
	manifest, chunks, err := encodeDraftPayload(receipt.Receipt, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftReceiptManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftStartReceiptEntry(principal, gameID, receipt.Receipt.CommandID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.OwnerKind, entry.Data.ContextRef = normalizedPersistedDraftOwnerKind(principal), principal.ContextRef
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.GameID, entry.Data.CommandID = principal.Subject, principal.SpaceID, gameID, receipt.Receipt.CommandID
	entry.Data.Action = receipt.Action
	entry.Data.Snapshot = competios.CloneDraftOutcomeSnapshot(receipt.Snapshot)
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	return chunkWrite{
		key: func(index int) *record.Key {
			return draftStartReceiptChunkKey(principal, gameID, receipt.Receipt.CommandID, index)
		}, chunks: chunks,
		hook: hook, setPoint: draftReceiptChunkSetPoint, deletePoint: noWritePoint,
	}.set(ctx, tx)
}

func writeDraftMutationResult(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, draftID competios.DraftID, result competios.DraftMutationResult, hook func(string) error) error {
	if result.CommandID == "" || result.Outcome.DraftID != draftID {
		return competios.ErrInvalidDraft
	}
	manifest, chunks, err := encodeDraftPayload(result, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftMutationResultManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftMutationResultEntry(principal, draftID, result.CommandID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.OwnerKind, entry.Data.ContextRef = normalizedPersistedDraftOwnerKind(principal), principal.ContextRef
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.DraftID, entry.Data.CommandID = principal.Subject, principal.SpaceID, draftID, result.CommandID
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	return chunkWrite{
		key: func(index int) *record.Key {
			return draftMutationResultChunkKey(principal, draftID, result.CommandID, index)
		}, chunks: chunks,
		hook: hook, setPoint: draftMutationResultChunkSetPoint, deletePoint: noWritePoint,
	}.set(ctx, tx)
}

func writeDraftPrimarySwitchReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal competios.DraftOwner, gameID string, receipt competios.DraftPrimarySwitchReceipt, hook func(string) error) error {
	manifest, chunks, err := encodeDraftPayload(receipt, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftPrimarySwitchReceiptManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftPrimarySwitchReceiptEntry(principal, gameID, receipt.CommandID)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.OwnerKind, entry.Data.ContextRef = normalizedPersistedDraftOwnerKind(principal), principal.ContextRef
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.GameID, entry.Data.CommandID = principal.Subject, principal.SpaceID, gameID, receipt.CommandID
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	return chunkWrite{
		key: func(index int) *record.Key {
			return draftPrimarySwitchReceiptChunkKey(principal, gameID, receipt.CommandID, index)
		}, chunks: chunks,
		hook: hook, setPoint: draftPrimarySwitchReceiptChunkSetPoint, deletePoint: noWritePoint,
	}.set(ctx, tx)
}

func writeDraftScopedCommandNamespace(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	namespace *competios.DraftScopedCommandNamespace,
	hook func(string) error,
) error {
	if namespace == nil || namespace.Validate() != nil ||
		len(namespace.LegacyDraftIDs) > maxPersistedDraftsPerOwner {
		return competios.ErrInvalidDraft
	}
	principal := competios.DraftOwner{Kind: namespace.OwnerKind, Subject: namespace.Subject, SpaceID: namespace.SpaceID, ContextRef: namespace.ContextRef}
	snapshot := draftScopedCommandNamespaceSnapshotFromContext(ctx, principal, namespace.GameID)
	if snapshot == nil || snapshot.Active ||
		!reflect.DeepEqual(snapshot.Namespace, *namespace) ||
		draftScopedCommandNamespaceDigest(namespace.LegacyDraftIDs) != snapshot.Digest ||
		len(namespace.LegacyDraftIDs) != snapshot.LegacyDraftCount ||
		snapshot.LegacyDraftPageCount != draftScopedCommandNamespacePageCount(snapshot.LegacyDraftCount) ||
		!validDraftScopedCommandLegacyBucketDigests(
			snapshot.LegacyCommandBucketDigests,
			snapshot.LegacyCommandCount,
		) ||
		snapshot.LegacyCommandIndexDigest != draftScopedCommandLegacyIndexDigest(
			principal,
			namespace.GameID,
			snapshot.Digest,
			snapshot.LegacyCommandCount,
			snapshot.LegacyCommandBucketDigests,
		) {
		return competios.ErrInvalidDraft
	}
	if err := hook(draftScopedCommandNamespaceSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftScopedCommandNamespaceEntry(principal, namespace.GameID)
	*entry.Data = persistedDraftScopedCommandNamespace{
		SchemaVersion:              namespace.SchemaVersion,
		OwnerKind:                  normalizedPersistedDraftOwnerKind(principal),
		Subject:                    namespace.Subject,
		SpaceID:                    namespace.SpaceID,
		ContextRef:                 namespace.ContextRef,
		GameID:                     namespace.GameID,
		LegacyDigest:               snapshot.Digest,
		LegacyDraftCount:           snapshot.LegacyDraftCount,
		PageCount:                  snapshot.LegacyDraftPageCount,
		LegacyCommandCount:         snapshot.LegacyCommandCount,
		LegacyCommandBucketDigests: append([]string(nil), snapshot.LegacyCommandBucketDigests...),
		LegacyCommandIndexDigest:   snapshot.LegacyCommandIndexDigest,
		OwnerRevision:              snapshot.OwnerRevision,
		OwnerDraftCount:            snapshot.OwnerDraftCount,
	}
	return tx.Set(ctx, entry.Record)
}

func writeDraftScopedCommand(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal competios.DraftOwner,
	scope competios.DraftScopedCommand,
	hook func(string) error,
) error {
	return writeDraftScopedCommandWithNamespace(ctx, tx, principal, scope, nil, hook)
}

func writeDraftScopedCommandWithNamespace(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal competios.DraftOwner,
	scope competios.DraftScopedCommand,
	namespace *competios.DraftScopedCommandNamespace,
	hook func(string) error,
) error {
	if scope.Validate() != nil {
		return competios.ErrInvalidDraft
	}
	if namespace != nil {
		if !namespace.MatchesOwner(principal, scope.GameID) {
			return competios.ErrInvalidDraft
		}
		if err := writeDraftScopedCommandNamespace(ctx, tx, namespace, hook); err != nil {
			return err
		}
	}
	if err := hook(draftScopedCommandSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftScopedCommandEntry(principal, scope.GameID, scope.CommandID)
	*entry.Data = persistedDraftScopedCommand{
		OwnerKind: normalizedPersistedDraftOwnerKind(principal),
		Subject:   principal.Subject, SpaceID: principal.SpaceID, ContextRef: principal.ContextRef, GameID: scope.GameID,
		CommandID: scope.CommandID, Command: scope,
	}
	return tx.Set(ctx, entry.Record)
}

func writeSubmittedCompetition(ctx context.Context, tx dal.ReadwriteTransaction, draftID competios.DraftID, competition *competios.Competition, hook func(string) error) error {
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return err
	}
	persisted.SourceDraftID = draftID
	entry := newPersistedCompetitionEntry(competition.ID)
	*entry.Data = persisted
	if err := hook(submittedCompetitionManifestSetPoint()); err != nil {
		return err
	}
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	return chunkWrite{
		key: func(index int) *record.Key { return competitionChunkKey(competition.ID, index) }, chunks: chunks,
		hook: hook, setPoint: submittedCompetitionChunkSetPoint, deletePoint: noWritePoint,
	}.set(ctx, tx)
}

func writeDraftOwnerPage(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal competios.DraftOwner,
	pageNumber int,
	ids []competios.DraftID,
	hook func(string) error,
) error {
	manifest, chunks, err := encodeDraftPayload(ids, 64*1024)
	if err != nil {
		return err
	}
	if err := hook(draftOwnerPageManifestSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftOwnerPageEntry(principal, pageNumber)
	entry.Data.persistedDraftPayload = manifest
	entry.Data.OwnerKind, entry.Data.ContextRef = normalizedPersistedDraftOwnerKind(principal), principal.ContextRef
	entry.Data.Subject, entry.Data.SpaceID, entry.Data.PageNumber = principal.Subject, principal.SpaceID, pageNumber
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	// Owner pages have a single reachable physical chunk. A valid page holds at
	// most maxDraftsPerOwnerPage safe draft IDs, while its encoded JSON is capped
	// at 64 KiB and a persistence chunk is 192 KiB. Consequently a valid prior
	// page cannot have a stale chunk to delete; advertising such a hook would
	// claim an impossible public aggregate boundary.
	return chunkWrite{
		key: func(index int) *record.Key { return draftOwnerPageChunkKey(principal, pageNumber, index) }, chunks: chunks,
		hook: hook, setPoint: draftOwnerPageChunkSetPoint, deletePoint: noWritePoint,
	}.set(ctx, tx)
}

func writeDraftOwnerIndex(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal competios.DraftOwner,
	index persistedDraftOwnerIndex,
	hook func(string) error,
) error {
	if err := hook(draftOwnerIndexSetPoint()); err != nil {
		return err
	}
	entry := newPersistedDraftOwnerIndexEntry(principal)
	*entry.Data = index
	return tx.Set(ctx, entry.Record)
}

func validDraftCall(principal competios.DraftOwner, id competios.DraftID, now time.Time) error {
	if now.IsZero() || competios.ValidateDraftOwner(principal) != nil || competios.ValidateDraftID(id) != nil {
		return competios.ErrInvalidDraftCommand
	}
	return nil
}

func ownsDraft(principal competios.DraftOwner, draft *competios.Draft) bool {
	return draft != nil && principal.Equal(draft.EffectivePrincipal())
}

func ownerPageExpectedCount(index persistedDraftOwnerIndex, pageNumber int) int {
	if pageNumber < 0 || pageNumber >= index.PageCount {
		return 0
	}
	if pageNumber < index.PageCount-1 {
		return maxDraftsPerOwnerPage
	}
	return int(index.DraftCount) - (index.PageCount-1)*maxDraftsPerOwnerPage
}

func draftIDInPage(ids []competios.DraftID, id competios.DraftID) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// validateDraftOwnerMembership makes the bounded owner index authoritative for
// every direct draft load. A draft record that is absent from its declared
// owner page is corruption, not an invitation to project, replay, expire,
// mutate or rebuild it through another access path.
func validateDraftOwnerMembership(ctx context.Context, getter recordGetter, principal competios.DraftOwner, index persistedDraftOwnerIndex, hasIndex bool, draft *competios.Draft, persisted persistedDraftRecord) error {
	if !hasIndex || draft == nil || persisted.OwnerPage < 0 || persisted.OwnerPage >= index.PageCount {
		return competios.ErrInvalidDraft
	}
	ids, _, found, err := loadDraftOwnerPage(ctx, getter, principal, persisted.OwnerPage)
	if err != nil {
		return err
	}
	if !found || len(ids) != ownerPageExpectedCount(index, persisted.OwnerPage) || !draftIDInPage(ids, draft.ID) {
		return competios.ErrInvalidDraft
	}
	return nil
}

// loadAndValidateDraftOwnerMembership reads all owner authority records before
// a caller can begin writing. Firestore transactions therefore retain their
// required read-before-write ordering even on expiry and replay paths.
func loadAndValidateDraftOwnerMembership(
	ctx context.Context,
	getter recordGetter,
	principal competios.DraftOwner,
	draft *competios.Draft,
	persisted persistedDraftRecord,
) (persistedDraftOwnerIndex, bool, error) {
	index, hasIndex, err := loadDraftOwnerIndex(ctx, getter, principal)
	if err != nil {
		return persistedDraftOwnerIndex{}, false, err
	}
	if err := validateDraftOwnerMembership(ctx, getter, principal, index, hasIndex, draft, persisted); err != nil {
		return persistedDraftOwnerIndex{}, false, err
	}
	return index, hasIndex, nil
}

// loadCurrentPrimaryDraft verifies and returns the slot's authoritative current
// target before a historical primary-switch replay can use its receipt. The
// slot is required: an absent slot may be the result of a later lifecycle
// transition and must not be recreated from history.
func loadCurrentPrimaryDraft(ctx context.Context, getter recordGetter, principal competios.DraftOwner, gameID string, slot *persistedDraftSlot) (*competios.Draft, persistedDraftRecord, error) {
	if slot == nil {
		return nil, persistedDraftRecord{}, competios.ErrInvalidDraft
	}
	draft, persisted, _, err := loadOwnedDraft(ctx, getter, principal, slot.DraftID)
	if err != nil {
		return nil, persistedDraftRecord{}, brokenBy(err, competios.ErrInvalidDraft)
	}
	if draft.GameID != gameID || draft.State != competios.DraftStateActive {
		return nil, persistedDraftRecord{}, competios.ErrInvalidDraft
	}
	return draft, persisted, nil
}

func (r *Repository) StartOrResumeDraft(ctx context.Context, command competios.StartOrResumeDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	return r.startOrResumeDraftForOwner(ctx, competios.DraftOwnerStartOrResumeDraftCommand{
		CommandID: command.CommandID, Principal: competios.AuthenticatedDraftOwner(command.Principal),
		GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (r *Repository) StartOrResumeProvisionalDraft(ctx context.Context, command competios.ProvisionalStartOrResumeDraftCommand, now time.Time) (competios.StartOrResumeDraftOutcome, error) {
	if competios.ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return competios.StartOrResumeDraftOutcome{}, competios.ErrInvalidDraftCommand
	}
	return r.startOrResumeDraftForOwner(ctx, command, now)
}

func (r *Repository) startOrResumeDraftForOwner(ctx context.Context, command competios.DraftOwnerStartOrResumeDraftCommand, now time.Time) (none competios.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || competios.ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return none, competios.ErrInvalidDraftCommand
	}
	if r == nil {
		return none, competios.ErrPortNotConfigured
	}
	release, err := r.acquireDraftStart(ctx, command.Principal, command.GameID)
	if err != nil {
		return none, err
	}
	defer release()
	owner := command.Principal
	creation := draftCreation{
		action: competios.DraftCreationActionStartOrResume, owner: owner, gameID: command.GameID,
		rulesetVersion: command.RulesetVersion, draftID: command.DraftID, now: now,
		scope: func(rulesetVersion string) (competios.DraftScopedCommand, error) {
			command := command
			command.RulesetVersion = rulesetVersion
			return competios.DraftOwnerStartOrResumeScope(command)
		},
		receipt: func(draft *competios.Draft) (competios.DraftCreationReceipt, error) {
			command := command
			command.RulesetVersion = draft.RulesetVersion
			return competios.NewDraftOwnerCreationReceipt(command, draft, now)
		},
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.StartOrResumeDraftOutcome, err error) {
		receipt, _, err := loadDraftStartReceipt(ctx, tx, owner, command.GameID, command.CommandID)
		if err != nil {
			return none, err
		}
		if receipt != nil {
			return creation.replay(ctx, r, tx, *receipt, end)
		}
		slot, err := loadDraftSlot(ctx, tx, owner, command.GameID)
		if err != nil {
			return none, err
		}
		var current *competios.Draft
		var persisted persistedDraftRecord
		if slot != nil {
			current, persisted, _, err = loadOwnedDraft(ctx, tx, owner, slot.DraftID)
			if err != nil {
				return none, brokenBy(err, competios.ErrInvalidDraft)
			}
			if current.GameID != command.GameID {
				return none, competios.ErrInvalidDraft
			}
		}
		if current == nil || current.ID != command.DraftID {
			if err := requireDraftAbsent(ctx, tx, command.DraftID); err != nil {
				return none, err
			}
		}
		if current != nil && !current.ExpireIfDue(now) && current.State == competios.DraftStateActive {
			scope, _ := creation.scope(current.RulesetVersion)
			namespace, err := claimNewScope(ctx, tx, owner, scope)
			if err != nil {
				return none, err
			}
			return creation.record(ctx, r, tx, current, scope, namespace)
		}
		return creation.create(ctx, r, tx, func(created *competios.Draft) error {
			if current != nil {
				if err := r.writeExpiredDraft(ctx, tx, owner, current, persisted, slot); err != nil {
					return err
				}
			}
			return writeDraftSlot(ctx, tx, owner, command.GameID, created.ID, r.failDraft)
		})
	})
}

func (r *Repository) GetDraft(ctx context.Context, principal competios.DraftPrincipal, id competios.DraftID, now time.Time) (*competios.Draft, error) {
	return r.getDraftForOwner(ctx, competios.AuthenticatedDraftOwner(principal), id, now)
}

func (r *Repository) GetProvisionalDraft(ctx context.Context, principal competios.DraftOwner, id competios.DraftID, now time.Time) (*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.getDraftForOwner(ctx, principal, id, now)
}

func (r *Repository) getDraftForOwner(ctx context.Context, principal competios.DraftOwner, id competios.DraftID, now time.Time) (*competios.Draft, error) {
	if err := validDraftCall(principal, id, now); err != nil {
		return nil, err
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, _ *draftCommandEnd) (*competios.Draft, error) {
		draft, previous, _, err := loadOwnedDraft(ctx, tx, principal, id)
		if err != nil {
			return nil, err
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return nil, err
		}
		if draft.ExpireIfDue(now) {
			if err := r.writeExpiredDraft(ctx, tx, principal, draft, previous, slot); err != nil {
				return nil, err
			}
			return draft, r.finishDraftCommit()
		}
		return draft, nil
	})
}

func (r *Repository) ListDrafts(ctx context.Context, principal competios.DraftPrincipal, now time.Time) ([]*competios.Draft, error) {
	return r.listDraftsForOwner(ctx, competios.AuthenticatedDraftOwner(principal), now)
}

func (r *Repository) ListProvisionalDrafts(ctx context.Context, principal competios.DraftOwner, now time.Time) ([]*competios.Draft, error) {
	if !principal.IsProvisional() {
		return nil, competios.ErrDraftNotFound
	}
	return r.listDraftsForOwner(ctx, principal, now)
}

func (r *Repository) listDraftsForOwner(ctx context.Context, principal competios.DraftOwner, now time.Time) (result []*competios.Draft, err error) {
	if now.IsZero() || competios.ValidateDraftOwner(principal) != nil {
		return nil, competios.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return nil, competios.ErrPortNotConfigured
	}

	for attempt := 0; attempt < maxOwnerListRetries; attempt++ {
		snapshot, exists, err := r.readDraftOwnerIndex(ctx, principal)
		if err != nil {
			return nil, err
		}
		if !exists {
			return []*competios.Draft{}, nil
		}
		candidate := make([]*competios.Draft, 0, int(snapshot.DraftCount))
		seen := make(map[competios.DraftID]struct{}, int(snapshot.DraftCount))
		restart := false
		for pageNumber := 0; pageNumber < snapshot.PageCount; pageNumber++ {
			page, pageErr := r.listDraftOwnerPage(ctx, principal, now, snapshot, pageNumber)
			if errors.Is(pageErr, errDraftOwnerIndexChanged) {
				restart = true
				break
			}
			if pageErr != nil {
				return nil, pageErr
			}
			for _, draft := range page {
				if _, duplicate := seen[draft.ID]; duplicate {
					return nil, competios.ErrInvalidDraft
				}
				seen[draft.ID] = struct{}{}
				candidate = append(candidate, draft)
			}
		}
		if restart {
			continue
		}
		current, currentExists, err := r.readDraftOwnerIndex(ctx, principal)
		if err != nil {
			return nil, err
		}
		if !currentExists || current != snapshot || int64(len(candidate)) != snapshot.DraftCount {
			continue
		}
		sort.Slice(candidate, func(i, j int) bool { return candidate[i].ID < candidate[j].ID })
		if err := r.failDraft(responseAfterCommit); err != nil {
			return nil, err
		}
		return candidate, nil
	}
	return nil, fmt.Errorf("list drafts: %w", errDraftOwnerIndexChanged)
}

var errDraftOwnerIndexChanged = errors.New("draft owner index changed during listing")

func (r *Repository) readDraftOwnerIndex(
	ctx context.Context,
	principal competios.DraftOwner,
) (index persistedDraftOwnerIndex, exists bool, err error) {
	err = r.runReadonly(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, principal)
		return loadErr
	})
	return index, exists, err
}

func (r *Repository) listDraftOwnerPage(
	ctx context.Context,
	principal competios.DraftOwner,
	now time.Time,
	snapshot persistedDraftOwnerIndex,
	pageNumber int,
) (result []*competios.Draft, err error) {
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		current, exists, err := loadDraftOwnerIndex(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !exists || current != snapshot {
			return errDraftOwnerIndexChanged
		}
		ids, _, found, err := loadDraftOwnerPage(ctx, tx, principal, pageNumber)
		if err != nil {
			return err
		}
		if !found || len(ids) != ownerPageExpectedCount(snapshot, pageNumber) {
			return competios.ErrInvalidDraft
		}
		type loaded struct {
			draft     *competios.Draft
			persisted persistedDraftRecord
			slot      *persistedDraftSlot
		}
		loadedDrafts := make([]loaded, 0, len(ids))
		for _, id := range ids {
			draft, persisted, err := loadDraft(ctx, tx, id)
			if err != nil {
				return err
			}
			if !ownsDraft(principal, draft) || persisted.OwnerPage != pageNumber {
				return competios.ErrInvalidDraft
			}
			slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
			if err != nil {
				return err
			}
			loadedDrafts = append(loadedDrafts, loaded{draft: draft, persisted: persisted, slot: slot})
		}
		toExpire := make([]loaded, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			if value.draft.ExpireIfDue(now) {
				toExpire = append(toExpire, value)
			}
		}
		if len(toExpire) > 0 {
			for _, value := range toExpire {
				if err := r.writeExpiredDraft(ctx, tx, principal, value.draft, value.persisted, value.slot); err != nil {
					return err
				}
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
		}
		result = make([]*competios.Draft, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			result = append(result, value.draft)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) UpdateDraft(ctx context.Context, command competios.DraftUpdateCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, competios.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.DraftUpdateScope(command, gameID)
	}, func(d *competios.Draft) (competios.DraftMutationOutcome, error) { return d.Update(command, now) })
}

func (r *Repository) UpdateProvisionalDraft(ctx context.Context, command competios.ProvisionalDraftUpdateCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.ProvisionalDraftUpdateScope(command, gameID)
	}, func(d *competios.Draft) (competios.DraftMutationOutcome, error) {
		return d.UpdateProvisional(command, now)
	})
}

func (r *Repository) AbandonDraft(ctx context.Context, command competios.DraftAbandonCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, competios.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.DraftAbandonScope(command, gameID)
	}, func(d *competios.Draft) (competios.DraftMutationOutcome, error) { return d.Abandon(command, now) })
}

func (r *Repository) AbandonProvisionalDraft(ctx context.Context, command competios.ProvisionalDraftAbandonCommand, now time.Time) (competios.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return competios.DraftMutationOutcome{}, competios.ErrDraftNotFound
	}
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(gameID string) (competios.DraftScopedCommand, error) {
		return competios.ProvisionalDraftAbandonScope(command, gameID)
	}, func(d *competios.Draft) (competios.DraftMutationOutcome, error) {
		return d.AbandonProvisional(command, now)
	})
}

func (r *Repository) mutateDraft(ctx context.Context, principal competios.DraftOwner, id competios.DraftID, now time.Time, newScope func(string) (competios.DraftScopedCommand, error), mutate func(*competios.Draft) (competios.DraftMutationOutcome, error)) (competios.DraftMutationOutcome, error) {
	if err := validDraftCall(principal, id, now); err != nil {
		return competios.DraftMutationOutcome{}, err
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.DraftMutationOutcome, err error) {
		draft, previous, _, err := loadOwnedDraft(ctx, tx, principal, id)
		if err != nil {
			return none, err
		}
		if ended, err := r.endDueDraft(ctx, tx, principal, draft, previous, now, end); ended {
			return none, err
		}
		scope, err := newScope(draft.GameID)
		if err != nil {
			return none, err
		}
		storedResult, recorded, err := findDraftMutation(ctx, tx, principal, draft, scope)
		if err != nil {
			return none, err
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return none, err
		}
		outcome, err := mutate(draft)
		if err != nil {
			return none, err
		}
		if outcome.Replayed {
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil {
				return none, err
			}
			return outcome, r.recordLegacyReplay(ctx, tx, principal, scope, recorded, end)
		}
		if storedResult != nil {
			return none, competios.ErrInvalidDraft
		}
		result, err := competios.NewDraftMutationResult(draft, scope.CommandID)
		if err != nil {
			return none, err
		}
		if err := r.writeDraftMutation(ctx, tx, principal, draft, previous, scope, result); err != nil {
			return none, err
		}
		if draft.State != competios.DraftStateActive && slot != nil && slot.DraftID == id {
			if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
				return none, err
			}
		}
		return outcome, r.finishDraftCommit()
	})
}

// findDraftMutation loads what is already known of a command on a draft. A
// scoped command that is absent from the draft's own history is corruption.
func findDraftMutation(ctx context.Context, getter recordGetter, owner competios.DraftOwner, draft *competios.Draft, scope competios.DraftScopedCommand) (stored *competios.DraftMutationResult, recorded bool, err error) {
	stored, _, err = loadDraftMutationResult(ctx, getter, owner, draft.ID, scope.CommandID)
	if err != nil {
		return nil, false, err
	}
	recorded, known, err := findDraftScopedCommand(ctx, getter, owner, scope)
	if err != nil {
		return nil, false, err
	}
	if _, exists := draft.CommandReceipts[scope.CommandID]; known && !exists {
		return nil, false, competios.ErrInvalidDraft
	}
	return stored, recorded, nil
}

// writeDraftMutation stores a changed draft with the durable result and the
// ledger entry of its command.
func (r *Repository) writeDraftMutation(ctx context.Context, tx dal.ReadwriteTransaction, owner competios.DraftOwner, draft *competios.Draft, previous persistedDraftRecord, scope competios.DraftScopedCommand, result competios.DraftMutationResult) error {
	namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
	if err != nil {
		return err
	}
	if err := writeDraft(ctx, tx, draft, previous, r.failDraft); err != nil {
		return err
	}
	if err := writeDraftMutationResult(ctx, tx, owner, draft.ID, result, r.failDraft); err != nil {
		return err
	}
	return writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft)
}

func (r *Repository) SubmitDraft(ctx context.Context, command competios.DraftSubmitCommand, now time.Time) (competios.DraftSubmissionOutcome, error) {
	owner := competios.AuthenticatedDraftOwner(command.Principal)
	if err := validDraftCall(owner, command.Target, now); err != nil {
		return competios.DraftSubmissionOutcome{}, err
	}
	return runDraftCommand(ctx, r, func(ctx context.Context, tx dal.ReadwriteTransaction, end *draftCommandEnd) (none competios.DraftSubmissionOutcome, err error) {
		draft, previous, _, err := loadOwnedDraft(ctx, tx, owner, command.Target)
		if err != nil {
			return none, err
		}
		if ended, err := r.endDueDraft(ctx, tx, owner, draft, previous, now, end); ended {
			return none, err
		}
		scope, err := competios.DraftSubmitScope(command, draft.GameID)
		if err != nil {
			return none, err
		}
		storedResult, recorded, err := findDraftMutation(ctx, tx, owner, draft, scope)
		if err != nil {
			return none, err
		}
		slot, err := loadDraftSlot(ctx, tx, owner, draft.GameID)
		if err != nil {
			return none, err
		}
		submission, err := draft.Submit(command, now)
		if err != nil {
			return none, err
		}
		existing, persistedCompetition, err := loadCompetition(ctx, tx, submission.Outcome.CompetitionID)
		if err != nil && !errors.Is(err, competios.ErrCompetitionNotFound) {
			return none, err
		}
		if existing != nil && !submission.Outcome.Replayed {
			return none, competios.ErrCompetitionAlreadyExists
		}
		if existing != nil || recorded {
			outcome, err := replaySubmission(draft, submission.Outcome, storedResult, existing, persistedCompetition)
			if err != nil {
				return none, err
			}
			return outcome, r.recordLegacyReplay(ctx, tx, owner, scope, recorded, end)
		}
		if storedResult != nil {
			return none, competios.ErrInvalidDraft
		}
		competition, result, err := newSubmission(draft, submission, command.CommandID, competios.NewDraftMutationResult)
		if err != nil {
			return none, err
		}
		// Competition manifest/chunks have no prior records; all records that may
		// be touched or deleted have been read before this point.
		if err := r.writeDraftMutation(ctx, tx, owner, draft, previous, scope, result); err != nil {
			return none, err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, r.failDraft); err != nil {
			return none, err
		}
		if slot != nil && slot.DraftID == draft.ID {
			if err := deleteDraftSlot(ctx, tx, owner, draft.GameID, r.failDraft); err != nil {
				return none, err
			}
		}
		return competios.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}, r.finishDraftCommit()
	})
}
