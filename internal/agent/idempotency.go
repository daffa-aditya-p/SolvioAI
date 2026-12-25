package agent

import (
	"sync"

	"solvio-agent/internal/schemas"
)

type idempotencyEntry struct {
	mu     sync.RWMutex
	status schemas.AgentRunStatus
}

// IdempotencyRegistry guarantees at-most-once execution per runId for the
// lifetime of the process (AI-AGENT-TECH-SPEC.md §3.3.1 #1).
type IdempotencyRegistry struct {
	entries sync.Map
}

// NewIdempotencyRegistry creates an empty dispatch idempotency registry.
func NewIdempotencyRegistry() *IdempotencyRegistry {
	return &IdempotencyRegistry{}
}

// TryClaim atomically claims runID before spawning an execution goroutine.
// Returns claimed=true for the first caller and claimed=false for duplicates.
func (r *IdempotencyRegistry) TryClaim(runID string) (claimed bool) {
	entry := &idempotencyEntry{status: schemas.AgentRunStatusRunning}
	_, loaded := r.entries.LoadOrStore(runID, entry)
	return !loaded
}

// SetStatus records the latest known status for runID (used by opt-in sync mode
// duplicate responses).
func (r *IdempotencyRegistry) SetStatus(runID string, status schemas.AgentRunStatus) {
	v, ok := r.entries.Load(runID)
	if !ok {
		return
	}
	entry := v.(*idempotencyEntry)
	entry.mu.Lock()
	entry.status = status
	entry.mu.Unlock()
}

// GetStatus returns the latest recorded status for runID if present.
func (r *IdempotencyRegistry) GetStatus(runID string) (schemas.AgentRunStatus, bool) {
	v, ok := r.entries.Load(runID)
	if !ok {
		return "", false
	}
	entry := v.(*idempotencyEntry)
	entry.mu.RLock()
	status := entry.status
	entry.mu.RUnlock()
	return status, true
}
