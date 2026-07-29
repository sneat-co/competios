package matchups

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

const chessRaidersContractGameID matchupscontract.GameID = "chess-raiders"

// DraftApplicationService is the authenticated, free-only Milestone 1
// application adapter. It depends only on trusted ports and the aggregate
// repositories; surface adapters import matchupscontract instead.
type DraftApplicationService struct {
	drafts       DraftRepository
	multiDrafts  MultiDraftRepository
	rulesetPins  DraftRulesetPinReader
	results      DraftCommandResultReader
	competitions Repository
	authority    DraftAuthority
	rulesets     DraftRulesetProvider
	clock        DraftClock
}

func NewDraftApplicationService(
	drafts DraftRepository,
	competitions Repository,
	authority DraftAuthority,
	rulesets DraftRulesetProvider,
	clock DraftClock,
) (*DraftApplicationService, error) {
	if drafts == nil || competitions == nil || authority == nil || rulesets == nil {
		return nil, ErrPortNotConfigured
	}
	if clock == nil {
		clock = time.Now
	}
	var multiDrafts MultiDraftRepository
	if capable, ok := drafts.(MultiDraftRepository); ok {
		multiDrafts = capable
	}
	var rulesetPins DraftRulesetPinReader
	if capable, ok := drafts.(DraftRulesetPinReader); ok {
		rulesetPins = capable
	}
	var results DraftCommandResultReader
	if capable, ok := drafts.(DraftCommandResultReader); ok {
		results = capable
	}
	return &DraftApplicationService{
		drafts:       drafts,
		multiDrafts:  multiDrafts,
		rulesetPins:  rulesetPins,
		results:      results,
		competitions: competitions,
		authority:    authority,
		rulesets:     rulesets,
		clock:        clock,
	}, nil
}

var _ matchupscontract.DraftApplication = (*DraftApplicationService)(nil)
var _ matchupscontract.MultiDraftApplication = (*DraftApplicationService)(nil)

func (s *DraftApplicationService) GetCapabilities(
	ctx context.Context,
	request matchupscontract.CapabilitiesRequest,
) (matchupscontract.CapabilitiesProjection, error) {
	if _, err := s.resolveAuthenticated(ctx, request.Caller); err != nil {
		return matchupscontract.CapabilitiesProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return matchupscontract.CapabilitiesProjection{}, matchupscontract.ErrNotFound
	}
	approved, err := s.rulesets.ApprovedChessRaiders(ctx)
	if err != nil {
		return matchupscontract.CapabilitiesProjection{}, err
	}
	if strings.TrimSpace(approved.Version) == "" {
		return matchupscontract.CapabilitiesProjection{}, ErrInvalidDraft
	}
	defaults := matchupscontract.DefaultChessRaidersDraftContent(matchupscontract.RulesetVersion(approved.Version))
	format, err := milestoneOneFixedKnockoutCapability()
	if err != nil {
		return matchupscontract.CapabilitiesProjection{}, err
	}
	return matchupscontract.CapabilitiesProjection{
		Games: []matchupscontract.GameCapability{{
			GameID:              chessRaidersContractGameID,
			DisplayName:         "Chess Raiders",
			Rulesets:            []matchupscontract.RulesetCapability{{RulesetVersion: matchupscontract.RulesetVersion(approved.Version), DisplayName: approved.DisplayName}},
			FormatTemplateIDs:   []matchupscontract.FormatTemplateID{matchupscontract.FormatTemplateFixedKnockout},
			DefaultDraftContent: &defaults,
		}},
		Formats:       []matchupscontract.FormatCapability{format},
		EconomicModes: matchupscontract.FreeOnlyEconomicModeCapabilities(),
	}, nil
}

func (s *DraftApplicationService) StartOrResumeDraft(
	ctx context.Context,
	command matchupscontract.StartOrResumeDraftCommand,
) (matchupscontract.DraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID {
		return matchupscontract.DraftOutcome{}, matchupscontract.ErrInvalidTransition
	}
	if command.Metadata.CommandID == "" {
		return matchupscontract.DraftOutcome{}, ErrInvalidDraftCommand
	}
	now := s.now()
	candidateID := deterministicDraftID(principal, command.GameID, command.Metadata.CommandID)
	rulesetVersion := ""
	// A command-keyed result lookup is a pure historical read. It covers the
	// important case where a normal-start command resumed an existing primary,
	// so its deterministic candidate was never created and cannot supply a pin.
	if s.results != nil {
		receipt, receiptErr := s.results.GetDraftCreationReceipt(
			ctx,
			principal,
			string(command.GameID),
			DraftCreationActionStartOrResume,
			string(command.Metadata.CommandID),
		)
		if receiptErr == nil {
			canonical, _, canonicalErr := DraftCreationCommandFromReceipt(string(command.GameID), receipt)
			if canonicalErr != nil {
				return matchupscontract.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return matchupscontract.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// Resolve the deterministic candidate through a pure historical-pin read.
	// A durable replay must not list or lifecycle-project drafts before the
	// repository command evaluates its own authority and expiry ordering.
	if s.rulesetPins != nil {
		pin, pinErr := s.rulesetPins.GetDraftRulesetPin(ctx, principal, candidateID)
		if pinErr == nil {
			rulesetVersion = pin
		} else if !errors.Is(pinErr, ErrDraftNotFound) {
			return matchupscontract.DraftOutcome{}, mapDraftApplicationError(pinErr)
		}
	}
	// A new normal start resumes an active primary when one exists. M2 has a
	// focused primary-slot read. An M1-only repository deliberately falls
	// through to the provider and lets its atomic command canonicalise an
	// existing primary or durable replay: the legacy ListDrafts surface
	// lifecycle-projects expiry and is therefore not a safe command preflight.
	if rulesetVersion == "" && s.multiDrafts != nil {
		primary, primaryErr := s.multiDrafts.GetPrimaryDraft(ctx, principal, string(command.GameID), now)
		if primaryErr == nil {
			rulesetVersion = primary.RulesetVersion
		} else if !errors.Is(primaryErr, ErrDraftNotFound) {
			return matchupscontract.DraftOutcome{}, mapDraftApplicationError(primaryErr)
		}
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return matchupscontract.DraftOutcome{}, providerErr
		}
		if strings.TrimSpace(approved.Version) == "" {
			return matchupscontract.DraftOutcome{}, ErrInvalidDraft
		}
		rulesetVersion = approved.Version
	}
	result, err := s.drafts.StartOrResumeDraft(ctx, StartOrResumeDraftCommand{
		CommandID:      string(command.Metadata.CommandID),
		Principal:      principal,
		GameID:         string(command.GameID),
		RulesetVersion: rulesetVersion,
		DraftID:        candidateID,
	}, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, principal, string(command.GameID), DraftCreationActionStartOrResume, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) CreateAdditionalDraft(ctx context.Context, command matchupscontract.CreateAdditionalDraftCommand) (matchupscontract.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return matchupscontract.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID || command.Metadata.CommandID == "" {
		return matchupscontract.DraftOutcome{}, matchupscontract.ErrInvalidTransition
	}
	now := s.now()
	candidateID := deterministicAdditionalDraftID(principal, command.GameID, command.Metadata.CommandID)
	rulesetVersion := ""
	if s.results != nil {
		receipt, receiptErr := s.results.GetDraftCreationReceipt(
			ctx,
			principal,
			string(command.GameID),
			DraftCreationActionAdditional,
			string(command.Metadata.CommandID),
		)
		if receiptErr == nil {
			canonical, _, canonicalErr := DraftCreationCommandFromReceipt(string(command.GameID), receipt)
			if canonicalErr != nil {
				return matchupscontract.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return matchupscontract.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// MultiDraftRepository includes the pure pin reader, so an exact replay
	// reaches no lifecycle-projecting preflight operation.
	pin, pinErr := s.rulesetPins.GetDraftRulesetPin(ctx, principal, candidateID)
	if pinErr == nil {
		rulesetVersion = pin
	} else if !errors.Is(pinErr, ErrDraftNotFound) {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(pinErr)
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return matchupscontract.DraftOutcome{}, providerErr
		}
		rulesetVersion = approved.Version
	}
	if strings.TrimSpace(rulesetVersion) == "" {
		return matchupscontract.DraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.multiDrafts.CreateAdditionalDraft(ctx, CreateAdditionalDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, GameID: string(command.GameID), RulesetVersion: rulesetVersion, DraftID: candidateID}, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, principal, string(command.GameID), DraftCreationActionAdditional, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) MakePrimaryDraft(ctx context.Context, command matchupscontract.MakePrimaryDraftCommand) (matchupscontract.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return matchupscontract.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	now := s.now()
	result, err := s.multiDrafts.MakePrimaryDraft(ctx, MakePrimaryDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, Target: DraftID(command.DraftID), ExpectedAggregateVersion: expected}, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) GetDraft(
	ctx context.Context,
	request matchupscontract.GetDraftRequest,
) (matchupscontract.DraftProjection, error) {
	principal, err := s.resolveAuthenticated(ctx, request.Caller)
	if err != nil {
		return matchupscontract.DraftProjection{}, err
	}
	now := s.now()
	draft, err := s.drafts.GetDraft(ctx, principal, DraftID(request.DraftID), now)
	if err != nil {
		return matchupscontract.DraftProjection{}, mapDraftApplicationError(err)
	}
	return projectDraft(draft), nil
}

func (s *DraftApplicationService) ListDrafts(
	ctx context.Context,
	request matchupscontract.ListDraftsRequest,
) (matchupscontract.DraftListProjection, error) {
	principal, err := s.resolveAuthenticated(ctx, request.Caller)
	if err != nil {
		return matchupscontract.DraftListProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return matchupscontract.DraftListProjection{}, matchupscontract.ErrNotFound
	}
	now := s.now()
	drafts, err := s.drafts.ListDrafts(ctx, principal, now)
	if err != nil {
		return matchupscontract.DraftListProjection{}, mapDraftApplicationError(err)
	}
	primaryGameID := string(request.GameID)
	if primaryGameID == "" {
		primaryGameID = string(chessRaidersContractGameID)
	}
	primary, primaryErr := s.getPrimaryDraft(ctx, principal, primaryGameID, drafts, now)
	if primaryErr != nil && !errors.Is(primaryErr, ErrDraftNotFound) {
		return matchupscontract.DraftListProjection{}, mapDraftApplicationError(primaryErr)
	}
	projection := matchupscontract.DraftListProjection{Drafts: make([]matchupscontract.DraftProjection, 0, len(drafts))}
	for _, draft := range drafts {
		if request.GameID != "" && string(request.GameID) != draft.GameID {
			continue
		}
		isPrimary := primary != nil && draft.ID == primary.ID
		item := projectDraft(draft)
		if draft.State == DraftStateActive && !isPrimary {
			item.AvailableActions = append(item.AvailableActions, matchupscontract.DraftActionMakePrimary)
		}
		projection.Drafts = append(projection.Drafts, item)
		if isPrimary {
			projection.PrimaryDraftID = item.DraftID
		}
	}
	return projection, nil
}

func (s *DraftApplicationService) getPrimaryDraft(
	ctx context.Context,
	principal DraftPrincipal,
	gameID string,
	ownedDrafts []*Draft,
	now time.Time,
) (*Draft, error) {
	if s.multiDrafts != nil {
		return s.multiDrafts.GetPrimaryDraft(ctx, principal, gameID, now)
	}
	var primary *Draft
	for _, draft := range ownedDrafts {
		if draft == nil || draft.GameID != gameID || draft.State != DraftStateActive {
			continue
		}
		if primary != nil {
			return nil, ErrInvalidDraft
		}
		primary = draft
	}
	if primary == nil {
		return nil, ErrDraftNotFound
	}
	return primary, nil
}

func (s *DraftApplicationService) UpdateDraft(
	ctx context.Context,
	command matchupscontract.UpdateDraftCommand,
) (matchupscontract.DraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	patch, err := translateDraftPatch(command.Patch)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	result, err := s.drafts.UpdateDraft(ctx, DraftUpdateCommand{
		CommandID:                string(command.Metadata.CommandID),
		Principal:                principal,
		Target:                   DraftID(command.DraftID),
		ExpectedAggregateVersion: expected,
		Patch:                    patch,
	}, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) AbandonDraft(
	ctx context.Context,
	command matchupscontract.AbandonDraftCommand,
) (matchupscontract.DraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return matchupscontract.DraftOutcome{}, err
	}
	result, err := s.drafts.AbandonDraft(ctx, DraftAbandonCommand{
		CommandID:                string(command.Metadata.CommandID),
		Principal:                principal,
		Target:                   DraftID(command.DraftID),
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) SubmitDraft(
	ctx context.Context,
	command matchupscontract.SubmitDraftCommand,
) (matchupscontract.SubmitDraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, err
	}
	// This read is after authority resolution and before the atomic repository
	// submit. The provider call below remains outside that transaction.
	draft, err := s.drafts.GetDraft(ctx, principal, DraftID(command.DraftID), now)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	if draft.GameID != string(chessRaidersContractGameID) {
		return matchupscontract.SubmitDraftOutcome{}, matchupscontract.ErrInvalidTransition
	}
	// GetDraft projects an authorised expiry durably. Terminal lifecycle state
	// is therefore authoritative and must be returned before consulting the
	// mutable ruleset provider. A submitted draft may be an exact replay and
	// must likewise reach its receipt during provider rotation or outage.
	switch draft.State {
	case DraftStateExpired:
		return matchupscontract.SubmitDraftOutcome{}, matchupscontract.ErrDraftExpired
	case DraftStateAbandoned:
		return matchupscontract.SubmitDraftOutcome{}, matchupscontract.ErrInvalidTransition
	case DraftStateActive:
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return matchupscontract.SubmitDraftOutcome{}, err
		}
	case DraftStateSubmitted:
		// Repository receipt evaluation below is the authoritative replay gate.
	default:
		return matchupscontract.SubmitDraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.drafts.SubmitDraft(ctx, DraftSubmitCommand{
		CommandID:                string(command.Metadata.CommandID),
		Principal:                principal,
		Target:                   DraftID(command.DraftID),
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	committedDraft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result.Draft, now)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.projectSubmissionCompetition(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.SubmitDraftOutcome{
		Draft:       committedDraft,
		Competition: competition,
		Replayed:    result.Replayed,
	}, nil
}

// projectStartOutcome and projectMutationOutcome prefer the durable semantic
// snapshot. Snapshot-less compatibility receipts are reconstructed from
// immutable draft history; they must never load and project a later aggregate
// state.
func (s *DraftApplicationService) projectStartOutcome(ctx context.Context, principal DraftPrincipal, gameID string, action DraftCreationAction, commandID string, outcome StartOrResumeDraftOutcome, now time.Time) (matchupscontract.DraftProjection, error) {
	if s.results != nil {
		receipt, err := s.results.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
		if err != nil {
			return matchupscontract.DraftProjection{}, err
		}
		if !sameStartOutcome(outcome, receipt.Receipt.Outcome) || receipt.Snapshot == nil {
			return matchupscontract.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(receipt.Snapshot), nil
	}
	draft, err := s.drafts.GetDraft(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return matchupscontract.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, outcome)
	if err != nil {
		return matchupscontract.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectMutationOutcome(ctx context.Context, principal DraftPrincipal, target DraftID, commandID string, outcome DraftMutationOutcome, now time.Time) (matchupscontract.DraftProjection, error) {
	if s.results != nil {
		result, err := s.results.GetDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return matchupscontract.DraftProjection{}, err
		}
		if !sameMutationOutcome(outcome, result.Outcome) || result.Snapshot == nil {
			return matchupscontract.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(result.Snapshot), nil
	}
	draft, err := s.drafts.GetDraft(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return matchupscontract.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, outcome)
	if err != nil {
		return matchupscontract.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectSubmissionCompetition(ctx context.Context, principal DraftPrincipal, target DraftID, commandID string, outcome DraftSubmissionOutcome, now time.Time) (matchupscontract.CompetitionProjection, error) {
	if s.results != nil {
		result, err := s.results.GetDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return matchupscontract.CompetitionProjection{}, err
		}
		if !sameMutationOutcome(outcome.Draft, result.Outcome) || result.CompetitionSnapshot == nil || result.CompetitionSnapshot.OwnerSpaceID != principal.SpaceID {
			return matchupscontract.CompetitionProjection{}, ErrInvalidDraft
		}
		return projectCompetitionSnapshot(result.CompetitionSnapshot), nil
	}
	draft, err := s.drafts.GetDraft(ctx, principal, outcome.Draft.DraftID, now)
	if err != nil {
		return matchupscontract.CompetitionProjection{}, err
	}
	snapshot, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, outcome.Draft)
	if err != nil || snapshot.OwnerSpaceID != principal.SpaceID {
		return matchupscontract.CompetitionProjection{}, ErrInvalidDraft
	}
	return projectCompetitionSnapshot(snapshot), nil
}

func sameStartOutcome(returned, persisted StartOrResumeDraftOutcome) bool {
	return returned.DraftID == persisted.DraftID &&
		returned.AggregateVersion == persisted.AggregateVersion &&
		returned.ContentRevision == persisted.ContentRevision &&
		returned.ExpiresAt.Equal(persisted.ExpiresAt)
}

func sameMutationOutcome(returned, persisted DraftMutationOutcome) bool {
	return returned.DraftID == persisted.DraftID &&
		returned.State == persisted.State &&
		returned.CompetitionID == persisted.CompetitionID &&
		returned.AggregateVersion == persisted.AggregateVersion &&
		returned.ContentRevision == persisted.ContentRevision &&
		returned.ExpiresAt.Equal(persisted.ExpiresAt)
}

func (s *DraftApplicationService) resolveAuthenticated(ctx context.Context, caller matchupscontract.CallerContext) (DraftPrincipal, error) {
	principal, err := s.authority.ResolveDraftPrincipal(ctx, caller)
	if err != nil || caller.Principal.Kind != matchupscontract.PrincipalAuthenticated || caller.Principal.ActorID == "" || ValidateDraftPrincipal(principal) != nil {
		return DraftPrincipal{}, matchupscontract.ErrNotFound
	}
	return principal, nil
}

func (s *DraftApplicationService) now() time.Time { return s.clock().UTC() }

func deterministicDraftID(principal DraftPrincipal, gameID matchupscontract.GameID, commandID matchupscontract.CommandID) DraftID {
	// The candidate contains only resolved trusted context and the durable start
	// command. A repository's primary-slot operation still decides whether an
	// existing active draft wins a concurrent normal start.
	sum := sha256.Sum256([]byte("matchups:draft-start:v1\x00" + principal.Subject + "\x00" + string(principal.SpaceID) + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func deterministicAdditionalDraftID(principal DraftPrincipal, gameID matchupscontract.GameID, commandID matchupscontract.CommandID) DraftID {
	sum := sha256.Sum256([]byte("matchups:draft-additional:v1\x00" + principal.Subject + "\x00" + string(principal.SpaceID) + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func parseOpaqueVersion(value matchupscontract.AggregateVersion, prefix byte) (int64, error) {
	encoded := string(value)
	if len(encoded) < 2 || encoded[0] != prefix {
		return 0, ErrInvalidDraftCommand
	}
	parsed, err := strconv.ParseInt(encoded[1:], 10, 64)
	if err != nil || parsed < 1 || encoded != string(prefix)+strconv.FormatInt(parsed, 10) {
		return 0, ErrInvalidDraftCommand
	}
	return parsed, nil
}

func opaqueAggregateVersion(version int64) matchupscontract.AggregateVersion {
	return matchupscontract.AggregateVersion(fmt.Sprintf("v%d", version))
}

func opaqueContentRevision(revision int64) matchupscontract.ContentRevision {
	return matchupscontract.ContentRevision(fmt.Sprintf("r%d", revision))
}

// milestoneOneFixedKnockoutCapability projects the generic contract helper
// onto the only format control this delivery slice can edit. Later slices may
// advertise further helper options, but clients must not infer them now.
func milestoneOneFixedKnockoutCapability() (matchupscontract.FormatCapability, error) {
	capability := matchupscontract.FixedKnockoutFormatCapability()
	for _, option := range capability.CapacityOptions {
		if option.Rounds == 2 && option.Capacity == 4 {
			capability.CapacityOptions = []matchupscontract.FormatCapacityOption{option}
			return capability, nil
		}
	}
	return matchupscontract.FormatCapability{}, ErrInvalidDraft
}

func translateDraftPatch(patch matchupscontract.DraftPatch) (DraftPatch, error) {
	if patch.GameID != nil || patch.RulesetVersion != nil || patch.ParticipantKind != nil || patch.Format != nil ||
		patch.SeedingPolicy != nil || patch.SchedulingPolicy != nil || patch.EconomicMode != nil {
		return DraftPatch{}, matchupscontract.ErrInvalidTransition
	}
	translated := DraftPatch{Title: patch.Title}
	if patch.Visibility != nil {
		value, ok := visibilityFromContract(*patch.Visibility)
		if !ok {
			return DraftPatch{}, matchupscontract.ErrInvalidTransition
		}
		translated.Visibility = &value
	}
	if patch.EnrolmentPolicy != nil {
		value, ok := enrollmentPolicyFromContract(*patch.EnrolmentPolicy)
		if !ok {
			return DraftPatch{}, matchupscontract.ErrInvalidTransition
		}
		translated.EnrollmentPolicy = &value
	}
	if translated.Title == nil && translated.Visibility == nil && translated.EnrollmentPolicy == nil {
		return DraftPatch{}, matchupscontract.ErrInvalidTransition
	}
	return translated, nil
}

func projectDraft(draft *Draft) matchupscontract.DraftProjection {
	capacity, _ := draft.Content.Format.RequiredEntries()
	projection := matchupscontract.DraftProjection{
		DraftID:          matchupscontract.DraftID(draft.ID),
		AggregateVersion: opaqueAggregateVersion(draft.AggregateVersion),
		ContentRevision:  opaqueContentRevision(draft.ContentRevision),
		State:            draftStateToContract(draft.State),
		OwnerKind:        matchupscontract.PrincipalAuthenticated,
		OwningSpaceID:    matchupscontract.SpaceID(draft.OwnerSpaceID),
		Content:          projectDraftContent(draft),
		Capacity:         uint16(capacity),
		CreatedAt:        draft.CreatedAt,
		UpdatedAt:        draft.LastMutation,
		ExpiresAt:        draft.ExpiresAt,
	}
	if draft.CompetitionID != "" {
		projection.SubmittedCompetitionID = matchupscontract.CompetitionID(draft.CompetitionID)
	}
	if draft.State == DraftStateActive {
		projection.AvailableActions = []matchupscontract.DraftAction{matchupscontract.DraftActionEdit, matchupscontract.DraftActionSubmit, matchupscontract.DraftActionAbandon}
	}
	return projection
}

func projectDraftSnapshot(snapshot *DraftOutcomeSnapshot) matchupscontract.DraftProjection {
	if snapshot == nil {
		return matchupscontract.DraftProjection{}
	}
	capacity, _ := snapshot.Content.Format.RequiredEntries()
	projection := matchupscontract.DraftProjection{
		DraftID:          matchupscontract.DraftID(snapshot.DraftID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.ContentRevision),
		State:            draftStateToContract(snapshot.State),
		OwnerKind:        matchupscontract.PrincipalAuthenticated,
		OwningSpaceID:    matchupscontract.SpaceID(snapshot.OwnerSpaceID),
		Content:          projectDraftContentSnapshot(snapshot),
		Capacity:         uint16(capacity),
		CreatedAt:        snapshot.CreatedAt,
		UpdatedAt:        snapshot.LastMutation,
		ExpiresAt:        snapshot.ExpiresAt,
	}
	if snapshot.CompetitionID != "" {
		projection.SubmittedCompetitionID = matchupscontract.CompetitionID(snapshot.CompetitionID)
	}
	if snapshot.State == DraftStateActive {
		projection.AvailableActions = []matchupscontract.DraftAction{matchupscontract.DraftActionEdit, matchupscontract.DraftActionSubmit, matchupscontract.DraftActionAbandon}
	}
	return projection
}

func projectDraftContent(draft *Draft) matchupscontract.DraftContent {
	return projectDraftContentFields(draft.Content, draft.GameID, draft.RulesetVersion)
}

func projectDraftContentSnapshot(snapshot *DraftOutcomeSnapshot) matchupscontract.DraftContent {
	return projectDraftContentFields(snapshot.Content, snapshot.GameID, snapshot.RulesetVersion)
}

func projectDraftContentFields(content DraftContent, gameID, rulesetVersion string) matchupscontract.DraftContent {
	return matchupscontract.DraftContent{
		Title:            content.Title,
		GameID:           matchupscontract.GameID(gameID),
		RulesetVersion:   matchupscontract.RulesetVersion(rulesetVersion),
		ParticipantKind:  participantKindToContract(content.ParticipantKind),
		Visibility:       visibilityToContract(content.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(content.EnrollmentPolicy),
		Format:           formatToContract(content.Format),
		SeedingPolicy:    matchupscontract.SeedingRandom,
		SchedulingPolicy: matchupscontract.SchedulingAfterDraw,
		EconomicMode:     matchupscontract.EconomicModeFree,
	}
}

func projectCompetitionSnapshot(snapshot *CompetitionOutcomeSnapshot) matchupscontract.CompetitionProjection {
	capacity, _ := snapshot.Format.RequiredEntries()
	return matchupscontract.CompetitionProjection{
		CompetitionID:    matchupscontract.CompetitionID(snapshot.CompetitionID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.AggregateVersion),
		State:            competitionStateToContract(snapshot.State),
		Title:            snapshot.Title,
		GameID:           matchupscontract.GameID(snapshot.GameID),
		RulesetVersion:   matchupscontract.RulesetVersion(snapshot.RulesetVersion),
		ParticipantKind:  participantKindToContract(snapshot.ParticipantKind),
		Visibility:       visibilityToContract(snapshot.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(snapshot.EnrollmentPolicy),
		Format:           formatToContract(snapshot.Format),
		Capacity:         uint16(capacity),
		EnrolledCount:    uint16(snapshot.EnrolledCount),
		WaitlistedCount:  uint16(snapshot.WaitlistedCount),
		EnrolmentLocked:  snapshot.State != CompetitionStatusEnrolling,
	}
}

func draftStateToContract(state DraftState) matchupscontract.DraftState {
	switch state {
	case DraftStateActive:
		return matchupscontract.DraftActive
	case DraftStateSubmitted:
		return matchupscontract.DraftSubmitted
	case DraftStateAbandoned:
		return matchupscontract.DraftAbandoned
	case DraftStateExpired:
		return matchupscontract.DraftExpired
	default:
		return ""
	}
}

func participantKindToContract(kind ParticipantKind) matchupscontract.ParticipantKind {
	if kind == ParticipantKindTeam {
		return matchupscontract.ParticipantTeam
	}
	return matchupscontract.ParticipantIndividual
}

func visibilityToContract(visibility Visibility) matchupscontract.Visibility {
	if visibility == VisibilityUnlisted {
		return matchupscontract.VisibilityUnlisted
	}
	return matchupscontract.VisibilityPublic
}

func visibilityFromContract(visibility matchupscontract.Visibility) (Visibility, bool) {
	switch visibility {
	case matchupscontract.VisibilityPublic:
		return VisibilityPublic, true
	case matchupscontract.VisibilityUnlisted:
		return VisibilityUnlisted, true
	default:
		return "", false
	}
}

func enrollmentPolicyToContract(policy EnrollmentPolicy) matchupscontract.EnrolmentPolicy {
	switch policy {
	case EnrollmentPolicyOpen:
		return matchupscontract.EnrolmentOpen
	case EnrollmentPolicyApprovalRequired:
		return matchupscontract.EnrolmentApprovalRequired
	case EnrollmentPolicyInviteOnly:
		return matchupscontract.EnrolmentInviteOnly
	default:
		return ""
	}
}

func enrollmentPolicyFromContract(policy matchupscontract.EnrolmentPolicy) (EnrollmentPolicy, bool) {
	switch policy {
	case matchupscontract.EnrolmentOpen:
		return EnrollmentPolicyOpen, true
	case matchupscontract.EnrolmentApprovalRequired:
		return EnrollmentPolicyApprovalRequired, true
	case matchupscontract.EnrolmentInviteOnly:
		return EnrollmentPolicyInviteOnly, true
	default:
		return "", false
	}
}

func formatToContract(format Format) matchupscontract.FormatSelection {
	if format.Kind == FormatKindPreferans9 {
		return matchupscontract.FormatSelection{TemplateID: matchupscontract.FormatTemplatePreferans9}
	}
	return matchupscontract.FormatSelection{TemplateID: matchupscontract.FormatTemplateFixedKnockout, Parameters: matchupscontract.FormatParameters{Rounds: uint8(format.KnockoutRounds)}}
}

func competitionStateToContract(status CompetitionStatus) matchupscontract.CompetitionState {
	switch status {
	case CompetitionStatusEnrolling:
		return matchupscontract.CompetitionEnrolling
	case CompetitionStatusLocked:
		return matchupscontract.CompetitionLocked
	case CompetitionStatusActive:
		return matchupscontract.CompetitionInProgress
	case CompetitionStatusCompleted:
		return matchupscontract.CompetitionCompleted
	case CompetitionStatusCancelled:
		return matchupscontract.CompetitionCancelled
	default:
		return ""
	}
}

func mapDraftApplicationError(err error) error {
	// Application entrypoints call this only after resolving current authority.
	// Therefore a typed stale error may reveal the current opaque version here;
	// callers that fail authority receive ErrNotFound before this mapper runs.
	var staleVersion *DraftStaleVersionError
	if errors.As(err, &staleVersion) {
		return &matchupscontract.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(staleVersion.CurrentVersion()),
		}
	}
	switch {
	case errors.Is(err, ErrDraftNotFound), errors.Is(err, ErrDraftUnauthorized):
		return matchupscontract.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return matchupscontract.ErrCommandConflict
	case errors.Is(err, ErrDraftExpired):
		return matchupscontract.ErrDraftExpired
	case errors.Is(err, ErrDraftClosed):
		return matchupscontract.ErrInvalidTransition
	default:
		return err
	}
}
