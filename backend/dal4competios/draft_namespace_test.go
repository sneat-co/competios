package dal4competios

import (
	"context"

	"github.com/sneat-co/competios/backend/competios"
)

// loadDraftScopedCommandNamespace reads a sealed namespace with its pages.
// Only tests do: commands need no more than the manifest.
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
