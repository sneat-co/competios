package production

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/competios/backend/api4competios"
	"github.com/sneat-co/competios/backend/api4competiosapp"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

func TestNewRefusesInvalidPolicyValues(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		mutate func(*Config)
		want   string
	}{
		"short platform key":      {func(c *Config) { c.PlatformCryptoKey = c.PlatformCryptoKey[:31] }, "competios production: platform cryptographic root must be 32 bytes"},
		"job of other deployment": {func(c *Config) { c.QualificationOutboxJob.DeploymentID = "other" }, "competios production: qualification outbox job has another deployment"},
		"rate limit":              {func(c *Config) { c.RateLimit.MaxRequests = 0 }, "competios rate limiter: incomplete configuration"},
		"execution event route":   {func(c *Config) { c.ExecutionEventRoute.Issuer = "" }, competios.ErrPortNotConfigured.Error()},
		"outbox limits":           {func(c *Config) { c.QualificationOutboxLimits = competios.QualificationOutboxRepairLimits{} }, "api4competiosapp: incomplete qualification outbox cron configuration"},
		"duplicate presentation":  {func(c *Config) { c.Presentation = append(c.Presentation, c.Presentation...) }, "api4competiosapp: duplicate public series route"},
		"first failure of several": {func(c *Config) {
			c.RateLimit.MaxRequests = 0
			c.Presentation = append(c.Presentation, c.Presentation...)
		}, "competios rate limiter: incomplete configuration"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			config := validConfig()
			test.mutate(&config)
			app, err := New(config)
			if app != nil || err == nil || err.Error() != test.want {
				t.Fatalf("New = %v, %v; want no application and %q", app, err, test.want)
			}
		})
	}
}

type ownerSpaceDirectory struct{}

func (ownerSpaceDirectory) ListActiveOrdinarySpacesForRoles(facade.ContextWithUser, coretypes.ExtID, []string) ([]contract4spaceus.ManagedSpace, error) {
	return []contract4spaceus.ManagedSpace{{SpaceID: "space1", Title: "Club", SpaceType: "club"}}, nil
}

func TestNewComposesOptionalOwnerSpaceDirectory(t *testing.T) {
	t.Parallel()
	principal := api4competios.Principal{Subject: "organiser"}
	config := validConfig()
	app, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.API.EventOwnerSpaces(t.Context(), principal); !errors.Is(err, api4competios.ErrInvalid) {
		t.Fatalf("owner spaces without a directory = %v, want ErrInvalid", err)
	}
	config.EventOwnerSpaces = ownerSpaceDirectory{}
	if app, err = New(config); err != nil {
		t.Fatal(err)
	}
	got, err := app.API.EventOwnerSpaces(t.Context(), principal)
	if want := (api4competios.EventOwnerSpaceDTO{SpaceID: "space1", Title: "Club", SpaceType: "club"}); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("owner spaces = %+v, %v; want %+v", got, err, want)
	}
}

func TestSystemRandomFillsWithFreshBytes(t *testing.T) {
	t.Parallel()
	first, second := make([]byte, 32), make([]byte, 32)
	if err := errors.Join(systemRandom(first), systemRandom(second)); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, make([]byte, 32)) || bytes.Equal(first, second) {
		t.Fatalf("random output is not fresh: %x, %x", first, second)
	}
}

type organiserAuthority struct {
	api4competiosapp.OrganiserOperationAuthority
	err error
}

func (a organiserAuthority) AuthorizeOrganiserOperation(context.Context, series.SpaceID, string) error {
	return a.err
}

func TestEventOrganiserAuthorizerHidesEveryRefusal(t *testing.T) {
	t.Parallel()
	caller := contract4competios.CallerContext{Principal: contract4competios.PrincipalRef{Kind: contract4competios.PrincipalAuthenticated, ActorID: "organiser"}}
	anonymous := caller
	anonymous.Principal.ActorID = ""
	for name, test := range map[string]struct {
		authority api4competiosapp.OrganiserOperationAuthority
		caller    contract4competios.CallerContext
		space     competios.SpaceID
		want      error
	}{
		"permitted":    {organiserAuthority{}, caller, "space", nil},
		"refused":      {organiserAuthority{err: errors.New("not an organiser")}, caller, "space", contract4competios.ErrNotFound},
		"unconfigured": {nil, caller, "space", contract4competios.ErrNotFound},
		"anonymous":    {organiserAuthority{}, anonymous, "space", contract4competios.ErrNotFound},
		"no space":     {organiserAuthority{}, caller, "", contract4competios.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := productionEventOrganiserAuthorizer{authority: test.authority}.AuthorizeEventOrganiser(t.Context(), test.caller, test.space)
			if err != test.want {
				t.Fatalf("err = %v, want %v", err, test.want)
			}
		})
	}
}
