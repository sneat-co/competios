package production

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/series"
)

// EditionEligibility is the game or programme policy boundary for an exact
// Series edition. Competios still enforces its own approved/accepted state and
// atomic capacity reservation; this port supplies only any additional
// event-specific eligibility fact.
type EditionEligibility interface {
	VerifyEditionEligibility(context.Context, series.SpaceID, series.EditionID, series.CreatorID) error
}

// EditionEligibilityFunc adapts a small configured policy function without
// making a nil function an implicit allow.
type EditionEligibilityFunc func(context.Context, series.SpaceID, series.EditionID, series.CreatorID) error

func (f EditionEligibilityFunc) VerifyEditionEligibility(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID, creatorID series.CreatorID) error {
	if f == nil {
		return series.ErrPortNotConfigured
	}
	return f(ctx, spaceID, editionID, creatorID)
}

// ConfiguredEditionPolicyConfig declares immutable public documents and
// capacity for one Series Space. Game-specific eligibility remains an explicit
// per-edition port so a reference event cannot accidentally inherit another
// event's admission policy.
type ConfiguredEditionPolicyConfig struct {
	SpaceID                         series.SpaceID
	ApplicationPrivacyNotices       []series.PublicDocument
	CurrentApplicationNoticeVersion string
	Editions                        []ConfiguredEdition
}

// ConfiguredEdition is the immutable policy for one edition. Documents are
// copied at construction and on read, preserving versioned terms once a host
// has accepted the configuration.
type ConfiguredEdition struct {
	ID                        series.EditionID
	ConfirmedCapacity         int
	ParticipationRequirements []series.PublicDocument
	Eligibility               EditionEligibility
}

// ConfiguredEditionPolicy is a reusable production EditionPort. It owns no
// durable state and neither reads nor writes a host database; the Series
// aggregate remains the authority for application and capacity history.
type ConfiguredEditionPolicy struct {
	spaceID       series.SpaceID
	currentNotice string
	notices       map[string]series.PublicDocument
	editions      map[series.EditionID]configuredEdition
}

type configuredEdition struct {
	capacity     int
	requirements map[string]series.PublicDocument
	eligibility  EditionEligibility
}

var _ series.EditionPort = (*ConfiguredEditionPolicy)(nil)

func NewConfiguredEditionPolicy(config ConfiguredEditionPolicyConfig) (*ConfiguredEditionPolicy, error) {
	if config.SpaceID == "" || config.CurrentApplicationNoticeVersion == "" || len(config.ApplicationPrivacyNotices) == 0 || len(config.Editions) == 0 {
		return nil, errors.New("competios production: configured edition policy is incomplete")
	}
	result := &ConfiguredEditionPolicy{
		spaceID:       config.SpaceID,
		currentNotice: config.CurrentApplicationNoticeVersion,
		notices:       make(map[string]series.PublicDocument, len(config.ApplicationPrivacyNotices)),
		editions:      make(map[series.EditionID]configuredEdition, len(config.Editions)),
	}
	for _, notice := range config.ApplicationPrivacyNotices {
		if err := series.ValidatePublicDocument(notice, notice.Version); err != nil {
			return nil, errors.New("competios production: invalid application privacy notice")
		}
		if _, exists := result.notices[notice.Version]; exists {
			return nil, errors.New("competios production: duplicate application privacy notice version")
		}
		result.notices[notice.Version] = clonePublicDocument(notice)
	}
	if _, exists := result.notices[result.currentNotice]; !exists {
		return nil, errors.New("competios production: current application privacy notice is not configured")
	}
	for _, configured := range config.Editions {
		if configured.ID == "" || configured.ConfirmedCapacity < 1 || configured.ConfirmedCapacity > 65535 || configured.Eligibility == nil || len(configured.ParticipationRequirements) == 0 {
			return nil, errors.New("competios production: invalid configured edition policy")
		}
		if _, exists := result.editions[configured.ID]; exists {
			return nil, errors.New("competios production: duplicate configured edition")
		}
		requirements := make(map[string]series.PublicDocument, len(configured.ParticipationRequirements))
		for _, document := range configured.ParticipationRequirements {
			if err := series.ValidatePublicDocument(document, document.Version); err != nil {
				return nil, errors.New("competios production: invalid participation requirements")
			}
			if _, exists := requirements[document.Version]; exists {
				return nil, errors.New("competios production: duplicate participation requirements version")
			}
			requirements[document.Version] = clonePublicDocument(document)
		}
		result.editions[configured.ID] = configuredEdition{capacity: configured.ConfirmedCapacity, requirements: requirements, eligibility: configured.Eligibility}
	}
	return result, nil
}

func (p *ConfiguredEditionPolicy) Eligibility(ctx context.Context, spaceID series.SpaceID, editionID series.EditionID, creatorID series.CreatorID) error {
	edition, err := p.edition(spaceID, editionID)
	if err != nil {
		return err
	}
	if creatorID == "" {
		return series.ErrUnauthorized
	}
	return edition.eligibility.VerifyEditionEligibility(ctx, spaceID, editionID, creatorID)
}

func (p *ConfiguredEditionPolicy) ConfirmedCapacity(_ context.Context, spaceID series.SpaceID, editionID series.EditionID) (int, error) {
	edition, err := p.edition(spaceID, editionID)
	if err != nil {
		return 0, err
	}
	return edition.capacity, nil
}

func (p *ConfiguredEditionPolicy) ApplicationPrivacyNotice(_ context.Context, spaceID series.SpaceID, version string) (series.PublicDocument, error) {
	if p == nil || p.spaceID == "" || spaceID != p.spaceID {
		return series.PublicDocument{}, series.ErrInvalidSeries
	}
	document, exists := p.notices[version]
	if !exists {
		return series.PublicDocument{}, series.ErrInvalidCommand
	}
	return clonePublicDocument(document), nil
}

func (p *ConfiguredEditionPolicy) CurrentApplicationPrivacyNotice(ctx context.Context, spaceID series.SpaceID) (series.PublicDocument, error) {
	if p == nil {
		return series.PublicDocument{}, series.ErrInvalidSeries
	}
	return p.ApplicationPrivacyNotice(ctx, spaceID, p.currentNotice)
}

func (p *ConfiguredEditionPolicy) ParticipationRequirements(_ context.Context, spaceID series.SpaceID, editionID series.EditionID, version string) (series.PublicDocument, error) {
	edition, err := p.edition(spaceID, editionID)
	if err != nil {
		return series.PublicDocument{}, err
	}
	document, exists := edition.requirements[version]
	if !exists {
		return series.PublicDocument{}, series.ErrInvalidCommand
	}
	return clonePublicDocument(document), nil
}

func (p *ConfiguredEditionPolicy) edition(spaceID series.SpaceID, editionID series.EditionID) (configuredEdition, error) {
	if p == nil || p.spaceID == "" || spaceID != p.spaceID || editionID == "" {
		return configuredEdition{}, series.ErrInvalidSeries
	}
	edition, exists := p.editions[editionID]
	if !exists {
		return configuredEdition{}, series.ErrInvalidSeries
	}
	return edition, nil
}

func clonePublicDocument(document series.PublicDocument) series.PublicDocument {
	return series.PublicDocument{Version: document.Version, Title: document.Title, Blocks: append([]string(nil), document.Blocks...)}
}
