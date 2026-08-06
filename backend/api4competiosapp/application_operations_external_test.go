package api4competiosapp_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
)

// operationResultPort makes the public facade prove the boundary it owns: the
// browser supplies only an opaque choice, while route identity is resolved to
// the internal context before the production organiser adapter receives it.
type operationResultPort struct {
	context api4competiosapp.OrganiserOperationContext
	command api4competios.OrganiserOperationCommand
	result  api4competios.OrganiserOperationDTO
	err     error
	calls   int
}

func (p *operationResultPort) ReadOrganiserOperations(context.Context, api4competiosapp.OrganiserOperationContext) (api4competios.OrganiserOperationsWorkspaceDTO, error) {
	return api4competios.OrganiserOperationsWorkspaceDTO{}, nil
}

func (p *operationResultPort) ExecuteOrganiserOperation(_ context.Context, operationContext api4competiosapp.OrganiserOperationContext, command api4competios.OrganiserOperationCommand) (api4competios.OrganiserOperationDTO, error) {
	p.calls++
	p.context = operationContext
	p.command = command
	return p.result, p.err
}

func TestOrganiserOperationResolvesOnlyTrustedRouteContext(t *testing.T) {
	port := &operationResultPort{result: api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: string(api4competios.OrganiserOperationLockBracket)}}
	f := newFixtureWithOperations(t, port)
	command := api4competios.OrganiserOperationCommand{
		Action:          api4competios.OrganiserOperationLockBracket,
		IdempotencyKey:  "lock-bracket-0001",
		ExpectedVersion: 7,
		SelectionHandle: "ops1.abcdefghijklmnop",
	}

	result, err := f.app.OrganiserOperation(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1", command)
	if err != nil || result.CompetitionVersion != 8 || result.Action != string(command.Action) {
		t.Fatalf("OrganiserOperation() = (%+v, %v)", result, err)
	}
	if port.calls != 1 || port.context.ActorSubject != "organiser" || port.context.SeriesSpace != "space" || port.context.EditionID != "edition-1" || port.command != command {
		t.Fatalf("adapter received calls=%d context=%+v command=%+v", port.calls, port.context, port.command)
	}
}

func TestOrganiserOperationRejectsMalformedAndUntrustworthyAdapterResults(t *testing.T) {
	port := &operationResultPort{result: api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: string(api4competios.OrganiserOperationLockBracket)}}
	f := newFixtureWithOperations(t, port)
	valid := api4competios.OrganiserOperationCommand{Action: api4competios.OrganiserOperationLockBracket, IdempotencyKey: "lock-bracket-0002", ExpectedVersion: 7, SelectionHandle: "ops1.abcdefghijklmnop"}

	for _, command := range []api4competios.OrganiserOperationCommand{
		{Action: "delete-competition", IdempotencyKey: valid.IdempotencyKey, ExpectedVersion: valid.ExpectedVersion, SelectionHandle: valid.SelectionHandle},
		{Action: valid.Action, ExpectedVersion: valid.ExpectedVersion, SelectionHandle: valid.SelectionHandle},
		{Action: valid.Action, IdempotencyKey: valid.IdempotencyKey, ExpectedVersion: valid.ExpectedVersion, SelectionHandle: "creator-id"},
	} {
		if _, err := f.app.OrganiserOperation(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1", command); !errors.Is(err, api4competios.ErrInvalid) {
			t.Fatalf("malformed command %+v error = %v", command, err)
		}
	}
	if port.calls != 0 {
		t.Fatalf("adapter was called for malformed browser input: %d", port.calls)
	}

	port.result = api4competios.OrganiserOperationDTO{CompetitionVersion: 8, Action: string(api4competios.OrganiserOperationLaunchContest)}
	if _, err := f.app.OrganiserOperation(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1", valid); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("mismatched adapter action error = %v", err)
	}
	port.result = api4competios.OrganiserOperationDTO{Action: string(valid.Action)}
	if _, err := f.app.OrganiserOperation(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1", valid); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("zero adapter version error = %v", err)
	}

	noAdapter := newFixture(t)
	if _, err := noAdapter.app.OrganiserOperation(context.Background(), api4competios.Principal{Subject: "organiser"}, "community-cup", "season-1", valid); err == nil {
		t.Fatal("operation succeeded without the trusted organiser adapter")
	}
}
