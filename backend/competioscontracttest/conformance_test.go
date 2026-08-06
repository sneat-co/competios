package competioscontracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/sneat-co/competios/backend/competioscontract"
)

type invalidLauncher struct{}

func (invalidLauncher) LaunchContest(
	context.Context,
	competioscontract.LaunchRequest,
) (competioscontract.LaunchOutcome, error) {
	return competioscontract.LaunchOutcome{GameInstanceID: "new-every-time"}, nil
}

type invalidResultSink struct{}

func (invalidResultSink) SubmitResult(
	context.Context,
	string,
	competioscontract.OrderedResult,
) (competioscontract.ResultAcknowledgement, error) {
	return competioscontract.ResultAcknowledgement{
		Status: competioscontract.ResultAcknowledgementAccepted,
	}, nil
}

type invalidContestStartSink struct{}

func (invalidContestStartSink) SubmitContestStart(
	context.Context,
	string,
	competioscontract.ContestStart,
) (competioscontract.ContestStartAcknowledgement, error) {
	return competioscontract.ContestStartAcknowledgement{
		Status: competioscontract.ContestStartAcknowledgementAccepted,
	}, nil
}

type conformingLauncher struct {
	mu           sync.Mutex
	fingerprints map[string][]byte
	games        map[string]string
}

func (f *conformingLauncher) LaunchContest(
	_ context.Context,
	request competioscontract.LaunchRequest,
) (competioscontract.LaunchOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(request)
	if err != nil {
		return competioscontract.LaunchOutcome{}, err
	}
	if f.fingerprints == nil {
		f.fingerprints = make(map[string][]byte)
		f.games = make(map[string]string)
	}
	if previous, ok := f.fingerprints[request.CommandID]; ok {
		if !bytes.Equal(previous, fingerprint) {
			return competioscontract.LaunchOutcome{}, competioscontract.ErrCommandConflict
		}
		return competioscontract.LaunchOutcome{
			GameInstanceID: f.games[request.CommandID],
			Replayed:       true,
		}, nil
	}
	gameID := fmt.Sprintf("game-%d", len(f.fingerprints)+1)
	f.fingerprints[request.CommandID] = fingerprint
	f.games[request.CommandID] = gameID
	return competioscontract.LaunchOutcome{GameInstanceID: gameID}, nil
}

type conformingResultSink struct {
	mu          sync.Mutex
	commandID   string
	fingerprint []byte
}

type conformingContestStartSink struct {
	mu          sync.Mutex
	commandID   string
	fingerprint []byte
}

func (f *conformingContestStartSink) SubmitContestStart(
	_ context.Context,
	commandID string,
	start competioscontract.ContestStart,
) (competioscontract.ContestStartAcknowledgement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(start)
	if err != nil {
		return competioscontract.ContestStartAcknowledgement{}, err
	}
	if f.fingerprint != nil {
		if f.commandID != commandID || !bytes.Equal(f.fingerprint, fingerprint) {
			return competioscontract.ContestStartAcknowledgement{}, competioscontract.ErrCommandConflict
		}
		return competioscontract.ContestStartAcknowledgement{
			Status: competioscontract.ContestStartAcknowledgementReplayed,
		}, nil
	}
	if start.ID == "" || start.CompetitionID != "cup" || start.ContestID != "contest" ||
		start.GameAdapterID != "chess-raiders" || start.GameInstanceID != "game-1" || start.StartedAt.IsZero() {
		return competioscontract.ContestStartAcknowledgement{}, errors.New("invalid contest start")
	}
	f.commandID = commandID
	f.fingerprint = fingerprint
	return competioscontract.ContestStartAcknowledgement{
		Status: competioscontract.ContestStartAcknowledgementAccepted,
	}, nil
}

func (f *conformingResultSink) SubmitResult(
	_ context.Context,
	commandID string,
	result competioscontract.OrderedResult,
) (competioscontract.ResultAcknowledgement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(result)
	if err != nil {
		return competioscontract.ResultAcknowledgement{}, err
	}
	if f.fingerprint != nil {
		if f.commandID != commandID || !bytes.Equal(f.fingerprint, fingerprint) {
			return competioscontract.ResultAcknowledgement{}, competioscontract.ErrCommandConflict
		}
		return competioscontract.ResultAcknowledgement{
			Status: competioscontract.ResultAcknowledgementReplayed,
		}, nil
	}
	if len(result.Placements) != 2 ||
		result.Placements[0].EntryID != "white" ||
		result.Placements[0].Rank != 1 ||
		result.Placements[1].EntryID != "black" ||
		result.Placements[1].Rank != 2 {
		return competioscontract.ResultAcknowledgement{}, errors.New("invalid ordered result")
	}
	f.commandID = commandID
	f.fingerprint = fingerprint
	return competioscontract.ResultAcknowledgement{
		Status: competioscontract.ResultAcknowledgementAccepted,
	}, nil
}

func TestGameLauncherConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckGameLauncher(func() competioscontract.GameLauncher {
		return &conformingLauncher{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming launcher violations: %v", violations)
	}
}

func TestResultSinkConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckResultSink(func() competioscontract.ResultSink {
		return &conformingResultSink{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming result sink violations: %v", violations)
	}
}

func TestContestStartSinkConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckContestStartSink(func() competioscontract.ContestStartSink {
		return &conformingContestStartSink{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming contest start sink violations: %v", violations)
	}
}

func TestGameLauncherConformanceRejectsInvalidImplementation(t *testing.T) {
	violations := CheckGameLauncher(func() competioscontract.GameLauncher {
		return invalidLauncher{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid launcher produced %d violations, want at least 2: %v", len(violations), violations)
	}
}

func TestResultSinkConformanceRejectsInvalidImplementation(t *testing.T) {
	violations := CheckResultSink(func() competioscontract.ResultSink {
		return invalidResultSink{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid sink produced %d violations, want at least 2: %v", len(violations), violations)
	}
}

func TestContestStartSinkConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckContestStartSink(func() competioscontract.ContestStartSink {
		return invalidContestStartSink{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid contest start sink produced %d violations, want at least 2: %v", len(violations), violations)
	}
}
