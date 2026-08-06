package production

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
)

type editionEligibilityStub struct {
	spaceID   series.SpaceID
	editionID series.EditionID
	creatorID series.CreatorID
	err       error
}

func (s *editionEligibilityStub) VerifyEditionEligibility(_ context.Context, spaceID series.SpaceID, editionID series.EditionID, creatorID series.CreatorID) error {
	s.spaceID, s.editionID, s.creatorID = spaceID, editionID, creatorID
	return s.err
}

func TestConfiguredEditionPolicy_BindsExactEditionDocumentsAndEligibility(t *testing.T) {
	eligibility := new(editionEligibilityStub)
	policy, err := NewConfiguredEditionPolicy(ConfiguredEditionPolicyConfig{
		SpaceID: "crcc-space", CurrentApplicationNoticeVersion: "application-v1",
		ApplicationPrivacyNotices: []series.PublicDocument{{Version: "application-v1", Title: "Application privacy", Blocks: []string{"Public profile only."}}},
		Editions: []ConfiguredEdition{{
			ID: "season-1", ConfirmedCapacity: 16, Eligibility: eligibility,
			ParticipationRequirements: []series.PublicDocument{{Version: "season-1-v1", Title: "Season 1 requirements", Blocks: []string{"Creator and champion."}}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = policy.Eligibility(context.Background(), "crcc-space", "season-1", "creator-1"); err != nil || eligibility.spaceID != "crcc-space" || eligibility.editionID != "season-1" || eligibility.creatorID != "creator-1" {
		t.Fatalf("eligibility err=%v call=(%q,%q,%q)", err, eligibility.spaceID, eligibility.editionID, eligibility.creatorID)
	}
	if capacity, err := policy.ConfirmedCapacity(context.Background(), "crcc-space", "season-1"); err != nil || capacity != 16 {
		t.Fatalf("capacity=(%d,%v)", capacity, err)
	}
	notice, err := policy.CurrentApplicationPrivacyNotice(context.Background(), "crcc-space")
	if err != nil || notice.Version != "application-v1" {
		t.Fatalf("notice=(%+v,%v)", notice, err)
	}
	notice.Blocks[0] = "mutated"
	again, err := policy.ApplicationPrivacyNotice(context.Background(), "crcc-space", "application-v1")
	if err != nil || again.Blocks[0] != "Public profile only." {
		t.Fatalf("notice defensive copy=(%+v,%v)", again, err)
	}
	requirements, err := policy.ParticipationRequirements(context.Background(), "crcc-space", "season-1", "season-1-v1")
	if err != nil || requirements.Title != "Season 1 requirements" {
		t.Fatalf("requirements=(%+v,%v)", requirements, err)
	}
}

func TestConfiguredEditionPolicy_FailsClosedForInvalidOrOutOfScopePolicy(t *testing.T) {
	if _, err := NewConfiguredEditionPolicy(ConfiguredEditionPolicyConfig{}); err == nil {
		t.Fatal("empty policy accepted")
	}
	if _, err := NewConfiguredEditionPolicy(ConfiguredEditionPolicyConfig{
		SpaceID: "space", CurrentApplicationNoticeVersion: "notice",
		ApplicationPrivacyNotices: []series.PublicDocument{{Version: "notice", Title: "Notice", Blocks: []string{"block"}}},
		Editions:                  []ConfiguredEdition{{ID: "edition", ConfirmedCapacity: 1, ParticipationRequirements: []series.PublicDocument{{Version: "terms", Title: "Terms", Blocks: []string{"block"}}}}},
	}); err == nil {
		t.Fatal("edition without eligibility accepted")
	}
	denied := errors.New("Chess policy rejected creator")
	policy, err := NewConfiguredEditionPolicy(ConfiguredEditionPolicyConfig{
		SpaceID: "space", CurrentApplicationNoticeVersion: "notice",
		ApplicationPrivacyNotices: []series.PublicDocument{{Version: "notice", Title: "Notice", Blocks: []string{"block"}}},
		Editions:                  []ConfiguredEdition{{ID: "edition", ConfirmedCapacity: 1, Eligibility: &editionEligibilityStub{err: denied}, ParticipationRequirements: []series.PublicDocument{{Version: "terms", Title: "Terms", Blocks: []string{"block"}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = policy.Eligibility(context.Background(), "other-space", "edition", "creator"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Fatalf("other Space eligibility = %v", err)
	}
	if _, err = policy.ParticipationRequirements(context.Background(), "space", "edition", "other"); !errors.Is(err, series.ErrInvalidCommand) {
		t.Fatalf("unknown requirements = %v", err)
	}
	if err = policy.Eligibility(context.Background(), "space", "edition", "creator"); !errors.Is(err, denied) {
		t.Fatalf("denied eligibility = %v", err)
	}
}
