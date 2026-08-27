package series

import (
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// BoundCreatorApplication is the exact application and edition-scoped
// commitment which may be used at an authenticated projection boundary.
// Missing commitments are represented by a canonical CommitmentNone value.
type BoundCreatorApplication struct {
	Application CreatorApplication
	Commitment  Commitment
}

// ValidateBoundCreatorApplication is the central persisted-state join for an
// authenticated creator and edition. ValidatePersistedSeries intentionally
// checks only the aggregate envelope; this function checks the application and
// every stored edition commitment before returning the requested binding.
func ValidateBoundCreatorApplication(value *Series, creatorID CreatorID, editionID EditionID) (BoundCreatorApplication, error) {
	if ValidatePersistedSeries(value) != nil || creatorID == "" || editionID == "" {
		return BoundCreatorApplication{}, ErrInvalidSeries
	}
	application, exists := value.Applications[creatorID]
	if !exists || application.CreatorID != creatorID || !validApplicationState(application.State) || !validApplicationTerminalState(application) {
		return BoundCreatorApplication{}, ErrInvalidSeries
	}
	for key, commitment := range application.Commitments {
		if !validPersistedCommitment(application.State, creatorID, key, commitment) {
			return BoundCreatorApplication{}, ErrInvalidSeries
		}
	}
	commitment, exists := application.Commitments[editionID]
	if !exists {
		commitment = Commitment{State: CommitmentNone, EditionID: editionID}
	}
	application.Commitments = cloneCommitments(application.Commitments)
	commitment.History = append([]CommitmentFact(nil), commitment.History...)
	return BoundCreatorApplication{Application: application, Commitment: commitment}, nil
}

// CreatorProgrammeRecordID derives the series-scoped identifier used by
// qualification and organiser facts. The same creator may apply to multiple
// Series Spaces, so a bare CreatorID is not a globally safe programme record.
func CreatorProgrammeRecordID(spaceID SpaceID, creatorID CreatorID) contract4competios.CreatorProgrammeRecordID {
	if spaceID == "" || creatorID == "" {
		return ""
	}
	digest := sha256.Sum256([]byte("competios:creator-programme-record:v1\x00" + string(spaceID) + "\x00" + string(creatorID)))
	return contract4competios.CreatorProgrammeRecordID("cpr1_" + base64.RawURLEncoding.EncodeToString(digest[:24]))
}

func validApplicationState(state ApplicationState) bool {
	switch state {
	case ApplicationDraft, ApplicationSubmitted, ApplicationUnderReview, ApplicationShortlisted, ApplicationApproved, ApplicationDeclined, ApplicationWithdrawn:
		return true
	default:
		return false
	}
}

func validApplicationTerminalState(application CreatorApplication) bool {
	terminal := application.State == ApplicationDeclined || application.State == ApplicationWithdrawn
	if terminal != !application.TerminalAt.IsZero() {
		return false
	}
	if application.PrivateRedactedAt.IsZero() {
		return true
	}
	return terminal && !application.PrivateRedactedAt.Before(application.TerminalAt.Add(TerminalPrivateRetention))
}

func validPersistedCommitment(applicationState ApplicationState, creatorID CreatorID, key EditionID, commitment Commitment) bool {
	if key == "" || commitment.EditionID != key || commitment.State == CommitmentNone || commitment.RecipientID != creatorID || commitment.TermsVersion == "" || commitment.Reason != "" || len(commitment.History) == 0 {
		return false
	}
	if applicationState != ApplicationApproved && applicationState != ApplicationDeclined && applicationState != ApplicationWithdrawn {
		return false
	}
	if (applicationState == ApplicationDeclined || applicationState == ApplicationWithdrawn) && activeCommitmentState(commitment.State) {
		return false
	}
	previous := CommitmentNone
	var previousAt time.Time
	for _, fact := range commitment.History {
		if fact.CommandID == "" || fact.ActorID == "" || fact.At.IsZero() || fact.From != previous || !validCommitmentTransition(fact.From, fact.To) || (!previousAt.IsZero() && fact.At.Before(previousAt)) {
			return false
		}
		previous, previousAt = fact.To, fact.At
	}
	return previous == commitment.State
}

func activeCommitmentState(state CommitmentState) bool {
	return state == CommitmentInvited || state == CommitmentAccepted || state == CommitmentConfirmed
}

func validCommitmentTransition(from, to CommitmentState) bool {
	switch from {
	case CommitmentNone:
		return to == CommitmentInvited
	case CommitmentInvited:
		return to == CommitmentAccepted || to == CommitmentDeclined || to == CommitmentWithdrawn || to == CommitmentRevoked || to == CommitmentCorrected
	case CommitmentAccepted:
		return to == CommitmentConfirmed || to == CommitmentWithdrawn || to == CommitmentRevoked || to == CommitmentCorrected
	case CommitmentConfirmed:
		return to == CommitmentWithdrawn || to == CommitmentRevoked || to == CommitmentCorrected
	default:
		return false
	}
}
