package competios

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// IndividualEnrollmentIdentity is a server-resolved application identity.
// EvidenceID identifies the trusted authority snapshot used for the stored
// self-acceptance; neither value is caller-authored.
type IndividualEnrollmentIdentity struct {
	UserID     string
	EvidenceID string
}

// IndividualEnrollmentAuthority resolves an authenticated host caller to the
// only individual participant it may read or mutate. Implementations must
// authenticate current application identity independently of caller DTO data.
type IndividualEnrollmentAuthority interface {
	ResolveIndividualEnrollmentIdentity(
		context.Context,
		contract4competios.CallerContext,
	) (IndividualEnrollmentIdentity, error)
}

type CompetitionClock func() time.Time
