package production

import (
	"context"
	"testing"

	"github.com/sneat-co/competios/backend/competios"
)

// TestNewRefusesEveryRemainingMissingPort extends
// TestNewFailsClosedForMissingProductionPorts (which already covers
// OrganiserAuthority, BootstrapCompetitionValidator, Teams,
// QualificationOutboxAuthority, a foreign deployment ID, an unbounded outbox
// job, a missing rate-limit policy, and a short crypto key) with the ports
// that test did not touch. New's own doc comment says construction is
// refused "until all externally-owned trust ports and local secrets exist";
// this proves that promise field by field rather than only for the ports an
// earlier test happened to pick.
//
// Regression caught: composing a durable Application from a Config missing
// one of these ports — most of which gate money, identity, or durable
// integrity (Enrollment, Adjudication, Scheduling, ExecutionProvider,
// QualificationAuth/Evidence/Mirror, every BootstrapX authority) — succeeding
// instead of failing, and the resulting Application being usable at all
// rather than nil.
func TestNewRefusesEveryRemainingMissingPort(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "db", mutate: func(c *Config) { c.DB = nil }},
		{name: "spaces", mutate: func(c *Config) { c.Spaces = nil }},
		{name: "series authority", mutate: func(c *Config) { c.SeriesAuth = nil }},
		{name: "associations", mutate: func(c *Config) { c.Associations = nil }},
		{name: "editions", mutate: func(c *Config) { c.Editions = nil }},
		{name: "enrollment", mutate: func(c *Config) { c.Enrollment = nil }},
		{name: "adjudication", mutate: func(c *Config) { c.Adjudication = nil }},
		{name: "rulesets", mutate: func(c *Config) { c.Rulesets = nil }},
		{name: "scheduling", mutate: func(c *Config) { c.Scheduling = nil }},
		{name: "execution provider", mutate: func(c *Config) { c.ExecutionProvider = nil }},
		{name: "execution event verifier", mutate: func(c *Config) { c.ExecutionEventVerifier = nil }},
		{name: "qualification authority", mutate: func(c *Config) { c.QualificationAuth = nil }},
		{name: "qualification evidence", mutate: func(c *Config) { c.QualificationEvidence = nil }},
		{name: "qualification mirror", mutate: func(c *Config) { c.QualificationMirror = nil }},
		{name: "bootstrap validator", mutate: func(c *Config) { c.BootstrapValidator = nil }},
		{name: "bootstrap authority", mutate: func(c *Config) { c.BootstrapAuthority = nil }},
		{name: "bootstrap spaces", mutate: func(c *Config) { c.BootstrapSpaces = nil }},
		{name: "bootstrap competition authority", mutate: func(c *Config) { c.BootstrapCompetitionAuthority = nil }},
		{name: "clock", mutate: func(c *Config) { c.Now = nil }},
		{name: "deployment scope", mutate: func(c *Config) { c.DeploymentScope = "" }},
		{name: "presentation", mutate: func(c *Config) { c.Presentation = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := validConfig()
			test.mutate(&config)
			app, err := New(config)
			if err == nil {
				t.Fatalf("missing %s was accepted", test.name)
			}
			if app != nil {
				t.Fatalf("missing %s returned a partially constructed Application: %+v", test.name, app)
			}
		})
	}
}

// TestNewRefusesPartiallyOverlappingMissingPorts proves the refusal is not an
// artifact of checking exactly one missing field at a time: an arbitrary
// subset of ports left unset together is refused the same way, and still
// returns no partial value.
func TestNewRefusesPartiallyOverlappingMissingPorts(t *testing.T) {
	config := validConfig()
	config.Scheduling = nil
	config.QualificationEvidence = nil
	config.BootstrapAuthority = nil
	app, err := New(config)
	if err == nil {
		t.Fatal("configuration missing three unrelated ports was accepted")
	}
	if app != nil {
		t.Fatalf("configuration missing three unrelated ports returned a partial Application: %+v", app)
	}
}

// noopAttendanceProjector is a minimal AttendanceProjector so a fully
// composed production Application can reach a live EventAttendanceService
// rather than the "unavailable" short-circuit every other test exercises.
type noopAttendanceProjector struct{}

func (noopAttendanceProjector) EnsureAttendanceInvitation(context.Context, competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	return competios.AttendanceProjection{}, nil
}
func (noopAttendanceProjector) RevokeAttendanceInvitation(context.Context, competios.AttendanceInvitationRequest) (competios.AttendanceProjection, error) {
	return competios.AttendanceProjection{}, nil
}

// TestProjectPendingAttendanceFailsClosedWithoutAnApplication proves the
// maintenance callback itself fails closed: neither a nil *Application nor
// one whose Attendance service was never composed lets a caller invoke a
// live projection sweep. Regression caught: a nil-receiver or nil-field bug
// here would panic in a scheduled job instead of returning a clean error.
func TestProjectPendingAttendanceFailsClosedWithoutAnApplication(t *testing.T) {
	ctx := context.Background()
	if _, err := (*Application)(nil).ProjectPendingAttendance(ctx, 10); err == nil {
		t.Fatal("nil application exposed attendance projection")
	}
	if _, err := (&Application{}).ProjectPendingAttendance(ctx, 10); err == nil {
		t.Fatal("unconfigured application exposed attendance projection")
	}
}

// TestProjectPendingAttendanceDelegatesThroughAFullyComposedApplication
// proves the production factory actually wires ProjectPendingAttendance to a
// real, usable EventAttendanceService: a deployment with no configured
// AttendanceProjector (the documented, supported default) still refuses the
// sweep with the underlying port error, while one with a configured
// projector runs it and returns real stats rather than an error.
//
// Regression caught: a wiring bug in New that leaves Application.Attendance
// pointing at a service built with the wrong projector (or none at all when
// one was configured), silently disabling or wrongly enabling attendance
// delivery for the whole deployment.
func TestProjectPendingAttendanceDelegatesThroughAFullyComposedApplication(t *testing.T) {
	ctx := context.Background()

	withoutProjector, err := New(validConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withoutProjector.ProjectPendingAttendance(ctx, 10); err == nil {
		t.Fatal("deployment with no configured attendance projector ran a projection sweep")
	}

	withProjectorConfig := validConfig()
	withProjectorConfig.AttendanceProjector = noopAttendanceProjector{}
	withProjector, err := New(withProjectorConfig)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := withProjector.ProjectPendingAttendance(ctx, 10)
	if err != nil {
		t.Fatalf("configured attendance projector = %+v, %v", stats, err)
	}
	if stats.Scanned != 0 {
		t.Fatalf("fresh deployment reported pending attendance work: %+v", stats)
	}
}
