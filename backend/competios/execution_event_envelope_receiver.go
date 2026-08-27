package competios

import (
	"context"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// ExecutionEventEnvelopeReceiver is the narrow game-facing callback adapter.
// It accepts only opaque transient transport, while ExecutionEventIngress
// remains the sole token verifier and competition mutator.
type ExecutionEventEnvelopeReceiver struct {
	ingress *ExecutionEventIngress
}

var _ contract4competios.ExecutionEventEnvelopeSink = (*ExecutionEventEnvelopeReceiver)(nil)

func NewExecutionEventEnvelopeReceiver(ingress *ExecutionEventIngress) (*ExecutionEventEnvelopeReceiver, error) {
	if ingress == nil {
		return nil, ErrPortNotConfigured
	}
	return &ExecutionEventEnvelopeReceiver{ingress: ingress}, nil
}

func (r *ExecutionEventEnvelopeReceiver) SubmitExecutionEventEnvelope(ctx context.Context, envelope contract4competios.ExecutionEventEnvelope) (contract4competios.EventAcknowledgement, error) {
	if r == nil || r.ingress == nil || !executionEventBodyWithinLimit(envelope.RawBody) || contract4competios.ValidateExecutionEventEnvelope(envelope) != nil {
		return contract4competios.EventAcknowledgement{}, contract4competios.ErrInvalidGrant
	}
	envelope = contract4competios.CloneExecutionEventEnvelope(envelope)
	return r.ingress.SubmitJSON(ctx, envelope.AccessToken, envelope.Method, envelope.Resource, envelope.ContentType, envelope.RawBody)
}
