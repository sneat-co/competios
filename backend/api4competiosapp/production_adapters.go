package api4competiosapp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

const (
	maxPresentationSeries      = 50
	maxPresentationRules       = 32
	maxPresentationActions     = 32
	maxPresentationEditions    = 50
	maxPresentationDescription = 4_000
	maxPresentationRuleBytes   = 1_000
	maxPresentationActionLabel = 160
	maxPresentationAliases     = 32
)

// ProductionEditionSlugResolver adapts a durable Edition repository for the
// API facade. A result is accepted only after both the slug index and the
// aggregate prove the supplied Space owns the same Edition.
type ProductionEditionSlugResolver struct {
	repository series.EditionSlugIdentityRepository
}

// NewProductionEditionSlugResolver constructs the production resolver over a
// durable Competios Edition repository. It has no game, host, or origin
// dependency.
func NewProductionEditionSlugResolver(repository series.EditionSlugIdentityRepository) (*ProductionEditionSlugResolver, error) {
	if repository == nil {
		return nil, errors.New("api4competiosapp: edition identity repository is required")
	}
	return &ProductionEditionSlugResolver{repository: repository}, nil
}

func (r *ProductionEditionSlugResolver) ResolveEditionSlug(ctx context.Context, spaceID series.SpaceID, slug string) (series.EditionID, error) {
	if r == nil || r.repository == nil || !validPresentationSlug(slug) || spaceID == "" {
		return "", series.ErrInvalidSeries
	}
	id, err := r.repository.ResolveEditionIDBySlug(ctx, spaceID, slug)
	if err != nil {
		return "", normalizeEditionNotFound(err)
	}
	edition, err := r.repository.GetEdition(ctx, spaceID, id)
	if err != nil {
		return "", normalizeEditionNotFound(err)
	}
	if edition.SpaceID != spaceID || edition.ID != id || edition.Slug != slug || series.ValidatePersistedEdition(edition) != nil {
		return "", series.ErrInvalidSeries
	}
	return id, nil
}

func (r *ProductionEditionSlugResolver) EditionSlug(ctx context.Context, spaceID series.SpaceID, id series.EditionID) (string, error) {
	if r == nil || r.repository == nil || spaceID == "" || id == "" {
		return "", series.ErrInvalidSeries
	}
	edition, err := r.repository.GetEdition(ctx, spaceID, id)
	if err != nil {
		return "", normalizeEditionNotFound(err)
	}
	if edition.SpaceID != spaceID || edition.ID != id || !validPresentationSlug(edition.Slug) || series.ValidatePersistedEdition(edition) != nil {
		return "", series.ErrInvalidSeries
	}
	resolvedID, err := r.repository.ResolveEditionIDBySlug(ctx, spaceID, edition.Slug)
	if err != nil {
		return "", normalizeEditionNotFound(err)
	}
	if resolvedID != id {
		return "", series.ErrInvalidSeries
	}
	return edition.Slug, nil
}

func normalizeEditionNotFound(err error) error {
	if errors.Is(err, series.ErrEditionNotFound) {
		return series.ErrSeriesNotFound
	}
	return err
}

var _ EditionSlugResolver = (*ProductionEditionSlugResolver)(nil)

// SeriesPresentationConfig is immutable host-owned public copy and route
// configuration. Competios derives every mutable fact (edition binding,
// competition state, capacity, and revision) from its durable repositories.
// The configuration deliberately carries no origin, Space ID, contacts,
// access evidence, or game-specific mechanics.
type SeriesPresentationConfig struct {
	Slug                string
	Description         string
	Rules               []string
	Actions             []Action
	CurrentEditionSlug  string
	HistoryEditionSlugs []string
	Competitions        []CompetitionPresentationConfig
}

// CompetitionPresentationConfig binds a stable public competition route to
// one immutable Series Edition target. The target competition ID is never a
// host setting: it is read and verified from the Edition aggregate.
type CompetitionPresentationConfig struct {
	Slug          string
	EditionSlug   string
	LegacyAliases []string
}

// RepositoryPublicPresentationConfig composes a generic presentation adapter.
// SeriesService supplies public visibility checks; the Edition and Competition
// repositories provide source-of-truth mutable presentation facts.
type RepositoryPublicPresentationConfig struct {
	SeriesService *series.Service
	Editions      series.EditionSlugIdentityRepository
	Competitions  competios.Repository
	Series        []SeriesPresentationConfig
}

// RepositoryPublicPresentation is the Competios-owned production implementation
// of PublicPresentationPort. Hosts supply branded copy and navigation only.
type RepositoryPublicPresentation struct {
	seriesService *series.Service
	editions      series.EditionSlugIdentityRepository
	competitions  competios.Repository
	bySeriesSlug  map[string]SeriesPresentationConfig
	byCompetition map[string]competitionRoute
	aliases       map[string]string
}

type competitionRoute struct {
	seriesSlug  string
	editionSlug string
	config      CompetitionPresentationConfig
}

// NewRepositoryPublicPresentation validates the complete bounded host
// configuration up front. Invalid or ambiguous routes cannot become public
// merely because a later repository lookup happens to succeed.
func NewRepositoryPublicPresentation(config RepositoryPublicPresentationConfig) (*RepositoryPublicPresentation, error) {
	if config.SeriesService == nil || config.Editions == nil || config.Competitions == nil {
		return nil, errors.New("api4competiosapp: public presentation repositories are required")
	}
	if len(config.Series) == 0 || len(config.Series) > maxPresentationSeries {
		return nil, errors.New("api4competiosapp: public presentation series are required and bounded")
	}
	result := &RepositoryPublicPresentation{
		seriesService: config.SeriesService,
		editions:      config.Editions,
		competitions:  config.Competitions,
		bySeriesSlug:  make(map[string]SeriesPresentationConfig, len(config.Series)),
		byCompetition: make(map[string]competitionRoute),
		aliases:       make(map[string]string),
	}
	for _, value := range config.Series {
		canonical, err := canonicalPresentationSeriesConfig(value)
		if err != nil {
			return nil, err
		}
		if _, exists := result.bySeriesSlug[canonical.Slug]; exists {
			return nil, errors.New("api4competiosapp: duplicate public series route")
		}
		result.bySeriesSlug[canonical.Slug] = canonical
		for _, competition := range canonical.Competitions {
			route := competitionRoute{seriesSlug: canonical.Slug, editionSlug: competition.EditionSlug, config: competition}
			if _, exists := result.byCompetition[competition.Slug]; exists {
				return nil, errors.New("api4competiosapp: duplicate public competition route")
			}
			if _, exists := result.aliases[competition.Slug]; exists {
				return nil, errors.New("api4competiosapp: competition route collides with an alias")
			}
			result.byCompetition[competition.Slug] = route
			for _, alias := range competition.LegacyAliases {
				if _, exists := result.byCompetition[alias]; exists || alias == competition.Slug {
					return nil, errors.New("api4competiosapp: competition alias collides with a canonical route")
				}
				if existing, exists := result.aliases[alias]; exists && existing != competition.Slug {
					return nil, errors.New("api4competiosapp: duplicate competition alias")
				}
				result.aliases[alias] = competition.Slug
			}
		}
	}
	return result, nil
}

func canonicalPresentationSeriesConfig(value SeriesPresentationConfig) (SeriesPresentationConfig, error) {
	if !validPresentationSlug(value.Slug) || !validPresentationText(value.Description, maxPresentationDescription, false) ||
		len(value.Rules) > maxPresentationRules || len(value.Actions) > maxPresentationActions ||
		len(value.HistoryEditionSlugs) > maxPresentationEditions || len(value.Competitions) > maxPresentationEditions {
		return SeriesPresentationConfig{}, errors.New("api4competiosapp: invalid public series presentation configuration")
	}
	value.Description = strings.TrimSpace(value.Description)
	value.Rules = append([]string(nil), value.Rules...)
	value.Actions = append([]Action(nil), value.Actions...)
	value.HistoryEditionSlugs = append([]string(nil), value.HistoryEditionSlugs...)
	value.Competitions = append([]CompetitionPresentationConfig(nil), value.Competitions...)
	seenEditions := map[string]bool{}
	if value.CurrentEditionSlug != "" {
		if !validPresentationSlug(value.CurrentEditionSlug) {
			return SeriesPresentationConfig{}, errors.New("api4competiosapp: invalid current edition route")
		}
		seenEditions[value.CurrentEditionSlug] = true
	}
	for index, rule := range value.Rules {
		if !validPresentationText(rule, maxPresentationRuleBytes, true) {
			return SeriesPresentationConfig{}, errors.New("api4competiosapp: invalid public rule")
		}
		value.Rules[index] = strings.TrimSpace(rule)
	}
	for index, action := range value.Actions {
		if !validPresentationText(action.Label, maxPresentationActionLabel, true) || !validNavigationTarget(action.Target) {
			return SeriesPresentationConfig{}, errors.New("api4competiosapp: invalid public navigation action")
		}
		value.Actions[index].Label = strings.TrimSpace(action.Label)
	}
	for _, slug := range value.HistoryEditionSlugs {
		if !validPresentationSlug(slug) || seenEditions[slug] {
			return SeriesPresentationConfig{}, errors.New("api4competiosapp: duplicate or invalid edition history route")
		}
		seenEditions[slug] = true
	}
	seenCompetition := map[string]bool{}
	seenCompetitionEdition := map[string]bool{}
	seenAliases := map[string]bool{}
	for index, competition := range value.Competitions {
		if !validPresentationSlug(competition.Slug) || !validPresentationSlug(competition.EditionSlug) || seenCompetition[competition.Slug] ||
			seenCompetitionEdition[competition.EditionSlug] || !seenEditions[competition.EditionSlug] || len(competition.LegacyAliases) > maxPresentationAliases {
			return SeriesPresentationConfig{}, errors.New("api4competiosapp: invalid public competition route")
		}
		seenCompetition[competition.Slug] = true
		seenCompetitionEdition[competition.EditionSlug] = true
		competition.LegacyAliases = append([]string(nil), competition.LegacyAliases...)
		for _, alias := range competition.LegacyAliases {
			if !validPresentationSlug(alias) || alias == competition.Slug || seenCompetition[alias] || seenAliases[alias] {
				return SeriesPresentationConfig{}, errors.New("api4competiosapp: duplicate or invalid competition alias")
			}
			seenAliases[alias] = true
		}
		value.Competitions[index] = competition
	}
	return value, nil
}

func validPresentationSlug(value string) bool { return navigationSlugPattern.MatchString(value) }

func validPresentationText(value string, max int, required bool) bool {
	trimmed := strings.TrimSpace(value)
	if (required && trimmed == "") || len(trimmed) > max || !utf8.ValidString(trimmed) {
		return false
	}
	for _, runeValue := range trimmed {
		if runeValue < ' ' && runeValue != '\n' && runeValue != '\t' {
			return false
		}
	}
	return true
}

func validNavigationTarget(value NavigationTarget) bool {
	_, ok := mapTarget(value)
	return ok
}

func (p *RepositoryPublicPresentation) SeriesPresentation(ctx context.Context, slug string) (SeriesPresentation, error) {
	public, config, err := p.publicSeriesConfig(ctx, slug)
	if err != nil {
		return SeriesPresentation{}, err
	}
	current, history, err := p.materializeConfiguredEditions(ctx, public.SpaceID, config)
	if err != nil {
		return SeriesPresentation{}, err
	}
	if err := p.validateDocumentActions(ctx, public.SpaceID, config); err != nil {
		return SeriesPresentation{}, err
	}
	return SeriesPresentation{Description: config.Description, Rules: append([]string(nil), config.Rules...), CurrentEdition: current, History: history, Actions: append([]Action(nil), config.Actions...)}, nil
}

// validateDocumentActions makes document navigation targets more than shaped
// strings: every configured version must resolve to the immutable public
// document for this public Series (and, where applicable, exact Edition).
func (p *RepositoryPublicPresentation) validateDocumentActions(ctx context.Context, spaceID series.SpaceID, config SeriesPresentationConfig) error {
	for _, action := range config.Actions {
		target := action.Target
		switch target.Kind {
		case "application-privacy-notice":
			if target.SeriesSlug != config.Slug {
				return series.ErrInvalidSeries
			}
			document, err := p.seriesService.ApplicationPrivacyNotice(ctx, spaceID, target.DocumentVersion)
			if err != nil {
				return err
			}
			if document.Version != target.DocumentVersion {
				return series.ErrInvalidSeries
			}
		case "edition-participation-requirements":
			if target.SeriesSlug != config.Slug || !configuredEdition(config, target.EditionSlug) {
				return series.ErrInvalidSeries
			}
			id, err := p.editions.ResolveEditionIDBySlug(ctx, spaceID, target.EditionSlug)
			if err != nil {
				return normalizeEditionNotFound(err)
			}
			document, err := p.seriesService.ParticipationRequirements(ctx, spaceID, id, target.DocumentVersion)
			if err != nil {
				return err
			}
			if document.Version != target.DocumentVersion {
				return series.ErrInvalidSeries
			}
		}
	}
	return nil
}

func (p *RepositoryPublicPresentation) EditionPresentation(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID, slug string) (EditionPresentation, error) {
	if p == nil || spaceID == "" || editionID == "" || !validPresentationSlug(slug) {
		return EditionPresentation{}, series.ErrInvalidSeries
	}
	_, config, err := p.publicSeriesConfigForSpace(ctx, spaceID)
	if err != nil {
		return EditionPresentation{}, err
	}
	if !configuredEdition(config, slug) {
		return EditionPresentation{}, series.ErrSeriesNotFound
	}
	edition, err := p.editions.GetEdition(ctx, spaceID, editionID)
	if err != nil {
		return EditionPresentation{}, normalizeEditionNotFound(err)
	}
	if edition.SpaceID != spaceID || edition.ID != editionID || edition.Slug != slug || series.ValidatePersistedEdition(edition) != nil {
		return EditionPresentation{}, series.ErrInvalidSeries
	}
	return p.editionPresentation(ctx, config, edition)
}

func (p *RepositoryPublicPresentation) CompetitionPresentation(ctx context.Context, slug string) (CompetitionPresentation, error) {
	if p == nil || !validPresentationSlug(slug) {
		return CompetitionPresentation{}, series.ErrSeriesNotFound
	}
	route, exists := p.byCompetition[slug]
	if !exists {
		return CompetitionPresentation{}, series.ErrSeriesNotFound
	}
	return p.competitionPresentation(ctx, route)
}

func (p *RepositoryPublicPresentation) CompetitionAlias(ctx context.Context, slug string) (string, error) {
	if p == nil || !validPresentationSlug(slug) {
		return "", series.ErrSeriesNotFound
	}
	canonical, exists := p.aliases[slug]
	if !exists {
		return "", series.ErrSeriesNotFound
	}
	if _, err := p.CompetitionPresentation(ctx, canonical); err != nil {
		return "", err
	}
	return canonical, nil
}

func (p *RepositoryPublicPresentation) publicSeriesConfig(ctx context.Context, slug string) (series.PublicSeriesProjection, SeriesPresentationConfig, error) {
	if p == nil || p.seriesService == nil || !validPresentationSlug(slug) {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrSeriesNotFound
	}
	config, exists := p.bySeriesSlug[slug]
	if !exists {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrSeriesNotFound
	}
	public, err := p.seriesService.PublicBySlug(ctx, slug)
	if err != nil {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, err
	}
	if public.Slug != slug || public.SpaceID == "" {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrInvalidSeries
	}
	return public, config, nil
}

func (p *RepositoryPublicPresentation) publicSeriesConfigForSpace(ctx context.Context, spaceID series.SpaceID) (series.PublicSeriesProjection, SeriesPresentationConfig, error) {
	if p == nil || spaceID == "" {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrSeriesNotFound
	}
	var found *struct {
		public series.PublicSeriesProjection
		config SeriesPresentationConfig
	}
	keys := make([]string, 0, len(p.bySeriesSlug))
	for slug := range p.bySeriesSlug {
		keys = append(keys, slug)
	}
	sort.Strings(keys)
	for _, slug := range keys {
		public, config, err := p.publicSeriesConfig(ctx, slug)
		if errors.Is(err, series.ErrSeriesNotFound) {
			continue
		}
		if err != nil {
			return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, err
		}
		if public.SpaceID != spaceID {
			continue
		}
		if found != nil {
			return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrInvalidSeries
		}
		found = &struct {
			public series.PublicSeriesProjection
			config SeriesPresentationConfig
		}{public: public, config: config}
	}
	if found == nil {
		return series.PublicSeriesProjection{}, SeriesPresentationConfig{}, series.ErrSeriesNotFound
	}
	return found.public, found.config, nil
}

func (p *RepositoryPublicPresentation) materializeConfiguredEditions(ctx context.Context, spaceID series.SpaceID, config SeriesPresentationConfig) (*EditionPresentation, []EditionSummary, error) {
	var current *EditionPresentation
	if config.CurrentEditionSlug != "" {
		id, err := p.editions.ResolveEditionIDBySlug(ctx, spaceID, config.CurrentEditionSlug)
		if err != nil {
			// A configured current edition whose document is not yet written
			// degrades to an empty "not yet open" shell — the series projection
			// (description, rules) still renders. Only a genuine infrastructure
			// error (not ErrEditionNotFound) propagates.
			if !errors.Is(err, series.ErrEditionNotFound) {
				return nil, nil, err
			}
		} else {
			edition, err := p.editions.GetEdition(ctx, spaceID, id)
			if err != nil {
				if !errors.Is(err, series.ErrEditionNotFound) {
					return nil, nil, err
				}
			} else {
				presented, err := p.editionPresentation(ctx, config, edition)
				if err != nil {
					return nil, nil, err
				}
				current = &presented
			}
		}
	}
	history := make([]EditionSummary, 0, len(config.HistoryEditionSlugs))
	for _, slug := range config.HistoryEditionSlugs {
		id, err := p.editions.ResolveEditionIDBySlug(ctx, spaceID, slug)
		if err != nil {
			// A history edition not yet provisioned is skipped rather than
			// treated as a series-level failure.
			if !errors.Is(err, series.ErrEditionNotFound) {
				return nil, nil, err
			}
			continue
		}
		edition, err := p.editions.GetEdition(ctx, spaceID, id)
		if err != nil {
			if !errors.Is(err, series.ErrEditionNotFound) {
				return nil, nil, err
			}
			continue
		}
		presented, err := p.editionPresentation(ctx, config, edition)
		if err != nil {
			return nil, nil, err
		}
		history = append(history, presented.EditionSummary)
	}
	return current, history, nil
}

func (p *RepositoryPublicPresentation) editionPresentation(ctx context.Context, config SeriesPresentationConfig, edition series.Edition) (EditionPresentation, error) {
	if series.ValidatePersistedEdition(edition) != nil || !configuredEdition(config, edition.Slug) || edition.Target == nil {
		return EditionPresentation{}, series.ErrSeriesNotFound
	}
	route, exists := configuredCompetition(config, edition.Slug)
	if !exists {
		return EditionPresentation{}, series.ErrSeriesNotFound
	}
	competition, err := p.competitions.Get(ctx, edition.Target.CompetitionID)
	if err != nil {
		if errors.Is(err, competios.ErrCompetitionNotFound) {
			return EditionPresentation{}, series.ErrSeriesNotFound
		}
		return EditionPresentation{}, err
	}
	if !validPublicEditionCompetition(edition, competition) {
		return EditionPresentation{}, series.ErrInvalidSeries
	}
	entrants, fixtures, champion := buildCompetitionProjection(competition)
	sum := editionSummaryFrom(edition, competition, route.Slug)
	sum.Champion = champion
	return EditionPresentation{EditionSummary: sum, Entrants: entrants, Fixtures: fixtures}, nil
}

func (p *RepositoryPublicPresentation) competitionPresentation(ctx context.Context, route competitionRoute) (CompetitionPresentation, error) {
	public, config, err := p.publicSeriesConfig(ctx, route.seriesSlug)
	if err != nil {
		return CompetitionPresentation{}, err
	}
	id, err := p.editions.ResolveEditionIDBySlug(ctx, public.SpaceID, route.editionSlug)
	if err != nil {
		return CompetitionPresentation{}, normalizeEditionNotFound(err)
	}
	edition, err := p.editions.GetEdition(ctx, public.SpaceID, id)
	if err != nil {
		return CompetitionPresentation{}, normalizeEditionNotFound(err)
	}
	if edition.SpaceID != public.SpaceID || edition.Slug != route.editionSlug || edition.Target == nil || !configuredEdition(config, route.editionSlug) {
		return CompetitionPresentation{}, series.ErrInvalidSeries
	}
	competition, err := p.competitions.Get(ctx, edition.Target.CompetitionID)
	if err != nil {
		if errors.Is(err, competios.ErrCompetitionNotFound) {
			return CompetitionPresentation{}, series.ErrSeriesNotFound
		}
		return CompetitionPresentation{}, err
	}
	if !validPublicEditionCompetition(edition, competition) {
		return CompetitionPresentation{}, series.ErrInvalidSeries
	}
	summary := editionSummaryFrom(edition, competition, route.config.Slug)
	entrants, fixtures, champion := buildCompetitionProjection(competition)
	presentation := CompetitionPresentation{Slug: route.config.Slug, Title: competition.Name, Revision: summary.Revision, Status: summary.Status, Dates: summary.Dates, Capacity: summary.Capacity, SeriesSlug: route.seriesSlug, LegacyAliases: append([]string(nil), route.config.LegacyAliases...), Format: string(competition.Format.Kind), Entrants: entrants, Fixtures: fixtures, Champion: champion}
	if competition.Format.Kind == competios.FormatKindRoundRobin {
		if standings, err := competition.ComputeRoundRobinStandings(); err == nil {
			names := entryNameMap(competition)
			rows := make([]StandingRow, 0, len(standings.Rows))
			for _, row := range standings.Rows {
				rows = append(rows, StandingRow{EntryID: string(row.EntryID), DisplayName: names[row.EntryID], Rank: row.Rank, Points: row.Points, Wins: row.Wins, Draws: row.Draws, Losses: row.Losses, Played: row.Played})
			}
			presentation.Standings = rows
		}
	}
	return presentation, nil
}

func configuredEdition(config SeriesPresentationConfig, slug string) bool {
	return config.CurrentEditionSlug == slug || containsString(config.HistoryEditionSlugs, slug)
}

func configuredCompetition(config SeriesPresentationConfig, editionSlug string) (CompetitionPresentationConfig, bool) {
	for _, item := range config.Competitions {
		if item.EditionSlug == editionSlug {
			return item, true
		}
	}
	return CompetitionPresentationConfig{}, false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func validPublicEditionCompetition(edition series.Edition, competition *competios.Competition) bool {
	return competition != nil && competition.Validate() == nil && competition.ID == edition.Target.CompetitionID &&
		competition.OwnerSpaceID == competios.SpaceID(edition.SpaceID) && competition.Visibility == competios.VisibilityPublic
}

// entryNameMap builds an entryID→display-name lookup from the competition's
// entries. Falls back to string(entry.ParticipantID) when DisplayName is empty.
func entryNameMap(competition *competios.Competition) map[competios.EntryID]string {
	m := make(map[competios.EntryID]string, len(competition.Entries))
	for _, e := range competition.Entries {
		name := e.DisplayName
		if name == "" {
			name = string(e.ParticipantID)
		}
		m[e.ID] = name
	}
	return m
}

// buildCompetitionProjection derives entrants, fixtures, and champion from the
// competition aggregate. Voided contests are included with status "voided" so
// the public page can show the bracket history. Byes produce no fixture entry
// (their slots are partially empty). Only non-withdrawn entries appear in
// the entrant list.
func buildCompetitionProjection(competition *competios.Competition) (entrants []Entrant, fixtures []Fixture, champion string) {
	names := entryNameMap(competition)

	for _, e := range competition.Entries {
		if !e.WithdrawnAt.IsZero() {
			continue
		}
		entrants = append(entrants, Entrant{DisplayName: names[e.ID]})
	}

	for _, stage := range competition.Stages {
		for _, contest := range stage.Contests {
			f := Fixture{
				Round:    contest.StageIndex,
				Position: contest.Index,
				Status:   string(contest.Status),
			}
			for _, slot := range contest.Slots {
				if slot.EntryID != "" {
					f.ParticipantDisplayNames = append(f.ParticipantDisplayNames, names[slot.EntryID])
				}
			}
			if contest.Scheduling.Status == competios.SchedulingStatusConfirmed && !contest.Scheduling.ConfirmedStartAt.IsZero() {
				t := contest.Scheduling.ConfirmedStartAt
				f.ScheduledAt = &t
			}
			if contest.EffectiveResultID != "" {
				for _, r := range contest.Results {
					if r.ID == contest.EffectiveResultID {
						for _, placement := range r.Placements {
							if placement.Rank == 1 {
								f.WinnerDisplayName = names[placement.EntryID]
								break
							}
						}
						break
					}
				}
			}
			fixtures = append(fixtures, f)
		}
	}

	if competition.Status == competios.CompetitionStatusCompleted {
		switch competition.Format.Kind {
		case competios.FormatKindFixedKnockout, competios.FormatKindByeCapableKnockoutV1:
			champion = names[competition.KnockoutChampion()]
		case competios.FormatKindRoundRobin:
			if standings, err := competition.ComputeRoundRobinStandings(); err == nil && len(standings.Rows) > 0 {
				champion = names[standings.Rows[0].EntryID]
			}
		}
	}
	return
}

func editionSummaryFrom(edition series.Edition, competition *competios.Competition, competitionSlug string) EditionSummary {
	minimum, _ := competition.Format.MinimumEntriesToLock()
	maximum, _ := competition.Format.RequiredEntries()
	confirmed := 0
	for _, entry := range competition.Entries {
		if entry.WithdrawnAt.IsZero() {
			confirmed++
		}
	}
	return EditionSummary{
		Slug: edition.Slug, CompetitionSlug: competitionSlug, Title: edition.Name, Revision: fmt.Sprintf("v%d", competition.Version),
		Status: string(competition.Status), Dates: Dates{NotAnnounced: true},
		Capacity: Capacity{Minimum: minimum, Target: maximum, Maximum: maximum, Confirmed: confirmed},
	}
}

var _ PublicPresentationPort = (*RepositoryPublicPresentation)(nil)
