package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"reflect"
	"sort"
	"strconv"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
)

// The immutable legacy-command directory makes an active namespace lookup
// independent of owner history. SHA-256's first byte selects one of 256
// buckets, a compact authenticated directory selects one immutable page, and
// the page contains at most 256 complete command summaries.
const (
	draftScopedCommandLegacyBucketsCollection = "legacyCommandBuckets"
	draftScopedCommandLegacyPagesCollection   = "pages"
	draftScopedCommandLegacyBucketCount       = 256
	draftScopedCommandLegacyPageSize          = 256
	maxPersistedLegacyScopedCommands          = 1 << 20
)

type draftScopedCommandLegacySummary struct {
	Scope       competios.DraftScopedCommand
	Conflicting bool
}

type persistedDraftScopedCommandLegacyEntry struct {
	CommandHash string                       `json:"commandHash" firestore:"commandHash"`
	Command     competios.DraftScopedCommand `json:"command" firestore:"command"`
	Conflicting bool                         `json:"conflicting" firestore:"conflicting"`
}

type persistedDraftScopedCommandLegacyBucket struct {
	SchemaVersion   int                      `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind       competios.DraftOwnerKind `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject         string                   `json:"subject" firestore:"subject"`
	SpaceID         competios.SpaceID        `json:"spaceID" firestore:"spaceID"`
	ContextRef      string                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID          string                   `json:"gameID" firestore:"gameID"`
	NamespaceDigest string                   `json:"namespaceDigest" firestore:"namespaceDigest"`
	BucketNumber    int                      `json:"bucketNumber" firestore:"bucketNumber"`
	EntryCount      int                      `json:"entryCount" firestore:"entryCount"`
	PageCount       int                      `json:"pageCount" firestore:"pageCount"`
	FirstHashes     []string                 `json:"firstHashes" firestore:"firstHashes"`
	PageDigests     []string                 `json:"pageDigests" firestore:"pageDigests"`
	BucketDigest    string                   `json:"bucketDigest" firestore:"bucketDigest"`
}

type persistedDraftScopedCommandLegacyPage struct {
	SchemaVersion   int                                      `json:"schemaVersion" firestore:"schemaVersion"`
	OwnerKind       competios.DraftOwnerKind                 `json:"ownerKind,omitempty" firestore:"ownerKind,omitempty"`
	Subject         string                                   `json:"subject" firestore:"subject"`
	SpaceID         competios.SpaceID                        `json:"spaceID" firestore:"spaceID"`
	ContextRef      string                                   `json:"contextRef,omitempty" firestore:"contextRef,omitempty"`
	GameID          string                                   `json:"gameID" firestore:"gameID"`
	NamespaceDigest string                                   `json:"namespaceDigest" firestore:"namespaceDigest"`
	BucketNumber    int                                      `json:"bucketNumber" firestore:"bucketNumber"`
	BucketDigest    string                                   `json:"bucketDigest" firestore:"bucketDigest"`
	PageNumber      int                                      `json:"pageNumber" firestore:"pageNumber"`
	PageDigest      string                                   `json:"pageDigest" firestore:"pageDigest"`
	Entries         []persistedDraftScopedCommandLegacyEntry `json:"entries" firestore:"entries"`
}

type persistedDraftScopedCommandLegacyBucketEntry = record.DataWithID[string, *persistedDraftScopedCommandLegacyBucket]
type persistedDraftScopedCommandLegacyPageEntry = record.DataWithID[string, *persistedDraftScopedCommandLegacyPage]

type draftScopedCommandLegacyBucket struct {
	Number       int
	Entries      []persistedDraftScopedCommandLegacyEntry
	FirstHashes  []string
	PageDigests  []string
	BucketDigest string
}

func draftScopedCommandLegacyBucketKey(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber int,
	bucketDigest string,
) *record.Key {
	return record.NewKeyWithParentAndID(
		draftScopedCommandNamespaceKey(principal, gameID),
		draftScopedCommandLegacyBucketsCollection,
		hashedDraftStorageID(
			"legacy-command-bucket",
			namespaceDigest,
			fmt.Sprintf("%03d", bucketNumber),
			bucketDigest,
		),
	)
}

func draftScopedCommandLegacyPageKey(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber int,
	bucketDigest string,
	pageNumber int,
) *record.Key {
	return record.NewKeyWithParentAndID(
		draftScopedCommandLegacyBucketKey(principal, gameID, namespaceDigest, bucketNumber, bucketDigest),
		draftScopedCommandLegacyPagesCollection,
		fmt.Sprintf("%06d", pageNumber),
	)
}

func newPersistedDraftScopedCommandLegacyBucketEntry(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber int,
	bucketDigest string,
) persistedDraftScopedCommandLegacyBucketEntry {
	key := draftScopedCommandLegacyBucketKey(principal, gameID, namespaceDigest, bucketNumber, bucketDigest)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedDraftScopedCommandLegacyBucket))
}

func newPersistedDraftScopedCommandLegacyPageEntry(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber int,
	bucketDigest string,
	pageNumber int,
) persistedDraftScopedCommandLegacyPageEntry {
	key := draftScopedCommandLegacyPageKey(
		principal,
		gameID,
		namespaceDigest,
		bucketNumber,
		bucketDigest,
		pageNumber,
	)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedDraftScopedCommandLegacyPage))
}

func draftScopedCommandLegacyBucketSetPoint(bucketNumber int) string {
	return beforeIndexedWrite("scoped-command-legacy-bucket", "set", bucketNumber)
}

func draftScopedCommandLegacyPageSetPoint(bucketNumber, pageNumber int) string {
	return beforeIndexedWrite(
		"scoped-command-legacy-page",
		"set",
		bucketNumber*maxPersistedLegacyScopedCommands+pageNumber,
	)
}

func draftScopedCommandLegacyHash(commandID string) (string, int, error) {
	if competios.ValidateDraftCommandID(commandID) != nil {
		return "", 0, competios.ErrInvalidDraft
	}
	sum := sha256.Sum256([]byte(commandID))
	return hex.EncodeToString(sum[:]), int(sum[0]), nil
}

func appendLegacyDigestPart(target hash.Hash, value string) {
	_, _ = target.Write([]byte{0})
	_, _ = target.Write([]byte(value))
}

func appendLegacyPrincipalDigest(target hash.Hash, principal competios.DraftOwner) {
	if principal.IsProvisional() {
		appendLegacyDigestPart(target, string(competios.DraftOwnerProvisional))
	}
	appendLegacyDigestPart(target, principal.Subject)
	appendLegacyDigestPart(target, string(principal.SpaceID))
	if principal.IsProvisional() {
		appendLegacyDigestPart(target, principal.ContextRef)
	}
}

func appendLegacyCommandEntryDigest(target hash.Hash, entry persistedDraftScopedCommandLegacyEntry) {
	appendLegacyDigestPart(target, entry.CommandHash)
	appendLegacyDigestPart(target, entry.Command.CommandID)
	appendLegacyDigestPart(target, entry.Command.GameID)
	appendLegacyDigestPart(target, entry.Command.Action)
	appendLegacyDigestPart(target, string(entry.Command.Target))
	appendLegacyDigestPart(target, entry.Command.Fingerprint)
	appendLegacyDigestPart(target, strconv.FormatBool(entry.Conflicting))
}

func draftScopedCommandLegacyPageDigest(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber, pageNumber int,
	entries []persistedDraftScopedCommandLegacyEntry,
) string {
	digest := sha256.New()
	appendLegacyDigestPart(digest, strconv.Itoa(competios.DraftScopedCommandNamespaceSchemaVersion))
	appendLegacyPrincipalDigest(digest, principal)
	appendLegacyDigestPart(digest, gameID)
	appendLegacyDigestPart(digest, namespaceDigest)
	appendLegacyDigestPart(digest, strconv.Itoa(bucketNumber))
	appendLegacyDigestPart(digest, strconv.Itoa(pageNumber))
	appendLegacyDigestPart(digest, strconv.Itoa(len(entries)))
	for _, entry := range entries {
		appendLegacyCommandEntryDigest(digest, entry)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func draftScopedCommandLegacyBucketDigest(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	bucketNumber, entryCount int,
	firstHashes, pageDigests []string,
) string {
	digest := sha256.New()
	appendLegacyDigestPart(digest, strconv.Itoa(competios.DraftScopedCommandNamespaceSchemaVersion))
	appendLegacyPrincipalDigest(digest, principal)
	appendLegacyDigestPart(digest, gameID)
	appendLegacyDigestPart(digest, namespaceDigest)
	appendLegacyDigestPart(digest, strconv.Itoa(bucketNumber))
	appendLegacyDigestPart(digest, strconv.Itoa(entryCount))
	appendLegacyDigestPart(digest, strconv.Itoa(len(pageDigests)))
	for index := range pageDigests {
		appendLegacyDigestPart(digest, firstHashes[index])
		appendLegacyDigestPart(digest, pageDigests[index])
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func draftScopedCommandLegacyPageCount(entryCount int) int {
	if entryCount <= 0 {
		return 0
	}
	return 1 + (entryCount-1)/draftScopedCommandLegacyPageSize
}

func draftScopedCommandLegacyPageEntryCount(entryCount, pageNumber int) int {
	pageCount := draftScopedCommandLegacyPageCount(entryCount)
	if pageNumber < 0 || pageNumber >= pageCount {
		return 0
	}
	if pageNumber < pageCount-1 {
		return draftScopedCommandLegacyPageSize
	}
	return entryCount - pageNumber*draftScopedCommandLegacyPageSize
}

func buildDraftScopedCommandLegacyBuckets(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	commands map[string]draftScopedCommandLegacySummary,
) ([]draftScopedCommandLegacyBucket, []string, error) {
	if competios.ValidateDraftOwner(principal) != nil || gameID != "chess-raiders" ||
		!validDraftScopedCommandNamespaceDigest(namespaceDigest) ||
		len(commands) > maxPersistedLegacyScopedCommands {
		return nil, nil, competios.ErrInvalidDraft
	}
	entriesByBucket := make([][]persistedDraftScopedCommandLegacyEntry, draftScopedCommandLegacyBucketCount)
	for commandID, summary := range commands {
		commandHash, bucketNumber, err := draftScopedCommandLegacyHash(commandID)
		if err != nil || summary.Scope.CommandID != commandID || summary.Scope.GameID != gameID ||
			summary.Scope.Validate() != nil {
			return nil, nil, competios.ErrInvalidDraft
		}
		entriesByBucket[bucketNumber] = append(entriesByBucket[bucketNumber], persistedDraftScopedCommandLegacyEntry{
			CommandHash: commandHash,
			Command:     summary.Scope,
			Conflicting: summary.Conflicting,
		})
	}
	bucketDigests := make([]string, draftScopedCommandLegacyBucketCount)
	buckets := make([]draftScopedCommandLegacyBucket, 0, draftScopedCommandLegacyBucketCount)
	for bucketNumber, entries := range entriesByBucket {
		if len(entries) == 0 {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].CommandHash < entries[j].CommandHash
		})
		for index := 1; index < len(entries); index++ {
			if entries[index-1].CommandHash >= entries[index].CommandHash {
				// A full SHA-256 collision has no safe exact-absence
				// interpretation, even if both natural command IDs survived.
				return nil, nil, competios.ErrInvalidDraft
			}
		}
		pageCount := draftScopedCommandLegacyPageCount(len(entries))
		firstHashes := make([]string, pageCount)
		pageDigests := make([]string, pageCount)
		for pageNumber := 0; pageNumber < pageCount; pageNumber++ {
			start := pageNumber * draftScopedCommandLegacyPageSize
			end := start + draftScopedCommandLegacyPageEntryCount(len(entries), pageNumber)
			firstHashes[pageNumber] = entries[start].CommandHash
			pageDigests[pageNumber] = draftScopedCommandLegacyPageDigest(
				principal,
				gameID,
				namespaceDigest,
				bucketNumber,
				pageNumber,
				entries[start:end],
			)
		}
		bucketDigest := draftScopedCommandLegacyBucketDigest(
			principal,
			gameID,
			namespaceDigest,
			bucketNumber,
			len(entries),
			firstHashes,
			pageDigests,
		)
		bucketDigests[bucketNumber] = bucketDigest
		buckets = append(buckets, draftScopedCommandLegacyBucket{
			Number:       bucketNumber,
			Entries:      entries,
			FirstHashes:  firstHashes,
			PageDigests:  pageDigests,
			BucketDigest: bucketDigest,
		})
	}
	return buckets, bucketDigests, nil
}

func validDraftScopedCommandLegacyBucketDigests(digests []string, commandCount int) bool {
	if len(digests) != draftScopedCommandLegacyBucketCount ||
		commandCount < 0 || commandCount > maxPersistedLegacyScopedCommands {
		return false
	}
	occupied := 0
	for _, digest := range digests {
		if digest == "" {
			continue
		}
		if !validDraftScopedCommandNamespaceDigest(digest) {
			return false
		}
		occupied++
	}
	return commandCount == 0 && occupied == 0 ||
		commandCount > 0 && occupied > 0 && occupied <= commandCount
}

func draftScopedCommandLegacyIndexDigest(
	principal competios.DraftOwner,
	gameID, namespaceDigest string,
	commandCount int,
	bucketDigests []string,
) string {
	digest := sha256.New()
	appendLegacyDigestPart(digest, strconv.Itoa(competios.DraftScopedCommandNamespaceSchemaVersion))
	appendLegacyPrincipalDigest(digest, principal)
	appendLegacyDigestPart(digest, gameID)
	appendLegacyDigestPart(digest, namespaceDigest)
	appendLegacyDigestPart(digest, strconv.Itoa(commandCount))
	for bucketNumber, bucketDigest := range bucketDigests {
		appendLegacyDigestPart(digest, strconv.Itoa(bucketNumber))
		appendLegacyDigestPart(digest, bucketDigest)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func (r *Repository) stageDraftScopedCommandLegacyIndex(
	ctx context.Context,
	snapshot *draftScopedCommandNamespaceSnapshot,
) error {
	if snapshot == nil || snapshot.Active || snapshot.Namespace.Validate() != nil ||
		draftScopedCommandNamespaceDigest(snapshot.Namespace.LegacyDraftIDs) != snapshot.Digest {
		return competios.ErrInvalidDraft
	}
	principal := competios.DraftOwner{
		Kind:       snapshot.Namespace.OwnerKind,
		Subject:    snapshot.Namespace.Subject,
		SpaceID:    snapshot.Namespace.SpaceID,
		ContextRef: snapshot.Namespace.ContextRef,
	}
	buckets, bucketDigests, err := buildDraftScopedCommandLegacyBuckets(
		principal,
		snapshot.Namespace.GameID,
		snapshot.Digest,
		snapshot.LegacyCommands,
	)
	if err != nil {
		return err
	}
	snapshot.LegacyCommandCount = len(snapshot.LegacyCommands)
	snapshot.LegacyCommandBucketDigests = append([]string(nil), bucketDigests...)
	snapshot.LegacyCommandIndexDigest = draftScopedCommandLegacyIndexDigest(
		principal,
		snapshot.Namespace.GameID,
		snapshot.Digest,
		snapshot.LegacyCommandCount,
		snapshot.LegacyCommandBucketDigests,
	)
	for _, bucket := range buckets {
		for pageNumber := range bucket.PageDigests {
			start := pageNumber * draftScopedCommandLegacyPageSize
			end := start + draftScopedCommandLegacyPageEntryCount(len(bucket.Entries), pageNumber)
			expected := persistedDraftScopedCommandLegacyPage{
				SchemaVersion:   snapshot.Namespace.SchemaVersion,
				OwnerKind:       normalizedPersistedDraftOwnerKind(principal),
				Subject:         snapshot.Namespace.Subject,
				SpaceID:         snapshot.Namespace.SpaceID,
				ContextRef:      snapshot.Namespace.ContextRef,
				GameID:          snapshot.Namespace.GameID,
				NamespaceDigest: snapshot.Digest,
				BucketNumber:    bucket.Number,
				BucketDigest:    bucket.BucketDigest,
				PageNumber:      pageNumber,
				PageDigest:      bucket.PageDigests[pageNumber],
				Entries: append(
					make([]persistedDraftScopedCommandLegacyEntry, 0, end-start),
					bucket.Entries[start:end]...,
				),
			}
			err := r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
				entry := newPersistedDraftScopedCommandLegacyPageEntry(
					principal,
					snapshot.Namespace.GameID,
					snapshot.Digest,
					bucket.Number,
					bucket.BucketDigest,
					pageNumber,
				)
				if err := tx.Get(txCtx, entry.Record); err == nil {
					if !reflect.DeepEqual(*entry.Data, expected) {
						return competios.ErrInvalidDraft
					}
					return nil
				} else if !record.IsNotFound(err) {
					return err
				}
				if err := r.failDraft(draftScopedCommandLegacyPageSetPoint(bucket.Number, pageNumber)); err != nil {
					return err
				}
				*entry.Data = expected
				return tx.Set(txCtx, entry.Record)
			}, dal.TxWithIsolationLevel(dal.TxSerializable), dal.TxWithAttempts(draftAdapterTransactionAttempts))
			if err != nil {
				return err
			}
		}
		expected := persistedDraftScopedCommandLegacyBucket{
			SchemaVersion:   snapshot.Namespace.SchemaVersion,
			OwnerKind:       normalizedPersistedDraftOwnerKind(principal),
			Subject:         snapshot.Namespace.Subject,
			SpaceID:         snapshot.Namespace.SpaceID,
			ContextRef:      snapshot.Namespace.ContextRef,
			GameID:          snapshot.Namespace.GameID,
			NamespaceDigest: snapshot.Digest,
			BucketNumber:    bucket.Number,
			EntryCount:      len(bucket.Entries),
			PageCount:       len(bucket.PageDigests),
			FirstHashes:     append([]string(nil), bucket.FirstHashes...),
			PageDigests:     append([]string(nil), bucket.PageDigests...),
			BucketDigest:    bucket.BucketDigest,
		}
		err := r.DB.RunReadwriteTransaction(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
			entry := newPersistedDraftScopedCommandLegacyBucketEntry(
				principal,
				snapshot.Namespace.GameID,
				snapshot.Digest,
				bucket.Number,
				bucket.BucketDigest,
			)
			if err := tx.Get(txCtx, entry.Record); err == nil {
				if !reflect.DeepEqual(*entry.Data, expected) {
					return competios.ErrInvalidDraft
				}
				return nil
			} else if !record.IsNotFound(err) {
				return err
			}
			if err := r.failDraft(draftScopedCommandLegacyBucketSetPoint(bucket.Number)); err != nil {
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

func loadDraftScopedCommandLegacySummary(
	ctx context.Context,
	getter competitionGetter,
	principal competios.DraftOwner,
	manifest *persistedDraftScopedCommandNamespace,
	commandID string,
) (*draftScopedCommandLegacySummary, error) {
	if manifest == nil ||
		!validDraftScopedCommandLegacyBucketDigests(
			manifest.LegacyCommandBucketDigests,
			manifest.LegacyCommandCount,
		) {
		return nil, competios.ErrInvalidDraft
	}
	commandHash, bucketNumber, err := draftScopedCommandLegacyHash(commandID)
	if err != nil {
		return nil, err
	}
	bucketDigest := manifest.LegacyCommandBucketDigests[bucketNumber]
	if bucketDigest == "" {
		return nil, nil
	}
	bucketEntry := newPersistedDraftScopedCommandLegacyBucketEntry(
		principal,
		manifest.GameID,
		manifest.LegacyDigest,
		bucketNumber,
		bucketDigest,
	)
	if err := getter.Get(ctx, bucketEntry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, competios.ErrInvalidDraft
		}
		return nil, err
	}
	bucket := bucketEntry.Data
	if bucket.SchemaVersion != manifest.SchemaVersion ||
		!persistedDraftPrincipalMatches(bucket.OwnerKind, bucket.Subject, bucket.SpaceID, bucket.ContextRef, principal) ||
		bucket.GameID != manifest.GameID || bucket.NamespaceDigest != manifest.LegacyDigest ||
		bucket.BucketNumber != bucketNumber || bucket.BucketDigest != bucketDigest ||
		bucket.EntryCount < 1 || bucket.EntryCount > manifest.LegacyCommandCount ||
		bucket.PageCount != draftScopedCommandLegacyPageCount(bucket.EntryCount) ||
		len(bucket.FirstHashes) != bucket.PageCount || len(bucket.PageDigests) != bucket.PageCount {
		return nil, competios.ErrInvalidDraft
	}
	for index := range bucket.FirstHashes {
		if !validDraftScopedCommandNamespaceDigest(bucket.FirstHashes[index]) ||
			!validDraftScopedCommandNamespaceDigest(bucket.PageDigests[index]) ||
			index > 0 && bucket.FirstHashes[index-1] >= bucket.FirstHashes[index] {
			return nil, competios.ErrInvalidDraft
		}
	}
	if draftScopedCommandLegacyBucketDigest(
		principal,
		manifest.GameID,
		manifest.LegacyDigest,
		bucketNumber,
		bucket.EntryCount,
		bucket.FirstHashes,
		bucket.PageDigests,
	) != bucketDigest {
		return nil, competios.ErrInvalidDraft
	}
	pageNumber := sort.SearchStrings(bucket.FirstHashes, commandHash)
	if pageNumber == len(bucket.FirstHashes) || bucket.FirstHashes[pageNumber] > commandHash {
		pageNumber--
	}
	if pageNumber < 0 {
		return nil, nil
	}
	pageEntry := newPersistedDraftScopedCommandLegacyPageEntry(
		principal,
		manifest.GameID,
		manifest.LegacyDigest,
		bucketNumber,
		bucketDigest,
		pageNumber,
	)
	if err := getter.Get(ctx, pageEntry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, competios.ErrInvalidDraft
		}
		return nil, err
	}
	page := pageEntry.Data
	expectedCount := draftScopedCommandLegacyPageEntryCount(bucket.EntryCount, pageNumber)
	if page.SchemaVersion != manifest.SchemaVersion ||
		!persistedDraftPrincipalMatches(page.OwnerKind, page.Subject, page.SpaceID, page.ContextRef, principal) ||
		page.GameID != manifest.GameID || page.NamespaceDigest != manifest.LegacyDigest ||
		page.BucketNumber != bucketNumber || page.BucketDigest != bucketDigest ||
		page.PageNumber != pageNumber || page.PageDigest != bucket.PageDigests[pageNumber] ||
		len(page.Entries) != expectedCount {
		return nil, competios.ErrInvalidDraft
	}
	for index, entry := range page.Entries {
		entryHash, entryBucket, hashErr := draftScopedCommandLegacyHash(entry.Command.CommandID)
		if hashErr != nil || entryHash != entry.CommandHash || entryBucket != bucketNumber ||
			entry.Command.GameID != manifest.GameID || entry.Command.Validate() != nil ||
			index > 0 && page.Entries[index-1].CommandHash >= entry.CommandHash {
			return nil, competios.ErrInvalidDraft
		}
	}
	if len(page.Entries) == 0 || page.Entries[0].CommandHash != bucket.FirstHashes[pageNumber] ||
		draftScopedCommandLegacyPageDigest(
			principal,
			manifest.GameID,
			manifest.LegacyDigest,
			bucketNumber,
			pageNumber,
			page.Entries,
		) != page.PageDigest {
		return nil, competios.ErrInvalidDraft
	}
	entryIndex := sort.Search(len(page.Entries), func(index int) bool {
		return page.Entries[index].CommandHash >= commandHash
	})
	if entryIndex == len(page.Entries) || page.Entries[entryIndex].CommandHash != commandHash {
		return nil, nil
	}
	entry := page.Entries[entryIndex]
	if entry.Command.CommandID != commandID {
		return nil, competios.ErrInvalidDraft
	}
	return &draftScopedCommandLegacySummary{
		Scope:       entry.Command,
		Conflicting: entry.Conflicting,
	}, nil
}
