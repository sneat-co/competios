package competiostest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/internal/faulttest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// Every check of the draft suites must notice an adapter in which any single
// call fails, accepts what it must refuse, or answers with nothing.
func TestDraftConformanceNoticesEveryAdapterDefect(t *testing.T) {
	t.Parallel()
	drafts := func(script *faulttest.Script) DraftRepositoryFactory {
		return func(hook func(string) error) competios.DraftRepository {
			return faultyDrafts{memoryDrafts(hook), script}
		}
	}
	var checks []func(DraftRepositoryFactory) []error
	for _, check := range slices.Concat(draftRepositoryChecks, multiDraftRepositoryChecks, []draftCheck{checkScopedCommandsBeyond(1)}) {
		checks = append(checks, check.run)
	}
	checks = append(checks, provisionalDraftChecks...)
	checks = append(checks, checkProvisionalClaimFault(beforeCommit), checkProvisionalClaimFault(responseAfterCommit), checkProvisionalClaimBetweenPages(2))
	sweepChecks(t, checks, drafts)
}

func TestMilestoneTwoFaultDiscoveryRequiresExactTraces(t *testing.T) {
	const write, draft = "before-write:slot", "before-write:draft"
	occurrences, err := discoverMilestoneTwoFaultOccurrences("primary switch", []string{draft, write, draft, beforeCommit, responseAfterCommit})
	if err != nil || len(occurrences) != 5 || occurrences[2] != (faultOccurrence{draft, 2}) {
		t.Fatalf("occurrences = %v, %v", occurrences, err)
	}
	for want, trace := range map[string][]string{
		"omitted all":                         nil,
		"unknown point":                       {write, "surprise", beforeCommit, responseAfterCommit},
		"omitted one of both":                 {draft, beforeCommit, responseAfterCommit},
		"requires exact":                      {beforeCommit, responseAfterCommit},
		"requires exact before-write":         {write, responseAfterCommit, beforeCommit},
		"before-commit/after-commit coverage": {write, beforeCommit, beforeCommit, responseAfterCommit},
	} {
		if _, err := discoverMilestoneTwoFaultOccurrences("primary switch", trace); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v = %v, want %q", trace, err, want)
		}
	}
}

func TestStoppedChecksAreViolations(t *testing.T) {
	want := errors.New("defective store")
	violations := runChecks(func() any { return nil },
		func(any) []error { panic(want) },
		func(any) []error { panic("no error") },
		func(any) []error { return nil },
	)
	if len(violations) != 2 || !errors.Is(violations[0], want) || !strings.Contains(violations[1].Error(), "no error") {
		t.Fatalf("violations = %v", violations)
	}
}

func memoryDrafts(hook func(string) error) *memoryrepo.Repository {
	return memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
		if hook == nil {
			return nil
		}
		return hook(string(point))
	})
}

type faultyDrafts struct {
	submittableProvisionalRepository
	script *faulttest.Script
}

func (f faultyDrafts) StartOrResumeDraft(a0 context.Context, a1 competios.StartOrResumeDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.StartOrResumeDraft(a0, a1, a2)
	f.script.Results("StartOrResumeDraft", &err, &r0)
	return
}

func (f faultyDrafts) GetDraft(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.GetDraft(a0, a1, a2, a3)
	f.script.Results("GetDraft", &err, &r0)
	return
}

func (f faultyDrafts) ListDrafts(a0 context.Context, a1 competios.DraftPrincipal, a2 time.Time) (r0 []*competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.ListDrafts(a0, a1, a2)
	f.script.Results("ListDrafts", &err, &r0)
	return
}

func (f faultyDrafts) UpdateDraft(a0 context.Context, a1 competios.DraftUpdateCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.UpdateDraft(a0, a1, a2)
	f.script.Results("UpdateDraft", &err, &r0)
	return
}

func (f faultyDrafts) AbandonDraft(a0 context.Context, a1 competios.DraftAbandonCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.AbandonDraft(a0, a1, a2)
	f.script.Results("AbandonDraft", &err, &r0)
	return
}

func (f faultyDrafts) SubmitDraft(a0 context.Context, a1 competios.DraftSubmitCommand, a2 time.Time) (r0 competios.DraftSubmissionOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.SubmitDraft(a0, a1, a2)
	f.script.Results("SubmitDraft", &err, &r0)
	return
}

func (f faultyDrafts) GetDraftRulesetPin(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID) (r0 string, err error) {
	r0, err = f.submittableProvisionalRepository.GetDraftRulesetPin(a0, a1, a2)
	f.script.Results("GetDraftRulesetPin", &err, &r0)
	return
}

func (f faultyDrafts) GetDraftCreationReceipt(a0 context.Context, a1 competios.DraftPrincipal, a2 string, a3 competios.DraftCreationAction, a4 string) (r0 competios.DraftCreationReceipt, err error) {
	r0, err = f.submittableProvisionalRepository.GetDraftCreationReceipt(a0, a1, a2, a3, a4)
	f.script.Results("GetDraftCreationReceipt", &err, &r0)
	return
}

func (f faultyDrafts) GetDraftMutationResult(a0 context.Context, a1 competios.DraftPrincipal, a2 competios.DraftID, a3 string) (r0 competios.DraftMutationResult, err error) {
	r0, err = f.submittableProvisionalRepository.GetDraftMutationResult(a0, a1, a2, a3)
	f.script.Results("GetDraftMutationResult", &err, &r0)
	return
}

func (f faultyDrafts) CreateAdditionalDraft(a0 context.Context, a1 competios.CreateAdditionalDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.CreateAdditionalDraft(a0, a1, a2)
	f.script.Results("CreateAdditionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) MakePrimaryDraft(a0 context.Context, a1 competios.MakePrimaryDraftCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.MakePrimaryDraft(a0, a1, a2)
	f.script.Results("MakePrimaryDraft", &err, &r0)
	return
}

func (f faultyDrafts) GetPrimaryDraft(a0 context.Context, a1 competios.DraftPrincipal, a2 string, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.GetPrimaryDraft(a0, a1, a2, a3)
	f.script.Results("GetPrimaryDraft", &err, &r0)
	return
}

func (f faultyDrafts) StartOrResumeProvisionalDraft(a0 context.Context, a1 competios.ProvisionalStartOrResumeDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.StartOrResumeProvisionalDraft(a0, a1, a2)
	f.script.Results("StartOrResumeProvisionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) CreateAdditionalProvisionalDraft(a0 context.Context, a1 competios.ProvisionalCreateAdditionalDraftCommand, a2 time.Time) (r0 competios.StartOrResumeDraftOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.CreateAdditionalProvisionalDraft(a0, a1, a2)
	f.script.Results("CreateAdditionalProvisionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) GetProvisionalDraft(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.GetProvisionalDraft(a0, a1, a2, a3)
	f.script.Results("GetProvisionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) ListProvisionalDrafts(a0 context.Context, a1 competios.DraftOwner, a2 time.Time) (r0 []*competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.ListProvisionalDrafts(a0, a1, a2)
	f.script.Results("ListProvisionalDrafts", &err, &r0)
	return
}

func (f faultyDrafts) GetProvisionalPrimaryDraft(a0 context.Context, a1 competios.DraftOwner, a2 string, a3 time.Time) (r0 *competios.Draft, err error) {
	r0, err = f.submittableProvisionalRepository.GetProvisionalPrimaryDraft(a0, a1, a2, a3)
	f.script.Results("GetProvisionalPrimaryDraft", &err, &r0)
	return
}

func (f faultyDrafts) UpdateProvisionalDraft(a0 context.Context, a1 competios.ProvisionalDraftUpdateCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.UpdateProvisionalDraft(a0, a1, a2)
	f.script.Results("UpdateProvisionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) AbandonProvisionalDraft(a0 context.Context, a1 competios.ProvisionalDraftAbandonCommand, a2 time.Time) (r0 competios.DraftMutationOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.AbandonProvisionalDraft(a0, a1, a2)
	f.script.Results("AbandonProvisionalDraft", &err, &r0)
	return
}

func (f faultyDrafts) GetProvisionalDraftRulesetPin(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID) (r0 string, err error) {
	r0, err = f.submittableProvisionalRepository.GetProvisionalDraftRulesetPin(a0, a1, a2)
	f.script.Results("GetProvisionalDraftRulesetPin", &err, &r0)
	return
}

func (f faultyDrafts) GetProvisionalDraftCreationReceipt(a0 context.Context, a1 competios.DraftOwner, a2 string, a3 competios.DraftCreationAction, a4 string) (r0 competios.DraftCreationReceipt, err error) {
	r0, err = f.submittableProvisionalRepository.GetProvisionalDraftCreationReceipt(a0, a1, a2, a3, a4)
	f.script.Results("GetProvisionalDraftCreationReceipt", &err, &r0)
	return
}

func (f faultyDrafts) GetProvisionalDraftMutationResult(a0 context.Context, a1 competios.DraftOwner, a2 competios.DraftID, a3 string) (r0 competios.DraftMutationResult, err error) {
	r0, err = f.submittableProvisionalRepository.GetProvisionalDraftMutationResult(a0, a1, a2, a3)
	f.script.Results("GetProvisionalDraftMutationResult", &err, &r0)
	return
}

func (f faultyDrafts) ClaimAndSubmitDraft(a0 context.Context, a1 competios.DraftClaimAndSubmitCommand, a2 time.Time) (r0 competios.DraftSubmissionOutcome, err error) {
	r0, err = f.submittableProvisionalRepository.ClaimAndSubmitDraft(a0, a1, a2)
	f.script.Results("ClaimAndSubmitDraft", &err, &r0)
	return
}

func (f faultyDrafts) Create(a0 context.Context, a1 *competios.Competition) (err error) {
	err = f.submittableProvisionalRepository.Create(a0, a1)
	f.script.Results("Create", &err)
	return
}

func (f faultyDrafts) Get(a0 context.Context, a1 competios.CompetitionID) (r0 *competios.Competition, err error) {
	r0, err = f.submittableProvisionalRepository.Get(a0, a1)
	f.script.Results("Get", &err, &r0)
	return
}

func (f faultyDrafts) Update(a0 context.Context, a1 competios.CompetitionID, a2 func(competition *competios.Competition) error) (r0 *competios.Competition, err error) {
	r0, err = f.submittableProvisionalRepository.Update(a0, a1, a2)
	f.script.Results("Update", &err, &r0)
	return
}
