package dal4competios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	organiserOperationPlansCollection = "organiserOperationPlans"
	organiserOperationPlanSchema      = 1
)

type OrganiserOperationPlanRepository struct{ DB dal.DB }

func NewOrganiserOperationPlanRepository(db dal.DB) *OrganiserOperationPlanRepository {
	return &OrganiserOperationPlanRepository{DB: db}
}

var _ competios.OrganiserOperationPlanRepository = (*OrganiserOperationPlanRepository)(nil)

type persistedOrganiserOperationPlan struct {
	Schema    int               `firestore:"schema"`
	SpaceID   competios.SpaceID `firestore:"spaceID"`
	EditionID string            `firestore:"editionID"`
	Version   int64             `firestore:"version"`
	Payload   []byte            `firestore:"payload"`
	SHA256    string            `firestore:"sha256"`
}

type persistedOrganiserOperationPlanEntry = record.DataWithID[string, *persistedOrganiserOperationPlan]

func organiserOperationPlanID(spaceID competios.SpaceID, editionID string) string {
	digest := sha256.Sum256([]byte("competios:organiser-operation-plan:v1\x00" + string(spaceID) + "\x00" + editionID))
	return hex.EncodeToString(digest[:])
}

func organiserOperationPlanKey(spaceID competios.SpaceID, editionID string) *record.Key {
	return record.NewKeyWithParentAndID(extensionKey(), organiserOperationPlansCollection, organiserOperationPlanID(spaceID, editionID))
}

func newOrganiserOperationPlanEntry(spaceID competios.SpaceID, editionID string) persistedOrganiserOperationPlanEntry {
	return record.NewDataWithID(organiserOperationPlanID(spaceID, editionID), organiserOperationPlanKey(spaceID, editionID), new(persistedOrganiserOperationPlan))
}

func (r *OrganiserOperationPlanRepository) CreateOrganiserOperationPlan(ctx context.Context, value *competios.OrganiserOperationPlan) error {
	if r == nil || r.DB == nil {
		return competios.ErrPortNotConfigured
	}
	if value == nil || value.Validate() != nil {
		return competios.ErrInvalidCommand
	}
	return r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newOrganiserOperationPlanEntry(value.SeriesSpaceID, value.EditionID)
		if err := requireAbsent(ctx, tx, entry.Record, competios.ErrCommandConflict); err != nil {
			return err
		}
		return storeEncoded(ctx, inserting(tx), entry, encodeOrganiserOperationPlan, value)
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
}

func (r *OrganiserOperationPlanRepository) GetOrganiserOperationPlan(ctx context.Context, spaceID competios.SpaceID, editionID string) (*competios.OrganiserOperationPlan, error) {
	if r == nil || r.DB == nil || spaceID == "" || editionID == "" {
		return nil, competios.ErrInvalidCommand
	}
	var result *competios.OrganiserOperationPlan
	err := r.DB.RunReadonlyTransaction(ctx, func(ctx context.Context, tx dal.ReadTransaction) error {
		entry := newOrganiserOperationPlanEntry(spaceID, editionID)
		if err := getRequired(ctx, tx, entry.Record, contract4competios.ErrNotFound); err != nil {
			return err
		}
		var err error
		result, err = decodeOrganiserOperationPlan(*entry.Data, spaceID, editionID)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return committed(result, err)
}

func (r *OrganiserOperationPlanRepository) UpdateOrganiserOperationPlan(ctx context.Context, spaceID competios.SpaceID, editionID string, update func(*competios.OrganiserOperationPlan) error) (*competios.OrganiserOperationPlan, error) {
	if r == nil || r.DB == nil || spaceID == "" || editionID == "" || update == nil {
		return nil, competios.ErrInvalidCommand
	}
	var result *competios.OrganiserOperationPlan
	err := r.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := newOrganiserOperationPlanEntry(spaceID, editionID)
		if err := getRequired(ctx, tx, entry.Record, contract4competios.ErrNotFound); err != nil {
			return err
		}
		candidate, err := decodeOrganiserOperationPlan(*entry.Data, spaceID, editionID)
		if err != nil {
			return err
		}
		version := candidate.Version
		if err := update(candidate); err != nil {
			return err
		}
		if candidate.SeriesSpaceID != spaceID || candidate.EditionID != editionID || candidate.Version != version+1 {
			return competios.ErrInvalidCommand
		}
		if err := storeEncoded(ctx, tx.Set, entry, encodeOrganiserOperationPlan, candidate); err != nil {
			return err
		}
		result, err = competios.CloneOrganiserOperationPlan(candidate)
		return err
	}, dal.TxWithIsolationLevel(dal.TxSerializable))
	return committed(result, err)
}

func encodeOrganiserOperationPlan(value *competios.OrganiserOperationPlan) (persistedOrganiserOperationPlan, error) {
	payload, digest, err := sealJSON(value, value.Validate() == nil, competios.MaxOrganiserOperationPlanBytes, competios.ErrInvalidCommand)
	if err != nil {
		return persistedOrganiserOperationPlan{}, err
	}
	return persistedOrganiserOperationPlan{
		Schema: organiserOperationPlanSchema, SpaceID: value.SeriesSpaceID, EditionID: value.EditionID, Version: value.Version,
		Payload: payload, SHA256: digest,
	}, nil
}

func decodeOrganiserOperationPlan(value persistedOrganiserOperationPlan, spaceID competios.SpaceID, editionID string) (*competios.OrganiserOperationPlan, error) {
	if value.Schema != organiserOperationPlanSchema || value.SpaceID != spaceID || value.EditionID != editionID || value.Version < 1 {
		return nil, competios.ErrInvalidCommand
	}
	var result competios.OrganiserOperationPlan
	if !openJSON(value.Payload, value.SHA256, competios.MaxOrganiserOperationPlanBytes, &result) || result.SeriesSpaceID != spaceID || result.EditionID != editionID || result.Version != value.Version || result.Validate() != nil {
		return nil, competios.ErrInvalidCommand
	}
	return competios.CloneOrganiserOperationPlan(&result)
}
