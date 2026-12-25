package competiostest_test

import (
	"testing"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/competiostest"
	"github.com/sneat-co/competios/backend/memoryrepo"
)

// These suites already run from memoryrepo and dal4competios. Repeating them
// inside competiostest_test instruments the harness package itself under the
// default `go test ./... -coverprofile` mode used by CI, which otherwise
// attributes cross-package harness execution as uncovered.

func TestEventRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckEventRepository(func() competiostest.EventRepositoryHarness {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func TestEventRegistrationRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckEventRegistrationRepository(func() competios.EventRegistrationRepository {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func TestEventSeriesRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckEventSeriesRepository(func() competiostest.EventSeriesRepositoryHarness {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func TestRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckRepository(func() competios.Repository {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func draftRepositoryWithHook(hook func(string) error) competios.DraftRepository {
	return memoryrepo.NewWithDraftFailureHook(func(point memoryrepo.DraftFailurePoint) error {
		if hook == nil {
			return nil
		}
		return hook(string(point))
	})
}

func TestDraftRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckDraftRepository(draftRepositoryWithHook) {
		t.Error(violation)
	}
}

func TestMultiDraftRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	t.Parallel()
	for _, violation := range competiostest.CheckMultiDraftRepository(draftRepositoryWithHook) {
		t.Error(violation)
	}
}

func TestProvisionalDraftRepositoryConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckProvisionalDraftRepository(draftRepositoryWithHook) {
		t.Error(violation)
	}
}

func TestIndividualEnrollmentConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckIndividualEnrollmentApplication(func() competios.Repository {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func TestManagedEnrollmentConformanceCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckManagedEnrollmentApplication(func() competios.Repository {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}

func TestExecutionPolicyIsolationCoveredInHarnessPackage(t *testing.T) {
	for _, violation := range competiostest.CheckExecutionPolicyIsolation(func() competios.Repository {
		return memoryrepo.New()
	}) {
		t.Error(violation)
	}
}
