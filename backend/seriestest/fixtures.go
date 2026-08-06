// Package seriestest provides reusable strict fakes and fixtures for hosts
// implementing the Tournament Series ports.
package seriestest

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sneat-co/competios/backend/series"
)

var Now = time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)

func CreateCommand(spaceID series.SpaceID) series.CreateSeriesCommand {
	return series.CreateSeriesCommand{CommandID: "create-series", SpaceID: spaceID, Slug: "community-cup", Name: "Community Cup", Visibility: series.VisibilityPublic, ConfirmedCapacity: 2}
}

func CreatorCommand(commandID string, version int64, creatorID series.CreatorID) series.Command {
	return series.Command{CommandID: series.CommandID(commandID), ExpectedVersion: version, CreatorID: creatorID, ApplicationNoticeVersion: "application-privacy-v1", Profile: series.PublicProfile{DisplayName: "Creator " + string(creatorID), CoarseRegion: "IE", Category: "Chess", Primary: series.Channel{ID: "channel-" + string(creatorID), Platform: "youtube", URL: "https://youtube.example/" + string(creatorID)}}, Private: series.PrivateData{Contact: "private@example.test"}}
}

type Spaces struct {
	Public    map[series.SpaceID]bool
	VerifyErr error
}

func (f *Spaces) VerifyTournamentSeriesSpace(_ context.Context, id series.SpaceID) error {
	if f.VerifyErr != nil {
		return f.VerifyErr
	}
	if id == "" {
		return errors.New("invalid space")
	}
	return nil
}
func (f *Spaces) IsPublicSpace(_ context.Context, id series.SpaceID) (bool, error) {
	if f.VerifyErr != nil {
		return false, f.VerifyErr
	}
	return f.Public[id], nil
}

type Authority struct {
	mu     sync.Mutex
	Denied map[string]map[series.Capability]error
	Calls  []series.Capability
}

func (f *Authority) Authorize(_ context.Context, _ series.SpaceID, actor string, capability series.Capability) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, capability)
	if denied := f.Denied[actor]; denied != nil && denied[capability] != nil {
		return denied[capability]
	}
	return nil
}

type Associations struct {
	Official map[series.SpaceID]bool
	Err      error
}

type Editions struct {
	Capacity      int
	TermsVersion  string
	TermsVersions map[series.EditionID]string
	Denied        error
	TermsErr      error
	NoticeVersion string
	NoticeErr     error
}

func (f *Editions) Eligibility(_ context.Context, _ series.SpaceID, _ series.EditionID, _ series.CreatorID) error {
	return f.Denied
}

func (f *Editions) ConfirmedCapacity(_ context.Context, _ series.SpaceID, _ series.EditionID) (int, error) {
	return f.Capacity, f.Denied
}

func (f *Editions) ApplicationPrivacyNotice(_ context.Context, _ series.SpaceID, version string) (series.PublicDocument, error) {
	if f.NoticeErr != nil {
		return series.PublicDocument{}, f.NoticeErr
	}
	expected := f.NoticeVersion
	if expected == "" {
		expected = "application-privacy-v1"
	}
	if version != expected {
		return series.PublicDocument{}, series.ErrInvalidCommand
	}
	return series.PublicDocument{Version: version, Title: "Application privacy notice", Blocks: []string{"Public profile and consented metrics may be public. Contacts and free text are never public.", "On decline or withdrawal, the public listing disappears immediately. Private contact and free text are physically redacted no later than 90 days after the terminal event."}}, nil
}

func (f *Editions) CurrentApplicationPrivacyNotice(ctx context.Context, spaceID series.SpaceID) (series.PublicDocument, error) {
	version := f.NoticeVersion
	if version == "" {
		version = "application-privacy-v1"
	}
	return f.ApplicationPrivacyNotice(ctx, spaceID, version)
}

func (f *Editions) ParticipationRequirements(_ context.Context, _ series.SpaceID, editionID series.EditionID, version string) (series.PublicDocument, error) {
	if f.Denied != nil {
		return series.PublicDocument{}, f.Denied
	}
	if f.TermsErr != nil {
		return series.PublicDocument{}, f.TermsErr
	}
	expected := f.TermsVersion
	if f.TermsVersions != nil {
		expected = f.TermsVersions[editionID]
	}
	if expected == "" || version != expected {
		return series.PublicDocument{}, series.ErrInvalidCommand
	}
	return series.PublicDocument{Version: version, Title: "Edition participation requirements", Blocks: []string{"Read these requirements before accepting this invitation."}}, nil
}

func (f *Associations) OfficialAssociation(_ context.Context, id series.SpaceID) (series.Association, error) {
	if f.Err != nil {
		return series.Association{}, f.Err
	}
	return series.Association{ID: "configured-association", Official: f.Official[id]}, nil
}
