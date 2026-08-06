package seriesinteraction

import (
	"context"
	"sync"
	"time"
)

// MemoryRepository is a strict conformance fixture, not a production store.
// It copies values at every boundary and keys interactions only by their hash.
type MemoryRepository struct {
	mu           sync.Mutex
	interactions map[string]StoredInteraction
	commands     map[string]StoredCommand
	// operationCommands maps an opaque operation+principal key to exactly one
	// command hash. It is the cross-handle/action mutual-exclusion ledger.
	operationCommands map[string]string
	Now               func() time.Time
}

func (r *MemoryRepository) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *MemoryRepository) Create(_ context.Context, value StoredInteraction) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !ValidateStoredInteraction(value, r.now(), 7*24*time.Hour) {
		return ErrInvalidInteraction
	}
	if r.interactions == nil {
		r.interactions = make(map[string]StoredInteraction)
		r.commands = make(map[string]StoredCommand)
		r.operationCommands = make(map[string]string)
	}
	if _, exists := r.interactions[value.Hash]; exists {
		return ErrInvalidInteraction
	}
	r.interactions[value.Hash] = cloneInteraction(value)
	return nil
}

func (r *MemoryRepository) Get(_ context.Context, hash string) (StoredInteraction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.interactions[hash]
	if !exists {
		return StoredInteraction{}, ErrInteractionNotFound
	}
	return cloneInteraction(value), nil
}

func (r *MemoryRepository) Update(_ context.Context, hash string, update func(*StoredInteraction) error) (StoredInteraction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.interactions[hash]
	if !exists {
		return StoredInteraction{}, ErrInteractionNotFound
	}
	value = cloneInteraction(value)
	before := cloneInteraction(value)
	if err := update(&value); err != nil {
		return StoredInteraction{}, err
	}
	if !ValidateStoredInteraction(value, r.now(), 7*24*time.Hour) || !ValidateInteractionUpdate(before, value) {
		return StoredInteraction{}, ErrInvalidInteraction
	}
	r.interactions[hash] = cloneInteraction(value)
	return cloneInteraction(value), nil
}

func (r *MemoryRepository) GetCommand(_ context.Context, hash string) (StoredCommand, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.commands[hash]
	if !exists {
		return StoredCommand{}, ErrInteractionNotFound
	}
	return cloneCommand(value), nil
}
func (r *MemoryRepository) ReserveAndLinkCommand(_ context.Context, interactionHash string, value StoredCommand) (StoredCommand, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.commands == nil {
		r.commands = make(map[string]StoredCommand)
	}
	if r.operationCommands == nil {
		r.operationCommands = make(map[string]string)
	}
	interaction, exists := r.interactions[interactionHash]
	if !exists || !ValidateStoredCommand(value) || value.OperationKey != OperationKey(interaction) || !interaction.ExpiresAt.After(r.now()) || !interaction.RevokedAt.IsZero() {
		return StoredCommand{}, false, ErrInteractionNotFound
	}
	if interaction.LastCommandID != "" {
		prior, exists := r.commands[hashString(interaction.LastCommandID)]
		if !exists {
			return StoredCommand{}, false, ErrInvalidInteraction
		}
		return cloneCommand(prior), false, nil
	}
	if priorHash, exists := r.operationCommands[value.OperationKey]; exists {
		prior, exists := r.commands[priorHash]
		if !exists || prior.OperationKey != value.OperationKey {
			return StoredCommand{}, false, ErrInvalidInteraction
		}
		interaction.LastCommandID = prior.CommandID
		r.interactions[interactionHash] = cloneInteraction(interaction)
		return cloneCommand(prior), false, nil
	}
	if prior, exists := r.commands[value.Hash]; exists {
		if !SameCommandReservation(prior, value) {
			return StoredCommand{}, false, ErrInvalidInteraction
		}
		interaction.LastCommandID = value.CommandID
		r.interactions[interactionHash] = cloneInteraction(interaction)
		r.operationCommands[value.OperationKey] = prior.Hash
		return cloneCommand(prior), false, nil
	}
	if value.State != CommandInFlight {
		return StoredCommand{}, false, ErrInvalidInteraction
	}
	interaction.LastCommandID = value.CommandID
	r.interactions[interactionHash] = cloneInteraction(interaction)
	r.commands[value.Hash] = cloneCommand(value)
	r.operationCommands[value.OperationKey] = value.Hash
	return cloneCommand(value), true, nil
}
func (r *MemoryRepository) UpdateCommand(_ context.Context, hash string, update func(*StoredCommand) error) (StoredCommand, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.commands[hash]
	if !exists {
		return StoredCommand{}, ErrInteractionNotFound
	}
	value = cloneCommand(value)
	before := cloneCommand(value)
	if err := update(&value); err != nil {
		return StoredCommand{}, err
	}
	if !ValidateCommandUpdate(before, value) {
		return StoredCommand{}, ErrInvalidInteraction
	}
	r.commands[hash] = cloneCommand(value)
	return cloneCommand(value), nil
}

func cloneCommand(value StoredCommand) StoredCommand {
	value.Outcome = cloneOutcome(value.Outcome)
	return value
}
