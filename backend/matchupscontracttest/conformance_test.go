package matchupscontracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/sneat-co/matchups/backend/matchupscontract"
)

type invalidLauncher struct{}

func (invalidLauncher) LaunchContest(
	context.Context,
	matchupscontract.LaunchRequest,
) (matchupscontract.LaunchOutcome, error) {
	return matchupscontract.LaunchOutcome{GameInstanceID: "new-every-time"}, nil
}

type invalidResultSink struct{}

func (invalidResultSink) SubmitResult(
	context.Context,
	string,
	matchupscontract.OrderedResult,
) (matchupscontract.ResultAcknowledgement, error) {
	return matchupscontract.ResultAcknowledgement{
		Status: matchupscontract.ResultAcknowledgementAccepted,
	}, nil
}

type invalidContestStartSink struct{}

func (invalidContestStartSink) SubmitContestStart(
	context.Context,
	string,
	matchupscontract.ContestStart,
) (matchupscontract.ContestStartAcknowledgement, error) {
	return matchupscontract.ContestStartAcknowledgement{
		Status: matchupscontract.ContestStartAcknowledgementAccepted,
	}, nil
}

type conformingLauncher struct {
	mu           sync.Mutex
	fingerprints map[string][]byte
	games        map[string]string
}

func (f *conformingLauncher) LaunchContest(
	_ context.Context,
	request matchupscontract.LaunchRequest,
) (matchupscontract.LaunchOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(request)
	if err != nil {
		return matchupscontract.LaunchOutcome{}, err
	}
	if f.fingerprints == nil {
		f.fingerprints = make(map[string][]byte)
		f.games = make(map[string]string)
	}
	if previous, ok := f.fingerprints[request.CommandID]; ok {
		if !bytes.Equal(previous, fingerprint) {
			return matchupscontract.LaunchOutcome{}, matchupscontract.ErrCommandConflict
		}
		return matchupscontract.LaunchOutcome{
			GameInstanceID: f.games[request.CommandID],
			Replayed:       true,
		}, nil
	}
	gameID := fmt.Sprintf("game-%d", len(f.fingerprints)+1)
	f.fingerprints[request.CommandID] = fingerprint
	f.games[request.CommandID] = gameID
	return matchupscontract.LaunchOutcome{GameInstanceID: gameID}, nil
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
	start matchupscontract.ContestStart,
) (matchupscontract.ContestStartAcknowledgement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(start)
	if err != nil {
		return matchupscontract.ContestStartAcknowledgement{}, err
	}
	if f.fingerprint != nil {
		if f.commandID != commandID || !bytes.Equal(f.fingerprint, fingerprint) {
			return matchupscontract.ContestStartAcknowledgement{}, matchupscontract.ErrCommandConflict
		}
		return matchupscontract.ContestStartAcknowledgement{
			Status: matchupscontract.ContestStartAcknowledgementReplayed,
		}, nil
	}
	if start.ID == "" || start.CompetitionID != "cup" || start.ContestID != "contest" ||
		start.GameAdapterID != "chess-raiders" || start.GameInstanceID != "game-1" || start.StartedAt.IsZero() {
		return matchupscontract.ContestStartAcknowledgement{}, errors.New("invalid contest start")
	}
	f.commandID = commandID
	f.fingerprint = fingerprint
	return matchupscontract.ContestStartAcknowledgement{
		Status: matchupscontract.ContestStartAcknowledgementAccepted,
	}, nil
}

func (f *conformingResultSink) SubmitResult(
	_ context.Context,
	commandID string,
	result matchupscontract.OrderedResult,
) (matchupscontract.ResultAcknowledgement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fingerprint, err := json.Marshal(result)
	if err != nil {
		return matchupscontract.ResultAcknowledgement{}, err
	}
	if f.fingerprint != nil {
		if f.commandID != commandID || !bytes.Equal(f.fingerprint, fingerprint) {
			return matchupscontract.ResultAcknowledgement{}, matchupscontract.ErrCommandConflict
		}
		return matchupscontract.ResultAcknowledgement{
			Status: matchupscontract.ResultAcknowledgementReplayed,
		}, nil
	}
	if len(result.Placements) != 2 ||
		result.Placements[0].EntryID != "white" ||
		result.Placements[0].Rank != 1 ||
		result.Placements[1].EntryID != "black" ||
		result.Placements[1].Rank != 2 {
		return matchupscontract.ResultAcknowledgement{}, errors.New("invalid ordered result")
	}
	f.commandID = commandID
	f.fingerprint = fingerprint
	return matchupscontract.ResultAcknowledgement{
		Status: matchupscontract.ResultAcknowledgementAccepted,
	}, nil
}

func TestGameLauncherConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckGameLauncher(func() matchupscontract.GameLauncher {
		return &conformingLauncher{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming launcher violations: %v", violations)
	}
}

func TestResultSinkConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckResultSink(func() matchupscontract.ResultSink {
		return &conformingResultSink{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming result sink violations: %v", violations)
	}
}

func TestContestStartSinkConformanceAcceptsReferenceFake(t *testing.T) {
	violations := CheckContestStartSink(func() matchupscontract.ContestStartSink {
		return &conformingContestStartSink{}
	})
	if len(violations) != 0 {
		t.Fatalf("conforming contest start sink violations: %v", violations)
	}
}

func TestGameLauncherConformanceRejectsInvalidImplementation(t *testing.T) {
	violations := CheckGameLauncher(func() matchupscontract.GameLauncher {
		return invalidLauncher{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid launcher produced %d violations, want at least 2: %v", len(violations), violations)
	}
}

func TestResultSinkConformanceRejectsInvalidImplementation(t *testing.T) {
	violations := CheckResultSink(func() matchupscontract.ResultSink {
		return invalidResultSink{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid sink produced %d violations, want at least 2: %v", len(violations), violations)
	}
}

func TestContestStartSinkConformanceRejectsUnsafeImplementation(t *testing.T) {
	violations := CheckContestStartSink(func() matchupscontract.ContestStartSink {
		return invalidContestStartSink{}
	})
	if len(violations) < 2 {
		t.Fatalf("invalid contest start sink produced %d violations, want at least 2: %v", len(violations), violations)
	}
}
