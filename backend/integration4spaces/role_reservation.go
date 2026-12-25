package integration4spaces

import (
	"context"
	"fmt"
	"time"

	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-go-core/facade"
)

// reserveRole reserves one Core Space role capability for actorID, has Core
// validate it, and returns it only if it binds the exact request within the
// requested time window; anything else is refused with the port's own refusal
// error. subject names the authority in reported errors.
func reserveRole(
	ctx context.Context,
	authority contract4spaceus.RoleCapabilityAuthority,
	now time.Time,
	subject, actorID string,
	request contract4spaceus.ReserveRoleCapabilityRequest,
	refusal error,
) (reservation contract4spaceus.Reservation, err error) {
	if reservation, err = authority.ReserveRoleCapability(facade.NewContextWithUserID(ctx, actorID), request); err != nil {
		return contract4spaceus.Reservation{}, fmt.Errorf("reserve %s: %w", subject, err)
	}
	if err = authority.ValidateReservation(ctx, reservation); err != nil {
		return contract4spaceus.Reservation{}, fmt.Errorf("validate %s: %w", subject, err)
	}
	if reservation.SpaceID != request.SpaceID || reservation.ActorID != actorID || reservation.Capability != request.Capability ||
		reservation.Purpose != request.Purpose || reservation.Stage != request.Stage ||
		reservation.ID == "" || reservation.EvidenceID == "" || reservation.CommandDigest == "" ||
		reservation.IssuedAt.IsZero() || reservation.ExpiresAt.IsZero() || !reservation.ExpiresAt.After(reservation.IssuedAt) ||
		reservation.ExpiresAt.Sub(reservation.IssuedAt) > request.TTL ||
		now.Before(reservation.IssuedAt) || !now.Before(reservation.ExpiresAt) {
		return contract4spaceus.Reservation{}, refusal
	}
	return reservation, nil
}
