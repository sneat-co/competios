package competios_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/memoryrepo"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// enrollmentDesk runs the commands of one entry against a Competition.
type enrollmentDesk struct {
	*competios.ManagedEnrollmentApplicationService
	store      *staleReadRepository
	individual *individualAuthority
	organiser  *managedOrganiserAuthority
	team       *managedTeamAuthority
	id         contract4competios.CompetitionID
}

// staleReadRepository can answer reads with a changed copy and change the
// stored Competition before the next update, as another writer does.
type staleReadRepository struct {
	*memoryrepo.Repository
	getErr       error
	read         func(*competios.Competition)
	beforeUpdate func(*competios.Competition)
}

func (r *staleReadRepository) Get(ctx context.Context, id competios.CompetitionID) (*competios.Competition, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	competition, err := r.Repository.Get(ctx, id)
	if err == nil && r.read != nil {
		r.read(competition)
	}
	return competition, err
}

func (r *staleReadRepository) Update(ctx context.Context, id competios.CompetitionID, update func(*competios.Competition) error) (*competios.Competition, error) {
	if r.beforeUpdate != nil {
		competition, err := r.Repository.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		r.beforeUpdate(competition)
		return nil, update(competition)
	}
	return r.Repository.Update(ctx, id, update)
}

func newEnrollmentDesk(t *testing.T, kind competios.ParticipantKind, policy competios.EnrollmentPolicy) *enrollmentDesk {
	t.Helper()
	repository, competition := newManagedCompetition(t, kind, competios.VisibilityPublic, policy)
	desk := &enrollmentDesk{store: &staleReadRepository{Repository: repository}, id: contract4competios.CompetitionID(competition.ID)}
	desk.individual, desk.organiser, desk.team = managedAuthorities()
	desk.ManagedEnrollmentApplicationService = newManagedApplication(t, desk.store, desk.individual, desk.organiser, desk.team)
	return desk
}

func (desk *enrollmentDesk) base(actor, command, version string) contract4competios.EntryCommandBase {
	return contract4competios.EntryCommandBase{
		Caller: managedCaller(actor), CompetitionID: desk.id, EntryID: "entry",
		Metadata: contract4competios.CommandMetadata{CommandID: contract4competios.CommandID(command), ExpectedAggregateVersion: contract4competios.AggregateVersion(version)},
	}
}

var (
	individualParticipant = contract4competios.ParticipantReference{Kind: contract4competios.ParticipantIndividual, UserID: "individual-user"}
	teamParticipant       = contract4competios.ParticipantReference{Kind: contract4competios.ParticipantTeam, TeamSpaceID: "team-space"}
)

func (desk *enrollmentDesk) requested(t *testing.T, participant contract4competios.ParticipantReference) {
	t.Helper()
	if _, err := desk.RequestEntry(context.Background(), contract4competios.RequestEntryCommand{
		EntryCommandBase: desk.base("individual", "request", "v1"), Participant: participant,
	}); err != nil {
		t.Fatal(err)
	}
}

// damageLedger makes the history of managed entries unreadable.
func damageLedger(competition *competios.Competition) {
	for id, command := range competition.ProcessedCommands {
		command.Action, command.Outcome = "managed-request-entry", []byte("{")
		competition.ProcessedCommands[id] = command
	}
}

func hide(competition *competios.Competition) { competition.Visibility = competios.VisibilityUnlisted }

func TestReleasedIndividualFlowBehindTheManagedService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	desk := newEnrollmentDesk(t, competios.ParticipantKindPerson, competios.EnrollmentPolicyOpen)
	desk.requested(t, individualParticipant)
	get := contract4competios.GetEntryRequest{
		Caller: managedCaller("individual"), CompetitionID: desk.id, EntryID: "entry", Purpose: contract4competios.ProjectionPurposeParticipant,
	}
	if entry, err := desk.GetEntry(ctx, get); err != nil || entry.State != contract4competios.EntryEnrolled || entry.Participant.ParticipantID != "individual-user" {
		t.Errorf("entry = %+v, %v, want the enrolled individual", entry, err)
	}
	get.Purpose = contract4competios.ProjectionPurposeTeamManager
	if _, err := desk.GetEntry(ctx, get); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Errorf("a team manager reads the entry of an individual: %v", err)
	}
	if _, err := desk.AcceptEntry(ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: desk.base("individual", "accept", "v2")}); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Errorf("acceptance of an entry without an invitation = %v", err)
	}
	withdrawn, err := desk.WithdrawEntry(ctx, contract4competios.WithdrawEntryCommand{EntryCommandBase: desk.base("individual", "withdraw", "v2")})
	if err != nil || withdrawn.Entry.State != contract4competios.EntryWithdrawn || withdrawn.Entry.AggregateVersion != "v3" {
		t.Errorf("withdrawal = %+v, %v", withdrawn, err)
	}
}

func TestEnrollmentCommandsAreRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	request := func(participant contract4competios.ParticipantReference, version string) func(*enrollmentDesk) error {
		return func(desk *enrollmentDesk) error {
			_, err := desk.RequestEntry(ctx, contract4competios.RequestEntryCommand{EntryCommandBase: desk.base("individual", "again", version), Participant: participant})
			return err
		}
	}
	accept := func(version string) func(*enrollmentDesk) error {
		return func(desk *enrollmentDesk) error {
			_, err := desk.AcceptEntry(ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: desk.base("individual", "accept", version)})
			return err
		}
	}
	approve := func(desk *enrollmentDesk) error {
		_, err := desk.ApproveEntry(ctx, contract4competios.ApproveEntryCommand{EntryCommandBase: desk.base("organiser", "approve", "v2")})
		return err
	}
	expired := func(desk *enrollmentDesk) error {
		service, err := competios.NewManagedEnrollmentApplicationService(desk.store, desk.individual, desk.organiser, desk.team,
			func() time.Time { return time.Date(2026, 7, 30, 10, 0, 0, 0, time.UTC) })
		if err != nil {
			return err
		}
		_, err = service.InviteEntry(ctx, contract4competios.InviteEntryCommand{EntryCommandBase: desk.base("organiser", "invite", "v2"), Participant: individualParticipant})
		return err
	}
	individualRequest := func(desk *enrollmentDesk) error {
		service, err := competios.NewIndividualEnrollmentApplicationService(desk.store, desk.individual, nil)
		if err != nil {
			return err
		}
		_, err = service.RequestEntry(ctx, contract4competios.RequestEntryCommand{EntryCommandBase: desk.base("individual", "again", "v1"), Participant: individualParticipant})
		return err
	}
	withdraw := func(actor, command, version string) func(*enrollmentDesk) error {
		return func(desk *enrollmentDesk) error {
			service, err := competios.NewIndividualEnrollmentApplicationService(desk.store, desk.individual, nil)
			if err != nil {
				return err
			}
			_, err = service.WithdrawEntry(ctx, contract4competios.WithdrawEntryCommand{EntryCommandBase: desk.base(actor, command, version)})
			return err
		}
	}
	unavailable := errors.New("unavailable")
	fail := func(desk *enrollmentDesk) { desk.store.getErr = unavailable }
	damage := func(desk *enrollmentDesk) { desk.store.read = damageLedger }
	refused, missing := contract4competios.ErrInvalidTransition, contract4competios.ErrNotFound
	for _, test := range []struct {
		name    string
		policy  competios.EnrollmentPolicy
		prepare func(*enrollmentDesk)
		call    func(*enrollmentDesk) error
		want    error
	}{
		{"request without a version", "", nil, request(individualParticipant, ""), refused},
		{"request without a participant kind", "", nil, request(contract4competios.ParticipantReference{}, "v2"), refused},
		{"request for no team", "", nil, request(contract4competios.ParticipantReference{Kind: contract4competios.ParticipantTeam}, "v2"), refused},
		{"request for a hidden Competition", "", func(desk *enrollmentDesk) { desk.store.read = hide }, request(individualParticipant, "v2"), missing},
		{"request in a damaged ledger", "", damage, request(individualParticipant, "v2"), refused},
		{"request while the store fails", "", fail, request(individualParticipant, "v2"), unavailable},
		{"acceptance without a version", "", nil, accept(""), refused},
		{"acceptance while the store fails", "", fail, accept("v2"), unavailable},
		{"acceptance in a damaged ledger", "", damage, accept("v2"), refused},
		{"approval of an entry that is not managed", "", nil, approve, missing},
		{"approval in a damaged ledger", "", damage, approve, refused},
		{"invitation under an expired authority", "", nil, expired, refused},
		{"proposal of a team without an actor", "", nil, func(desk *enrollmentDesk) error {
			base := desk.base("", "invite", "v2")
			_, err := desk.RequestEntry(ctx, contract4competios.RequestEntryCommand{EntryCommandBase: base, Participant: teamParticipant})
			return err
		}, missing},
		{"request while the Competition is hidden", competios.EnrollmentPolicyApprovalRequired, func(desk *enrollmentDesk) { desk.store.beforeUpdate = hide }, request(individualParticipant, "v1"), missing},
		{"individual request while it is hidden", "", func(desk *enrollmentDesk) { desk.store.beforeUpdate = hide }, individualRequest, missing},
		{"withdrawal by a stranger", "", nil, withdraw("stranger", "withdraw", "v2"), missing},
		{"withdrawal without a version", "", nil, withdraw("individual", "withdraw", ""), refused},
		{"withdrawal while the store fails", "", fail, withdraw("individual", "withdraw", "v2"), unavailable},
		{"withdrawal with the ID of the request", "", nil, withdraw("individual", "request", "v2"), contract4competios.ErrCommandConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			policy := test.policy
			if policy == "" {
				policy = competios.EnrollmentPolicyOpen
			}
			desk := newEnrollmentDesk(t, competios.ParticipantKindPerson, policy)
			if test.policy == "" {
				desk.requested(t, individualParticipant)
			}
			before, err := desk.store.Repository.Get(ctx, competios.CompetitionID(desk.id))
			if err != nil {
				t.Fatal(err)
			}
			if test.prepare != nil {
				test.prepare(desk)
			}
			if err := test.call(desk); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
			if after, err := desk.store.Repository.Get(ctx, competios.CompetitionID(desk.id)); err != nil || !reflect.DeepEqual(after, before) {
				t.Errorf("a refused command changed the Competition: %v", err)
			}
		})
	}
}

func TestEnrollmentReadsAreRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	readEntry := func(actor string, id contract4competios.EntryID, purpose contract4competios.ProjectionPurpose) func(*enrollmentDesk) error {
		return func(desk *enrollmentDesk) error {
			_, err := desk.GetEntry(ctx, contract4competios.GetEntryRequest{Caller: managedCaller(actor), CompetitionID: desk.id, EntryID: id, Purpose: purpose})
			return err
		}
	}
	readCompetition := func(actor string, purpose contract4competios.ProjectionPurpose) func(*enrollmentDesk) error {
		return func(desk *enrollmentDesk) error {
			_, err := desk.GetCompetition(ctx, contract4competios.GetCompetitionRequest{Caller: managedCaller(actor), CompetitionID: desk.id, Purpose: purpose})
			return err
		}
	}
	const (
		participant = contract4competios.ProjectionPurposeParticipant
		manager     = contract4competios.ProjectionPurposeTeamManager
		organiser   = contract4competios.ProjectionPurposeOrganiser
	)
	unavailable := errors.New("unavailable")
	fail := func(desk *enrollmentDesk) { desk.store.getErr = unavailable }
	damage := func(desk *enrollmentDesk) { desk.store.read = damageLedger }
	missing := contract4competios.ErrNotFound
	for _, test := range []struct {
		name    string
		kind    competios.ParticipantKind
		prepare func(*enrollmentDesk)
		read    func(*enrollmentDesk) error
		want    error
	}{
		{"Competition as a participant", competios.ParticipantKindPerson, nil, readCompetition("individual", participant), missing},
		{"public Competition without an actor", competios.ParticipantKindPerson, nil, readCompetition("", contract4competios.ProjectionPurposePublic), missing},
		{"organiser's Competition while the store fails", competios.ParticipantKindPerson, fail, readCompetition("organiser", organiser), unavailable},
		{"organiser's Competition as a stranger", competios.ParticipantKindPerson, func(desk *enrollmentDesk) { desk.organiser.identity.SpaceID = "other" }, readCompetition("organiser", organiser), missing},
		{"organiser's Competition in a damaged ledger", competios.ParticipantKindPerson, damage, readCompetition("organiser", organiser), contract4competios.ErrInvalidTransition},
		{"entry without an ID", competios.ParticipantKindPerson, nil, readEntry("individual", "", participant), missing},
		{"entry while the store fails", competios.ParticipantKindPerson, fail, readEntry("individual", "entry", participant), unavailable},
		{"entry in a damaged ledger", competios.ParticipantKindPerson, damage, readEntry("individual", "entry", participant), contract4competios.ErrInvalidTransition},
		{"entry of another person", competios.ParticipantKindPerson, func(desk *enrollmentDesk) {
			desk.individual.identities["stranger"] = competios.IndividualEnrollmentIdentity{UserID: "stranger", EvidenceID: "evidence"}
		}, readEntry("stranger", "entry", participant), missing},
		{"entry of a person as a team manager", competios.ParticipantKindPerson, nil, readEntry("individual", "entry", manager), missing},
		{"entry of a team as a participant", competios.ParticipantKindTeam, nil, readEntry("individual", "entry", participant), missing},
		{"entry of a team without an actor", competios.ParticipantKindTeam, nil, readEntry("", "entry", manager), missing},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			desk := newEnrollmentDesk(t, test.kind, competios.EnrollmentPolicyApprovalRequired)
			participant := individualParticipant
			if test.kind == competios.ParticipantKindTeam {
				participant = teamParticipant
			}
			desk.requested(t, participant)
			if test.prepare != nil {
				test.prepare(desk)
			}
			if err := test.read(desk); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestOrganiserQueueHoldsOnlyWhatNeedsAttention(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	desk := newEnrollmentDesk(t, competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	desk.requested(t, individualParticipant)
	queue := func() []contract4competios.EntryProjection {
		t.Helper()
		competition, err := desk.GetCompetition(ctx, contract4competios.GetCompetitionRequest{
			Caller: managedCaller("organiser"), CompetitionID: desk.id, Purpose: contract4competios.ProjectionPurposeOrganiser,
		})
		if err != nil {
			t.Fatal(err)
		}
		return competition.ApprovalQueue
	}
	if waiting := queue(); len(waiting) != 1 || waiting[0].EntryID != "entry" {
		t.Errorf("queue = %+v, want the requested entry", waiting)
	}
	if _, err := desk.RejectEntry(ctx, contract4competios.RejectEntryCommand{EntryCommandBase: desk.base("organiser", "reject", "v2")}); err != nil {
		t.Fatal(err)
	}
	if waiting := queue(); len(waiting) != 0 {
		t.Errorf("queue after the decision = %+v, want none", waiting)
	}
}

func TestIndividualServiceRefusesUnreadableEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	desk := newEnrollmentDesk(t, competios.ParticipantKindPerson, competios.EnrollmentPolicyOpen)
	desk.requested(t, individualParticipant)
	service, err := competios.NewIndividualEnrollmentApplicationService(desk.store, desk.individual, func() time.Time { return time.Time{} })
	if err != nil {
		t.Fatal(err)
	}
	read := func(actor string) error {
		_, err := service.GetEntry(ctx, contract4competios.GetEntryRequest{
			Caller: managedCaller(actor), CompetitionID: desk.id, EntryID: "entry", Purpose: contract4competios.ProjectionPurposeParticipant,
		})
		return err
	}
	if err := read("individual"); err != nil {
		t.Fatal(err)
	}
	if err := read("stranger"); !errors.Is(err, contract4competios.ErrNotFound) {
		t.Errorf("read by a stranger = %v", err)
	}
	desk.store.getErr = errors.New("unavailable")
	if err := read("individual"); !errors.Is(err, desk.store.getErr) {
		t.Errorf("read while the store fails = %v", err)
	}
}

func TestTeamAcceptanceNeedsACanonicalRoster(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	desk := newEnrollmentDesk(t, competios.ParticipantKindTeam, competios.EnrollmentPolicyApprovalRequired)
	desk.requested(t, teamParticipant)
	desk.team.acceptance.Roster = []competios.RosterMember{{UserID: "twin"}, {UserID: "twin"}}
	if _, err := desk.AcceptEntry(ctx, contract4competios.AcceptEntryCommand{EntryCommandBase: desk.base("captain", "accept", "v2")}); !errors.Is(err, contract4competios.ErrInvalidTransition) {
		t.Errorf("acceptance with a member twice = %v, want ErrInvalidTransition", err)
	}
}

func TestApprovalOfAFullCompetitionWaitlists(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	desk := newEnrollmentDesk(t, competios.ParticipantKindPerson, competios.EnrollmentPolicyApprovalRequired)
	var last contract4competios.EntryOutcome
	version := contract4competios.AggregateVersion("v1")
	for _, user := range []string{"first", "second", "third"} {
		desk.individual.identities[contract4competios.ActorID(user)] = competios.IndividualEnrollmentIdentity{UserID: user, EvidenceID: "evidence"}
		request := desk.base(user, "request-"+user, string(version))
		request.EntryID = contract4competios.EntryID(user)
		requested, err := desk.RequestEntry(ctx, contract4competios.RequestEntryCommand{
			EntryCommandBase: request, Participant: contract4competios.ParticipantReference{Kind: contract4competios.ParticipantIndividual, UserID: contract4competios.UserID(user)},
		})
		if err != nil {
			t.Fatal(err)
		}
		approve := desk.base("organiser", "approve-"+user, string(requested.Entry.AggregateVersion))
		approve.EntryID = request.EntryID
		if last, err = desk.ApproveEntry(ctx, contract4competios.ApproveEntryCommand{EntryCommandBase: approve}); err != nil {
			t.Fatal(err)
		}
		version = last.Entry.AggregateVersion
	}
	if last.Entry.State != contract4competios.EntryWaitlisted || last.Entry.WaitlistPosition != 1 {
		t.Errorf("third entry = %+v, want the first of the waitlist", last.Entry)
	}
}
