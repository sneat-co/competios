package production

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/series"
)

// This file covers the edition policy's REFUSAL surface — the branches that
// decide when a caller is turned away — plus the defensive copying its own doc
// comment promises. edition_policy_test.go already covers the happy path; what
// was missing is every way the policy is supposed to say no, which is the half
// where a silent regression is dangerous rather than merely wrong.

func validEditionNotice() series.PublicDocument {
	return series.PublicDocument{Version: "application-v1", Title: "Application privacy", Blocks: []string{"Public profile only."}}
}

func validEditionRequirements() series.PublicDocument {
	return series.PublicDocument{Version: "season-1-v1", Title: "Season 1 requirements", Blocks: []string{"Creator and champion."}}
}

func validEditionPolicyConfig() ConfiguredEditionPolicyConfig {
	return ConfiguredEditionPolicyConfig{
		SpaceID:                         "crcc-space",
		CurrentApplicationNoticeVersion: "application-v1",
		ApplicationPrivacyNotices:       []series.PublicDocument{validEditionNotice()},
		Editions: []ConfiguredEdition{{
			ID: "season-1", ConfirmedCapacity: 16, Eligibility: new(editionEligibilityStub),
			ParticipationRequirements: []series.PublicDocument{validEditionRequirements()},
		}},
	}
}

// A nil policy function must not be an implicit allow. This is the single most
// consequential line in the file — EditionEligibilityFunc's own doc comment
// exists to promise it — because the failure mode is admitting every creator to
// an edition whose game-specific policy was simply never wired.
func TestEditionEligibilityFunc_NilIsRefusalNotImplicitAllow(t *testing.T) {
	var unconfigured EditionEligibilityFunc
	err := unconfigured.VerifyEditionEligibility(context.Background(), "crcc-space", "season-1", "creator-1")
	if !errors.Is(err, series.ErrPortNotConfigured) {
		t.Fatalf("nil eligibility func: got %v, want %v", err, series.ErrPortNotConfigured)
	}
}

func TestEditionEligibilityFunc_DelegatesEveryArgumentUnchanged(t *testing.T) {
	var gotSpace series.SpaceID
	var gotEdition series.EditionID
	var gotCreator series.CreatorID
	sentinel := errors.New("policy refused")
	configured := EditionEligibilityFunc(func(_ context.Context, spaceID series.SpaceID, editionID series.EditionID, creatorID series.CreatorID) error {
		gotSpace, gotEdition, gotCreator = spaceID, editionID, creatorID
		return sentinel
	})
	err := configured.VerifyEditionEligibility(context.Background(), "crcc-space", "season-1", "creator-1")
	if !errors.Is(err, sentinel) {
		t.Fatalf("configured func error: got %v, want %v", err, sentinel)
	}
	if gotSpace != "crcc-space" || gotEdition != "season-1" || gotCreator != "creator-1" {
		t.Fatalf("arguments not passed through: %q %q %q", gotSpace, gotEdition, gotCreator)
	}
}

func TestNewConfiguredEditionPolicy_RejectsEveryIncompleteOrContradictoryConfig(t *testing.T) {
	cases := map[string]func(c *ConfiguredEditionPolicyConfig){
		"no space":                     func(c *ConfiguredEditionPolicyConfig) { c.SpaceID = "" },
		"no current notice version":    func(c *ConfiguredEditionPolicyConfig) { c.CurrentApplicationNoticeVersion = "" },
		"no notices":                   func(c *ConfiguredEditionPolicyConfig) { c.ApplicationPrivacyNotices = nil },
		"no editions":                  func(c *ConfiguredEditionPolicyConfig) { c.Editions = nil },
		"invalid notice document":      func(c *ConfiguredEditionPolicyConfig) { c.ApplicationPrivacyNotices[0].Blocks = nil },
		"current notice not among set": func(c *ConfiguredEditionPolicyConfig) { c.CurrentApplicationNoticeVersion = "application-v9" },
		"duplicate notice version": func(c *ConfiguredEditionPolicyConfig) {
			c.ApplicationPrivacyNotices = append(c.ApplicationPrivacyNotices, validEditionNotice())
		},
		"edition without id":       func(c *ConfiguredEditionPolicyConfig) { c.Editions[0].ID = "" },
		"edition capacity zero":    func(c *ConfiguredEditionPolicyConfig) { c.Editions[0].ConfirmedCapacity = 0 },
		"edition capacity too big": func(c *ConfiguredEditionPolicyConfig) { c.Editions[0].ConfirmedCapacity = 65536 },
		"edition without eligibility port": func(c *ConfiguredEditionPolicyConfig) {
			c.Editions[0].Eligibility = nil
		},
		"edition without requirements": func(c *ConfiguredEditionPolicyConfig) {
			c.Editions[0].ParticipationRequirements = nil
		},
		"invalid requirements document": func(c *ConfiguredEditionPolicyConfig) {
			c.Editions[0].ParticipationRequirements[0].Title = ""
		},
		"duplicate requirements version": func(c *ConfiguredEditionPolicyConfig) {
			c.Editions[0].ParticipationRequirements = append(c.Editions[0].ParticipationRequirements, validEditionRequirements())
		},
		"duplicate edition": func(c *ConfiguredEditionPolicyConfig) {
			c.Editions = append(c.Editions, c.Editions[0])
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			config := validEditionPolicyConfig()
			corrupt(&config)
			policy, err := NewConfiguredEditionPolicy(config)
			if err == nil {
				t.Fatalf("expected refusal, got a policy")
			}
			if policy != nil {
				t.Fatalf("a refused configuration must yield no policy, got %#v", policy)
			}
		})
	}
}

// Capacity 1 and 65535 are the inclusive ends of the accepted range. Asserted
// because the bound checks above are `< 1` and `> 65535`, and an off-by-one in
// either direction would silently close a legitimate edition size.
func TestNewConfiguredEditionPolicy_AcceptsBothEndsOfTheCapacityRange(t *testing.T) {
	for _, capacity := range []int{1, 65535} {
		config := validEditionPolicyConfig()
		config.Editions[0].ConfirmedCapacity = capacity
		policy, err := NewConfiguredEditionPolicy(config)
		if err != nil {
			t.Fatalf("capacity %d rejected: %v", capacity, err)
		}
		got, err := policy.ConfirmedCapacity(context.Background(), "crcc-space", "season-1")
		if err != nil || got != capacity {
			t.Fatalf("capacity %d: got %d, %v", capacity, got, err)
		}
	}
}

func TestConfiguredEditionPolicy_RefusesUnknownSpaceEditionAndCreator(t *testing.T) {
	policy, err := NewConfiguredEditionPolicy(validEditionPolicyConfig())
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	ctx := context.Background()

	t.Run("eligibility refuses an anonymous creator before consulting the port", func(t *testing.T) {
		// The stub records what it was asked; it must be asked nothing at all.
		spy := new(editionEligibilityStub)
		config := validEditionPolicyConfig()
		config.Editions[0].Eligibility = spy
		withSpy, err := NewConfiguredEditionPolicy(config)
		if err != nil {
			t.Fatalf("config rejected: %v", err)
		}
		if err := withSpy.Eligibility(ctx, "crcc-space", "season-1", ""); !errors.Is(err, series.ErrUnauthorized) {
			t.Fatalf("empty creator: got %v, want %v", err, series.ErrUnauthorized)
		}
		if spy.creatorID != "" || spy.editionID != "" {
			t.Fatalf("eligibility port consulted for an anonymous creator: %#v", spy)
		}
	})

	t.Run("every accessor refuses a foreign space", func(t *testing.T) {
		if _, err := policy.ConfirmedCapacity(ctx, "other-space", "season-1"); !errors.Is(err, series.ErrInvalidSeries) {
			t.Errorf("ConfirmedCapacity: got %v", err)
		}
		if _, err := policy.ApplicationPrivacyNotice(ctx, "other-space", "application-v1"); !errors.Is(err, series.ErrInvalidSeries) {
			t.Errorf("ApplicationPrivacyNotice: got %v", err)
		}
		if _, err := policy.ParticipationRequirements(ctx, "other-space", "season-1", "season-1-v1"); !errors.Is(err, series.ErrInvalidSeries) {
			t.Errorf("ParticipationRequirements: got %v", err)
		}
		if err := policy.Eligibility(ctx, "other-space", "season-1", "creator-1"); !errors.Is(err, series.ErrInvalidSeries) {
			t.Errorf("Eligibility: got %v", err)
		}
	})

	t.Run("every accessor refuses an unknown or empty edition", func(t *testing.T) {
		for _, editionID := range []series.EditionID{"", "season-9"} {
			if _, err := policy.ConfirmedCapacity(ctx, "crcc-space", editionID); !errors.Is(err, series.ErrInvalidSeries) {
				t.Errorf("ConfirmedCapacity(%q): got %v", editionID, err)
			}
			if _, err := policy.ParticipationRequirements(ctx, "crcc-space", editionID, "season-1-v1"); !errors.Is(err, series.ErrInvalidSeries) {
				t.Errorf("ParticipationRequirements(%q): got %v", editionID, err)
			}
		}
	})

	t.Run("an unknown document version is an invalid command, not a missing series", func(t *testing.T) {
		if _, err := policy.ApplicationPrivacyNotice(ctx, "crcc-space", "application-v9"); !errors.Is(err, series.ErrInvalidCommand) {
			t.Errorf("unknown notice version: got %v, want %v", err, series.ErrInvalidCommand)
		}
		if _, err := policy.ParticipationRequirements(ctx, "crcc-space", "season-1", "season-1-v9"); !errors.Is(err, series.ErrInvalidCommand) {
			t.Errorf("unknown requirements version: got %v, want %v", err, series.ErrInvalidCommand)
		}
	})
}

// A nil *ConfiguredEditionPolicy must refuse rather than panic. The methods
// carry explicit nil receiver checks, so this asserts they keep working: a
// panic here would take down a request path rather than return an error.
func TestConfiguredEditionPolicy_NilReceiverRefusesInsteadOfPanicking(t *testing.T) {
	var policy *ConfiguredEditionPolicy
	ctx := context.Background()
	if _, err := policy.ApplicationPrivacyNotice(ctx, "crcc-space", "application-v1"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("ApplicationPrivacyNotice on nil policy: got %v", err)
	}
	if _, err := policy.CurrentApplicationPrivacyNotice(ctx, "crcc-space"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("CurrentApplicationPrivacyNotice on nil policy: got %v", err)
	}
	if _, err := policy.ConfirmedCapacity(ctx, "crcc-space", "season-1"); !errors.Is(err, series.ErrInvalidSeries) {
		t.Errorf("ConfirmedCapacity on nil policy: got %v", err)
	}
}

// The type's own doc comment promises documents are "copied at construction and
// on read, preserving versioned terms once a host has accepted the
// configuration." Without this test that promise is prose: a caller mutating
// the returned Blocks, or the config slice after construction, would rewrite
// terms a host already agreed to.
func TestConfiguredEditionPolicy_DocumentsAreCopiedOnConstructionAndOnRead(t *testing.T) {
	config := validEditionPolicyConfig()
	policy, err := NewConfiguredEditionPolicy(config)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	ctx := context.Background()

	// Mutating the caller's own config slice after construction must not reach
	// the policy.
	config.ApplicationPrivacyNotices[0].Blocks[0] = "REWRITTEN AFTER ACCEPTANCE"
	config.Editions[0].ParticipationRequirements[0].Blocks[0] = "REWRITTEN AFTER ACCEPTANCE"

	notice, err := policy.CurrentApplicationPrivacyNotice(ctx, "crcc-space")
	if err != nil {
		t.Fatalf("current notice: %v", err)
	}
	if notice.Blocks[0] != "Public profile only." {
		t.Fatalf("construction did not copy the notice: %q", notice.Blocks[0])
	}
	requirements, err := policy.ParticipationRequirements(ctx, "crcc-space", "season-1", "season-1-v1")
	if err != nil {
		t.Fatalf("requirements: %v", err)
	}
	if requirements.Blocks[0] != "Creator and champion." {
		t.Fatalf("construction did not copy the requirements: %q", requirements.Blocks[0])
	}

	// Mutating a returned document must not reach the next reader.
	notice.Blocks[0] = "REWRITTEN BY A READER"
	requirements.Blocks[0] = "REWRITTEN BY A READER"

	again, err := policy.CurrentApplicationPrivacyNotice(ctx, "crcc-space")
	if err != nil {
		t.Fatalf("current notice, second read: %v", err)
	}
	if again.Blocks[0] != "Public profile only." {
		t.Fatalf("read did not copy the notice: %q", again.Blocks[0])
	}
	requirementsAgain, err := policy.ParticipationRequirements(ctx, "crcc-space", "season-1", "season-1-v1")
	if err != nil {
		t.Fatalf("requirements, second read: %v", err)
	}
	if requirementsAgain.Blocks[0] != "Creator and champion." {
		t.Fatalf("read did not copy the requirements: %q", requirementsAgain.Blocks[0])
	}
}
