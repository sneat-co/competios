package matchupstest

import (
	"testing"

	"github.com/sneat-co/matchups/backend/matchups"
	"github.com/sneat-co/matchups/backend/memoryrepo"
)

func TestIndividualEnrollmentApplicationConformanceAcceptsMemoryRepository(
	t *testing.T,
) {
	violations := CheckIndividualEnrollmentApplication(
		func() matchups.Repository {
			return memoryrepo.New()
		},
	)
	if len(violations) != 0 {
		t.Fatalf("memory repository violations = %v", violations)
	}
}
