package competios

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competioscontract"
)

const chessRaidersContractGameID competioscontract.GameID = "chess-raiders"

// DraftApplicationService is the authenticated, free-only Milestone 1
// application adapter. It depends only on trusted ports and the aggregate
// repositories; surface adapters import competioscontract instead.
type DraftApplicationService struct {
	drafts               DraftRepository
	multiDrafts          MultiDraftRepository
	provisionalDrafts    ProvisionalDraftRepository
	rulesetPins          DraftRulesetPinReader
	results              DraftCommandResultReader
	competitions         Repository
	authority            DraftAuthority
	provisionalAuthority ProvisionalDraftAuthority
	claimSourceAuthority DraftClaimSourceAuthority
	rulesets             DraftRulesetProvider
	clock                DraftClock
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
	var provisionalDrafts ProvisionalDraftRepository
	if capable, ok := drafts.(ProvisionalDraftRepository); ok {
		provisionalDrafts = capable
	}
	var provisionalAuthority ProvisionalDraftAuthority
	if capable, ok := authority.(ProvisionalDraftAuthority); ok {
		provisionalAuthority = capable
	}
	var claimSourceAuthority DraftClaimSourceAuthority
	if capable, ok := authority.(DraftClaimSourceAuthority); ok {
		claimSourceAuthority = capable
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
		drafts:               drafts,
		multiDrafts:          multiDrafts,
		provisionalDrafts:    provisionalDrafts,
		rulesetPins:          rulesetPins,
		results:              results,
		competitions:         competitions,
		authority:            authority,
		provisionalAuthority: provisionalAuthority,
		claimSourceAuthority: claimSourceAuthority,
		rulesets:             rulesets,
		clock:                clock,
	}, nil
}

var _ competioscontract.DraftApplication = (*DraftApplicationService)(nil)
var _ competioscontract.MultiDraftApplication = (*DraftApplicationService)(nil)
var _ competioscontract.ProvisionalDraftApplication = (*DraftApplicationService)(nil)

func (s *DraftApplicationService) GetCapabilities(
	ctx context.Context,
	request competioscontract.CapabilitiesRequest,
) (competioscontract.CapabilitiesProjection, error) {
	if _, err := s.resolveDraftOwner(ctx, request.Caller); err != nil {
		return competioscontract.CapabilitiesProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return competioscontract.CapabilitiesProjection{}, competioscontract.ErrNotFound
	}
	approved, err := s.rulesets.ApprovedChessRaiders(ctx)
	if err != nil {
		return competioscontract.CapabilitiesProjection{}, err
	}
	if strings.TrimSpace(approved.Version) == "" {
		return competioscontract.CapabilitiesProjection{}, ErrInvalidDraft
	}
	defaults := competioscontract.DefaultChessRaidersDraftContent(competioscontract.RulesetVersion(approved.Version))
	format, err := milestoneOneFixedKnockoutCapability()
	if err != nil {
		return competioscontract.CapabilitiesProjection{}, err
	}
	byeCapable := competioscontract.ByeCapableKnockoutV1FormatCapability()
	return competioscontract.CapabilitiesProjection{
		Games: []competioscontract.GameCapability{{
			GameID:      chessRaidersContractGameID,
			DisplayName: "Chess Raiders",
			Rulesets:    []competioscontract.RulesetCapability{{RulesetVersion: competioscontract.RulesetVersion(approved.Version), DisplayName: approved.DisplayName}},
			FormatTemplateIDs: []competioscontract.FormatTemplateID{
				competioscontract.FormatTemplateFixedKnockout,
				competioscontract.FormatTemplateByeCapableKnockoutV1,
			},
			DefaultDraftContent: &defaults,
		}},
		Formats:       []competioscontract.FormatCapability{format, byeCapable},
		EconomicModes: competioscontract.FreeOnlyEconomicModeCapabilities(),
	}, nil
}

func (s *DraftApplicationService) StartOrResumeDraft(
	ctx context.Context,
	command competioscontract.StartOrResumeDraftCommand,
) (competioscontract.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID {
		return competioscontract.DraftOutcome{}, competioscontract.ErrInvalidTransition
	}
	if command.Metadata.CommandID == "" {
		return competioscontract.DraftOutcome{}, ErrInvalidDraftCommand
	}
	now := s.now()
	candidateID := deterministicDraftID(principal, command.GameID, command.Metadata.CommandID)
	rulesetVersion := ""
	// A command-keyed result lookup is a pure historical read. It covers the
	// important case where a normal-start command resumed an existing primary,
	// so its deterministic candidate was never created and cannot supply a pin.
	if s.results != nil {
		receipt, receiptErr := s.getDraftCreationReceipt(
			ctx,
			principal,
			string(command.GameID),
			DraftCreationActionStartOrResume,
			string(command.Metadata.CommandID),
		)
		if receiptErr == nil {
			canonical, _, canonicalErr := DraftCreationCommandFromReceipt(string(command.GameID), receipt)
			if canonicalErr != nil {
				return competioscontract.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return competioscontract.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// Resolve the deterministic candidate through a pure historical-pin read.
	// A durable replay must not list or lifecycle-project drafts before the
	// repository command evaluates its own authority and expiry ordering.
	if s.rulesetPins != nil {
		pin, pinErr := s.getDraftRulesetPin(ctx, principal, candidateID)
		if pinErr == nil {
			rulesetVersion = pin
		} else if !errors.Is(pinErr, ErrDraftNotFound) {
			return competioscontract.DraftOutcome{}, mapDraftApplicationError(pinErr)
		}
	}
	// A new normal start resumes an active primary when one exists. M2 has a
	// focused primary-slot read. An M1-only repository deliberately falls
	// through to the provider and lets its atomic command canonicalise an
	// existing primary or durable replay: the legacy ListDrafts surface
	// lifecycle-projects expiry and is therefore not a safe command preflight.
	if rulesetVersion == "" && s.multiDrafts != nil && principal.IsAuthenticated() {
		authenticated, conversionErr := principal.AuthenticatedPrincipal()
		if conversionErr != nil {
			return competioscontract.DraftOutcome{}, mapDraftApplicationError(conversionErr)
		}
		primary, primaryErr := s.multiDrafts.GetPrimaryDraft(ctx, authenticated, string(command.GameID), now)
		if primaryErr == nil {
			rulesetVersion = primary.RulesetVersion
		} else if !errors.Is(primaryErr, ErrDraftNotFound) {
			return competioscontract.DraftOutcome{}, mapDraftApplicationError(primaryErr)
		}
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return competioscontract.DraftOutcome{}, providerErr
		}
		if strings.TrimSpace(approved.Version) == "" {
			return competioscontract.DraftOutcome{}, ErrInvalidDraft
		}
		rulesetVersion = approved.Version
	}
	result, err := s.startOrResumeDraft(ctx, principal, string(command.Metadata.CommandID), string(command.GameID), rulesetVersion, candidateID, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, principal, string(command.GameID), DraftCreationActionStartOrResume, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) CreateAdditionalDraft(ctx context.Context, command competioscontract.CreateAdditionalDraftCommand) (competioscontract.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return competioscontract.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	if command.GameID != chessRaidersContractGameID || command.Metadata.CommandID == "" {
		return competioscontract.DraftOutcome{}, competioscontract.ErrInvalidTransition
	}
	now := s.now()
	owner := AuthenticatedDraftOwner(principal)
	candidateID := deterministicAdditionalDraftID(owner, command.GameID, command.Metadata.CommandID)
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
				return competioscontract.DraftOutcome{}, mapDraftApplicationError(canonicalErr)
			}
			rulesetVersion = canonical.RulesetVersion
		} else if !errors.Is(receiptErr, ErrDraftNotFound) {
			return competioscontract.DraftOutcome{}, mapDraftApplicationError(receiptErr)
		}
	}
	// MultiDraftRepository includes the pure pin reader, so an exact replay
	// reaches no lifecycle-projecting preflight operation.
	pin, pinErr := s.rulesetPins.GetDraftRulesetPin(ctx, principal, candidateID)
	if pinErr == nil {
		rulesetVersion = pin
	} else if !errors.Is(pinErr, ErrDraftNotFound) {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(pinErr)
	}
	if rulesetVersion == "" {
		approved, providerErr := s.rulesets.ApprovedChessRaiders(ctx)
		if providerErr != nil {
			return competioscontract.DraftOutcome{}, providerErr
		}
		rulesetVersion = approved.Version
	}
	if strings.TrimSpace(rulesetVersion) == "" {
		return competioscontract.DraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.multiDrafts.CreateAdditionalDraft(ctx, CreateAdditionalDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, GameID: string(command.GameID), RulesetVersion: rulesetVersion, DraftID: candidateID}, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectStartOutcome(ctx, owner, string(command.GameID), DraftCreationActionAdditional, string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) MakePrimaryDraft(ctx context.Context, command competioscontract.MakePrimaryDraftCommand) (competioscontract.DraftOutcome, error) {
	if s.multiDrafts == nil {
		return competioscontract.DraftOutcome{}, ErrPortNotConfigured
	}
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	now := s.now()
	result, err := s.multiDrafts.MakePrimaryDraft(ctx, MakePrimaryDraftCommand{CommandID: string(command.Metadata.CommandID), Principal: principal, Target: DraftID(command.DraftID), ExpectedAggregateVersion: expected}, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, AuthenticatedDraftOwner(principal), DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) GetDraft(
	ctx context.Context,
	request competioscontract.GetDraftRequest,
) (competioscontract.DraftProjection, error) {
	principal, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return competioscontract.DraftProjection{}, err
	}
	now := s.now()
	draft, err := s.getDraftForOwner(ctx, principal, DraftID(request.DraftID), now)
	if err != nil {
		return competioscontract.DraftProjection{}, mapDraftApplicationError(err)
	}
	return projectDraft(draft), nil
}

func (s *DraftApplicationService) ListDrafts(
	ctx context.Context,
	request competioscontract.ListDraftsRequest,
) (competioscontract.DraftListProjection, error) {
	principal, err := s.resolveDraftOwner(ctx, request.Caller)
	if err != nil {
		return competioscontract.DraftListProjection{}, err
	}
	if request.GameID != "" && request.GameID != chessRaidersContractGameID {
		return competioscontract.DraftListProjection{}, competioscontract.ErrNotFound
	}
	now := s.now()
	drafts, err := s.listDraftsForOwner(ctx, principal, now)
	if err != nil {
		return competioscontract.DraftListProjection{}, mapDraftApplicationError(err)
	}
	primaryGameID := string(request.GameID)
	if primaryGameID == "" {
		primaryGameID = string(chessRaidersContractGameID)
	}
	primary, primaryErr := s.getPrimaryDraft(ctx, principal, primaryGameID, drafts, now)
	if primaryErr != nil && !errors.Is(primaryErr, ErrDraftNotFound) {
		return competioscontract.DraftListProjection{}, mapDraftApplicationError(primaryErr)
	}
	projection := competioscontract.DraftListProjection{Drafts: make([]competioscontract.DraftProjection, 0, len(drafts))}
	for _, draft := range drafts {
		if request.GameID != "" && string(request.GameID) != draft.GameID {
			continue
		}
		isPrimary := primary != nil && draft.ID == primary.ID
		item := projectDraft(draft)
		if principal.IsAuthenticated() && draft.State == DraftStateActive && !isPrimary {
			item.AvailableActions = append(item.AvailableActions, competioscontract.DraftActionMakePrimary)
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
	principal DraftOwner,
	gameID string,
	ownedDrafts []*Draft,
	now time.Time,
) (*Draft, error) {
	if s.multiDrafts != nil && principal.IsAuthenticated() {
		authenticated, err := principal.AuthenticatedPrincipal()
		if err != nil {
			return nil, err
		}
		return s.multiDrafts.GetPrimaryDraft(ctx, authenticated, gameID, now)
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
	command competioscontract.UpdateDraftCommand,
) (competioscontract.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	patch, err := translateDraftPatch(command.Patch)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	result, err := s.updateDraftForOwner(ctx, principal, string(command.Metadata.CommandID), DraftID(command.DraftID), expected, patch, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) AbandonDraft(
	ctx context.Context,
	command competioscontract.AbandonDraftCommand,
) (competioscontract.DraftOutcome, error) {
	principal, err := s.resolveDraftOwner(ctx, command.Caller)
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return competioscontract.DraftOutcome{}, err
	}
	result, err := s.abandonDraftForOwner(ctx, principal, string(command.Metadata.CommandID), DraftID(command.DraftID), expected, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	draft, err := s.projectMutationOutcome(ctx, principal, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.DraftOutcome{Draft: draft, Replayed: result.Replayed}, nil
}

func (s *DraftApplicationService) SubmitDraft(
	ctx context.Context,
	command competioscontract.SubmitDraftCommand,
) (competioscontract.SubmitDraftOutcome, error) {
	principal, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, err
	}
	now := s.now()
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, err
	}
	// This read is after authority resolution and before the atomic repository
	// submit. The provider call below remains outside that transaction.
	draft, err := s.drafts.GetDraft(ctx, principal, DraftID(command.DraftID), now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	if draft.GameID != string(chessRaidersContractGameID) {
		return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrInvalidTransition
	}
	// GetDraft projects an authorised expiry durably. Terminal lifecycle state
	// is therefore authoritative and must be returned before consulting the
	// mutable ruleset provider. A submitted draft may be an exact replay and
	// must likewise reach its receipt during provider rotation or outage.
	switch draft.State {
	case DraftStateExpired:
		return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrDraftExpired
	case DraftStateAbandoned:
		return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrInvalidTransition
	case DraftStateActive:
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return competioscontract.SubmitDraftOutcome{}, err
		}
	case DraftStateSubmitted:
		// Repository receipt evaluation below is the authoritative replay gate.
	default:
		return competioscontract.SubmitDraftOutcome{}, ErrInvalidDraft
	}
	result, err := s.drafts.SubmitDraft(ctx, DraftSubmitCommand{
		CommandID:                string(command.Metadata.CommandID),
		Principal:                principal,
		Target:                   DraftID(command.DraftID),
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	owner := AuthenticatedDraftOwner(principal)
	committedDraft, err := s.projectMutationOutcome(ctx, owner, DraftID(command.DraftID), string(command.Metadata.CommandID), result.Draft, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.projectSubmissionCompetition(ctx, owner, DraftID(command.DraftID), string(command.Metadata.CommandID), result, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.SubmitDraftOutcome{
		Draft:       committedDraft,
		Competition: competition,
		Replayed:    result.Replayed,
	}, nil
}

func (s *DraftApplicationService) ClaimAndSubmitDraft(
	ctx context.Context,
	command competioscontract.ClaimAndSubmitDraftCommand,
) (competioscontract.SubmitDraftOutcome, error) {
	if s.provisionalDrafts == nil || s.claimSourceAuthority == nil {
		return competioscontract.SubmitDraftOutcome{}, ErrPortNotConfigured
	}
	target, err := s.resolveAuthenticated(ctx, command.Caller)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, err
	}
	if command.DraftID == "" || command.Metadata.CommandID == "" {
		return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrNotFound
	}
	source, err := s.claimSourceAuthority.ResolveProvisionalDraftClaimSource(ctx, command.DraftID)
	if err != nil || ValidateDraftOwner(source) != nil || !source.IsProvisional() {
		return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrNotFound
	}
	expected, err := parseOpaqueVersion(command.Metadata.ExpectedAggregateVersion, 'v')
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, err
	}
	draftID := DraftID(command.DraftID)
	commandID := string(command.Metadata.CommandID)
	now := s.now()

	// An exact durable result proves that provider validation already won the
	// original commit. Replays therefore remain available during provider
	// rotation or outage, while a new claim revalidates its immutable pin.
	hasResult := false
	if s.results != nil {
		if _, resultErr := s.results.GetDraftMutationResult(ctx, target, draftID, commandID); resultErr == nil {
			hasResult = true
		} else if !errors.Is(resultErr, ErrDraftNotFound) {
			return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(resultErr)
		}
	}
	if !hasResult {
		draft, draftErr := s.getDraftForOwner(ctx, source, draftID, now)
		if draftErr != nil {
			return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(draftErr)
		}
		if draft.State == DraftStateExpired {
			return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrDraftExpired
		}
		if draft.State != DraftStateActive || draft.GameID != string(chessRaidersContractGameID) {
			return competioscontract.SubmitDraftOutcome{}, competioscontract.ErrInvalidTransition
		}
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return competioscontract.SubmitDraftOutcome{}, err
		}
	}
	result, err := s.provisionalDrafts.ClaimAndSubmitDraft(ctx, DraftClaimAndSubmitCommand{
		CommandID:                commandID,
		Source:                   source,
		Target:                   AuthenticatedDraftOwner(target),
		DraftID:                  draftID,
		ExpectedAggregateVersion: expected,
	}, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	targetOwner := AuthenticatedDraftOwner(target)
	committedDraft, err := s.projectMutationOutcome(ctx, targetOwner, draftID, commandID, result.Draft, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.projectSubmissionCompetition(ctx, targetOwner, draftID, commandID, result, now)
	if err != nil {
		return competioscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	return competioscontract.SubmitDraftOutcome{
		Draft:       committedDraft,
		Competition: competition,
		Replayed:    result.Replayed,
	}, nil
}

// projectStartOutcome and projectMutationOutcome prefer the durable semantic
// snapshot. Snapshot-less compatibility receipts are reconstructed from
// immutable draft history; they must never load and project a later aggregate
// state.
func (s *DraftApplicationService) projectStartOutcome(ctx context.Context, principal DraftOwner, gameID string, action DraftCreationAction, commandID string, outcome StartOrResumeDraftOutcome, now time.Time) (competioscontract.DraftProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		receipt, err := s.getDraftCreationReceipt(ctx, principal, gameID, action, commandID)
		if err != nil {
			return competioscontract.DraftProjection{}, err
		}
		if !sameStartOutcome(outcome, receipt.Receipt.Outcome) || receipt.Snapshot == nil {
			return competioscontract.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(receipt.Snapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return competioscontract.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftStartOutcomeSnapshot(draft, outcome)
	if err != nil {
		return competioscontract.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectMutationOutcome(ctx context.Context, principal DraftOwner, target DraftID, commandID string, outcome DraftMutationOutcome, now time.Time) (competioscontract.DraftProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		result, err := s.getDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return competioscontract.DraftProjection{}, err
		}
		if !sameMutationOutcome(outcome, result.Outcome) || result.Snapshot == nil {
			return competioscontract.DraftProjection{}, ErrInvalidDraft
		}
		return projectDraftSnapshot(result.Snapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.DraftID, now)
	if err != nil {
		return competioscontract.DraftProjection{}, err
	}
	snapshot, err := ReconstructDraftMutationOutcomeSnapshot(draft, outcome)
	if err != nil {
		return competioscontract.DraftProjection{}, err
	}
	return projectDraftSnapshot(snapshot), nil
}

func (s *DraftApplicationService) projectSubmissionCompetition(ctx context.Context, principal DraftOwner, target DraftID, commandID string, outcome DraftSubmissionOutcome, now time.Time) (competioscontract.CompetitionProjection, error) {
	if s.results != nil || principal.IsProvisional() {
		result, err := s.getDraftMutationResult(ctx, principal, target, commandID)
		if err != nil {
			return competioscontract.CompetitionProjection{}, err
		}
		if !sameMutationOutcome(outcome.Draft, result.Outcome) || result.CompetitionSnapshot == nil || result.CompetitionSnapshot.OwnerSpaceID != principal.SpaceID {
			return competioscontract.CompetitionProjection{}, ErrInvalidDraft
		}
		return projectCompetitionSnapshot(result.CompetitionSnapshot), nil
	}
	draft, err := s.getDraftForOwner(ctx, principal, outcome.Draft.DraftID, now)
	if err != nil {
		return competioscontract.CompetitionProjection{}, err
	}
	snapshot, err := ReconstructDraftSubmissionCompetitionSnapshot(draft, outcome.Draft)
	if err != nil || snapshot.OwnerSpaceID != principal.SpaceID {
		return competioscontract.CompetitionProjection{}, ErrInvalidDraft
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

func (s *DraftApplicationService) startOrResumeDraft(
	ctx context.Context,
	owner DraftOwner,
	commandID, gameID, rulesetVersion string,
	draftID DraftID,
	now time.Time,
) (StartOrResumeDraftOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return StartOrResumeDraftOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.StartOrResumeProvisionalDraft(ctx, ProvisionalStartOrResumeDraftCommand{
			CommandID:      commandID,
			Principal:      owner,
			GameID:         gameID,
			RulesetVersion: rulesetVersion,
			DraftID:        draftID,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return StartOrResumeDraftOutcome{}, err
	}
	return s.drafts.StartOrResumeDraft(ctx, StartOrResumeDraftCommand{
		CommandID:      commandID,
		Principal:      principal,
		GameID:         gameID,
		RulesetVersion: rulesetVersion,
		DraftID:        draftID,
	}, now)
}

func (s *DraftApplicationService) getDraftForOwner(ctx context.Context, owner DraftOwner, draftID DraftID, now time.Time) (*Draft, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return nil, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraft(ctx, owner, draftID, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return nil, err
	}
	return s.drafts.GetDraft(ctx, principal, draftID, now)
}

func (s *DraftApplicationService) listDraftsForOwner(ctx context.Context, owner DraftOwner, now time.Time) ([]*Draft, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return nil, ErrPortNotConfigured
		}
		return s.provisionalDrafts.ListProvisionalDrafts(ctx, owner, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return nil, err
	}
	return s.drafts.ListDrafts(ctx, principal, now)
}

func (s *DraftApplicationService) updateDraftForOwner(
	ctx context.Context,
	owner DraftOwner,
	commandID string,
	draftID DraftID,
	expected int64,
	patch DraftPatch,
	now time.Time,
) (DraftMutationOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.UpdateProvisionalDraft(ctx, ProvisionalDraftUpdateCommand{
			CommandID:                commandID,
			Principal:                owner,
			Target:                   draftID,
			ExpectedAggregateVersion: expected,
			Patch:                    patch,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	return s.drafts.UpdateDraft(ctx, DraftUpdateCommand{
		CommandID:                commandID,
		Principal:                principal,
		Target:                   draftID,
		ExpectedAggregateVersion: expected,
		Patch:                    patch,
	}, now)
}

func (s *DraftApplicationService) abandonDraftForOwner(
	ctx context.Context,
	owner DraftOwner,
	commandID string,
	draftID DraftID,
	expected int64,
	now time.Time,
) (DraftMutationOutcome, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationOutcome{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.AbandonProvisionalDraft(ctx, ProvisionalDraftAbandonCommand{
			CommandID:                commandID,
			Principal:                owner,
			Target:                   draftID,
			ExpectedAggregateVersion: expected,
		}, now)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationOutcome{}, err
	}
	return s.drafts.AbandonDraft(ctx, DraftAbandonCommand{
		CommandID:                commandID,
		Principal:                principal,
		Target:                   draftID,
		ExpectedAggregateVersion: expected,
	}, now)
}

func (s *DraftApplicationService) getDraftRulesetPin(ctx context.Context, owner DraftOwner, draftID DraftID) (string, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return "", ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftRulesetPin(ctx, owner, draftID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return "", err
	}
	return s.rulesetPins.GetDraftRulesetPin(ctx, principal, draftID)
}

func (s *DraftApplicationService) getDraftCreationReceipt(
	ctx context.Context,
	owner DraftOwner,
	gameID string,
	action DraftCreationAction,
	commandID string,
) (DraftCreationReceipt, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftCreationReceipt{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftCreationReceipt(ctx, owner, gameID, action, commandID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftCreationReceipt{}, err
	}
	return s.results.GetDraftCreationReceipt(ctx, principal, gameID, action, commandID)
}

func (s *DraftApplicationService) getDraftMutationResult(
	ctx context.Context,
	owner DraftOwner,
	draftID DraftID,
	commandID string,
) (DraftMutationResult, error) {
	if owner.IsProvisional() {
		if s.provisionalDrafts == nil {
			return DraftMutationResult{}, ErrPortNotConfigured
		}
		return s.provisionalDrafts.GetProvisionalDraftMutationResult(ctx, owner, draftID, commandID)
	}
	principal, err := owner.AuthenticatedPrincipal()
	if err != nil {
		return DraftMutationResult{}, err
	}
	return s.results.GetDraftMutationResult(ctx, principal, draftID, commandID)
}

func (s *DraftApplicationService) resolveAuthenticated(ctx context.Context, caller competioscontract.CallerContext) (DraftPrincipal, error) {
	principal, err := s.authority.ResolveDraftPrincipal(ctx, caller)
	if err != nil || caller.Principal.Kind != competioscontract.PrincipalAuthenticated ||
		caller.Principal.ActorID == "" ||
		ValidateDraftPrincipal(principal) != nil {
		return DraftPrincipal{}, competioscontract.ErrNotFound
	}
	return principal, nil
}

func (s *DraftApplicationService) resolveDraftOwner(ctx context.Context, caller competioscontract.CallerContext) (DraftOwner, error) {
	if caller.Principal.Kind == competioscontract.PrincipalAuthenticated {
		principal, err := s.resolveAuthenticated(ctx, caller)
		if err != nil {
			return DraftOwner{}, err
		}
		return AuthenticatedDraftOwner(principal), nil
	}
	if caller.Principal.Kind != competioscontract.PrincipalProvisional ||
		s.provisionalDrafts == nil || s.provisionalAuthority == nil {
		// Preserve the M1 authority-before-repository fence for unsupported and
		// anonymous callers without treating the authenticated resolver's
		// output as provisional authority.
		_, _ = s.authority.ResolveDraftPrincipal(ctx, caller)
		return DraftOwner{}, competioscontract.ErrNotFound
	}
	if caller.Principal.Provisional == nil ||
		caller.Principal.Provisional.BotProfileID == "" ||
		caller.Principal.Provisional.TelegramUserRef == "" {
		return DraftOwner{}, competioscontract.ErrNotFound
	}
	principal, err := s.provisionalAuthority.ResolveProvisionalDraftPrincipal(ctx, caller)
	if err != nil || ValidateDraftOwner(principal) != nil || !principal.IsProvisional() {
		return DraftOwner{}, competioscontract.ErrNotFound
	}
	if caller.SpaceID != "" {
		if principal.SpaceID != SpaceID(caller.SpaceID) || principal.ContextRef != "" {
			return DraftOwner{}, competioscontract.ErrNotFound
		}
	} else if principal.SpaceID != "" || principal.ContextRef == "" {
		return DraftOwner{}, competioscontract.ErrNotFound
	}
	return canonicalDraftPrincipal(principal), nil
}

func (s *DraftApplicationService) now() time.Time { return s.clock().UTC() }

func deterministicDraftID(principal DraftOwner, gameID competioscontract.GameID, commandID competioscontract.CommandID) DraftID {
	// The candidate contains only resolved trusted context and the durable start
	// command. A repository's primary-slot operation still decides whether an
	// existing active draft wins a concurrent normal start.
	namespace := "competios:draft-start:v1\x00"
	context := string(principal.SpaceID)
	if principal.IsProvisional() {
		namespace = "competios:draft-start:v2:provisional\x00"
		context += "\x00" + principal.ContextRef
	}
	sum := sha256.Sum256([]byte(namespace + principal.Subject + "\x00" + context + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func deterministicAdditionalDraftID(principal DraftOwner, gameID competioscontract.GameID, commandID competioscontract.CommandID) DraftID {
	sum := sha256.Sum256([]byte("competios:draft-additional:v1\x00" + principal.Subject + "\x00" + string(principal.SpaceID) + "\x00" + string(gameID) + "\x00" + string(commandID)))
	return DraftID("draft-" + fmt.Sprintf("%x", sum[:]))
}

func parseOpaqueVersion(value competioscontract.AggregateVersion, prefix byte) (int64, error) {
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

func opaqueAggregateVersion(version int64) competioscontract.AggregateVersion {
	return competioscontract.AggregateVersion(fmt.Sprintf("v%d", version))
}

func opaqueContentRevision(revision int64) competioscontract.ContentRevision {
	return competioscontract.ContentRevision(fmt.Sprintf("r%d", revision))
}

// milestoneOneFixedKnockoutCapability projects the generic contract helper
// onto the only format control this delivery slice can edit. Later slices may
// advertise further helper options, but clients must not infer them now.
func milestoneOneFixedKnockoutCapability() (competioscontract.FormatCapability, error) {
	capability := competioscontract.FixedKnockoutFormatCapability()
	for _, option := range capability.CapacityOptions {
		if option.Rounds == 2 && option.Capacity == 4 {
			capability.CapacityOptions = []competioscontract.FormatCapacityOption{option}
			return capability, nil
		}
	}
	return competioscontract.FormatCapability{}, ErrInvalidDraft
}

func translateDraftPatch(patch competioscontract.DraftPatch) (DraftPatch, error) {
	if patch.GameID != nil || patch.RulesetVersion != nil || patch.ParticipantKind != nil || patch.Format != nil ||
		patch.SeedingPolicy != nil || patch.SchedulingPolicy != nil || patch.EconomicMode != nil {
		return DraftPatch{}, competioscontract.ErrInvalidTransition
	}
	translated := DraftPatch{Title: patch.Title}
	if patch.Visibility != nil {
		value, ok := visibilityFromContract(*patch.Visibility)
		if !ok {
			return DraftPatch{}, competioscontract.ErrInvalidTransition
		}
		translated.Visibility = &value
	}
	if patch.EnrolmentPolicy != nil {
		value, ok := enrollmentPolicyFromContract(*patch.EnrolmentPolicy)
		if !ok {
			return DraftPatch{}, competioscontract.ErrInvalidTransition
		}
		translated.EnrollmentPolicy = &value
	}
	if translated.Title == nil && translated.Visibility == nil && translated.EnrollmentPolicy == nil {
		return DraftPatch{}, competioscontract.ErrInvalidTransition
	}
	return translated, nil
}

func projectDraft(draft *Draft) competioscontract.DraftProjection {
	capacity, _ := draft.Content.Format.RequiredEntries()
	owner := draft.EffectivePrincipal()
	projection := competioscontract.DraftProjection{
		DraftID:          competioscontract.DraftID(draft.ID),
		AggregateVersion: opaqueAggregateVersion(draft.AggregateVersion),
		ContentRevision:  opaqueContentRevision(draft.ContentRevision),
		State:            draftStateToContract(draft.State),
		OwnerKind:        ownerKindToContract(owner),
		Content:          projectDraftContent(draft),
		Capacity:         uint16(capacity),
		CreatedAt:        draft.CreatedAt,
		UpdatedAt:        draft.LastMutation,
		ExpiresAt:        draft.ExpiresAt,
	}
	if owner.IsAuthenticated() {
		projection.OwningSpaceID = competioscontract.SpaceID(owner.SpaceID)
	}
	if draft.CompetitionID != "" {
		projection.SubmittedCompetitionID = competioscontract.CompetitionID(draft.CompetitionID)
	}
	if draft.State == DraftStateActive {
		if owner.IsAuthenticated() {
			projection.AvailableActions = []competioscontract.DraftAction{competioscontract.DraftActionEdit, competioscontract.DraftActionSubmit, competioscontract.DraftActionAbandon}
		} else {
			projection.AvailableActions = []competioscontract.DraftAction{competioscontract.DraftActionEdit, competioscontract.DraftActionAbandon}
		}
	}
	return projection
}

func projectDraftSnapshot(snapshot *DraftOutcomeSnapshot) competioscontract.DraftProjection {
	if snapshot == nil {
		return competioscontract.DraftProjection{}
	}
	capacity, _ := snapshot.Content.Format.RequiredEntries()
	projection := competioscontract.DraftProjection{
		DraftID:          competioscontract.DraftID(snapshot.DraftID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.ContentRevision),
		State:            draftStateToContract(snapshot.State),
		OwnerKind:        snapshotOwnerKindToContract(snapshot),
		Content:          projectDraftContentSnapshot(snapshot),
		Capacity:         uint16(capacity),
		CreatedAt:        snapshot.CreatedAt,
		UpdatedAt:        snapshot.LastMutation,
		ExpiresAt:        snapshot.ExpiresAt,
	}
	if normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerAuthenticated {
		projection.OwningSpaceID = competioscontract.SpaceID(snapshot.OwnerSpaceID)
	}
	if snapshot.CompetitionID != "" {
		projection.SubmittedCompetitionID = competioscontract.CompetitionID(snapshot.CompetitionID)
	}
	if snapshot.State == DraftStateActive {
		if normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerAuthenticated {
			projection.AvailableActions = []competioscontract.DraftAction{competioscontract.DraftActionEdit, competioscontract.DraftActionSubmit, competioscontract.DraftActionAbandon}
		} else {
			projection.AvailableActions = []competioscontract.DraftAction{competioscontract.DraftActionEdit, competioscontract.DraftActionAbandon}
		}
	}
	return projection
}

func ownerKindToContract(owner DraftOwner) competioscontract.PrincipalKind {
	if owner.IsProvisional() {
		return competioscontract.PrincipalProvisional
	}
	return competioscontract.PrincipalAuthenticated
}

func snapshotOwnerKindToContract(snapshot *DraftOutcomeSnapshot) competioscontract.PrincipalKind {
	if snapshot != nil && normalizedDraftOwnerKind(snapshot.OwnerKind) == DraftOwnerProvisional {
		return competioscontract.PrincipalProvisional
	}
	return competioscontract.PrincipalAuthenticated
}

func projectDraftContent(draft *Draft) competioscontract.DraftContent {
	return projectDraftContentFields(draft.Content, draft.GameID, draft.RulesetVersion)
}

func projectDraftContentSnapshot(snapshot *DraftOutcomeSnapshot) competioscontract.DraftContent {
	return projectDraftContentFields(snapshot.Content, snapshot.GameID, snapshot.RulesetVersion)
}

func projectDraftContentFields(content DraftContent, gameID, rulesetVersion string) competioscontract.DraftContent {
	return competioscontract.DraftContent{
		Title:            content.Title,
		GameID:           competioscontract.GameID(gameID),
		RulesetVersion:   competioscontract.RulesetVersion(rulesetVersion),
		ParticipantKind:  participantKindToContract(content.ParticipantKind),
		Visibility:       visibilityToContract(content.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(content.EnrollmentPolicy),
		Format:           formatToContract(content.Format),
		SeedingPolicy:    competioscontract.SeedingRandom,
		SchedulingPolicy: competioscontract.SchedulingAfterDraw,
		EconomicMode:     competioscontract.EconomicModeFree,
	}
}

func projectCompetitionSnapshot(snapshot *CompetitionOutcomeSnapshot) competioscontract.CompetitionProjection {
	capacity, _ := snapshot.Format.RequiredEntries()
	return competioscontract.CompetitionProjection{
		CompetitionID:    competioscontract.CompetitionID(snapshot.CompetitionID),
		AggregateVersion: opaqueAggregateVersion(snapshot.AggregateVersion),
		ContentRevision:  opaqueContentRevision(snapshot.AggregateVersion),
		State:            competitionStateToContract(snapshot.State),
		Title:            snapshot.Title,
		GameID:           competioscontract.GameID(snapshot.GameID),
		RulesetVersion:   competioscontract.RulesetVersion(snapshot.RulesetVersion),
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

func draftStateToContract(state DraftState) competioscontract.DraftState {
	switch state {
	case DraftStateActive:
		return competioscontract.DraftActive
	case DraftStateSubmitted:
		return competioscontract.DraftSubmitted
	case DraftStateAbandoned:
		return competioscontract.DraftAbandoned
	case DraftStateExpired:
		return competioscontract.DraftExpired
	default:
		return ""
	}
}

func participantKindToContract(kind ParticipantKind) competioscontract.ParticipantKind {
	if kind == ParticipantKindTeam {
		return competioscontract.ParticipantTeam
	}
	return competioscontract.ParticipantIndividual
}

func visibilityToContract(visibility Visibility) competioscontract.Visibility {
	if visibility == VisibilityUnlisted {
		return competioscontract.VisibilityUnlisted
	}
	return competioscontract.VisibilityPublic
}

func visibilityFromContract(visibility competioscontract.Visibility) (Visibility, bool) {
	switch visibility {
	case competioscontract.VisibilityPublic:
		return VisibilityPublic, true
	case competioscontract.VisibilityUnlisted:
		return VisibilityUnlisted, true
	default:
		return "", false
	}
}

func enrollmentPolicyToContract(policy EnrollmentPolicy) competioscontract.EnrolmentPolicy {
	switch policy {
	case EnrollmentPolicyOpen:
		return competioscontract.EnrolmentOpen
	case EnrollmentPolicyApprovalRequired:
		return competioscontract.EnrolmentApprovalRequired
	case EnrollmentPolicyInviteOnly:
		return competioscontract.EnrolmentInviteOnly
	default:
		return ""
	}
}

func enrollmentPolicyFromContract(policy competioscontract.EnrolmentPolicy) (EnrollmentPolicy, bool) {
	switch policy {
	case competioscontract.EnrolmentOpen:
		return EnrollmentPolicyOpen, true
	case competioscontract.EnrolmentApprovalRequired:
		return EnrollmentPolicyApprovalRequired, true
	case competioscontract.EnrolmentInviteOnly:
		return EnrollmentPolicyInviteOnly, true
	default:
		return "", false
	}
}

func formatToContract(format Format) competioscontract.FormatSelection {
	switch format.Kind {
	case FormatKindPreferans9:
		return competioscontract.FormatSelection{TemplateID: competioscontract.FormatTemplatePreferans9}
	case FormatKindByeCapableKnockoutV1:
		return competioscontract.FormatSelection{TemplateID: competioscontract.FormatTemplateByeCapableKnockoutV1, Parameters: competioscontract.FormatParameters{Rounds: uint8(format.KnockoutRounds)}}
	default:
		return competioscontract.FormatSelection{TemplateID: competioscontract.FormatTemplateFixedKnockout, Parameters: competioscontract.FormatParameters{Rounds: uint8(format.KnockoutRounds)}}
	}
}

func competitionStateToContract(status CompetitionStatus) competioscontract.CompetitionState {
	switch status {
	case CompetitionStatusEnrolling:
		return competioscontract.CompetitionEnrolling
	case CompetitionStatusLocked:
		return competioscontract.CompetitionLocked
	case CompetitionStatusActive:
		return competioscontract.CompetitionInProgress
	case CompetitionStatusCompleted:
		return competioscontract.CompetitionCompleted
	case CompetitionStatusCancelled:
		return competioscontract.CompetitionCancelled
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
		return &competioscontract.StaleVersionError{
			CurrentAggregateVersion: opaqueAggregateVersion(staleVersion.CurrentVersion()),
		}
	}
	switch {
	case errors.Is(err, ErrDraftNotFound), errors.Is(err, ErrDraftUnauthorized):
		return competioscontract.ErrNotFound
	case errors.Is(err, ErrCommandConflict):
		return competioscontract.ErrCommandConflict
	case errors.Is(err, ErrDraftExpired):
		return competioscontract.ErrDraftExpired
	case errors.Is(err, ErrDraftClosed):
		return competioscontract.ErrInvalidTransition
	default:
		return err
	}
}
