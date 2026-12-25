package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

const (
	referenceBootstrapClaimsCollection    = "referenceBootstrapClaims"
	seriesEditionsCollection              = "seriesEditions"
	seriesEditionSlugSpacesCollection     = "seriesEditionSlugSpaces"
	seriesEditionSlugsCollection          = "seriesEditionSlugs"
	seriesEditionTargetsCollection        = "seriesEditionTargets"
	competitionCreationReceiptsCollection = "competitionCreationReceipts"

	referenceBootstrapSchemaVersion = 1

	referenceBootstrapAfterClaimWritePoint               = "reference-bootstrap:after-claim-write"
	referenceBootstrapAfterEditionWritePoint             = "reference-bootstrap:after-edition-write"
	referenceBootstrapAfterEditionSlugWritePoint         = "reference-bootstrap:after-edition-slug-write"
	referenceBootstrapAfterEditionBindingWritePoint      = "reference-bootstrap:after-edition-binding-write"
	referenceBootstrapAfterEditionSummaryWritePoint      = "reference-bootstrap:after-edition-summary-write"
	referenceBootstrapAfterEditionTargetWritePoint       = "reference-bootstrap:after-edition-target-write"
	referenceBootstrapAfterCompetitionReceiptWritePoint  = "reference-bootstrap:after-competition-receipt-write"
	referenceBootstrapAfterCompetitionManifestWritePoint = "reference-bootstrap:after-competition-manifest-write"
)

func referenceBootstrapAfterCompetitionChunkWritePoint(index int) string {
	return fmt.Sprintf("reference-bootstrap:after-competition-chunk-write:%d", index)
}

type persistedReferenceBootstrapClaim struct {
	SchemaVersion int                                           `json:"schemaVersion" firestore:"schemaVersion"`
	Claim         series.ReferenceBootstrapClaim                `json:"claim" firestore:"claim"`
	Authority     series.ReferenceBootstrapAuthorityReservation `json:"authority" firestore:"authority"`
}

type persistedSeriesEdition struct {
	SchemaVersion int            `json:"schemaVersion" firestore:"schemaVersion"`
	Edition       series.Edition `json:"edition" firestore:"edition"`
}

type persistedSeriesEditionSlug struct {
	SchemaVersion       int                     `json:"schemaVersion" firestore:"schemaVersion"`
	SeriesSpaceID       series.SpaceID          `json:"seriesSpaceID" firestore:"seriesSpaceID"`
	Slug                string                  `json:"slug" firestore:"slug"`
	EditionID           series.EditionID        `json:"editionID" firestore:"editionID"`
	Name                string                  `json:"name" firestore:"name"`
	TargetCompetitionID competios.CompetitionID `json:"targetCompetitionID,omitempty" firestore:"targetCompetitionID,omitempty"`
}

type persistedSeriesEditionTarget struct {
	SchemaVersion int                               `json:"schemaVersion" firestore:"schemaVersion"`
	CompetitionID competios.CompetitionID           `json:"competitionID" firestore:"competitionID"`
	Reference     series.CompetitionSeriesReference `json:"reference" firestore:"reference"`
}

type persistedCompetitionCreationReceipt struct {
	SchemaVersion int                                  `json:"schemaVersion" firestore:"schemaVersion"`
	CompetitionID competios.CompetitionID              `json:"competitionID" firestore:"competitionID"`
	Receipt       competios.CompetitionCreationReceipt `json:"receipt" firestore:"receipt"`
}

type persistedReferenceBootstrapClaimEntry = record.DataWithID[string, *persistedReferenceBootstrapClaim]
type persistedSeriesEditionEntry = record.DataWithID[string, *persistedSeriesEdition]
type persistedSeriesEditionSlugEntry = record.DataWithID[string, *persistedSeriesEditionSlug]
type persistedSeriesEditionTargetEntry = record.DataWithID[string, *persistedSeriesEditionTarget]
type persistedCompetitionCreationReceiptEntry = record.DataWithID[string, *persistedCompetitionCreationReceipt]

func referenceBootstrapKey(collection, kind string, parts ...string) *record.Key {
	return referenceBootstrapKeyWithParent(extensionKey(), collection, kind, parts...)
}

func referenceBootstrapKeyWithParent(parent *record.Key, collection, kind string, parts ...string) *record.Key {
	digest := sha256.New()
	_, _ = digest.Write([]byte(kind))
	for _, part := range parts {
		_, _ = digest.Write([]byte{0})
		_, _ = digest.Write([]byte(part))
	}
	id := kind + "-" + hex.EncodeToString(digest.Sum(nil))
	return record.NewKeyWithParentAndID(parent, collection, id)
}

func referenceBootstrapClaimKey(commandID string) *record.Key {
	return referenceBootstrapKey(referenceBootstrapClaimsCollection, "claim", commandID)
}

func seriesEditionKey(spaceID series.SpaceID, editionID series.EditionID) *record.Key {
	return referenceBootstrapKey(seriesEditionsCollection, "edition", string(spaceID), string(editionID))
}

func seriesEditionSlugKey(spaceID series.SpaceID, slug string) *record.Key {
	return referenceBootstrapKeyWithParent(seriesEditionSlugSpaceKey(spaceID), seriesEditionSlugsCollection, "edition-slug", string(spaceID), slug)
}

func seriesEditionSlugSpaceKey(spaceID series.SpaceID) *record.Key {
	return referenceBootstrapKey(seriesEditionSlugSpacesCollection, "edition-slug-space", string(spaceID))
}

func seriesEditionTargetKey(competitionID competios.CompetitionID) *record.Key {
	return referenceBootstrapKey(seriesEditionTargetsCollection, "edition-target", string(competitionID))
}

func competitionCreationReceiptKey(competitionID competios.CompetitionID) *record.Key {
	return referenceBootstrapKey(competitionCreationReceiptsCollection, "competition-creation", string(competitionID))
}

func newReferenceBootstrapClaimEntry(commandID string) persistedReferenceBootstrapClaimEntry {
	key := referenceBootstrapClaimKey(commandID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedReferenceBootstrapClaim))
}

func newSeriesEditionEntry(spaceID series.SpaceID, editionID series.EditionID) persistedSeriesEditionEntry {
	key := seriesEditionKey(spaceID, editionID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesEdition))
}

func newSeriesEditionSlugEntry(spaceID series.SpaceID, slug string) persistedSeriesEditionSlugEntry {
	key := seriesEditionSlugKey(spaceID, slug)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesEditionSlug))
}

func newSeriesEditionSlugQueryRecord(spaceID series.SpaceID) record.Record {
	key := record.NewIncompleteKey(seriesEditionSlugsCollection, reflect.String, seriesEditionSlugSpaceKey(spaceID))
	return record.NewRecordWithData(key, new(persistedSeriesEditionSlug))
}

func newSeriesEditionTargetEntry(competitionID competios.CompetitionID) persistedSeriesEditionTargetEntry {
	key := seriesEditionTargetKey(competitionID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedSeriesEditionTarget))
}

func newCompetitionCreationReceiptEntry(competitionID competios.CompetitionID) persistedCompetitionCreationReceiptEntry {
	key := competitionCreationReceiptKey(competitionID)
	return record.NewDataWithID(fmt.Sprint(key.ID), key, new(persistedCompetitionCreationReceipt))
}

func (r *Repository) ClaimReferenceBootstrap(
	ctx context.Context,
	claim series.ReferenceBootstrapClaim,
	authority series.ReferenceBootstrapAuthorityReservation,
) error {
	if !series.ValidReferenceBootstrapClaim(claim) {
		return series.ErrInvalidSeries
	}
	provenance := claimProvenance(claim.CommandID, authority.ActorID)
	observedAt := r.referenceBootstrapNow()
	return r.runSeriesReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		if !series.ValidReferenceBootstrapAuthorityReservation(authority, provenance, authority.SpaceID, observedAt) ||
			r.validateReferenceBootstrapAuthority(txCtx, tx, authority, observedAt) != nil {
			return series.ErrInvalidSeries
		}
		existing := newReferenceBootstrapClaimEntry(claim.CommandID)
		if exists, err := getOptional(txCtx, tx, existing.Record); err != nil {
			return err
		} else if exists {
			if !validPersistedReferenceBootstrapClaim(*existing.Data, claim.CommandID) {
				return series.ErrInvalidSeries
			}
			if existing.Data.Claim.Fingerprint != claim.Fingerprint {
				return series.ErrReferenceBootstrapCommandConflict
			}
			return nil
		}
		candidate := newReferenceBootstrapClaimEntry(claim.CommandID)
		*candidate.Data = persistedReferenceBootstrapClaim{
			SchemaVersion: referenceBootstrapSchemaVersion,
			Claim:         claim,
			Authority:     authority,
		}
		if err := tx.Insert(txCtx, candidate.Record); err != nil {
			return err
		}
		return r.failReferenceBootstrap(referenceBootstrapAfterClaimWritePoint)
	})
}

func (r *Repository) validateReferenceBootstrapAuthority(ctx context.Context, tx dal.ReadwriteTransaction, authority series.ReferenceBootstrapAuthorityReservation, observedAt time.Time) error {
	if r.bootstrapValidator == nil {
		return nil
	}
	return r.bootstrapValidator.ValidateReferenceBootstrapAuthorityInTransaction(ctx, tx, authority, observedAt)
}

func claimProvenance(commandID, actorID string) series.BootstrapProvenance {
	return series.BootstrapProvenance{
		RootCommandID:  commandID,
		StageCommandID: series.BootstrapStageCommandID(commandID, series.BootstrapStageClaim),
		ActorID:        actorID,
		Stage:          series.BootstrapStageClaim,
	}
}

func validPersistedReferenceBootstrapClaim(value persistedReferenceBootstrapClaim, commandID string) bool {
	return value.SchemaVersion == referenceBootstrapSchemaVersion && value.Claim.CommandID == commandID &&
		series.ValidReferenceBootstrapClaim(value.Claim) &&
		series.ValidReferenceBootstrapAuthorityReservation(
			value.Authority,
			claimProvenance(commandID, value.Authority.ActorID),
			value.Authority.SpaceID,
			value.Authority.ReservedAt,
		)
}

func (r *Repository) EnsureEdition(
	ctx context.Context,
	candidate series.Edition,
	_ time.Time,
) (edition series.Edition, created bool, err error) {
	observedAt := r.referenceBootstrapNow()
	err = r.runSeriesReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		edition = series.Edition{}
		created = false
		if !series.ValidEditionAtCommit(candidate, observedAt) ||
			r.validateReferenceBootstrapAuthority(txCtx, tx, candidate.Created.Authority, observedAt) != nil {
			return series.ErrInvalidSeries
		}
		existing, _, loadErr := loadEdition(txCtx, tx, candidate.SpaceID, candidate.ID, series.ErrEditionNotFound)
		if loadErr == nil {
			edition = existing
			return validateEditionTargetClosure(txCtx, tx, existing)
		}
		if !errors.Is(loadErr, series.ErrEditionNotFound) {
			return loadErr
		}

		slug := newSeriesEditionSlugEntry(candidate.SpaceID, candidate.Slug)
		if exists, getErr := getOptional(txCtx, tx, slug.Record); getErr != nil {
			return getErr
		} else if exists {
			if !validPersistedSeriesEditionSlug(*slug.Data, candidate.SpaceID, candidate.Slug) {
				return series.ErrInvalidSeries
			}
			if slug.Data.EditionID != candidate.ID {
				return series.ErrCommandConflict
			}
			return series.ErrInvalidSeries // slug index without its Edition is corrupt
		}

		editionEntry := newSeriesEditionEntry(candidate.SpaceID, candidate.ID)
		*editionEntry.Data = persistedSeriesEdition{SchemaVersion: referenceBootstrapSchemaVersion, Edition: cloneSeriesEdition(candidate)}
		*slug.Data = persistedSeriesEditionSlugFromEdition(candidate)
		if insertErr := tx.Insert(txCtx, editionEntry.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterEditionWritePoint); hookErr != nil {
			return hookErr
		}
		if insertErr := tx.Insert(txCtx, slug.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterEditionSlugWritePoint); hookErr != nil {
			return hookErr
		}
		edition = cloneSeriesEdition(candidate)
		created = true
		return nil
	})
	if err != nil {
		return series.Edition{}, false, err
	}
	return edition, created, nil
}

func (r *Repository) EnsureEditionTargetCompetition(
	ctx context.Context,
	spaceID series.SpaceID,
	editionID series.EditionID,
	binding series.EditionCompetitionBinding,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (stored *competios.Competition, created bool, err error) {
	receipt = competios.CloneCompetitionCreationReceipt(receipt)
	if competition == nil || competition.ID != binding.CompetitionID || competition.ID != receipt.Request.CompetitionID ||
		competition.OwnerSpaceID != receipt.Request.OwnerSpaceID || competios.SpaceID(spaceID) != competition.OwnerSpaceID ||
		competios.IsDraftCompetitionID(competition.ID) || !competios.ValidCompetitionGenesisCandidate(competition, receipt) || !series.ValidEditionCompetitionCreationReceipt(receipt, binding, spaceID) {
		return nil, false, competios.ErrInvalidCompetition
	}
	persistedCompetition, chunks, err := encodeCompetition(competition)
	if err != nil {
		return nil, false, err
	}
	observedAt := r.referenceBootstrapNow()
	err = r.runSeriesReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored = nil
		created = false
		now := observedAt
		if !series.ValidEditionBindingAtCommit(spaceID, editionID, binding, now) ||
			!competios.ValidCompetitionCreationReceiptAt(receipt, now) ||
			r.validateReferenceBootstrapAuthority(txCtx, tx, binding.Authority, observedAt) != nil ||
			r.validateCompetitionCreationAuthority(txCtx, tx, receipt, observedAt) != nil {
			return series.ErrInvalidSeries
		}
		edition, slugEntry, loadErr := loadEdition(txCtx, tx, spaceID, editionID, series.ErrEditionNotFound)
		if loadErr != nil {
			return loadErr
		}

		targetEntry := newSeriesEditionTargetEntry(binding.CompetitionID)
		targetExists, getErr := getOptional(txCtx, tx, targetEntry.Record)
		if getErr != nil {
			return getErr
		}
		if targetExists && !validPersistedSeriesEditionTarget(*targetEntry.Data, binding.CompetitionID) {
			return series.ErrInvalidSeries
		}

		existing, _, _, loadErr := loadSourcedCompetition(txCtx, tx, competition.ID)
		if loadErr != nil && !errors.Is(loadErr, competios.ErrCompetitionNotFound) {
			return loadErr
		}

		receiptEntry := newCompetitionCreationReceiptEntry(competition.ID)
		receiptExists, getErr := getOptional(txCtx, tx, receiptEntry.Record)
		if getErr != nil {
			return getErr
		}
		if receiptExists && !validPersistedCompetitionCreationReceipt(*receiptEntry.Data, competition.ID, competition.OwnerSpaceID) {
			return competios.ErrInvalidCompetition
		}

		if edition.Target != nil {
			if edition.Target.CompetitionID != binding.CompetitionID {
				return series.ErrEditionTargetConflict
			}
			if !targetExists || targetEntry.Data.Reference.SeriesSpaceID != spaceID || targetEntry.Data.Reference.EditionID != editionID ||
				existing == nil || existing.OwnerSpaceID != competios.SpaceID(spaceID) || !receiptExists ||
				!competios.ValidLoadedCompetitionCreation(existing, receiptEntry.Data.Receipt) ||
				!series.ValidEditionCompetitionCreationReceipt(receiptEntry.Data.Receipt, *edition.Target, spaceID) {
				return series.ErrInvalidSeries
			}
			if !competios.SameImmutableCompetition(existing, competition) {
				return series.ErrCommandConflict
			}
			stored = existing
			return nil
		}
		if targetExists {
			if targetEntry.Data.Reference.SeriesSpaceID != spaceID || targetEntry.Data.Reference.EditionID != editionID {
				return series.ErrEditionTargetConflict
			}
			return series.ErrInvalidSeries
		}
		if existing != nil || receiptExists {
			if existing != nil && !competios.SameImmutableCompetition(existing, competition) {
				return series.ErrCommandConflict
			}
			return series.ErrInvalidSeries // pre-existing creation state cannot be retroactively adopted
		}

		edition.Target = cloneEditionCompetitionBinding(&binding)
		if series.ValidatePersistedEdition(edition) != nil {
			return series.ErrInvalidSeries
		}
		editionEntry := newSeriesEditionEntry(spaceID, editionID)
		*editionEntry.Data = persistedSeriesEdition{SchemaVersion: referenceBootstrapSchemaVersion, Edition: edition}
		*slugEntry.Data = persistedSeriesEditionSlugFromEdition(edition)
		*targetEntry.Data = persistedSeriesEditionTarget{
			SchemaVersion: referenceBootstrapSchemaVersion,
			CompetitionID: binding.CompetitionID,
			Reference:     series.CompetitionSeriesReference{SeriesSpaceID: spaceID, EditionID: editionID},
		}
		if setErr := tx.Set(txCtx, editionEntry.Record); setErr != nil {
			return setErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterEditionBindingWritePoint); hookErr != nil {
			return hookErr
		}
		if setErr := tx.Set(txCtx, slugEntry.Record); setErr != nil {
			return setErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterEditionSummaryWritePoint); hookErr != nil {
			return hookErr
		}
		if insertErr := tx.Insert(txCtx, targetEntry.Record); insertErr != nil {
			return insertErr
		}
		if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterEditionTargetWritePoint); hookErr != nil {
			return hookErr
		}

		creation := newCompetitionCreationClaim(competition, persistedCompetition, chunks, receipt)
		if writeErr := r.writeCompetitionCreationInTransaction(txCtx, tx, competition.ID, creation); writeErr != nil {
			return writeErr
		}
		stored, err = competios.CloneCompetition(competition)
		created = true
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return stored, created, nil
}

// loadEdition loads an Edition with the slug record that agrees with it.
func loadEdition(ctx context.Context, tx dal.ReadSession, spaceID series.SpaceID, editionID series.EditionID, missing error) (series.Edition, persistedSeriesEditionSlugEntry, error) {
	entry := newSeriesEditionEntry(spaceID, editionID)
	if err := getRequired(ctx, tx, entry.Record, missing); err != nil {
		return series.Edition{}, persistedSeriesEditionSlugEntry{}, err
	}
	if !validPersistedSeriesEdition(*entry.Data, spaceID, editionID) {
		return series.Edition{}, persistedSeriesEditionSlugEntry{}, series.ErrInvalidSeries
	}
	slug := newSeriesEditionSlugEntry(spaceID, entry.Data.Edition.Slug)
	if err := getRequired(ctx, tx, slug.Record, series.ErrInvalidSeries); err != nil {
		return series.Edition{}, persistedSeriesEditionSlugEntry{}, err
	}
	if !seriesEditionSlugMatchesEdition(*slug.Data, entry.Data.Edition) {
		return series.Edition{}, persistedSeriesEditionSlugEntry{}, series.ErrInvalidSeries
	}
	return entry.Data.Edition, slug, nil
}

func (r *Repository) GetEdition(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID) (edition series.Edition, err error) {
	err = r.runSeriesReadonly(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		var loadErr error
		if edition, _, loadErr = loadEdition(txCtx, tx, spaceID, editionID, series.ErrEditionNotFound); loadErr != nil {
			return loadErr
		}
		return validateEditionTargetClosure(txCtx, tx, edition)
	})
	if err != nil {
		return series.Edition{}, err
	}
	return edition, nil
}

func (r *Repository) GetEditionBySlug(
	ctx context.Context,
	spaceID series.SpaceID,
	slug string,
) (series.EditionSummary, error) {
	edition, err := r.getEditionBySlug(ctx, spaceID, slug)
	if err != nil {
		return series.EditionSummary{}, err
	}
	return series.EditionSummaryFromEdition(edition)
}

// getEditionBySlug checks the slug namespace and the loaded aggregate in one
// serializable read.
func (r *Repository) getEditionBySlug(ctx context.Context, spaceID series.SpaceID, slug string) (edition series.Edition, err error) {
	if slug == "" || !series.ValidEditionSummaryPageRequest(spaceID, slug, 1) {
		return series.Edition{}, series.ErrInvalidSeries
	}
	err = r.runSeriesReadonly(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		slugEntry := newSeriesEditionSlugEntry(spaceID, slug)
		if getErr := getRequired(txCtx, tx, slugEntry.Record, series.ErrEditionNotFound); getErr != nil {
			return getErr
		}
		if validationErr := validateSeriesEditionSlugNamespace(txCtx, tx, spaceID); validationErr != nil {
			return validationErr
		}
		var loadErr error
		edition, loadErr = loadEditionForSlug(txCtx, tx, *slugEntry.Data, spaceID, slug)
		return loadErr
	})
	return edition, err
}

// ResolveEditionIDBySlug is the protected identity join behind the public
// summary lookup. The slug namespace and loaded aggregate are checked in the
// same serializable read before the ID is returned to a composed facade.
func (r *Repository) ResolveEditionIDBySlug(
	ctx context.Context,
	spaceID series.SpaceID,
	slug string,
) (series.EditionID, error) {
	edition, err := r.getEditionBySlug(ctx, spaceID, slug)
	return edition.ID, err
}

func (r *Repository) ListEditionSummaries(
	ctx context.Context,
	spaceID series.SpaceID,
	pageToken string,
	limit int,
) (page series.EditionSummaryPage, err error) {
	if !series.ValidEditionSummaryPageRequest(spaceID, pageToken, limit) {
		return series.EditionSummaryPage{}, series.ErrInvalidSeries
	}
	err = r.runSeriesReadonly(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		builder := dal.From(dal.NewCollectionRef(seriesEditionSlugsCollection, "", seriesEditionSlugSpaceKey(spaceID))).NewQuery().
			OrderBy(dal.AscendingField("slug")).Limit(limit + 1)
		if pageToken != "" {
			builder = builder.WhereField("slug", dal.GreaterThen, pageToken)
		}
		query := builder.SelectIntoRecord(func() record.Record { return newSeriesEditionSlugQueryRecord(spaceID) })
		records, queryErr := dal.ExecuteQueryAndReadAllToRecords(txCtx, query, tx, dal.WithLimit(limit+1))
		if queryErr != nil {
			return queryErr
		}
		summaries := make([]series.EditionSummary, 0, min(len(records), limit))
		for _, item := range records {
			value, ok := item.Data().(*persistedSeriesEditionSlug)
			if !ok || value == nil || !seriesEditionSlugRecordHasCanonicalKey(item, spaceID, *value) {
				return series.ErrInvalidSeries
			}
			loaded, loadErr := loadEditionForSlug(txCtx, tx, *value, spaceID, value.Slug)
			if loadErr != nil {
				return loadErr
			}
			if len(summaries) < limit {
				summary, _ := series.EditionSummaryFromEdition(loaded)
				summaries = append(summaries, summary)
			}
		}
		page = series.EditionSummaryPage{Editions: summaries}
		if len(records) > limit {
			page.NextPageToken = summaries[len(summaries)-1].Slug
		}
		return nil
	})
	return page, err
}

// validateSeriesEditionSlugNamespace makes a shadow record fail closed for
// singular public lookups too. A list performs the same physical-key check for
// every record it returns.
func validateSeriesEditionSlugNamespace(ctx context.Context, tx dal.ReadSession, spaceID series.SpaceID) error {
	query := dal.From(dal.NewCollectionRef(seriesEditionSlugsCollection, "", seriesEditionSlugSpaceKey(spaceID))).NewQuery().
		OrderBy(dal.AscendingField("slug")).
		SelectIntoRecord(func() record.Record { return newSeriesEditionSlugQueryRecord(spaceID) })
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, tx)
	if err != nil {
		return err
	}
	for _, item := range records {
		value, ok := item.Data().(*persistedSeriesEditionSlug)
		if !ok || value == nil || !seriesEditionSlugRecordHasCanonicalKey(item, spaceID, *value) {
			return series.ErrInvalidSeries
		}
	}
	return nil
}

func seriesEditionSlugRecordHasCanonicalKey(item record.Record, expectedSpaceID series.SpaceID, value persistedSeriesEditionSlug) bool {
	return validPersistedSeriesEditionSlug(value, expectedSpaceID, value.Slug) &&
		item != nil && item.Key().Equal(seriesEditionSlugKey(expectedSpaceID, value.Slug))
}

func loadEditionForSlug(
	ctx context.Context,
	tx dal.ReadSession,
	slug persistedSeriesEditionSlug,
	expectedSpaceID series.SpaceID,
	expectedSlug string,
) (series.Edition, error) {
	if !validPersistedSeriesEditionSlug(slug, expectedSpaceID, expectedSlug) {
		return series.Edition{}, series.ErrInvalidSeries
	}
	editionEntry := newSeriesEditionEntry(slug.SeriesSpaceID, slug.EditionID)
	if err := getRequired(ctx, tx, editionEntry.Record, series.ErrInvalidSeries); err != nil {
		return series.Edition{}, err
	}
	if !validPersistedSeriesEdition(*editionEntry.Data, slug.SeriesSpaceID, slug.EditionID) ||
		!seriesEditionSlugMatchesEdition(slug, editionEntry.Data.Edition) {
		return series.Edition{}, series.ErrInvalidSeries
	}
	if err := validateEditionTargetClosure(ctx, tx, editionEntry.Data.Edition); err != nil {
		return series.Edition{}, err
	}
	return cloneSeriesEdition(editionEntry.Data.Edition), nil
}

func validateEditionTargetClosure(ctx context.Context, tx dal.ReadSession, edition series.Edition) error {
	if edition.Target == nil {
		return nil
	}
	competitionID := edition.Target.CompetitionID
	target := newSeriesEditionTargetEntry(competitionID)
	if err := getRequired(ctx, tx, target.Record, series.ErrInvalidSeries); err != nil {
		return err
	}
	if !validPersistedSeriesEditionTarget(*target.Data, competitionID) ||
		target.Data.Reference.SeriesSpaceID != edition.SpaceID || target.Data.Reference.EditionID != edition.ID {
		return series.ErrInvalidSeries
	}
	return validateEditionCompetition(ctx, tx, edition)
}

// validateEditionCompetition checks that the Competition that an Edition names
// exists and was created for it.
func validateEditionCompetition(ctx context.Context, tx dal.ReadSession, edition series.Edition) error {
	competitionID := edition.Target.CompetitionID
	competition, _, _, err := loadSourcedCompetition(ctx, tx, competitionID)
	if errors.Is(err, competios.ErrCompetitionNotFound) {
		return series.ErrInvalidSeries
	}
	if err != nil {
		return err
	}
	receipt := newCompetitionCreationReceiptEntry(competitionID)
	if err := getRequired(ctx, tx, receipt.Record, series.ErrInvalidSeries); err != nil {
		return err
	}
	if competition.OwnerSpaceID != competios.SpaceID(edition.SpaceID) ||
		!validPersistedCompetitionCreationReceipt(*receipt.Data, competitionID, competition.OwnerSpaceID) || !competios.ValidLoadedCompetitionCreation(competition, receipt.Data.Receipt) ||
		!series.ValidEditionCompetitionCreationReceipt(receipt.Data.Receipt, *edition.Target, edition.SpaceID) {
		return series.ErrInvalidSeries
	}
	return nil
}

func (r *Repository) GetCompetitionSeriesReference(
	ctx context.Context,
	competitionID competios.CompetitionID,
) (reference series.CompetitionSeriesReference, err error) {
	err = r.runSeriesReadonly(ctx, func(txCtx context.Context, tx dal.ReadTransaction) error {
		target := newSeriesEditionTargetEntry(competitionID)
		if getErr := getRequired(txCtx, tx, target.Record, series.ErrEditionNotFound); getErr != nil {
			return getErr
		}
		if !validPersistedSeriesEditionTarget(*target.Data, competitionID) {
			return series.ErrInvalidSeries
		}
		edition, _, loadErr := loadEdition(txCtx, tx, target.Data.Reference.SeriesSpaceID, target.Data.Reference.EditionID, series.ErrInvalidSeries)
		if loadErr != nil {
			return loadErr
		}
		if edition.Target == nil || edition.Target.CompetitionID != competitionID {
			return series.ErrInvalidSeries
		}
		reference = target.Data.Reference
		return validateEditionCompetition(txCtx, tx, edition)
	})
	if err != nil {
		return series.CompetitionSeriesReference{}, err
	}
	return reference, nil
}

func validPersistedSeriesEdition(value persistedSeriesEdition, spaceID series.SpaceID, editionID series.EditionID) bool {
	return value.SchemaVersion == referenceBootstrapSchemaVersion && value.Edition.SpaceID == spaceID && value.Edition.ID == editionID &&
		series.ValidatePersistedEdition(value.Edition) == nil
}

func validPersistedSeriesEditionSlug(value persistedSeriesEditionSlug, spaceID series.SpaceID, slug string) bool {
	return value.SchemaVersion == referenceBootstrapSchemaVersion && value.SeriesSpaceID == spaceID && value.Slug == slug &&
		slug != "" && series.ValidEditionSummaryPageRequest(spaceID, slug, 1) &&
		len(value.SeriesSpaceID) > 0 && len(value.SeriesSpaceID) <= series.MaxReferenceBootstrapSpaceIDLength &&
		len(value.EditionID) > 0 && len(value.EditionID) <= series.MaxReferenceBootstrapCommandIDLength &&
		len(value.Name) > 0 && len(value.Name) <= series.MaxReferenceBootstrapDisplayLength &&
		(value.TargetCompetitionID == "" || competios.ValidateCompetitionID(value.TargetCompetitionID) == nil)
}

func validPersistedSeriesEditionTarget(value persistedSeriesEditionTarget, competitionID competios.CompetitionID) bool {
	return value.SchemaVersion == referenceBootstrapSchemaVersion && value.CompetitionID == competitionID &&
		len(value.Reference.SeriesSpaceID) > 0 && len(value.Reference.SeriesSpaceID) <= series.MaxReferenceBootstrapSpaceIDLength &&
		len(value.Reference.EditionID) > 0 && len(value.Reference.EditionID) <= series.MaxReferenceBootstrapCommandIDLength
}

func validPersistedCompetitionCreationReceipt(
	value persistedCompetitionCreationReceipt,
	competitionID competios.CompetitionID,
	ownerSpaceID competios.SpaceID,
) bool {
	return value.SchemaVersion == referenceBootstrapSchemaVersion && value.CompetitionID == competitionID &&
		value.Receipt.Request.CompetitionID == competitionID && value.Receipt.Request.OwnerSpaceID == ownerSpaceID &&
		competios.ValidCompetitionCreationReceipt(value.Receipt)
}

func persistedSeriesEditionSlugFromEdition(edition series.Edition) persistedSeriesEditionSlug {
	return persistedSeriesEditionSlug{
		SchemaVersion: referenceBootstrapSchemaVersion,
		SeriesSpaceID: edition.SpaceID,
		Slug:          edition.Slug,
		EditionID:     edition.ID,
		Name:          edition.Name,
		TargetCompetitionID: func() competios.CompetitionID {
			if edition.Target != nil {
				return edition.Target.CompetitionID
			}
			return ""
		}(),
	}
}

func seriesEditionSlugMatchesEdition(value persistedSeriesEditionSlug, edition series.Edition) bool {
	if !validPersistedSeriesEditionSlug(value, edition.SpaceID, edition.Slug) {
		return false
	}
	summary, err := series.EditionSummaryFromEdition(edition)
	return err == nil && summary.Slug == value.Slug && summary.Name == value.Name &&
		value.EditionID == edition.ID &&
		((edition.Target == nil && value.TargetCompetitionID == "") || (edition.Target != nil && value.TargetCompetitionID == edition.Target.CompetitionID))
}

func cloneSeriesEdition(value series.Edition) series.Edition {
	value.Target = cloneEditionCompetitionBinding(value.Target)
	return value
}

func cloneEditionCompetitionBinding(value *series.EditionCompetitionBinding) *series.EditionCompetitionBinding {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

func (r *Repository) EnsureCompetitionCreation(
	ctx context.Context,
	competition *competios.Competition,
	receipt competios.CompetitionCreationReceipt,
) (stored *competios.Competition, created bool, err error) {
	receipt = competios.CloneCompetitionCreationReceipt(receipt)
	if competition == nil || competition.ID != receipt.Request.CompetitionID || competition.OwnerSpaceID != receipt.Request.OwnerSpaceID ||
		competios.IsDraftCompetitionID(competition.ID) || !competios.ValidCompetitionGenesisCandidate(competition, receipt) {
		return nil, false, competios.ErrInvalidCompetition
	}
	persisted, chunks, err := encodeCompetition(competition)
	if err != nil {
		return nil, false, err
	}
	err = r.runReadwrite(ctx, func(txCtx context.Context, tx dal.ReadwriteTransaction) error {
		stored, created, err = r.ensureCompetitionCreationInTransaction(txCtx, tx, competition, persisted, chunks, receipt)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return stored, created, nil
}

// competitionCreationClaim is the outcome of the read phase of protected
// Competition genesis. When existing is non-nil the Competition already
// exists and there is nothing left to write; otherwise the write phase must
// insert the receipt, the manifest and its chunks below.
type competitionCreationClaim struct {
	existing *competios.Competition
	receipt  persistedCompetitionCreationReceiptEntry
	manifest persistedCompetitionEntry
	chunks   [][]byte
	clone    *competios.Competition
}

// competitionCreationClaimResult reports the (stored, created) pair a caller
// of readCompetitionCreationInTransaction ultimately returns, without forcing
// every caller to branch on which half of the claim is populated.
func competitionCreationClaimResult(claim competitionCreationClaim) (stored *competios.Competition, created bool) {
	if claim.existing != nil {
		return claim.existing, false
	}
	return claim.clone, true
}

// readCompetitionCreationInTransaction performs every Get the protected
// Competition-genesis write needs — the authority fence, the existing-
// aggregate check and the existing-receipt check — and returns a claim ready
// to write. Firestore forbids reading after writing in a transaction, so
// callers must finish every other Get in their own transaction before calling
// writeCompetitionCreationInTransaction.
func (r *Repository) readCompetitionCreationInTransaction(
	txCtx context.Context,
	tx dal.ReadwriteTransaction,
	competition *competios.Competition,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
	receipt competios.CompetitionCreationReceipt,
) (competitionCreationClaim, error) {
	observedAt := r.referenceBootstrapNow()
	if !competios.ValidCompetitionCreationReceiptAt(receipt, observedAt) ||
		r.validateCompetitionCreationAuthority(txCtx, tx, receipt, observedAt) != nil {
		return competitionCreationClaim{}, competios.ErrInvalidCompetition
	}
	loaded, _, _, loadErr := loadSourcedCompetition(txCtx, tx, competition.ID)
	if loadErr != nil && !errors.Is(loadErr, competios.ErrCompetitionNotFound) {
		return competitionCreationClaim{}, loadErr
	}
	claim := newCompetitionCreationClaim(competition, persisted, chunks, receipt)
	existingReceipt := newCompetitionCreationReceiptEntry(competition.ID)
	if loaded == nil {
		// A receipt without its aggregate is a partial-write invariant violation.
		return claim, requireAbsent(txCtx, tx, existingReceipt.Record, competios.ErrInvalidCompetition)
	}
	if getErr := getRequired(txCtx, tx, existingReceipt.Record, competios.ErrInvalidCompetition); getErr != nil {
		return competitionCreationClaim{}, getErr
	}
	if !validPersistedCompetitionCreationReceipt(*existingReceipt.Data, loaded.ID, loaded.OwnerSpaceID) || !competios.ValidLoadedCompetitionCreation(loaded, existingReceipt.Data.Receipt) {
		return competitionCreationClaim{}, competios.ErrInvalidCompetition
	}
	return competitionCreationClaim{existing: loaded}, nil
}

// newCompetitionCreationClaim prepares the records of a new Competition.
func newCompetitionCreationClaim(competition *competios.Competition, persisted persistedCompetitionRecord, chunks [][]byte, receipt competios.CompetitionCreationReceipt) competitionCreationClaim {
	receiptEntry := newCompetitionCreationReceiptEntry(competition.ID)
	*receiptEntry.Data = persistedCompetitionCreationReceipt{
		SchemaVersion: referenceBootstrapSchemaVersion,
		CompetitionID: competition.ID,
		Receipt:       competios.CloneCompetitionCreationReceipt(receipt),
	}
	manifest := newPersistedCompetitionEntry(competition.ID)
	*manifest.Data = persisted
	// The competition was validated when it was encoded, so it can be cloned.
	clone, _ := competios.CloneCompetition(competition)
	return competitionCreationClaim{receipt: receiptEntry, manifest: manifest, chunks: chunks, clone: clone}
}

// writeCompetitionCreationInTransaction performs the writes gathered by
// readCompetitionCreationInTransaction. It is a no-op when the Competition
// already existed.
func (r *Repository) writeCompetitionCreationInTransaction(
	txCtx context.Context,
	tx dal.ReadwriteTransaction,
	competitionID competios.CompetitionID,
	claim competitionCreationClaim,
) error {
	if claim.existing != nil {
		return nil
	}
	if insertErr := tx.Insert(txCtx, claim.receipt.Record); insertErr != nil {
		return insertErr
	}
	if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterCompetitionReceiptWritePoint); hookErr != nil {
		return hookErr
	}
	if insertErr := tx.Insert(txCtx, claim.manifest.Record); insertErr != nil {
		return insertErr
	}
	if hookErr := r.failReferenceBootstrap(referenceBootstrapAfterCompetitionManifestWritePoint); hookErr != nil {
		return hookErr
	}
	return chunkWrite{
		key: func(index int) *record.Key { return competitionChunkKey(competitionID, index) }, chunks: claim.chunks,
		after: at(r.failReferenceBootstrap, referenceBootstrapAfterCompetitionChunkWritePoint),
	}.insert(txCtx, tx)
}

// ensureCompetitionCreationInTransaction is the single protected
// Competition-genesis write, run as one self-contained read phase followed by
// one write phase. Event creation instead calls the two phases directly
// (interleaved with its own reservation reads and writes) rather than
// restating the authority fence, the receipt rules and the source-integrity
// checks, so a Competition written under an Event is written exactly the way
// every other protected Competition is.
func (r *Repository) ensureCompetitionCreationInTransaction(
	txCtx context.Context,
	tx dal.ReadwriteTransaction,
	competition *competios.Competition,
	persisted persistedCompetitionRecord,
	chunks [][]byte,
	receipt competios.CompetitionCreationReceipt,
) (stored *competios.Competition, created bool, err error) {
	claim, err := r.readCompetitionCreationInTransaction(txCtx, tx, competition, persisted, chunks, receipt)
	if err != nil {
		return nil, false, err
	}
	if err = r.writeCompetitionCreationInTransaction(txCtx, tx, competition.ID, claim); err != nil {
		return nil, false, err
	}
	stored, created = competitionCreationClaimResult(claim)
	return stored, created, nil
}

var (
	_ series.ReferenceBootstrapLedger           = (*Repository)(nil)
	_ series.EditionRepository                  = (*Repository)(nil)
	_ series.EditionSlugIdentityRepository      = (*Repository)(nil)
	_ series.EditionTargetCompetitionRepository = (*Repository)(nil)
	_ competios.CompetitionCreationRepository   = (*Repository)(nil)
)
