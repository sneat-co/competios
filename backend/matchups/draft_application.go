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
	return &DraftApplicationService{
		drafts:       drafts,
		competitions: competitions,
		authority:    authority,
		rulesets:     rulesets,
		clock:        clock,
	}, nil
}

var _ matchupscontract.DraftApplication = (*DraftApplicationService)(nil)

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
	ownedDrafts, err := s.drafts.ListDrafts(ctx, principal, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	// A normal start first resumes the active primary for this game. Its pin
	// must also canonicalize a different command's receipt, otherwise provider
	// rotation makes that command's identical retry conflict. If no primary is
	// active, retain this deterministic candidate's historical pin before
	// consulting the provider.
	rulesetVersion := ""
	candidateRulesetVersion := ""
	for _, draft := range ownedDrafts {
		if draft.ID == candidateID {
			candidateRulesetVersion = draft.RulesetVersion
		}
		if draft.GameID == string(command.GameID) && draft.State == DraftStateActive {
			rulesetVersion = draft.RulesetVersion
			break
		}
	}
	if rulesetVersion == "" {
		rulesetVersion = candidateRulesetVersion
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
	draft, err := s.drafts.GetDraft(ctx, principal, result.DraftID, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: projectDraft(draft), Replayed: result.Replayed}, nil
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
	projection := matchupscontract.DraftListProjection{Drafts: make([]matchupscontract.DraftProjection, 0, len(drafts))}
	for _, draft := range drafts {
		if request.GameID != "" && string(request.GameID) != draft.GameID {
			continue
		}
		item := projectDraft(draft)
		projection.Drafts = append(projection.Drafts, item)
		if item.State == matchupscontract.DraftActive {
			projection.PrimaryDraftID = item.DraftID
		}
	}
	return projection, nil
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
	draft, err := s.drafts.GetDraft(ctx, principal, result.DraftID, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: projectDraft(draft), Replayed: result.Replayed}, nil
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
	draft, err := s.drafts.GetDraft(ctx, principal, result.DraftID, now)
	if err != nil {
		return matchupscontract.DraftOutcome{}, mapDraftApplicationError(err)
	}
	return matchupscontract.DraftOutcome{Draft: projectDraft(draft), Replayed: result.Replayed}, nil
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
	// A submitted draft proves the atomic submission and durable receipt already
	// committed. Its authorised retry must reach that receipt even if the
	// mutable provider later rotates or is unavailable. Every non-submitted
	// draft, including every uncommitted first submission, still revalidates its
	// pinned ruleset before the repository can attempt a commit.
	if draft.State != DraftStateSubmitted {
		if err := s.rulesets.RevalidatePinnedChessRaiders(ctx, draft.RulesetVersion); err != nil {
			return matchupscontract.SubmitDraftOutcome{}, err
		}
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
	committedDraft, err := s.drafts.GetDraft(ctx, principal, result.Draft.DraftID, now)
	if err != nil {
		return matchupscontract.SubmitDraftOutcome{}, mapDraftApplicationError(err)
	}
	competition, err := s.competitions.Get(ctx, result.CompetitionID)
	if err != nil || competition.OwnerSpaceID != principal.SpaceID {
		return matchupscontract.SubmitDraftOutcome{}, matchupscontract.ErrNotFound
	}
	return matchupscontract.SubmitDraftOutcome{
		Draft:       projectDraft(committedDraft),
		Competition: projectCompetition(competition),
		Replayed:    result.Replayed,
	}, nil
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

func projectDraftContent(draft *Draft) matchupscontract.DraftContent {
	return matchupscontract.DraftContent{
		Title:            draft.Content.Title,
		GameID:           matchupscontract.GameID(draft.GameID),
		RulesetVersion:   matchupscontract.RulesetVersion(draft.RulesetVersion),
		ParticipantKind:  participantKindToContract(draft.Content.ParticipantKind),
		Visibility:       visibilityToContract(draft.Content.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(draft.Content.EnrollmentPolicy),
		Format:           formatToContract(draft.Content.Format),
		SeedingPolicy:    matchupscontract.SeedingRandom,
		SchedulingPolicy: matchupscontract.SchedulingAfterDraw,
		EconomicMode:     matchupscontract.EconomicModeFree,
	}
}

func projectCompetition(competition *Competition) matchupscontract.CompetitionProjection {
	capacity, _ := competition.Format.RequiredEntries()
	return matchupscontract.CompetitionProjection{
		CompetitionID:    matchupscontract.CompetitionID(competition.ID),
		AggregateVersion: opaqueAggregateVersion(competition.Version),
		ContentRevision:  opaqueContentRevision(competition.Version),
		State:            competitionStateToContract(competition.Status),
		Title:            competition.Name,
		GameID:           matchupscontract.GameID(competition.GameID),
		RulesetVersion:   matchupscontract.RulesetVersion(competition.RulesetVersion),
		ParticipantKind:  participantKindToContract(competition.ParticipantKind),
		Visibility:       visibilityToContract(competition.Visibility),
		EnrolmentPolicy:  enrollmentPolicyToContract(competition.EnrollmentPolicy),
		Format:           formatToContract(competition.Format),
		Capacity:         uint16(capacity),
		EnrolledCount:    uint16(len(competition.Entries)),
		WaitlistedCount:  uint16(len(competition.Waitlist)),
		EnrolmentLocked:  competition.Status != CompetitionStatusEnrolling,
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
