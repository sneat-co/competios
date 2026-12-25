package seriesinteraction

// This file is the production composition seam for the reusable tournament
// card.  It deliberately contains no game, bot, URL, Space-storage, or host
// database logic: those remain behind the narrow ports below.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const (
	maxProductionSeries = 50
	maxCardCopy         = 500
	sealedBindingV2     = 2
)

// TournamentInteractionAuthority is intentionally host-injected.  It is
// called at issue and again on every resolve, before Competios releases a
// personal projection or replays a command receipt.
type TournamentInteractionAuthority interface {
	AuthorizeTournamentSeriesInteraction(context.Context, Subject, series.SpaceID, series.EditionID, contract4competios.BotProfileID, contract4competios.InteractionSurface, contract4competios.InteractionPurpose) error
}

// TournamentPersonalStatePort joins qualification, roster, pairing and
// completion state owned by the existing Competios services.  The port returns
// only display-safe data; it never leaks relation, roster, battle or account
// IDs.  A production factory requires it, so an unavailable authoritative
// join fails closed rather than presenting a partial personal state as truth.
type TournamentPersonalStatePort interface {
	PersonalTournamentState(context.Context, TournamentBinding, *series.Series) (TournamentPersonalState, error)
}

// TournamentCreatorResolver is the authoritative Competios identity join. A
// host principal is not assumed to be a creator-programme identifier.
type TournamentCreatorResolver interface {
	ResolveTournamentCreator(context.Context, Subject, series.SpaceID, series.EditionID) (series.CreatorID, error)
}

type TournamentPersonalState struct {
	Qualifier   *contract4competios.PersonalQualifierProjection
	EntryRoster *contract4competios.PersonalEntryRosterProjection
	Pairing     *contract4competios.PersonalPairingProjection
	Completion  *contract4competios.PersonalCompletionProjection
	NextAction  string
	// SourceRevision is a bounded digest of the validated Competios competition
	// and qualification state. It is combined with the safe projection and
	// Series version before a callback version is emitted.
	SourceRevision string
}

// TournamentCardPresentationConfig is bounded, origin-neutral public copy.
// Mutable capacity, state and actual entry count always come from durable
// Competios aggregates.
type TournamentCardPresentationConfig struct {
	SeriesSlug                       string
	EditionSlug                      string
	ParticipationRequirementsVersion contract4competios.DocumentVersion
	FormatSummary                    string
	PublishedTimeline                string
	PublishedDeadline                *time.Time
}

// ProductionTournamentCardConfig supplies the already constructed durable
// repositories and generic authority/state ports.  Secrets are required so a
// process cannot accidentally emit portable, forgeable bindings.
type ProductionTournamentCardConfig struct {
	SeriesService           *series.Service
	SeriesRepository        series.Repository
	EditionRepository       series.EditionSlugIdentityRepository
	CompetitionRepository   competios.Repository
	QualificationRepository competios.QualificationRepository
	InteractionRepository   Repository
	Authority               TournamentInteractionAuthority
	Creators                TournamentCreatorResolver
	PersonalState           TournamentPersonalStatePort
	IdentityKey             []byte
	BindingKey              []byte
	Presentations           []TournamentCardPresentationConfig
	Now                     func() time.Time
	Random                  io.Reader
}

// ProductionTournamentCard is the narrow assembled result.  Callers expose
// Application only; Registry/Service remain Competios composition details.
type ProductionTournamentCard struct {
	Application contract4competios.TournamentSeriesCardApplication
	service     *Service
	registry    *SealedTournamentBindingRegistry
}

type ResolveTournamentBattleNavigationRequest struct {
	BotProfileID contract4competios.BotProfileID
	Subject      contract4competios.InteractionSubject
	LaunchHandle contract4competios.TournamentLaunchHandle
	Target       contract4competios.TournamentNavigationTarget
}

// ResolveTournamentBattleNavigation is the authenticated Competios web handoff
// for an opaque battle target. It rechecks current authority before returning
// the typed internal adapter/battle pair.
func (p *ProductionTournamentCard) ResolveTournamentBattleNavigation(ctx context.Context, request ResolveTournamentBattleNavigationRequest) (ResolvedTournamentBattleTarget, error) {
	if p == nil || p.service == nil || p.registry == nil || request.BotProfileID == "" || request.Subject.PrincipalRef == "" || request.LaunchHandle == "" || request.Target.Kind != contract4competios.TournamentNavigationBattle {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	stored, err := p.service.repository.Get(ctx, hashHandle(contract4competios.InteractionHandle(request.LaunchHandle)))
	if err != nil {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	value := subject(request.BotProfileID, request.Subject)
	binding, err := p.registry.storedBinding(ctx, value, stored)
	if err != nil || p.registry.authority.AuthorizeTournamentSeriesInteraction(ctx, value, binding.SpaceID, binding.EditionID, binding.BotProfileID, binding.Surface, binding.Purpose) != nil {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	return p.registry.ResolveTournamentBattleNavigation(ctx, value, stored, request.Target)
}

// TournamentBinding is trusted, decrypted Competios-only data.  It has no
// JSON tags to make accidental transport serialization conspicuous.
type TournamentBinding struct {
	OperationRef                     contract4competios.OperationRef
	BotProfileID                     contract4competios.BotProfileID
	Principal                        IdentityDigest
	Telegram                         IdentityDigest
	Surface                          contract4competios.InteractionSurface
	Purpose                          contract4competios.InteractionPurpose
	SpaceID                          series.SpaceID
	CreatorID                        series.CreatorID
	EditionID                        series.EditionID
	SeriesSlug                       string
	EditionSlug                      string
	ParticipationRequirementsVersion contract4competios.DocumentVersion
	ExpectedVersion                  int64
	ExpiresAt                        time.Time
}

type sealedTournamentBinding struct {
	Version       int    `json:"v"`
	Operation     string `json:"o"`
	Bot           string `json:"b"`
	Principal     string `json:"p"`
	Telegram      string `json:"t,omitempty"`
	Surface       string `json:"s"`
	Purpose       string `json:"u"`
	Space         string `json:"x"`
	Creator       string `json:"c"`
	Edition       string `json:"e"`
	SeriesSlug    string `json:"ss"`
	EditionSlug   string `json:"es"`
	Document      string `json:"d"`
	VersionAtBind int64  `json:"a"`
	ExpiresUnix   int64  `json:"z"`
}

// SealedTournamentBindingRegistry is stateless: a binding is AES-GCM sealed
// with deployment-shared keys, then persisted only as the existing opaque
// interaction reference.  There is no duplicate domain snapshot to drift.
type SealedTournamentBindingRegistry struct {
	aead             cipher.AEAD
	binder           IdentityBinder
	now              func() time.Time
	random           io.Reader
	configs          map[string]TournamentCardPresentationConfig
	authority        TournamentInteractionAuthority
	battleNavigation tournamentBattleNavigationResolver
}

func NewSealedTournamentBindingRegistry(bindingKey []byte, binder IdentityBinder, authority TournamentInteractionAuthority, configs []TournamentCardPresentationConfig, now func() time.Time, random io.Reader) (*SealedTournamentBindingRegistry, error) {
	block, err := aes.NewCipher(bindingKey)
	if err != nil || len(bindingKey) != 32 || binder == nil || authority == nil || now == nil {
		return nil, ErrInvalidInteraction
	}
	if random == nil {
		random = rand.Reader
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(configs) == 0 || len(configs) > maxProductionSeries {
		return nil, ErrInvalidInteraction
	}
	bySlug := make(map[string]TournamentCardPresentationConfig, len(configs))
	for _, config := range configs {
		canonical, err := canonicalCardConfig(config)
		if err != nil {
			return nil, ErrInvalidInteraction
		}
		if _, exists := bySlug[canonical.SeriesSlug]; exists {
			return nil, ErrInvalidInteraction
		}
		bySlug[canonical.SeriesSlug] = canonical
	}
	return &SealedTournamentBindingRegistry{aead: aead, binder: binder, now: now, random: random, configs: bySlug, authority: authority}, nil
}

func canonicalCardConfig(value TournamentCardPresentationConfig) (TournamentCardPresentationConfig, error) {
	if !validSlug(value.SeriesSlug) || !validSlug(value.EditionSlug) || !validDocumentVersion(value.ParticipationRequirementsVersion) || !validCardCopy(value.FormatSummary) || !validCardCopy(value.PublishedTimeline) {
		return TournamentCardPresentationConfig{}, ErrInvalidInteraction
	}
	value.FormatSummary = strings.TrimSpace(value.FormatSummary)
	value.PublishedTimeline = strings.TrimSpace(value.PublishedTimeline)
	if value.PublishedDeadline != nil {
		deadline := value.PublishedDeadline.UTC()
		if deadline.IsZero() {
			return TournamentCardPresentationConfig{}, ErrInvalidInteraction
		}
		value.PublishedDeadline = &deadline
	}
	return value, nil
}

func validCardCopy(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && len(value) <= maxCardCopy
}

func (r *SealedTournamentBindingRegistry) config(slug string) (TournamentCardPresentationConfig, error) {
	config, ok := r.configs[slug]
	if !ok {
		return TournamentCardPresentationConfig{}, ErrInvalidInteraction
	}
	return config, nil
}

func (r *SealedTournamentBindingRegistry) issue(ctx context.Context, subject Subject, binding TournamentBinding) (contract4competios.BindingRef, error) {
	if r == nil || !r.validBinding(binding) || subject.BotProfileID != binding.BotProfileID || subject.PrincipalRef == "" || !binding.ExpiresAt.After(r.now().UTC()) {
		return "", ErrInvalidInteraction
	}
	principal, telegram, err := r.binder.BindIdentity(ctx, subject)
	if err != nil || principal != binding.Principal || telegram != binding.Telegram {
		return "", ErrInvalidInteraction
	}
	payload, err := json.Marshal(sealedTournamentBinding{Version: sealedBindingV2, Operation: string(binding.OperationRef), Bot: string(binding.BotProfileID), Principal: string(binding.Principal), Telegram: string(binding.Telegram), Surface: string(binding.Surface), Purpose: string(binding.Purpose), Space: string(binding.SpaceID), Creator: string(binding.CreatorID), Edition: string(binding.EditionID), SeriesSlug: binding.SeriesSlug, EditionSlug: binding.EditionSlug, Document: string(binding.ParticipationRequirementsVersion), VersionAtBind: binding.ExpectedVersion, ExpiresUnix: binding.ExpiresAt.UTC().Unix()})
	if err != nil || len(payload) > 1024 {
		return "", ErrInvalidInteraction
	}
	return r.seal(payload)
}

// sealedBindingContext separates this use of the binding key from any other.
const sealedBindingContext = "competios:tournament-binding:v2"

func (r *SealedTournamentBindingRegistry) seal(payload []byte) (contract4competios.BindingRef, error) {
	nonce := make([]byte, r.aead.NonceSize())
	if _, err := io.ReadFull(r.random, nonce); err != nil {
		return "", err
	}
	sealed := r.aead.Seal(nil, nonce, payload, []byte(sealedBindingContext))
	return contract4competios.BindingRef("br2." + base64.RawURLEncoding.EncodeToString(append(nonce, sealed...))), nil
}

func (r *SealedTournamentBindingRegistry) open(ref contract4competios.BindingRef) (TournamentBinding, error) {
	raw, ok := sealedBindingBytes(string(ref))
	if r == nil || !ok {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	payload, err := r.aead.Open(nil, raw[:r.aead.NonceSize()], raw[r.aead.NonceSize():], []byte(sealedBindingContext))
	if err != nil || len(payload) > 1024 {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	var decoded sealedTournamentBinding
	if json.Unmarshal(payload, &decoded) != nil || decoded.Version != sealedBindingV2 {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	binding := TournamentBinding{OperationRef: contract4competios.OperationRef(decoded.Operation), BotProfileID: contract4competios.BotProfileID(decoded.Bot), Principal: IdentityDigest(decoded.Principal), Telegram: IdentityDigest(decoded.Telegram), Surface: contract4competios.InteractionSurface(decoded.Surface), Purpose: contract4competios.InteractionPurpose(decoded.Purpose), SpaceID: series.SpaceID(decoded.Space), CreatorID: series.CreatorID(decoded.Creator), EditionID: series.EditionID(decoded.Edition), SeriesSlug: decoded.SeriesSlug, EditionSlug: decoded.EditionSlug, ParticipationRequirementsVersion: contract4competios.DocumentVersion(decoded.Document), ExpectedVersion: decoded.VersionAtBind, ExpiresAt: time.Unix(decoded.ExpiresUnix, 0).UTC()}
	if !r.validBinding(binding) {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	return binding, nil
}

func (r *SealedTournamentBindingRegistry) validBinding(value TournamentBinding) bool {
	if !validOperationRef(value.OperationRef) || value.BotProfileID == "" || !ValidIdentityDigest(value.Principal) || (value.Telegram != "" && !ValidIdentityDigest(value.Telegram)) || !validPurposeSurface(value.Purpose, value.Surface) || value.SpaceID == "" || value.CreatorID == "" || value.EditionID == "" || !validSlug(value.SeriesSlug) || !validSlug(value.EditionSlug) || !validDocumentVersion(value.ParticipationRequirementsVersion) || value.ExpectedVersion < 1 || value.ExpiresAt.IsZero() || value.ExpiresAt.Location() != time.UTC {
		return false
	}
	config, err := r.config(value.SeriesSlug)
	return err == nil && config.EditionSlug == value.EditionSlug && config.ParticipationRequirementsVersion == value.ParticipationRequirementsVersion
}

func (r *SealedTournamentBindingRegistry) ValidateBinding(ctx context.Context, subject Subject, operation contract4competios.OperationRef, ref contract4competios.BindingRef, purpose contract4competios.InteractionPurpose) error {
	_, err := r.boundReference(ctx, subject, operation, ref, purpose)
	return err
}

// boundReference opens a sealed reference and proves that it was issued to
// this subject for this operation and purpose and has not expired.
func (r *SealedTournamentBindingRegistry) boundReference(ctx context.Context, subject Subject, operation contract4competios.OperationRef, ref contract4competios.BindingRef, purpose contract4competios.InteractionPurpose) (TournamentBinding, error) {
	binding, err := r.open(ref)
	if err != nil || operation != binding.OperationRef || purpose != binding.Purpose || subject.BotProfileID != binding.BotProfileID || subject.PrincipalRef == "" || !binding.ExpiresAt.After(r.now().UTC()) {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	principal, telegram, err := r.binder.BindIdentity(ctx, subject)
	if err != nil || principal != binding.Principal || telegram != binding.Telegram {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	return binding, nil
}

func (r *SealedTournamentBindingRegistry) ValidateStoredBinding(ctx context.Context, subject Subject, stored StoredInteraction) error {
	_, err := r.storedBinding(ctx, subject, stored)
	return err
}

// storedBinding returns the trusted binding sealed in a live interaction, once
// the interaction's own columns prove to be the ones it was issued with.
func (r *SealedTournamentBindingRegistry) storedBinding(ctx context.Context, subject Subject, stored StoredInteraction) (TournamentBinding, error) {
	binding, err := r.boundReference(ctx, subject, stored.OperationRef, stored.BindingRef, stored.Purpose)
	if err != nil || !stored.RevokedAt.IsZero() || !stored.ExpiresAt.After(r.now().UTC()) || stored.BotProfileID != binding.BotProfileID || stored.Surface != binding.Surface || stored.ExpectedVersion != fmt.Sprintf("v%d", binding.ExpectedVersion) || stored.ExpiresAt.UTC().Unix() != binding.ExpiresAt.Unix() {
		return TournamentBinding{}, ErrInvalidInteraction
	}
	return binding, nil
}

func (r *SealedTournamentBindingRegistry) ValidatePersonalNavigation(ctx context.Context, subject Subject, stored StoredInteraction, target contract4competios.TournamentNavigationTarget) error {
	binding, err := r.storedBinding(ctx, subject, stored)
	if err != nil || target.SeriesSlug != binding.SeriesSlug || target.EditionSlug != binding.EditionSlug {
		return ErrInvalidInteraction
	}
	if target.Kind == contract4competios.TournamentNavigationBattle {
		_, err = r.ResolveTournamentBattleNavigation(ctx, subject, stored, target)
		return err
	}
	if target.Kind == contract4competios.TournamentNavigationEditionParticipationRequirements && target.DocumentVersion != binding.ParticipationRequirementsVersion {
		return ErrInvalidInteraction
	}
	return nil
}

// ResolveTournamentBattleNavigation performs the same subject/binding checks
// as card refresh before exposing a typed internal battle target to Competios'
// web adapter.
func (r *SealedTournamentBindingRegistry) ResolveTournamentBattleNavigation(ctx context.Context, subject Subject, stored StoredInteraction, target contract4competios.TournamentNavigationTarget) (ResolvedTournamentBattleTarget, error) {
	binding, err := r.storedBinding(ctx, subject, stored)
	if err != nil || r.battleNavigation == nil || target.SeriesSlug != binding.SeriesSlug || target.EditionSlug != binding.EditionSlug {
		return ResolvedTournamentBattleTarget{}, ErrInvalidInteraction
	}
	return r.battleNavigation.ResolveTournamentBattleNavigation(ctx, binding, target)
}

func (r *SealedTournamentBindingRegistry) ResolveSeriesCommandBinding(ctx context.Context, subject Subject, stored StoredInteraction) (SeriesCommandBinding, error) {
	binding, err := r.storedBinding(ctx, subject, stored)
	if err != nil {
		return SeriesCommandBinding{}, err
	}
	return SeriesCommandBinding{SpaceID: binding.SpaceID, CreatorID: binding.CreatorID, EditionID: binding.EditionID, CallerSubjectID: string(binding.CreatorID), ExpectedVersion: binding.ExpectedVersion}, nil
}

var _ BindingRegistry = (*SealedTournamentBindingRegistry)(nil)
var _ StoredBindingRegistry = (*SealedTournamentBindingRegistry)(nil)
var _ SeriesCommandBindingResolver = (*SealedTournamentBindingRegistry)(nil)

// productionAuthority turns the generic host capability into the existing
// interaction Authority contract without putting any host persistence here.
type productionAuthority struct {
	registry  *SealedTournamentBindingRegistry
	authority TournamentInteractionAuthority
}

func (a productionAuthority) AuthorizeInteractionIssue(ctx context.Context, subject Subject, stored StoredInteraction) error {
	return a.authorize(ctx, subject, stored)
}
func (a productionAuthority) AuthorizeInteraction(ctx context.Context, subject Subject, stored StoredInteraction, _ contract4competios.InteractionAction) error {
	return a.authorize(ctx, subject, stored)
}
func (a productionAuthority) authorize(ctx context.Context, subject Subject, stored StoredInteraction) error {
	binding, err := a.registry.storedBinding(ctx, subject, stored)
	if err != nil || a.authority.AuthorizeTournamentSeriesInteraction(ctx, subject, binding.SpaceID, binding.EditionID, binding.BotProfileID, binding.Surface, binding.Purpose) != nil {
		return ErrInvalidInteraction
	}
	return nil
}

// productionCardBindingPort performs the durable card lookup before sealing a
// binding.  It does not cache aggregate data, so changing visibility,
// authority, documents or competition state is observed on refresh.
type productionCardBindingPort struct{ runtime *productionRuntime }
type productionRuntime struct {
	seriesService    *series.Service
	seriesRepository series.Repository
	editions         series.EditionSlugIdentityRepository
	competitions     competios.Repository
	interactions     Repository
	registry         *SealedTournamentBindingRegistry
	authority        TournamentInteractionAuthority
	creators         TournamentCreatorResolver
	now              func() time.Time
}

func (p productionCardBindingPort) BindTournamentSeriesCard(ctx context.Context, request TournamentSeriesCardBindingRequest) (TournamentSeriesCardBinding, error) {
	if p.runtime == nil || request.Subject.PrincipalRef == "" || !validSlug(request.SeriesSlug) || !validPurposeSurface(contract4competios.InteractionPurposePersonalStatus, request.Surface) {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	current, err := p.runtime.resolveCurrent(ctx, request.SeriesSlug)
	if err != nil {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	aggregate, edition, config := current.aggregate, current.edition, current.config
	subject := subject(request.BotProfileID, request.Subject)
	if err := p.runtime.authority.AuthorizeTournamentSeriesInteraction(ctx, subject, aggregate.SpaceID, edition.ID, request.BotProfileID, request.Surface, contract4competios.InteractionPurposePersonalStatus); err != nil {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	creator, err := p.runtime.creators.ResolveTournamentCreator(ctx, subject, aggregate.SpaceID, edition.ID)
	if err != nil || creator == "" {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	principal, telegram, err := p.runtime.registry.binder.BindIdentity(ctx, subject)
	if err != nil {
		return TournamentSeriesCardBinding{}, ErrInvalidInteraction
	}
	op, err := p.runtime.operation()
	if err != nil {
		return TournamentSeriesCardBinding{}, err
	}
	expires := p.runtime.now().UTC().Add(cardLifetime)
	binding := TournamentBinding{OperationRef: op, BotProfileID: request.BotProfileID, Principal: principal, Telegram: telegram, Surface: request.Surface, Purpose: contract4competios.InteractionPurposePersonalStatus, SpaceID: aggregate.SpaceID, CreatorID: creator, EditionID: edition.ID, SeriesSlug: config.SeriesSlug, EditionSlug: config.EditionSlug, ParticipationRequirementsVersion: config.ParticipationRequirementsVersion, ExpectedVersion: aggregate.Version, ExpiresAt: expires}
	ref, err := p.runtime.registry.issue(ctx, subject, binding)
	if err != nil {
		return TournamentSeriesCardBinding{}, err
	}
	return TournamentSeriesCardBinding{OperationRef: op, BindingRef: ref, ExpectedVersion: fmt.Sprintf("v%d", aggregate.Version), ParticipationRequirementsVersion: config.ParticipationRequirementsVersion, ExpiresAt: expires, Presentation: current.presentation}, nil
}

func (p productionCardBindingPort) PresentationForTournamentSeriesCard(ctx context.Context, request TournamentSeriesCardPresentationRequest) (TournamentSeriesCardRefresh, error) {
	if p.runtime == nil || request.Subject.PrincipalRef == "" || request.LaunchHandle == "" {
		return TournamentSeriesCardRefresh{}, ErrInvalidInteraction
	}
	stored, err := p.runtime.interactions.Get(ctx, hashHandle(contract4competios.InteractionHandle(request.LaunchHandle)))
	if err != nil {
		return TournamentSeriesCardRefresh{}, ErrInvalidInteraction
	}
	subject := subject(request.BotProfileID, request.Subject)
	binding, err := p.runtime.registry.storedBinding(ctx, subject, stored)
	if err != nil || stored.Surface != request.Surface {
		return TournamentSeriesCardRefresh{}, ErrInvalidInteraction
	}
	if err := p.runtime.authority.AuthorizeTournamentSeriesInteraction(ctx, subject, binding.SpaceID, binding.EditionID, request.BotProfileID, request.Surface, binding.Purpose); err != nil {
		return TournamentSeriesCardRefresh{}, ErrInvalidInteraction
	}
	current, err := p.runtime.resolveCurrent(ctx, binding.SeriesSlug)
	if err != nil || current.aggregate.SpaceID != binding.SpaceID || current.edition.ID != binding.EditionID {
		return TournamentSeriesCardRefresh{}, ErrInvalidInteraction
	}
	return TournamentSeriesCardRefresh{ParticipationRequirementsVersion: binding.ParticipationRequirementsVersion, ExpiresAt: stored.ExpiresAt, Presentation: current.presentation}, nil
}

func (p *productionRuntime) operation() (contract4competios.OperationRef, error) {
	raw := make([]byte, 24)
	if _, err := io.ReadFull(p.registry.random, raw); err != nil {
		return "", err
	}
	return contract4competios.OperationRef("op2." + base64.RawURLEncoding.EncodeToString(raw)), nil
}

// currentCard is one Series' validated durable state and the public
// presentation derived from exactly that state.
type currentCard struct {
	aggregate    *series.Series
	edition      series.Edition
	config       TournamentCardPresentationConfig
	presentation contract4competios.TournamentSeriesCardPresentation
}

func (p *productionRuntime) resolveCurrent(ctx context.Context, slug string) (currentCard, error) {
	config, err := p.registry.config(slug)
	if err != nil {
		return currentCard{}, err
	}
	public, err := p.seriesService.PublicBySlug(ctx, slug)
	if err != nil {
		return currentCard{}, err
	}
	aggregate, err := p.seriesRepository.GetBySlug(ctx, slug)
	if err != nil || aggregate == nil || aggregate.SpaceID != public.SpaceID || aggregate.Slug != public.Slug || aggregate.Name != public.Name || aggregate.EditorialRank != public.EditorialRank || aggregate.Visibility != series.VisibilityPublic || public.Momentum.Receipt.SeriesSpaceID != aggregate.SpaceID || public.Momentum.Receipt.SourceVersion != aggregate.Version {
		return currentCard{}, ErrInvalidInteraction
	}
	editionID, err := p.editions.ResolveEditionIDBySlug(ctx, aggregate.SpaceID, config.EditionSlug)
	if err != nil {
		return currentCard{}, err
	}
	edition, competition, err := resolveTargetCompetition(ctx, p.editions, p.competitions, aggregate.SpaceID, editionID, config.EditionSlug)
	if err != nil || competition.Visibility != competios.VisibilityPublic {
		return currentCard{}, ErrInvalidInteraction
	}
	if _, err := p.seriesService.ParticipationRequirements(ctx, aggregate.SpaceID, edition.ID, string(config.ParticipationRequirementsVersion)); err != nil {
		return currentCard{}, ErrInvalidInteraction
	}
	presentation, err := presentCard(public, aggregate, edition, competition, config)
	return currentCard{aggregate: aggregate, edition: edition, config: config, presentation: presentation}, err
}

// presentCard derives public copy from a validated competition.
func presentCard(public series.PublicSeriesProjection, aggregate *series.Series, edition series.Edition, competition *competios.Competition, config TournamentCardPresentationConfig) (contract4competios.TournamentSeriesCardPresentation, error) {
	minimum, minimumErr := competition.Format.MinimumEntriesToLock()
	maximum, maximumErr := competition.Format.RequiredEntries()
	confirmed := 0
	for _, entry := range competition.Entries {
		if entry.WithdrawnAt.IsZero() {
			confirmed++
		}
	}
	seriesProjection := contract4competios.PublicTournamentSeriesProjection{Slug: public.Slug, Name: public.Name, Official: public.Official, EditorialRank: public.EditorialRank, CurrentEdition: edition.Slug, MinimumParties: uint16(minimum), TargetParties: uint16(maximum), MaximumParties: uint16(maximum), Navigation: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationSeries, SeriesSlug: public.Slug}}
	editionProjection := contract4competios.PublicTournamentEditionProjection{Slug: edition.Slug, Name: edition.Name, State: string(competition.Status), ConfirmedParties: uint16(confirmed), MaximumParties: uint16(maximum), Bracket: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEdition, SeriesSlug: public.Slug, EditionSlug: edition.Slug}, History: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationHistory, SeriesSlug: public.Slug, EditionSlug: edition.Slug}}
	presentation := contract4competios.TournamentSeriesCardPresentation{Series: seriesProjection, Edition: editionProjection, ParticipationRequirements: contract4competios.TournamentNavigationTarget{Kind: contract4competios.TournamentNavigationEditionParticipationRequirements, SeriesSlug: public.Slug, EditionSlug: edition.Slug, DocumentVersion: config.ParticipationRequirementsVersion}, FormatSummary: config.FormatSummary, PublishedTimeline: config.PublishedTimeline, PublishedDeadline: cloneDeadline(config.PublishedDeadline)}
	version, versionErr := publicPresentationVersion(aggregate.Version, competition.Version, presentation)
	if err := errors.Join(minimumErr, maximumErr, versionErr); err != nil {
		return contract4competios.TournamentSeriesCardPresentation{}, err
	}
	presentation.Series.ProjectionVersion = version
	presentation.Edition.ProjectionVersion = version
	presentation.ProjectionVersion = version
	return presentation, nil
}

func publicPresentationVersion(seriesVersion, competitionVersion int64, presentation contract4competios.TournamentSeriesCardPresentation) (string, error) {
	if seriesVersion < 1 || competitionVersion < 0 {
		return "", ErrInvalidInteraction
	}
	presentation.Series.ProjectionVersion = ""
	presentation.Edition.ProjectionVersion = ""
	presentation.ProjectionVersion = ""
	return projectionRevision("u1_", presentation, strconv.FormatInt(seriesVersion, 10), strconv.FormatInt(competitionVersion, 10))
}

func personalProjectionVersion(seriesVersion int64, sourceRevision, presentationRevision string, projection contract4competios.PersonalTournamentStatusProjection) (string, error) {
	if seriesVersion < 1 || !validVersion(sourceRevision) || !validVersion(presentationRevision) {
		return "", ErrInvalidInteraction
	}
	projection.ProjectionVersion = ""
	return projectionRevision("p1_", projection, strconv.FormatInt(seriesVersion, 10), sourceRevision, presentationRevision)
}

// projectionRevision digests a projection, which must not carry a revision yet,
// together with the revisions of the durable sources it was derived from.
func projectionRevision(prefix string, projection any, sources ...string) (string, error) {
	encoded, err := json.Marshal(projection)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, source := range sources {
		_, _ = hash.Write(append([]byte(source), 0))
	}
	_, _ = hash.Write(encoded)
	return prefix + base64.RawURLEncoding.EncodeToString(hash.Sum(nil)[:9]), nil
}

func cloneDeadline(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := value.UTC()
	return &copy
}

// productionProjectionReader re-reads the sealed binding and durable Series
// aggregate for every card refresh.  The personal port supplies related state
// only after the registry has proven its subject/edition closure.
type productionProjectionReader struct {
	runtime  *productionRuntime
	personal TournamentPersonalStatePort
}

func (p productionProjectionReader) DiscoverTournamentSeries(ctx context.Context, _ contract4competios.BotProfileID) ([]contract4competios.PublicTournamentSeriesProjection, error) {
	keys := make([]string, 0, len(p.runtime.registry.configs))
	for key := range p.runtime.registry.configs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]contract4competios.PublicTournamentSeriesProjection, 0, len(keys))
	for _, key := range keys {
		current, err := p.runtime.resolveCurrent(ctx, key)
		if err != nil {
			// Configuration is an explicit publication decision.  Silently
			// omitting a configured Series would make broken durable state look
			// like a deliberate unlisting, so discovery fails closed instead.
			return nil, ErrInvalidInteraction
		}
		result = append(result, current.presentation.Series)
	}
	return result, nil
}
func (p productionProjectionReader) PublicTournamentEdition(ctx context.Context, _ contract4competios.BotProfileID, seriesSlug, editionSlug string) (contract4competios.PublicTournamentEditionProjection, error) {
	current, err := p.runtime.resolveCurrent(ctx, seriesSlug)
	if err != nil || editionSlug != current.edition.Slug {
		return contract4competios.PublicTournamentEditionProjection{}, ErrInvalidInteraction
	}
	return current.presentation.Edition, nil
}
func (p productionProjectionReader) CurrentInteractionProjection(ctx context.Context, subject Subject, stored StoredInteraction) (contract4competios.PersonalTournamentStatusProjection, error) {
	return p.BuildPersonalSeriesProjection(ctx, subject, stored, nil)
}
func (p productionProjectionReader) BuildPersonalSeriesProjection(ctx context.Context, subject Subject, stored StoredInteraction, _ *series.Series) (contract4competios.PersonalTournamentStatusProjection, error) {
	binding, err := p.runtime.registry.storedBinding(ctx, subject, stored)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	creator, err := p.runtime.creators.ResolveTournamentCreator(ctx, subject, binding.SpaceID, binding.EditionID)
	if err != nil || creator != binding.CreatorID {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	// The creator resolver may itself read the Series aggregate. Resolve the
	// complete current card afterwards so a concurrent lifecycle mutation
	// cannot be projected from an older caller-supplied aggregate and the
	// callback revision covers the same public sources as the card.
	current, err := p.runtime.resolveCurrent(ctx, binding.SeriesSlug)
	if err != nil || current.aggregate.SpaceID != binding.SpaceID || current.edition.ID != binding.EditionID {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	bound, err := series.ValidateBoundCreatorApplication(current.aggregate, binding.CreatorID, binding.EditionID)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	state, err := p.personal.PersonalTournamentState(ctx, binding, current.aggregate)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, err
	}
	projection := contract4competios.PersonalTournamentStatusProjection{ApplicationState: string(bound.Application.State), CommitmentState: string(bound.Commitment.State), Qualifier: state.Qualifier, EntryRoster: state.EntryRoster, Pairing: state.Pairing, Completion: state.Completion, NextAction: state.NextAction}
	projection.ProjectionVersion, err = personalProjectionVersion(current.aggregate.Version, state.SourceRevision, current.presentation.ProjectionVersion, projection)
	if err != nil {
		return contract4competios.PersonalTournamentStatusProjection{}, ErrInvalidInteraction
	}
	return projection, nil
}

var _ ProjectionReader = productionProjectionReader{}
var _ SeriesPersonalProjectionBuilder = productionProjectionReader{}

func NewProductionTournamentSeriesCard(config ProductionTournamentCardConfig) (*ProductionTournamentCard, error) {
	if config.SeriesService == nil || config.SeriesRepository == nil || config.InteractionRepository == nil || config.Authority == nil {
		return nil, ErrInvalidInteraction
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	binder, err := NewHMACIdentityBinder(config.IdentityKey)
	if err != nil {
		return nil, err
	}
	registry, err := NewSealedTournamentBindingRegistry(config.BindingKey, binder, config.Authority, config.Presentations, config.Now, config.Random)
	if err != nil {
		return nil, err
	}
	battleNavigation, battleErr := NewCompetiosTournamentBattleNavigation(config.BindingKey, config.EditionRepository, config.CompetitionRepository, config.QualificationRepository)
	registry.battleNavigation = battleNavigation
	creators, personal := config.Creators, config.PersonalState
	var creatorsErr, personalErr error
	if creators == nil {
		creators, creatorsErr = NewCompetiosTournamentCreatorResolver(config.SeriesRepository)
	}
	if personal == nil {
		personal, personalErr = NewCompetiosTournamentPersonalState(CompetiosTournamentPersonalStateConfig{Editions: config.EditionRepository, Competitions: config.CompetitionRepository, Qualifications: config.QualificationRepository, BattleNavigation: battleNavigation})
	}
	runtime := &productionRuntime{seriesService: config.SeriesService, seriesRepository: config.SeriesRepository, editions: config.EditionRepository, competitions: config.CompetitionRepository, interactions: config.InteractionRepository, registry: registry, authority: config.Authority, creators: creators, now: config.Now}
	reader := productionProjectionReader{runtime: runtime, personal: personal}
	source := &SeriesProjectionSource{Reader: reader, Service: config.SeriesService, Repository: config.SeriesRepository, Bindings: registry, Projector: reader}
	service, serviceErr := New(config.InteractionRepository, productionAuthority{registry: registry, authority: config.Authority}, source, binder, registry, config.Now)
	facade, facadeErr := NewTournamentSeriesCardFacade(service, productionCardBindingPort{runtime: runtime}, config.Now)
	if err = errors.Join(battleErr, creatorsErr, personalErr, serviceErr, facadeErr); err != nil {
		return nil, err
	}
	return &ProductionTournamentCard{Application: facade, service: service, registry: registry}, nil
}

var _ TournamentSeriesCardBindingPort = productionCardBindingPort{}
