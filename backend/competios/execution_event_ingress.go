package competios

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

const maxExecutionEventBodyBytes = 64 * 1024

func executionEventBodyWithinLimit(rawBody []byte) bool {
	return len(rawBody) > 0 && len(rawBody) <= maxExecutionEventBodyBytes
}

// ExecutionEventIngress is the sole token-verification and mutation entrypoint.
// It verifies the opaque bearer token against the exact raw HTTP body and
// configured route before any aggregate read or mutation. Callers cannot construct a
// VerifiedOperationGrant and reach the domain service directly.
type ExecutionEventIngress struct {
	service  *Service
	verifier contract4competios.OperationGrantVerifier
	route    ExecutionEventRoutePolicy
}

// ExecutionEventRoutePolicy fixes the trusted callback endpoint. Provider and
// adapter identity are event-bound; issuer/audience/subject and transport
// identity are host configuration, never request fields.
type ExecutionEventRoutePolicy struct {
	Issuer      string
	Subject     string
	Audience    string
	TokenType   contract4competios.GrantTokenType
	ContentType string
	Method      string
	Resource    string
}

func NewExecutionEventIngress(service *Service, verifier contract4competios.OperationGrantVerifier, route ExecutionEventRoutePolicy) (*ExecutionEventIngress, error) {
	if service == nil || verifier == nil || route.Issuer == "" || route.Subject == "" || route.Audience == "" || route.TokenType != contract4competios.GrantTokenTypeAccessJWT || route.ContentType == "" || route.Method == "" || route.Resource == "" {
		return nil, ErrPortNotConfigured
	}
	return &ExecutionEventIngress{service: service, verifier: verifier, route: route}, nil
}

// SubmitJSON verifies the opaque token before decoding a bounded raw body. Any malformed body,
// wrong configured route, foreign token, or self-asserted/mismatched claim is
// rejected before the service can inspect or mutate contest state.
func (i *ExecutionEventIngress) SubmitJSON(ctx context.Context, token contract4competios.EncodedAccessToken, method, resource, contentType string, rawBody []byte) (contract4competios.EventAcknowledgement, error) {
	if i == nil || i.service == nil || i.verifier == nil || token == "" || method != i.route.Method || resource != i.route.Resource || contentType != i.route.ContentType || !executionEventBodyWithinLimit(rawBody) {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrInvalidGrant
	}
	grant, err := i.verifier.VerifyOperationGrant(ctx, token)
	if err != nil {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrInvalidGrant
	}
	var event contract4competios.ExecutionEvent
	if err := json.Unmarshal(rawBody, &event); err != nil || contract4competios.ValidateExecutionEvent(event) != nil {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrInvalidGrant
	}
	route := contract4competios.OperationRouteBinding{
		Issuer: i.route.Issuer, Subject: i.route.Subject, Audience: i.route.Audience,
		TokenType: i.route.TokenType, Scope: contract4competios.GrantScopeForPurpose(grant.Claims.Purpose), Purpose: grant.Claims.Purpose,
		ProviderID: event.ProviderID, AdapterID: event.AdapterID,
		TransportContentType: contentType, RawTransportDigest: contract4competios.DigestRawTransportBody(contentType, rawBody),
		Method: method, Resource: resource,
	}
	if err := contract4competios.ValidateEventGrantForEvent(grant, route, event); err != nil {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrInvalidGrant
	}
	outcome, err := i.service.acceptExecutionEvent(ctx, string(event.CommandID), event)
	if errors.Is(err, ErrCommandConflict) {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrCommandConflict
	}
	if err != nil {
		return contract4competios.EventAcknowledgement{}, err
	}
	status := contract4competios.EventAcknowledgementAccepted
	if outcome.Replayed {
		status = contract4competios.EventAcknowledgementReplayed
	}
	return contract4competios.EventAcknowledgement{Status: status}, nil
}
