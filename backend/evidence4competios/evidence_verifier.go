// Package evidence4competios implements Competios' QualificationEvidenceVerifier
// port by reading the abstract competios.Repository the source competition
// itself is stored in. It deliberately does not import a concrete storage
// package (e.g. dal4competios): any competios.Repository implementation,
// production or fake, works here.
package evidence4competios

import (
	"context"
	"errors"

	"github.com/sneat-co/competios/backend/competios"
)

// ErrExternalManualEvidenceUnsupported is the typed, fail-closed rejection of
// QualificationSourceExternalManual evidence. There is no internal result to
// verify it against and Season 1 defines no external proof schema; a Season 1
// qualification is granted only via a real internal result
// (QualificationSourceCreated or QualificationSourceLinked). See this
// module's Season 1 founder-reviewable default D2.
var ErrExternalManualEvidenceUnsupported = errors.New("evidence4competios: external-manual qualification evidence is not supported")

// EvidenceVerifierConfig is the one dependency this verifier needs: the same
// abstract repository the target/source competitions are stored in.
type EvidenceVerifierConfig struct {
	Repository competios.Repository
}

// EvidenceVerifier implements competios.QualificationEvidenceVerifier for
// internal (Created/Linked) qualification evidence. It resolves the exact
// immutable source result the evidence names, at the exact revision the
// evidence recorded, and requires the claimed champion to be a member of
// that result's rank-1 (winning) entry roster.
type EvidenceVerifier struct {
	repository competios.Repository
}

var _ competios.QualificationEvidenceVerifier = (*EvidenceVerifier)(nil)

func NewEvidenceVerifier(config EvidenceVerifierConfig) (*EvidenceVerifier, error) {
	if config.Repository == nil {
		return nil, errors.New("evidence4competios: a Competios repository is required")
	}
	return &EvidenceVerifier{repository: config.Repository}, nil
}

// VerifyQualificationEvidence implements the port. It first checks the
// supplied reservation binds the exact command -- the same fields
// QualificationAuthorityReservation.binds checks, reimplemented here because
// that method is unexported to package competios -- before performing any
// repository read, exactly as the port's doc comment requires.
func (v *EvidenceVerifier) VerifyQualificationEvidence(ctx context.Context, reservation competios.QualificationAuthorityReservation, command competios.QualificationCommand) error {
	if v == nil || v.repository == nil {
		return competios.ErrPortNotConfigured
	}
	if !reservationBindsCommand(reservation, command) {
		return competios.ErrInvalidQualification
	}
	if err := command.Evidence.Validate(); err != nil {
		return err
	}
	switch command.Evidence.Kind {
	case competios.QualificationSourceExternalManual:
		return ErrExternalManualEvidenceUnsupported
	case competios.QualificationSourceCreated, competios.QualificationSourceLinked:
		return v.verifyInternalEvidence(ctx, command)
	default:
		return competios.ErrInvalidQualification
	}
}

func (v *EvidenceVerifier) verifyInternalEvidence(ctx context.Context, command competios.QualificationCommand) error {
	evidence := command.Evidence
	source, err := v.repository.Get(ctx, evidence.SourceCompetitionID)
	if err != nil {
		return err
	}
	if source == nil {
		return competios.ErrInvalidQualification
	}
	result, contestRevision, found := findResultAtRevision(source, evidence.SourceResultID)
	if !found || contestRevision != evidence.SourceResultRevision {
		return competios.ErrInvalidQualification
	}
	winner, found := rankOnePlacement(result)
	if !found {
		return competios.ErrInvalidQualification
	}
	entry := findEntry(source, winner.EntryID)
	if entry == nil {
		return competios.ErrInvalidQualification
	}
	for _, member := range entry.Roster {
		if member.UserID == command.ChampionUserID {
			return nil
		}
	}
	return competios.ErrInvalidQualification
}

// findResultAtRevision locates resultID anywhere in the competition's stages
// and returns it together with the exact Contest.Revision it was found at.
// Revision is compared by the caller against the evidence's recorded
// SourceResultRevision: the verifier must resolve an IMMUTABLE result
// revision, not merely the latest one, so a source competition corrected or
// re-adjudicated after this qualification's evidence was recorded no longer
// silently reverifies against a moved target.
func findResultAtRevision(competition *competios.Competition, resultID competios.ResultID) (result competios.OrderedResult, contestRevision int64, found bool) {
	for stageIndex := range competition.Stages {
		contests := competition.Stages[stageIndex].Contests
		for contestIndex := range contests {
			contest := &contests[contestIndex]
			for _, candidate := range contest.Results {
				if candidate.ID == resultID {
					return candidate, contest.Revision, true
				}
			}
		}
	}
	return competios.OrderedResult{}, 0, false
}

func rankOnePlacement(result competios.OrderedResult) (competios.Placement, bool) {
	for _, placement := range result.Placements {
		if placement.Rank == 1 {
			return placement, true
		}
	}
	return competios.Placement{}, false
}

func findEntry(competition *competios.Competition, entryID competios.EntryID) *competios.Entry {
	for index := range competition.Entries {
		if competition.Entries[index].ID == entryID {
			return &competition.Entries[index]
		}
	}
	return nil
}

// reservationBindsCommand reimplements QualificationAuthorityReservation's
// unexported binds() check field-for-field: this package cannot call the
// method itself, but the port's own doc comment requires the verifier to
// perform the exact equivalent check before any protected read.
func reservationBindsCommand(reservation competios.QualificationAuthorityReservation, command competios.QualificationCommand) bool {
	return reservation.ID != "" && reservation.CommandID == command.CommandID &&
		reservation.TargetCompetitionID == command.TargetCompetitionID && reservation.ActorUserID == command.ActorUserID
}
