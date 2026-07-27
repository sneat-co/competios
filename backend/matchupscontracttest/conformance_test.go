package matchupscontracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type conformingLauncher struct {
	mu          sync.Mutex
	fingerprint []byte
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
	if f.fingerprint == nil {
		f.fingerprint = fingerprint
		return matchupscontract.LaunchOutcome{GameInstanceID: "game-1"}, nil
	}
	if !bytes.Equal(f.fingerprint, fingerprint) {
		return matchupscontract.LaunchOutcome{}, matchupscontract.ErrCommandConflict
	}
	return matchupscontract.LaunchOutcome{GameInstanceID: "game-1", Replayed: true}, nil
}

type conformingResultSink struct {
	mu          sync.Mutex
	commandID   string
	fingerprint []byte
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
