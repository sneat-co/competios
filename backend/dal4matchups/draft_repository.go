package dal4matchups

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/matchups/backend/matchups"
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
	draftPayloadEncoding                   = "json+gzip"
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

type persistedDraftPayload struct {
	SchemaVersion int    `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding      string `json:"encoding" firestore:"encoding"`
	ChunkCount    int    `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize   int    `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256 string `json:"payloadSHA256" firestore:"payloadSHA256"`
}

type persistedDraftChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

// Every hashed storage key repeats its natural-key fields. This makes a hash
// collision or a copied/corrupt document fail closed before it is acted on.
type persistedDraftRecord struct {
	persistedDraftPayload
	DraftID         matchups.DraftID        `json:"draftID" firestore:"draftID"`
	OwnerKind       matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	OwnerSubject    string                  `json:"ownerSubject" firestore:"ownerSubject"`
	OwnerSpaceID    matchups.SpaceID        `json:"ownerSpaceID" firestore:"ownerSpaceID"`
	OwnerContextRef string                  `json:"ownerContextRef,omitempty" firestore:"ownerContextRef,omitempty"`
	GameID          string                  `json:"gameID" firestore:"gameID"`
	OwnerPage       int                     `json:"ownerPage" firestore:"ownerPage"`
}

type persistedDraftSlot struct {
	OwnerKind  matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                  `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                  `json:"gameID" firestore:"gameID"`
	DraftID    matchups.DraftID        `json:"draftID" firestore:"draftID"`
}

type persistedDraftStartReceipt struct {
	persistedDraftPayload
	OwnerKind  matchups.DraftOwnerKind        `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                         `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID               `json:"spaceID" firestore:"spaceID"`
	ContextRef string                         `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                         `json:"gameID" firestore:"gameID"`
	CommandID  string                         `json:"commandID" firestore:"commandID"`
	Action     matchups.DraftCreationAction   `json:"action,omitempty" firestore:"action,omitempty"`
	Snapshot   *matchups.DraftOutcomeSnapshot `json:"snapshot,omitempty" firestore:"snapshot,omitempty"`
}

type persistedDraftPrimarySwitchReceipt struct {
	persistedDraftPayload
	OwnerKind  matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                  `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                  `json:"gameID" firestore:"gameID"`
	CommandID  string                  `json:"commandID" firestore:"commandID"`
}

type persistedDraftMutationResult struct {
	persistedDraftPayload
	OwnerKind  matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                  `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	DraftID    matchups.DraftID        `json:"draftID" firestore:"draftID"`
	CommandID  string                  `json:"commandID" firestore:"commandID"`
}

type persistedDraftScopedCommand struct {
	OwnerKind  matchups.DraftOwnerKind     `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                      `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID            `json:"spaceID" firestore:"spaceID"`
	ContextRef string                      `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID     string                      `json:"gameID" firestore:"gameID"`
	CommandID  string                      `json:"commandID" firestore:"commandID"`
	Command    matchups.DraftScopedCommand `json:"command" firestore:"command"`
}

// persistedDraftScopedCommandNamespace is the immutable migration manifest.
// Its complete pre-ledger ID set and exact legacy-command directory live in
// digest-bound child records so an existing owner can cross the former
// single-document boundary without making every later command scan history.
type persistedDraftScopedCommandNamespace struct {
	SchemaVersion              int                     `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind                  matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject                    string                  `json:"subject" firestore:"subject"`
	SpaceID                    matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef                 string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID                     string                  `json:"gameID" firestore:"gameID"`
	LegacyDigest               string                  `json:"legacyDigest" firestore:"legacyDigest"`
	LegacyDraftCount           int                     `json:"legacyDraftCount" firestore:"legacyDraftCount"`
	PageCount                  int                     `json:"pageCount" firestore:"pageCount"`
	LegacyCommandCount         int                     `json:"legacyCommandCount" firestore:"legacyCommandCount"`
	LegacyCommandBucketDigests []string                `json:"legacyCommandBucketDigests" firestore:"legacyCommandBucketDigests"`
	LegacyCommandIndexDigest   string                  `json:"legacyCommandIndexDigest" firestore:"legacyCommandIndexDigest"`
	OwnerRevision              int64                   `json:"ownerRevision" firestore:"ownerRevision"`
	OwnerDraftCount            int64                   `json:"ownerDraftCount" firestore:"ownerDraftCount"`
}

type persistedDraftScopedCommandNamespacePage struct {
	SchemaVersion   int                     `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind       matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject         string                  `json:"subject" firestore:"subject"`
	SpaceID         matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef      string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID          string                  `json:"gameID" firestore:"gameID"`
	NamespaceDigest string                  `json:"namespaceDigest" firestore:"namespaceDigest"`
	PageNumber      int                     `json:"pageNumber" firestore:"pageNumber"`
	LegacyDraftIDs  []matchups.DraftID      `json:"legacyDraftIDs" firestore:"legacyDraftIDs"`
}

type persistedDraftOwnerIndex struct {
	SchemaVersion int                     `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind     matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject       string                  `json:"subject" firestore:"subject"`
	SpaceID       matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef    string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	PageCount     int                     `json:"pageCount" firestore:"pageCount"`
	DraftCount    int64                   `json:"draftCount" firestore:"draftCount"`
	Revision      int64                   `json:"revision" firestore:"revision"`
}

type persistedDraftOwnerPage struct {
	persistedDraftPayload
	OwnerKind  matchups.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject    string                  `json:"subject" firestore:"subject"`
	SpaceID    matchups.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef string                  `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	PageNumber int                     `json:"pageNumber" firestore:"pageNumber"`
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
	Namespace                  matchups.DraftScopedCommandNamespace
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
	Principal matchups.DraftOwner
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

func normalizedPersistedDraftOwnerKind(principal matchups.DraftOwner) matchups.DraftOwnerKind {
	if principal.IsProvisional() {
		return matchups.DraftOwnerProvisional
	}
	return ""
}

func persistedDraftPrincipalMatches(
	ownerKind matchups.DraftOwnerKind,
	subject string,
	spaceID matchups.SpaceID,
	contextRef string,
	principal matchups.DraftOwner,
) bool {
	return ownerKind == normalizedPersistedDraftOwnerKind(principal) &&
		subject == principal.Subject && spaceID == principal.SpaceID &&
		contextRef == principal.ContextRef
}

func hashedDraftPrincipalStorageID(namespace string, principal matchups.DraftOwner, tail ...string) string {
	parts := []string{namespace}
	if principal.IsProvisional() {
		parts = append(parts, string(matchups.DraftOwnerProvisional))
	}
	parts = append(parts, principal.Subject, string(principal.SpaceID))
	if principal.IsProvisional() {
		parts = append(parts, principal.ContextRef)
	}
	parts = append(parts, tail...)
	return hashedDraftStorageID(parts...)
}

func draftKey(draftID matchups.DraftID) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftsCollection, hashedDraftStorageID("draft", string(draftID)))
}

func draftChildKey(draftID matchups.DraftID, collection string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftKey(draftID), collection, fmt.Sprintf("%06d", index))
}

func draftSlotKey(principal matchups.DraftOwner, gameID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftSlotsCollection,
		hashedDraftPrincipalStorageID("slot", principal, gameID))
}

func draftStartReceiptKey(principal matchups.DraftOwner, gameID, commandID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftStartReceiptsCollection,
		hashedDraftPrincipalStorageID("start-receipt", principal, gameID, commandID))
}

func draftStartReceiptChunkKey(principal matchups.DraftOwner, gameID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftStartReceiptKey(principal, gameID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftPrimarySwitchReceiptKey(principal matchups.DraftOwner, gameID, commandID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftPrimarySwitchReceiptsCollection,
		hashedDraftPrincipalStorageID("primary-switch-receipt", principal, gameID, commandID))
}

func draftPrimarySwitchReceiptChunkKey(principal matchups.DraftOwner, gameID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftPrimarySwitchReceiptKey(principal, gameID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftMutationResultKey(principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftMutationResultsCollection,
		hashedDraftPrincipalStorageID("mutation-result", principal, string(draftID), commandID))
}

func draftMutationResultChunkKey(principal matchups.DraftOwner, draftID matchups.DraftID, commandID string, index int) *record.Key {
	return record.NewKeyWithParentAndID(draftMutationResultKey(principal, draftID, commandID), chunksCollection, fmt.Sprintf("%06d", index))
}

func draftScopedCommandKey(principal matchups.DraftOwner, gameID, commandID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftScopedCommandsCollection,
		hashedDraftPrincipalStorageID("scoped-command", principal, gameID, commandID))
}

func draftScopedCommandNamespaceKey(principal matchups.DraftOwner, gameID string) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftScopedCommandNamespacesCollection,
		hashedDraftPrincipalStorageID("scoped-command-namespace", principal, gameID))
}

func draftScopedCommandNamespacePageKey(principal matchups.DraftOwner, gameID, digest string, pageNumber int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftScopedCommandNamespaceKey(principal, gameID),
		draftScopedCommandNamespacePages,
		fmt.Sprintf("%s-%06d", digest, pageNumber),
	)
}

func draftOwnerIndexKey(principal matchups.DraftOwner) *record.Key {
	parent := record.NewKeyWithID("ext", extensionID)
	return record.NewKeyWithParentAndID(parent, draftOwnersCollection,
		hashedDraftPrincipalStorageID("owner", principal))
}

func draftOwnerPageKey(principal matchups.DraftOwner, pageNumber int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerIndexKey(principal),
		draftOwnerPagesCollection,
		fmt.Sprintf("%06d", pageNumber),
	)
}

func draftOwnerPageChunkKey(principal matchups.DraftOwner, pageNumber, index int) *record.Key {
	return record.NewKeyWithParentAndID(
		draftOwnerPageKey(principal, pageNumber),
		chunksCollection,
		fmt.Sprintf("%06d", index),
	)
}

func newPersistedDraftEntry(id matchups.DraftID) persistedDraftRecordEntry {
	return record.NewDataWithID(string(id), draftKey(id), new(persistedDraftRecord))
}

func newPersistedDraftSlotEntry(principal matchups.DraftOwner, gameID string) persistedDraftSlotEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("slot", principal, gameID), draftSlotKey(principal, gameID), new(persistedDraftSlot))
}

func newPersistedDraftStartReceiptEntry(principal matchups.DraftOwner, gameID, commandID string) persistedDraftStartReceiptEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("start-receipt", principal, gameID, commandID), draftStartReceiptKey(principal, gameID, commandID), new(persistedDraftStartReceipt))
}

func newPersistedDraftPrimarySwitchReceiptEntry(principal matchups.DraftOwner, gameID, commandID string) persistedDraftPrimarySwitchReceiptEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("primary-switch-receipt", principal, gameID, commandID), draftPrimarySwitchReceiptKey(principal, gameID, commandID), new(persistedDraftPrimarySwitchReceipt))
}

func newPersistedDraftMutationResultEntry(principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) persistedDraftMutationResultEntry {
	return record.NewDataWithID(
		hashedDraftPrincipalStorageID("mutation-result", principal, string(draftID), commandID),
		draftMutationResultKey(principal, draftID, commandID),
		new(persistedDraftMutationResult),
	)
}

func newPersistedDraftScopedCommandEntry(principal matchups.DraftOwner, gameID, commandID string) persistedDraftScopedCommandEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("scoped-command", principal, gameID, commandID), draftScopedCommandKey(principal, gameID, commandID), new(persistedDraftScopedCommand))
}

func newPersistedDraftScopedCommandNamespaceEntry(principal matchups.DraftOwner, gameID string) persistedDraftScopedCommandNamespaceEntry {
	return record.NewDataWithID(
		hashedDraftPrincipalStorageID("scoped-command-namespace", principal, gameID),
		draftScopedCommandNamespaceKey(principal, gameID),
		new(persistedDraftScopedCommandNamespace),
	)
}

func newPersistedDraftScopedCommandNamespacePageEntry(principal matchups.DraftOwner, gameID, digest string, pageNumber int) persistedDraftScopedCommandNamespacePageEntry {
	return record.NewDataWithID(
		fmt.Sprintf("%s-%06d", digest, pageNumber),
		draftScopedCommandNamespacePageKey(principal, gameID, digest, pageNumber),
		new(persistedDraftScopedCommandNamespacePage),
	)
}

func newPersistedDraftOwnerIndexEntry(principal matchups.DraftOwner) persistedDraftOwnerIndexEntry {
	return record.NewDataWithID(hashedDraftPrincipalStorageID("owner", principal), draftOwnerIndexKey(principal), new(persistedDraftOwnerIndex))
}

func newPersistedDraftOwnerPageEntry(principal matchups.DraftOwner, pageNumber int) persistedDraftOwnerPageEntry {
	return record.NewDataWithID(
		fmt.Sprintf("%06d", pageNumber),
		draftOwnerPageKey(principal, pageNumber),
		new(persistedDraftOwnerPage),
	)
}

func encodeDraftPayload(value any, maxJSONBytes int) (persistedDraftPayload, [][]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return persistedDraftPayload{}, nil, err
	}
	if len(raw) == 0 || len(raw) > maxJSONBytes {
		return persistedDraftPayload{}, nil, matchups.ErrInvalidDraft
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		return persistedDraftPayload{}, nil, err
	}
	if err := writer.Close(); err != nil {
		return persistedDraftPayload{}, nil, err
	}
	payload := compressed.Bytes()
	count := (len(payload) + persistedDraftChunkSize - 1) / persistedDraftChunkSize
	if count < 1 || count > maxPersistedDraftChunks {
		return persistedDraftPayload{}, nil, matchups.ErrInvalidDraft
	}
	chunks := make([][]byte, count)
	for index := range chunks {
		start := index * persistedDraftChunkSize
		end := min(start+persistedDraftChunkSize, len(payload))
		chunks[index] = append([]byte(nil), payload[start:end]...)
	}
	sum := sha256.Sum256(payload)
	return persistedDraftPayload{SchemaVersion: draftPayloadSchemaVersion, Encoding: draftPayloadEncoding, ChunkCount: count, PayloadSize: len(payload), PayloadSHA256: hex.EncodeToString(sum[:])}, chunks, nil
}

func decodeDraftPayload(manifest persistedDraftPayload, chunks [][]byte, maxJSONBytes int, target any) error {
	if manifest.SchemaVersion != draftPayloadSchemaVersion || manifest.Encoding != draftPayloadEncoding ||
		manifest.ChunkCount < 1 || manifest.ChunkCount > maxPersistedDraftChunks ||
		manifest.ChunkCount != len(chunks) || manifest.PayloadSize < 1 ||
		manifest.PayloadSize > manifest.ChunkCount*persistedDraftChunkSize ||
		manifest.PayloadSize <= (manifest.ChunkCount-1)*persistedDraftChunkSize ||
		len(manifest.PayloadSHA256) != sha256.Size*2 {
		return matchups.ErrInvalidDraft
	}
	payload := make([]byte, 0, manifest.PayloadSize)
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > persistedDraftChunkSize || (index < len(chunks)-1 && len(chunk) != persistedDraftChunkSize) {
			return matchups.ErrInvalidDraft
		}
		payload = append(payload, chunk...)
	}
	if len(payload) != manifest.PayloadSize {
		return matchups.ErrInvalidDraft
	}
	sum := sha256.Sum256(payload)
	if hex.EncodeToString(sum[:]) != manifest.PayloadSHA256 {
		return matchups.ErrInvalidDraft
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return matchups.ErrInvalidDraft
	}
	raw, readErr := io.ReadAll(io.LimitReader(reader, int64(maxJSONBytes)+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || len(raw) == 0 || len(raw) > maxJSONBytes || json.Unmarshal(raw, target) != nil {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func getDraftChunks(ctx context.Context, getter competitionGetter, parent func(int) *record.Key, count int) ([][]byte, error) {
	if count < 1 || count > maxPersistedDraftChunks {
		return nil, matchups.ErrInvalidDraft
	}
	chunks := make([][]byte, count)
	for index := range chunks {
		entry := record.NewDataWithID(fmt.Sprintf("%06d", index), parent(index), new(persistedDraftChunk))
		if err := getter.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return nil, matchups.ErrInvalidDraft
			}
			return nil, err
		}
		chunks[index] = append([]byte(nil), entry.Data.Data...)
	}
	return chunks, nil
}

func loadDraft(ctx context.Context, getter competitionGetter, id matchups.DraftID) (*matchups.Draft, persistedDraftRecord, error) {
	if err := matchups.ValidateDraftID(id); err != nil {
		return nil, persistedDraftRecord{}, err
	}
	entry := newPersistedDraftEntry(id)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, persistedDraftRecord{}, matchups.ErrDraftNotFound
		}
		return nil, persistedDraftRecord{}, err
	}
	persisted := *entry.Data
	if persisted.DraftID != id || persisted.OwnerPage < 0 {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key { return draftChildKey(id, chunksCollection, index) }, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftRecord{}, err
	}
	var draft matchups.Draft
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, maxDraftJSONBytes, &draft); err != nil ||
		draft.Validate() != nil {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	effectiveOwner := draft.EffectivePrincipal()
	if draft.ID != id ||
		effectiveOwner.Subject != persisted.OwnerSubject ||
		effectiveOwner.SpaceID != persisted.OwnerSpaceID ||
		effectiveOwner.ContextRef != persisted.OwnerContextRef ||
		normalizedPersistedDraftOwnerKind(effectiveOwner) != persisted.OwnerKind ||
		draft.GameID != persisted.GameID {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	return &draft, persisted, nil
}

func loadDraftSlot(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, gameID string) (*persistedDraftSlot, error) {
	entry := newPersistedDraftSlotEntry(principal, gameID)
	if err := getter.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if !persistedDraftPrincipalMatches(entry.Data.OwnerKind, entry.Data.Subject, entry.Data.SpaceID, entry.Data.ContextRef, principal) ||
		entry.Data.GameID != gameID || matchups.ValidateDraftID(entry.Data.DraftID) != nil {
		return nil, matchups.ErrInvalidDraft
	}
	return entry.Data, nil
}

func loadDraftStartReceipt(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, gameID, commandID string) (*matchups.DraftCreationReceipt, persistedDraftStartReceipt, error) {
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
		return nil, persistedDraftStartReceipt{}, matchups.ErrInvalidDraft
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
		action = matchups.DraftCreationActionStartOrResume
	}
	var flat matchups.DraftStartReceipt
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &flat); err == nil {
		receipt := matchups.DraftCreationReceipt{
			Action:   action,
			Receipt:  flat,
			Snapshot: matchups.CloneDraftOutcomeSnapshot(persisted.Snapshot),
		}
		if matchups.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) == nil {
			return &receipt, persisted, nil
		}
	}
	var receipt matchups.DraftCreationReceipt
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &receipt); err != nil ||
		matchups.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) != nil ||
		persisted.Action != "" && persisted.Action != receipt.Action ||
		persisted.Snapshot != nil && !reflect.DeepEqual(persisted.Snapshot, receipt.Snapshot) {
		return nil, persistedDraftStartReceipt{}, matchups.ErrInvalidDraft
	}
	return &receipt, persisted, nil
}

func loadDraftMutationResult(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, draftID matchups.DraftID, commandID string) (*matchups.DraftMutationResult, persistedDraftMutationResult, error) {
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
		return nil, persistedDraftMutationResult{}, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftMutationResultChunkKey(principal, draftID, commandID, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftMutationResult{}, err
	}
	var result matchups.DraftMutationResult
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &result); err != nil {
		return nil, persistedDraftMutationResult{}, matchups.ErrInvalidDraft
	}
	return &result, persisted, nil
}

// validateStoredDraftMutationResult keeps the public retry path fail-closed
// when an additive projection was persisted. Nil is the valid legacy case:
// the pure reader reconstructs it from aggregate history without backfilling.
func validateStoredDraftMutationResult(draft *matchups.Draft, result *matchups.DraftMutationResult) error {
	if result != nil && matchups.ValidateDraftMutationResult(draft, *result) != nil {
		return matchups.ErrInvalidDraft
	}
	return nil
}

func loadDraftPrimarySwitchReceipt(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, gameID, commandID string) (*matchups.DraftPrimarySwitchReceipt, persistedDraftPrimarySwitchReceipt, error) {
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
		return nil, persistedDraftPrimarySwitchReceipt{}, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftPrimarySwitchReceiptChunkKey(principal, gameID, commandID, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, err
	}
	var receipt matchups.DraftPrimarySwitchReceipt
	authenticated, authErr := principal.AuthenticatedPrincipal()
	if authErr != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, matchups.ErrInvalidDraft
	}
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &receipt); err != nil ||
		matchups.ValidateStoredDraftPrimarySwitchReceipt(authenticated, receipt) != nil {
		return nil, persistedDraftPrimarySwitchReceipt{}, matchups.ErrInvalidDraft
	}
	return &receipt, persisted, nil
}

func loadDraftScopedCommand(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, gameID, commandID string) (*matchups.DraftScopedCommand, error) {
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
		return nil, matchups.ErrInvalidDraft
	}
	command := persisted.Command
	return &command, nil
}

func loadDraftScopedCommandNamespace(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftOwner,
	gameID string,
) (*matchups.DraftScopedCommandNamespace, error) {
	persisted, err := loadDraftScopedCommandNamespaceManifest(ctx, getter, principal, gameID)
	if err != nil || persisted == nil {
		return nil, err
	}
	legacyDraftIDs := make([]matchups.DraftID, 0, persisted.LegacyDraftCount)
	for pageNumber := 0; pageNumber < persisted.PageCount; pageNumber++ {
		pageEntry := newPersistedDraftScopedCommandNamespacePageEntry(principal, gameID, persisted.LegacyDigest, pageNumber)
		if err := getter.Get(ctx, pageEntry.Record); err != nil {
			if record.IsNotFound(err) {
				return nil, matchups.ErrInvalidDraft
			}
			return nil, err
		}
		page := pageEntry.Data
		expectedCount := draftScopedCommandNamespacePageEntryCount(persisted.LegacyDraftCount, pageNumber)
		if page.SchemaVersion != persisted.SchemaVersion ||
			!persistedDraftPrincipalMatches(page.OwnerKind, page.Subject, page.SpaceID, page.ContextRef, principal) ||
			page.GameID != gameID || page.NamespaceDigest != persisted.LegacyDigest ||
			page.PageNumber != pageNumber || len(page.LegacyDraftIDs) != expectedCount {
			return nil, matchups.ErrInvalidDraft
		}
		legacyDraftIDs = append(legacyDraftIDs, page.LegacyDraftIDs...)
	}
	namespace := matchups.DraftScopedCommandNamespace{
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
		return nil, matchups.ErrInvalidDraft
	}
	return &namespace, nil
}

func loadDraftScopedCommandNamespaceManifest(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftOwner,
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
	if persisted.SchemaVersion != matchups.DraftScopedCommandNamespaceSchemaVersion ||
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
		return nil, matchups.ErrInvalidDraft
	}
	return &persisted, nil
}

func draftScopedCommandNamespaceDigest(ids []matchups.DraftID) string {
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
	return 1 + (legacyDraftCount-1)/matchups.DraftScopedCommandNamespacePageSize
}

func draftScopedCommandNamespacePageEntryCount(legacyDraftCount, pageNumber int) int {
	pageCount := draftScopedCommandNamespacePageCount(legacyDraftCount)
	if pageNumber < 0 || pageNumber >= pageCount {
		return 0
	}
	if pageNumber < pageCount-1 {
		return matchups.DraftScopedCommandNamespacePageSize
	}
	return legacyDraftCount - pageNumber*matchups.DraftScopedCommandNamespacePageSize
}

// hasDraftScopedCommand distinguishes the authoritative new ledger from a
// matching legacy receipt found by checkDraftScopedCommand. Only the latter
// needs the one-time lazy ledger reservation on replay.
func hasDraftScopedCommand(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, scope matchups.DraftScopedCommand) (bool, error) {
	if scope.Validate() != nil {
		return false, matchups.ErrInvalidDraft
	}
	command, err := loadDraftScopedCommand(ctx, getter, principal, scope.GameID, scope.CommandID)
	return command != nil, err
}

// checkDraftScopedCommand is the common principal/Space/game command
// namespace. Direct-ledger replays are self-contained. A command not present
// there uses a digest-verified historical snapshot prepared outside the user
// transaction. Once active, its exact bucket directory loads at most one
// bounded legacy-command page, keeping the authoritative transaction size
// independent of owner history.
func checkDraftScopedCommand(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, scope matchups.DraftScopedCommand) (bool, error) {
	if scope.Validate() != nil {
		return false, matchups.ErrInvalidDraft
	}
	existing, err := loadDraftScopedCommand(ctx, getter, principal, scope.GameID, scope.CommandID)
	if err != nil {
		return false, err
	}
	if existing != nil {
		if !existing.Matches(scope) {
			return true, matchups.ErrCommandConflict
		}
		return true, nil
	}
	matched := false
	if receipt, _, err := loadDraftStartReceipt(ctx, getter, principal, scope.GameID, scope.CommandID); err != nil {
		return false, err
	} else if receipt != nil {
		legacy, err := matchups.DraftScopeFromCreationReceipt(scope.GameID, *receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, matchups.ErrCommandConflict
		}
		matched = true
	}
	if receipt, _, err := loadDraftPrimarySwitchReceipt(ctx, getter, principal, scope.GameID, scope.CommandID); err != nil {
		return false, err
	} else if receipt != nil {
		legacy, err := matchups.DraftScopeFromPrimarySwitchReceipt(scope.GameID, *receipt)
		if err != nil || !legacy.Matches(scope) {
			return false, matchups.ErrCommandConflict
		}
		matched = true
	}
	snapshot := draftScopedCommandNamespaceSnapshotFromContext(ctx, principal, scope.GameID)
	if snapshot == nil {
		return false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
	}
	manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, getter, principal, scope.GameID)
	if err != nil {
		return false, err
	}
	if manifest == nil {
		if snapshot.Active {
			return false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
		}
		if err := validateDraftScopedCommandNamespaceOwnerSnapshot(ctx, getter, snapshot); err != nil {
			return false, err
		}
	} else if !draftScopedCommandNamespaceManifestMatchesSnapshot(manifest, snapshot) {
		if !snapshot.Active {
			// Another command sealed the namespace after this unsealed
			// preflight. Refresh from the immutable active manifest instead of
			// treating a legitimate concurrent winner as corruption.
			return false, &draftScopedCommandNamespacePreflightRequired{Principal: principal, GameID: scope.GameID}
		}
		return false, matchups.ErrInvalidDraft
	}
	if snapshot.Active {
		legacy, err := loadDraftScopedCommandLegacySummary(ctx, getter, principal, manifest, scope.CommandID)
		if err != nil {
			return false, err
		}
		if legacy != nil {
			if legacy.Conflicting || !legacy.Scope.Matches(scope) {
				return false, matchups.ErrCommandConflict
			}
			matched = true
		}
	} else if legacy, exists := snapshot.LegacyCommands[scope.CommandID]; exists {
		if legacy.Conflicting || !legacy.Scope.Matches(scope) {
			return false, matchups.ErrCommandConflict
		}
		matched = true
	}
	return matched, nil
}

// prepareDraftScopedCommandNamespace returns only an already staged immutable
// snapshot. Its pages were written independently before this transaction; the
// successful command atomically activates just the constant-size manifest.
func prepareDraftScopedCommandNamespace(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftOwner,
	gameID string,
) (*matchups.DraftScopedCommandNamespace, error) {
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
	namespace := matchups.CloneDraftScopedCommandNamespace(snapshot.Namespace)
	return &namespace, nil
}

func draftScopedCommandNamespaceSnapshotFromContext(
	ctx context.Context,
	principal matchups.DraftOwner,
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
	getter competitionGetter,
	snapshot *draftScopedCommandNamespaceSnapshot,
) error {
	index, found, err := loadDraftOwnerIndex(ctx, getter, matchups.DraftOwner{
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
			Principal: matchups.DraftOwner{Kind: snapshot.Namespace.OwnerKind, Subject: snapshot.Namespace.Subject, SpaceID: snapshot.Namespace.SpaceID, ContextRef: snapshot.Namespace.ContextRef},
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
	principal matchups.DraftOwner,
	gameID string,
) (
	persistedDraftOwnerIndex,
	bool,
	[]matchups.DraftID,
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
	if index.DraftCount > matchups.MaxSynchronousLegacyScopedCommandDrafts {
		return persistedDraftOwnerIndex{}, false, nil, nil, matchups.ErrDraftMigrationRequired
	}
	legacyDraftIDs := make([]matchups.DraftID, 0, min(int(index.DraftCount), maxPersistedDraftsPerOwner))
	legacyCommands := make(map[string]draftScopedCommandLegacySummary)
	for pageNumber := 0; pageNumber < index.PageCount; pageNumber++ {
		var pageDrafts []*matchups.Draft
		err := r.DB.RunReadonlyTransaction(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
			ids, _, found, loadErr := loadDraftOwnerPage(txCtx, tx, principal, pageNumber)
			if loadErr != nil {
				return loadErr
			}
			if !found || len(ids) != ownerPageExpectedCount(index, pageNumber) {
				return matchups.ErrInvalidDraft
			}
			pageDrafts = make([]*matchups.Draft, 0, len(ids))
			for _, id := range ids {
				draft, persisted, loadErr := loadDraft(txCtx, tx, id)
				if loadErr != nil {
					return loadErr
				}
				if !ownsDraft(principal, draft) || persisted.OwnerPage != pageNumber {
					return matchups.ErrInvalidDraft
				}
				pageDrafts = append(pageDrafts, draft)
			}
			return nil
		}, dal.TxWithIsolationLevel(dal.TxSerializable))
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

func loadDraftOwnerIndex(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner) (persistedDraftOwnerIndex, bool, error) {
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
		return persistedDraftOwnerIndex{}, false, matchups.ErrInvalidDraft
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
	getter competitionGetter,
	principal matchups.DraftOwner,
	pageNumber int,
) ([]matchups.DraftID, persistedDraftOwnerPage, bool, error) {
	if pageNumber < 0 {
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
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
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
	}
	chunks, err := getDraftChunks(ctx, getter, func(index int) *record.Key {
		return draftOwnerPageChunkKey(principal, pageNumber, index)
	}, persisted.ChunkCount)
	if err != nil {
		return nil, persistedDraftOwnerPage{}, false, err
	}
	var ids []matchups.DraftID
	if err := decodeDraftPayload(persisted.persistedDraftPayload, chunks, 64*1024, &ids); err != nil ||
		len(ids) < 1 ||
		len(ids) > maxDraftsPerOwnerPage {
		return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
	}
	seen := make(map[matchups.DraftID]struct{}, len(ids))
	for _, id := range ids {
		if matchups.ValidateDraftID(id) != nil {
			return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
		}
		if _, exists := seen[id]; exists {
			return nil, persistedDraftOwnerPage{}, false, matchups.ErrInvalidDraft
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
		err := r.DB.RunReadwriteTransaction(
			ctx,
			func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				if namespaceSnapshot != nil {
					txCtx = context.WithValue(txCtx, draftScopedCommandNamespaceSnapshotContextKey{}, namespaceSnapshot)
				}
				return worker(txCtx, tx)
			},
			dal.TxWithIsolationLevel(dal.TxSerializable),
			dal.TxWithAttempts(draftAdapterTransactionAttempts),
		)
		var preflight *draftScopedCommandNamespacePreflightRequired
		if errors.As(err, &preflight) {
			namespacePreflights++
			if namespacePreflights > maxDraftTransactionBatches {
				return matchups.ErrInvalidDraft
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
	principal matchups.DraftOwner,
	gameID string,
) (*draftScopedCommandNamespaceSnapshot, error) {
	if r == nil || r.DB == nil || matchups.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" {
		return nil, matchups.ErrInvalidDraft
	}
	manifest, err := loadDraftScopedCommandNamespaceManifest(ctx, r.DB, principal, gameID)
	if err != nil {
		return nil, err
	}
	if manifest != nil {
		return &draftScopedCommandNamespaceSnapshot{
			Namespace: matchups.DraftScopedCommandNamespace{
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
	namespace, err := matchups.NewDraftScopedCommandNamespaceForOwner(principal, gameID, ids)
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
	draft *matchups.Draft,
	commands map[string]draftScopedCommandLegacySummary,
) error {
	if draft == nil || draft.GameID != gameID || draft.Validate() != nil || commands == nil {
		return matchups.ErrInvalidDraft
	}
	for commandID, receipt := range draft.CommandReceipts {
		if receipt.Action == "draft.relinquish-primary" {
			continue
		}
		scope, err := matchups.DraftScopeFromAggregateReceipt(gameID, receipt)
		if err != nil || scope.CommandID != commandID {
			return matchups.ErrInvalidDraft
		}
		if existing, found := commands[commandID]; found {
			if !existing.Scope.Matches(scope) {
				existing.Conflicting = true
				commands[commandID] = existing
			}
			continue
		}
		if len(commands) >= maxPersistedLegacyScopedCommands {
			return matchups.ErrInvalidDraft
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
		return matchups.ErrInvalidDraft
	}
	principal := matchups.DraftOwner{Kind: snapshot.Namespace.OwnerKind, Subject: snapshot.Namespace.Subject, SpaceID: snapshot.Namespace.SpaceID, ContextRef: snapshot.Namespace.ContextRef}
	pageCount := draftScopedCommandNamespacePageCount(len(snapshot.Namespace.LegacyDraftIDs))
	for pageNumber := 0; pageNumber < pageCount; pageNumber++ {
		start := pageNumber * matchups.DraftScopedCommandNamespacePageSize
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
			LegacyDraftIDs:  append(make([]matchups.DraftID, 0, end-start), snapshot.Namespace.LegacyDraftIDs[start:end]...),
		}
		err := r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			entry := newPersistedDraftScopedCommandNamespacePageEntry(principal, snapshot.Namespace.GameID, snapshot.Digest, pageNumber)
			if err := tx.Get(txCtx, entry.Record); err == nil {
				if !reflect.DeepEqual(*entry.Data, expected) {
					return matchups.ErrInvalidDraft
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
		}, dal.TxWithIsolationLevel(dal.TxSerializable), dal.TxWithAttempts(draftAdapterTransactionAttempts))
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

func writeDraft(ctx context.Context, tx dal.ReadwriteTransaction, draft *matchups.Draft, previous persistedDraftRecord, hasPrevious bool, hook func(string) error) error {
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
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftChildKey(draft.ID, chunksCollection, index), &persistedDraftChunk{Data: data})
		if err := hook(draftChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	if hasPrevious {
		for index := len(chunks); index < previous.ChunkCount; index++ {
			if err := hook(draftChunkDeletePoint(index)); err != nil {
				return err
			}
			if err := tx.Delete(ctx, draftChildKey(draft.ID, chunksCollection, index)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftOwner, gameID string, id matchups.DraftID, hook func(string) error) error {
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

func deleteDraftSlot(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftOwner, gameID string, hook func(string) error) error {
	if err := hook(draftSlotDeletePoint()); err != nil {
		return err
	}
	return tx.Delete(ctx, draftSlotKey(principal, gameID))
}

func writeDraftStartReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftOwner, gameID string, receipt matchups.DraftCreationReceipt, hook func(string) error) error {
	if matchups.ValidateStoredDraftCreationReceiptForOwner(principal, gameID, receipt) != nil {
		return matchups.ErrInvalidDraft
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
	entry.Data.Snapshot = matchups.CloneDraftOutcomeSnapshot(receipt.Snapshot)
	if err := tx.Set(ctx, entry.Record); err != nil {
		return err
	}
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftStartReceiptChunkKey(principal, gameID, receipt.Receipt.CommandID, index), &persistedDraftChunk{Data: data})
		if err := hook(draftReceiptChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftMutationResult(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftOwner, draftID matchups.DraftID, result matchups.DraftMutationResult, hook func(string) error) error {
	if result.CommandID == "" || result.Outcome.DraftID != draftID {
		return matchups.ErrInvalidDraft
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
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftMutationResultChunkKey(principal, draftID, result.CommandID, index), &persistedDraftChunk{Data: data})
		if err := hook(draftMutationResultChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftPrimarySwitchReceipt(ctx context.Context, tx dal.ReadwriteTransaction, principal matchups.DraftOwner, gameID string, receipt matchups.DraftPrimarySwitchReceipt, hook func(string) error) error {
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
	for index, data := range chunks {
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), draftPrimarySwitchReceiptChunkKey(principal, gameID, receipt.CommandID, index), &persistedDraftChunk{Data: data})
		if err := hook(draftPrimarySwitchReceiptChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftScopedCommandNamespace(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	namespace *matchups.DraftScopedCommandNamespace,
	hook func(string) error,
) error {
	if namespace == nil || namespace.Validate() != nil ||
		len(namespace.LegacyDraftIDs) > maxPersistedDraftsPerOwner {
		return matchups.ErrInvalidDraft
	}
	principal := matchups.DraftOwner{Kind: namespace.OwnerKind, Subject: namespace.Subject, SpaceID: namespace.SpaceID, ContextRef: namespace.ContextRef}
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
		return matchups.ErrInvalidDraft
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
	principal matchups.DraftOwner,
	scope matchups.DraftScopedCommand,
	hook func(string) error,
) error {
	return writeDraftScopedCommandWithNamespace(ctx, tx, principal, scope, nil, hook)
}

func writeDraftScopedCommandWithNamespace(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal matchups.DraftOwner,
	scope matchups.DraftScopedCommand,
	namespace *matchups.DraftScopedCommandNamespace,
	hook func(string) error,
) error {
	if scope.Validate() != nil {
		return matchups.ErrInvalidDraft
	}
	if namespace != nil {
		if !namespace.MatchesOwner(principal, scope.GameID) {
			return matchups.ErrInvalidDraft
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

func writeSubmittedCompetition(ctx context.Context, tx dal.ReadwriteTransaction, draftID matchups.DraftID, competition *matchups.Competition, hook func(string) error) error {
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
	for index, data := range chunks {
		chunk := newPersistedCompetitionChunkEntry(competition.ID, index)
		chunk.Data.Data = data
		if err := hook(submittedCompetitionChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	return nil
}

func writeDraftOwnerPage(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal matchups.DraftOwner,
	pageNumber int,
	ids []matchups.DraftID,
	previous persistedDraftOwnerPage,
	hasPrevious bool,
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
	for index, data := range chunks {
		chunk := record.NewDataWithID(
			fmt.Sprintf("%06d", index),
			draftOwnerPageChunkKey(principal, pageNumber, index),
			&persistedDraftChunk{Data: data},
		)
		if err := hook(draftOwnerPageChunkSetPoint(index)); err != nil {
			return err
		}
		if err := tx.Set(ctx, chunk.Record); err != nil {
			return err
		}
	}
	// Owner pages have a single reachable physical chunk. A valid page holds at
	// most maxDraftsPerOwnerPage safe draft IDs, while its encoded JSON is capped
	// at 64 KiB and a persistence chunk is 192 KiB. Consequently a valid prior
	// page cannot have a stale chunk to delete; advertising such a hook would
	// claim an impossible public aggregate boundary.
	_ = previous
	_ = hasPrevious
	return nil
}

func writeDraftOwnerIndex(
	ctx context.Context,
	tx dal.ReadwriteTransaction,
	principal matchups.DraftOwner,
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

func validDraftCall(principal matchups.DraftOwner, id matchups.DraftID, now time.Time) error {
	if now.IsZero() || matchups.ValidateDraftOwner(principal) != nil || matchups.ValidateDraftID(id) != nil {
		return matchups.ErrInvalidDraftCommand
	}
	return nil
}

func ownsDraft(principal matchups.DraftOwner, draft *matchups.Draft) bool {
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

func draftIDInPage(ids []matchups.DraftID, id matchups.DraftID) bool {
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
func validateDraftOwnerMembership(ctx context.Context, getter competitionGetter, principal matchups.DraftOwner, index persistedDraftOwnerIndex, hasIndex bool, draft *matchups.Draft, persisted persistedDraftRecord) error {
	if !hasIndex || draft == nil || persisted.OwnerPage < 0 || persisted.OwnerPage >= index.PageCount {
		return matchups.ErrInvalidDraft
	}
	ids, _, found, err := loadDraftOwnerPage(ctx, getter, principal, persisted.OwnerPage)
	if err != nil {
		return err
	}
	if !found || len(ids) != ownerPageExpectedCount(index, persisted.OwnerPage) || !draftIDInPage(ids, draft.ID) {
		return matchups.ErrInvalidDraft
	}
	return nil
}

// loadAndValidateDraftOwnerMembership reads all owner authority records before
// a caller can begin writing. Firestore transactions therefore retain their
// required read-before-write ordering even on expiry and replay paths.
func loadAndValidateDraftOwnerMembership(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftOwner,
	draft *matchups.Draft,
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
func loadCurrentPrimaryDraft(
	ctx context.Context,
	getter competitionGetter,
	principal matchups.DraftOwner,
	gameID string,
	slot *persistedDraftSlot,
	ownerIndex persistedDraftOwnerIndex,
	hasOwnerIndex bool,
) (*matchups.Draft, persistedDraftRecord, error) {
	if slot == nil {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	draft, persisted, err := loadDraft(ctx, getter, slot.DraftID)
	if errors.Is(err, matchups.ErrDraftNotFound) {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	if err != nil {
		return nil, persistedDraftRecord{}, err
	}
	if !ownsDraft(principal, draft) || draft.GameID != gameID || draft.State != matchups.DraftStateActive {
		return nil, persistedDraftRecord{}, matchups.ErrInvalidDraft
	}
	if err := validateDraftOwnerMembership(ctx, getter, principal, ownerIndex, hasOwnerIndex, draft, persisted); err != nil {
		return nil, persistedDraftRecord{}, err
	}
	return draft, persisted, nil
}

func canonicalStartCommand(command matchups.DraftOwnerStartOrResumeDraftCommand, draft *matchups.Draft) matchups.DraftOwnerStartOrResumeDraftCommand {
	command.RulesetVersion = draft.RulesetVersion
	return command
}

func (r *Repository) StartOrResumeDraft(ctx context.Context, command matchups.StartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	return r.startOrResumeDraftForOwner(ctx, matchups.DraftOwnerStartOrResumeDraftCommand{
		CommandID: command.CommandID, Principal: matchups.AuthenticatedDraftOwner(command.Principal),
		GameID: command.GameID, RulesetVersion: command.RulesetVersion, DraftID: command.DraftID,
	}, now)
}

func (r *Repository) StartOrResumeProvisionalDraft(ctx context.Context, command matchups.ProvisionalStartOrResumeDraftCommand, now time.Time) (matchups.StartOrResumeDraftOutcome, error) {
	if matchups.ValidateProvisionalStartOrResumeDraftCommand(command) != nil {
		return matchups.StartOrResumeDraftOutcome{}, matchups.ErrInvalidDraftCommand
	}
	return r.startOrResumeDraftForOwner(ctx, command, now)
}

func (r *Repository) startOrResumeDraftForOwner(ctx context.Context, command matchups.DraftOwnerStartOrResumeDraftCommand, now time.Time) (outcome matchups.StartOrResumeDraftOutcome, err error) {
	if now.IsZero() || matchups.ValidateDraftOwnerStartOrResumeDraftCommand(command) != nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	release, err := r.acquireDraftStart(ctx, command.Principal, command.GameID)
	if err != nil {
		return outcome, err
	}
	defer release()
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.StartOrResumeDraftOutcome{}
		postCommitErr = nil
		skipPostCommitResponse = false
		receipt, _, err := loadDraftStartReceipt(ctx, tx, command.Principal, command.GameID, command.CommandID)
		if err != nil {
			return err
		}
		if receipt != nil {
			draft, previous, err := loadDraft(ctx, tx, receipt.Receipt.Outcome.DraftID)
			if err != nil || !ownsDraft(command.Principal, draft) || draft.GameID != command.GameID {
				return matchups.ErrCommandConflict
			}
			if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, command.Principal, draft, previous); err != nil {
				return err
			}
			canonicalCommand := canonicalStartCommand(command, draft)
			if receipt.Action != matchups.DraftCreationActionStartOrResume || matchups.ValidateDraftOwnerStartReceipt(canonicalCommand, receipt.Receipt) != nil {
				return matchups.ErrCommandConflict
			}
			if err := matchups.ValidateDraftCreationReceiptAgainstDraftForOwner(command.Principal, command.GameID, *receipt, draft); err != nil {
				return err
			}
			scope, err := matchups.DraftOwnerStartOrResumeScope(canonicalCommand)
			if err != nil {
				return err
			}
			scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, command.Principal, scope)
			if err != nil {
				return err
			}
			if _, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
				return err
			}
			if draft.ExpireIfDue(now) {
				slot, slotErr := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
				if slotErr != nil {
					return slotErr
				}
				if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
					return err
				}
				if slot != nil && slot.DraftID == draft.ID {
					if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, r.failDraft); err != nil {
						return err
					}
				}
				postCommitErr = matchups.ErrDraftExpired
				return r.finishDraftCommit()
			}
			if draft.State == matchups.DraftStateExpired {
				postCommitErr = matchups.ErrDraftExpired
				return nil
			}
			outcome = receipt.Receipt.Outcome
			outcome.Replayed = true
			if scopedLedgerExists {
				// An exact ledger-backed replay is a read-only historical result.
				skipPostCommitResponse = true
				return nil
			}
			namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Principal, scope.GameID)
			if err != nil {
				return err
			}
			if err := writeDraftScopedCommandWithNamespace(ctx, tx, command.Principal, scope, namespace, r.failDraft); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}

		slot, err := loadDraftSlot(ctx, tx, command.Principal, command.GameID)
		if err != nil {
			return err
		}
		var current *matchups.Draft
		var currentPersisted persistedDraftRecord
		if slot != nil {
			current, currentPersisted, err = loadDraft(ctx, tx, slot.DraftID)
			if err != nil {
				return err
			}
			if !ownsDraft(command.Principal, current) || current.GameID != command.GameID {
				return matchups.ErrInvalidDraft
			}
		}
		candidate, _, candidateErr := loadDraft(ctx, tx, command.DraftID)
		if candidateErr != nil && candidateErr != matchups.ErrDraftNotFound {
			return candidateErr
		}
		ownerIndex, hasOwner, err := loadDraftOwnerIndex(ctx, tx, command.Principal)
		if err != nil {
			return err
		}
		if current != nil {
			if err := validateDraftOwnerMembership(ctx, tx, command.Principal, ownerIndex, hasOwner, current, currentPersisted); err != nil {
				return err
			}
		}
		if candidate != nil && (current == nil || candidate.ID != current.ID) {
			return matchups.ErrInvalidDraft
		}

		if current != nil && !current.ExpireIfDue(now) && current.State == matchups.DraftStateActive {
			outcome = draftStartOutcome(current)
			canonicalCommand := canonicalStartCommand(command, current)
			scope, err := matchups.DraftOwnerStartOrResumeScope(canonicalCommand)
			if err != nil {
				return err
			}
			if scopeKnown, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
				return err
			} else if scopeKnown {
				// The ledger is only an index over the durable start receipt. Never
				// create a new receipt if that source of truth is missing.
				return matchups.ErrInvalidDraft
			}
			namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Principal, scope.GameID)
			if err != nil {
				return err
			}
			if err := r.persistStart(ctx, tx, canonicalCommand, current, scope, namespace, now); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}
		if hasOwner && ownerIndex.DraftCount >= maxPersistedDraftsPerOwner {
			return matchups.ErrInvalidDraft
		}
		pageNumber := 0
		var pageIDs []matchups.DraftID
		var ownerPage persistedDraftOwnerPage
		var hasOwnerPage bool
		if hasOwner {
			pageNumber = ownerIndex.PageCount - 1
			pageIDs, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if !hasOwnerPage || len(pageIDs) != ownerPageExpectedCount(ownerIndex, pageNumber) {
				return matchups.ErrInvalidDraft
			}
			if len(pageIDs) == maxDraftsPerOwnerPage {
				pageNumber++
				_, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(
					ctx,
					tx,
					command.Principal,
					pageNumber,
				)
				if err != nil {
					return err
				}
				if hasOwnerPage {
					return matchups.ErrInvalidDraft
				}
				pageIDs = nil
			}
		} else {
			pageIDs, ownerPage, hasOwnerPage, err = loadDraftOwnerPage(ctx, tx, command.Principal, pageNumber)
			if err != nil {
				return err
			}
			if hasOwnerPage {
				return matchups.ErrInvalidDraft
			}
		}
		created, err := matchups.NewDraftForOwner(
			command.DraftID,
			command.Principal,
			command.GameID,
			command.RulesetVersion,
			now.UTC(),
		)
		if err != nil {
			return err
		}
		scope, err := matchups.DraftOwnerStartOrResumeScope(command)
		if err != nil {
			return err
		}
		if scopeKnown, err := checkDraftScopedCommand(ctx, tx, command.Principal, scope); err != nil {
			return err
		} else if scopeKnown {
			return matchups.ErrInvalidDraft
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, command.Principal, scope.GameID)
		if err != nil {
			return err
		}
		// All required records (including any stale slot/draft and owner index)
		// have been read before the first write below.
		if current != nil {
			if err := writeDraft(ctx, tx, current, currentPersisted, true, r.failDraft); err != nil {
				return err
			}
			if err := deleteDraftSlot(ctx, tx, command.Principal, command.GameID, r.failDraft); err != nil {
				return err
			}
		}
		if err := writeDraft(ctx, tx, created, persistedDraftRecord{OwnerPage: pageNumber}, false, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftSlot(ctx, tx, command.Principal, command.GameID, created.ID, r.failDraft); err != nil {
			return err
		}
		pageIDs = append(pageIDs, created.ID)
		if err := writeDraftOwnerPage(ctx, tx, command.Principal, pageNumber, pageIDs, ownerPage, hasOwnerPage, r.failDraft); err != nil {
			return err
		}
		if !hasOwner {
			ownerIndex = persistedDraftOwnerIndex{
				SchemaVersion: draftOwnerSchemaVersion,
				OwnerKind:     normalizedPersistedDraftOwnerKind(command.Principal),
				Subject:       command.Principal.Subject,
				SpaceID:       command.Principal.SpaceID,
				ContextRef:    command.Principal.ContextRef,
				PageCount:     1,
				DraftCount:    1,
				Revision:      1,
			}
		} else {
			if pageNumber == ownerIndex.PageCount {
				ownerIndex.PageCount++
			}
			ownerIndex.DraftCount++
			ownerIndex.Revision++
		}
		if err := writeDraftOwnerIndex(ctx, tx, command.Principal, ownerIndex, r.failDraft); err != nil {
			return err
		}
		outcome = draftStartOutcome(created)
		if err := r.persistStart(ctx, tx, canonicalStartCommand(command, created), created, scope, namespace, now); err != nil {
			return err
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.StartOrResumeDraftOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return matchups.StartOrResumeDraftOutcome{}, err
		}
	}
	return matchups.CloneStartOrResumeDraftOutcome(outcome), nil
}

// persistStart is only called after its target has been read/created and all
// other transaction records have been read. It never calls external code.
func (r *Repository) persistStart(ctx context.Context, tx dal.ReadwriteTransaction, command matchups.DraftOwnerStartOrResumeDraftCommand, draft *matchups.Draft, scope matchups.DraftScopedCommand, namespace *matchups.DraftScopedCommandNamespace, now time.Time) error {
	receipt, err := matchups.NewDraftOwnerCreationReceipt(command, draft, now)
	if err != nil {
		return err
	}
	if err := writeDraftStartReceipt(ctx, tx, command.Principal, command.GameID, receipt, r.failDraft); err != nil {
		return err
	}
	return writeDraftScopedCommandWithNamespace(ctx, tx, command.Principal, scope, namespace, r.failDraft)
}

func draftStartOutcome(draft *matchups.Draft) matchups.StartOrResumeDraftOutcome {
	return matchups.DraftStartOutcomeFor(draft)
}

func (r *Repository) GetDraft(ctx context.Context, principal matchups.DraftPrincipal, id matchups.DraftID, now time.Time) (*matchups.Draft, error) {
	return r.getDraftForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), id, now)
}

func (r *Repository) GetProvisionalDraft(ctx context.Context, principal matchups.DraftOwner, id matchups.DraftID, now time.Time) (*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.getDraftForOwner(ctx, principal, id, now)
}

func (r *Repository) getDraftForOwner(ctx context.Context, principal matchups.DraftOwner, id matchups.DraftID, now time.Time) (result *matchups.Draft, err error) {
	if err := validDraftCall(principal, id, now); err != nil {
		return nil, err
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		draft, previous, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, previous); err != nil {
			return err
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return err
		}
		if draft.ExpireIfDue(now) {
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == id {
				if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
					return err
				}
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
		}
		result, err = matchups.CloneDraft(draft)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.failDraft(responseAfterCommit); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) ListDrafts(ctx context.Context, principal matchups.DraftPrincipal, now time.Time) ([]*matchups.Draft, error) {
	return r.listDraftsForOwner(ctx, matchups.AuthenticatedDraftOwner(principal), now)
}

func (r *Repository) ListProvisionalDrafts(ctx context.Context, principal matchups.DraftOwner, now time.Time) ([]*matchups.Draft, error) {
	if !principal.IsProvisional() {
		return nil, matchups.ErrDraftNotFound
	}
	return r.listDraftsForOwner(ctx, principal, now)
}

func (r *Repository) listDraftsForOwner(ctx context.Context, principal matchups.DraftOwner, now time.Time) (result []*matchups.Draft, err error) {
	if now.IsZero() || matchups.ValidateDraftOwner(principal) != nil {
		return nil, matchups.ErrInvalidDraftCommand
	}
	if r == nil || r.DB == nil {
		return nil, matchups.ErrPortNotConfigured
	}

	for attempt := 0; attempt < maxOwnerListRetries; attempt++ {
		snapshot, exists, err := r.readDraftOwnerIndex(ctx, principal)
		if err != nil {
			return nil, err
		}
		if !exists {
			return []*matchups.Draft{}, nil
		}
		candidate := make([]*matchups.Draft, 0, int(snapshot.DraftCount))
		seen := make(map[matchups.DraftID]struct{}, int(snapshot.DraftCount))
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
					return nil, matchups.ErrInvalidDraft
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
	principal matchups.DraftOwner,
) (index persistedDraftOwnerIndex, exists bool, err error) {
	err = r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		index, exists, loadErr = loadDraftOwnerIndex(ctx, tx, principal)
		return loadErr
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return index, exists, err
}

func (r *Repository) listDraftOwnerPage(
	ctx context.Context,
	principal matchups.DraftOwner,
	now time.Time,
	snapshot persistedDraftOwnerIndex,
	pageNumber int,
) (result []*matchups.Draft, err error) {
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
			return matchups.ErrInvalidDraft
		}
		type loaded struct {
			draft     *matchups.Draft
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
				return matchups.ErrInvalidDraft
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
				if err := writeDraft(ctx, tx, value.draft, value.persisted, true, r.failDraft); err != nil {
					return err
				}
				if value.slot != nil && value.slot.DraftID == value.draft.ID {
					if err := deleteDraftSlot(ctx, tx, principal, value.draft.GameID, r.failDraft); err != nil {
						return err
					}
				}
			}
			if err := r.finishDraftCommit(); err != nil {
				return err
			}
		}
		result = make([]*matchups.Draft, 0, len(loadedDrafts))
		for _, value := range loadedDrafts {
			clone, err := matchups.CloneDraft(value.draft)
			if err != nil {
				return err
			}
			result = append(result, clone)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) UpdateDraft(ctx context.Context, command matchups.DraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, matchups.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.DraftUpdateScope(command, gameID)
	}, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) { return d.Update(command, now) })
}

func (r *Repository) UpdateProvisionalDraft(ctx context.Context, command matchups.ProvisionalDraftUpdateCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.ProvisionalDraftUpdateScope(command, gameID)
	}, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return d.UpdateProvisional(command, now)
	})
}

func (r *Repository) AbandonDraft(ctx context.Context, command matchups.DraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	return r.mutateDraft(ctx, matchups.AuthenticatedDraftOwner(command.Principal), command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.DraftAbandonScope(command, gameID)
	}, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) { return d.Abandon(command, now) })
}

func (r *Repository) AbandonProvisionalDraft(ctx context.Context, command matchups.ProvisionalDraftAbandonCommand, now time.Time) (matchups.DraftMutationOutcome, error) {
	if !command.Principal.IsProvisional() {
		return matchups.DraftMutationOutcome{}, matchups.ErrDraftNotFound
	}
	return r.mutateDraft(ctx, command.Principal, command.Target, now, func(gameID string) (matchups.DraftScopedCommand, error) {
		return matchups.ProvisionalDraftAbandonScope(command, gameID)
	}, func(d *matchups.Draft) (matchups.DraftMutationOutcome, error) {
		return d.AbandonProvisional(command, now)
	})
}

func (r *Repository) mutateDraft(ctx context.Context, principal matchups.DraftOwner, id matchups.DraftID, now time.Time, newScope func(string) (matchups.DraftScopedCommand, error), mutate func(*matchups.Draft) (matchups.DraftMutationOutcome, error)) (outcome matchups.DraftMutationOutcome, err error) {
	if mutate == nil || newScope == nil {
		return outcome, matchups.ErrInvalidDraftCommand
	}
	if err := validDraftCall(principal, id, now); err != nil {
		return outcome, err
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.DraftMutationOutcome{}
		postCommitErr = nil
		skipPostCommitResponse = false
		draft, previous, err := loadDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ownsDraft(principal, draft) {
			return matchups.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, principal, draft, previous); err != nil {
			return err
		}
		if draft.State == matchups.DraftStateExpired {
			return matchups.ErrDraftExpired
		}
		if !now.Before(draft.ExpiresAt) {
			if draft.State != matchups.DraftStateActive {
				return matchups.ErrDraftClosed
			}
			slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
			if err != nil {
				return err
			}
			if !draft.ExpireIfDue(now) {
				return matchups.ErrInvalidDraft
			}
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == id {
				if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
					return err
				}
			}
			postCommitErr = matchups.ErrDraftExpired
			return r.finishDraftCommit()
		}
		scope, err := newScope(draft.GameID)
		if err != nil {
			return err
		}
		storedResult, _, err := loadDraftMutationResult(ctx, tx, principal, id, scope.CommandID)
		if err != nil {
			return err
		}
		scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, principal, scope)
		if err != nil {
			return err
		}
		knownScope, err := checkDraftScopedCommand(ctx, tx, principal, scope)
		if err != nil {
			return err
		}
		if knownScope {
			if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
				return matchups.ErrInvalidDraft
			}
		}
		if scopedLedgerExists {
			// Deterministic expiry has already been evaluated. Before that
			// boundary, a completed command is a read-only historical replay.
			var mutationErr error
			outcome, mutationErr = mutate(draft)
			if mutationErr != nil {
				return mutationErr
			}
			if !outcome.Replayed {
				return matchups.ErrInvalidDraft
			}
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil {
				return err
			}
			skipPostCommitResponse = true
			return nil
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, principal, scope.GameID)
		if err != nil {
			return err
		}
		slot, err := loadDraftSlot(ctx, tx, principal, draft.GameID)
		if err != nil {
			return err
		}
		var mutationErr error
		outcome, mutationErr = mutate(draft)
		if mutationErr != nil {
			return mutationErr
		}
		if outcome.Replayed {
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil {
				return err
			}
			// A receipt discovered without a scoped ledger is legacy data. Backfill
			// that namespace once, without rewriting the aggregate or slot.
			if err := writeDraftScopedCommandWithNamespace(ctx, tx, principal, scope, namespace, r.failDraft); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}
		if storedResult != nil {
			return matchups.ErrInvalidDraft
		}
		result, err := matchups.NewDraftMutationResult(draft, scope.CommandID)
		if err != nil {
			return err
		}
		if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftMutationResult(ctx, tx, principal, id, result, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, principal, scope, namespace, r.failDraft); err != nil {
			return err
		}
		if draft.State != matchups.DraftStateActive && slot != nil && slot.DraftID == id {
			if err := deleteDraftSlot(ctx, tx, principal, draft.GameID, r.failDraft); err != nil {
				return err
			}
		}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.DraftMutationOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return matchups.DraftMutationOutcome{}, err
		}
	}
	return matchups.CloneDraftMutationOutcome(outcome), nil
}

func (r *Repository) SubmitDraft(ctx context.Context, command matchups.DraftSubmitCommand, now time.Time) (outcome matchups.DraftSubmissionOutcome, err error) {
	owner := matchups.AuthenticatedDraftOwner(command.Principal)
	if err := validDraftCall(owner, command.Target, now); err != nil {
		return outcome, err
	}
	if r == nil || r.DB == nil {
		return outcome, matchups.ErrPortNotConfigured
	}
	var postCommitErr error
	skipPostCommitResponse := false
	err = r.runDraftReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		outcome = matchups.DraftSubmissionOutcome{}
		postCommitErr = nil
		skipPostCommitResponse = false
		draft, previous, err := loadDraft(ctx, tx, command.Target)
		if err != nil {
			return err
		}
		if !ownsDraft(owner, draft) {
			return matchups.ErrDraftNotFound
		}
		if _, _, err := loadAndValidateDraftOwnerMembership(ctx, tx, owner, draft, previous); err != nil {
			return err
		}
		if draft.State == matchups.DraftStateExpired {
			return matchups.ErrDraftExpired
		}
		if !now.Before(draft.ExpiresAt) {
			if draft.State != matchups.DraftStateActive {
				return matchups.ErrDraftClosed
			}
			slot, err := loadDraftSlot(ctx, tx, owner, draft.GameID)
			if err != nil {
				return err
			}
			if !draft.ExpireIfDue(now) {
				return matchups.ErrInvalidDraft
			}
			if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
				return err
			}
			if slot != nil && slot.DraftID == draft.ID {
				if err := deleteDraftSlot(ctx, tx, owner, draft.GameID, r.failDraft); err != nil {
					return err
				}
			}
			postCommitErr = matchups.ErrDraftExpired
			return r.finishDraftCommit()
		}
		scope, err := matchups.DraftSubmitScope(command, draft.GameID)
		if err != nil {
			return err
		}
		storedResult, _, err := loadDraftMutationResult(ctx, tx, owner, command.Target, scope.CommandID)
		if err != nil {
			return err
		}
		scopedLedgerExists, err := hasDraftScopedCommand(ctx, tx, owner, scope)
		if err != nil {
			return err
		}
		knownScope, err := checkDraftScopedCommand(ctx, tx, owner, scope)
		if err != nil {
			return err
		}
		if knownScope {
			if _, exists := draft.CommandReceipts[scope.CommandID]; !exists {
				return matchups.ErrInvalidDraft
			}
		}
		if scopedLedgerExists {
			// Expiry has already lost at this timestamp, so an authoritative
			// scoped-ledger replay cannot rewrite the draft or touch its slot.
			submission, submitErr := draft.Submit(command, now)
			if submitErr != nil {
				return submitErr
			}
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil {
				return err
			}
			competitionID := submission.Outcome.CompetitionID
			existing, persistedCompetition, getErr := loadCompetition(ctx, tx, competitionID)
			if getErr != nil && getErr != matchups.ErrCompetitionNotFound {
				return getErr
			}
			if existing == nil || !submission.Outcome.Replayed || persistedCompetition.SourceDraftID != draft.ID {
				return matchups.ErrInvalidCompetition
			}
			if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, existing); err != nil {
				return err
			}
			outcome = matchups.DraftSubmissionOutcome{Replayed: true, Draft: submission.Outcome, CompetitionID: competitionID}
			skipPostCommitResponse = true
			return nil
		}
		namespace, err := prepareDraftScopedCommandNamespace(ctx, tx, owner, scope.GameID)
		if err != nil {
			return err
		}
		slot, err := loadDraftSlot(ctx, tx, owner, draft.GameID)
		if err != nil {
			return err
		}
		submission, submitErr := draft.Submit(command, now)
		if submitErr != nil {
			return submitErr
		}
		competitionID := submission.Outcome.CompetitionID
		existing, persistedCompetition, getErr := loadCompetition(ctx, tx, competitionID)
		if getErr != nil && getErr != matchups.ErrCompetitionNotFound {
			return getErr
		}
		if existing != nil {
			if !submission.Outcome.Replayed {
				return matchups.ErrCompetitionAlreadyExists
			}
			if err := validateStoredDraftMutationResult(draft, storedResult); err != nil {
				return err
			}
			if persistedCompetition.SourceDraftID != draft.ID {
				return matchups.ErrInvalidCompetition
			}
			if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, existing); err != nil {
				return err
			}
			outcome = matchups.DraftSubmissionOutcome{Replayed: true, Draft: submission.Outcome, CompetitionID: competitionID}
			// This is the legacy aggregate-receipt migration path. With no scoped
			// ledger present, one atomic reservation is still required.
			if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
				return err
			}
			return r.finishDraftCommit()
		}
		competition, err := matchups.NewCompetitionFromDraftSubmission(submission.CompetitionInput, command.CommandID)
		if err != nil {
			return err
		}
		if err := matchups.ValidateCompetitionMatchesSubmittedDraft(draft, competition); err != nil {
			return err
		}
		if storedResult != nil {
			return matchups.ErrInvalidDraft
		}
		result, err := matchups.NewDraftMutationResult(draft, scope.CommandID)
		if err != nil {
			return err
		}
		// Competition manifest/chunks have no prior records; all records that may
		// be touched or deleted have been read before this point.
		if err := writeDraft(ctx, tx, draft, previous, true, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftMutationResult(ctx, tx, owner, command.Target, result, r.failDraft); err != nil {
			return err
		}
		if err := writeDraftScopedCommandWithNamespace(ctx, tx, owner, scope, namespace, r.failDraft); err != nil {
			return err
		}
		if err := writeSubmittedCompetition(ctx, tx, draft.ID, competition, r.failDraft); err != nil {
			return err
		}
		if slot != nil && slot.DraftID == draft.ID {
			if err := deleteDraftSlot(ctx, tx, owner, draft.GameID, r.failDraft); err != nil {
				return err
			}
		}
		outcome = matchups.DraftSubmissionOutcome{Draft: submission.Outcome, CompetitionID: competition.ID}
		return r.finishDraftCommit()
	})
	if err != nil {
		return matchups.DraftSubmissionOutcome{}, err
	}
	if !skipPostCommitResponse {
		if err := r.finishDraftResponse(postCommitErr); err != nil {
			return matchups.DraftSubmissionOutcome{}, err
		}
	}
	return matchups.CloneDraftSubmissionOutcome(outcome), nil
}
