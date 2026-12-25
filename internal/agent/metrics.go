package agent

import (
	"sync/atomic"
	"time"

	"solvio-agent/internal/schemas"
)

// MetricsSnapshot is a public, PII-free, secret-free aggregate snapshot exposed
// via GET /api/meta for the read-only ops status console.
type MetricsSnapshot struct {
	StartedAt              string `json:"startedAt"`
	UptimeSeconds          int64  `json:"uptimeSeconds"`
	AcceptedAsyncTotal     int64  `json:"acceptedAsyncTotal"`
	AcceptedSyncTotal      int64  `json:"acceptedSyncTotal"`
	DuplicateSkippedTotal  int64  `json:"duplicateSkippedTotal"`
	ActiveRuns             int64  `json:"activeRuns"`
	CompletedTotal         int64  `json:"completedTotal"`
	NeedsInputTotal        int64  `json:"needsInputTotal"`
	NeedsManualReviewTotal int64  `json:"needsManualReviewTotal"`
	FailedTotal            int64  `json:"failedTotal"`
	ToolCallsTotal         int64  `json:"toolCallsTotal"`
	ToolFailuresTotal      int64  `json:"toolFailuresTotal"`
	ReplanningTotal        int64  `json:"replanningTotal"`
	LastRunFinishedAt      string `json:"lastRunFinishedAt,omitempty"`
}

// Metrics tracks process-local aggregate operational counters with atomics.
type Metrics struct {
	startedAt              time.Time
	acceptedAsyncTotal     atomic.Int64
	acceptedSyncTotal      atomic.Int64
	duplicateSkippedTotal  atomic.Int64
	activeRuns             atomic.Int64
	completedTotal         atomic.Int64
	needsInputTotal        atomic.Int64
	needsManualReviewTotal atomic.Int64
	failedTotal            atomic.Int64
	toolCallsTotal         atomic.Int64
	toolFailuresTotal      atomic.Int64
	replanningTotal        atomic.Int64
	lastRunFinishedUnix    atomic.Int64
}

// NewMetrics initializes Metrics stamped at process startup.
func NewMetrics() *Metrics {
	return &Metrics{startedAt: time.Now().UTC()}
}

func (m *Metrics) IncAcceptedAsync()    { m.acceptedAsyncTotal.Add(1) }
func (m *Metrics) IncAcceptedSync()     { m.acceptedSyncTotal.Add(1) }
func (m *Metrics) IncDuplicateSkipped() { m.duplicateSkippedTotal.Add(1) }
func (m *Metrics) IncActiveRun()        { m.activeRuns.Add(1) }
func (m *Metrics) DecActiveRun()        { m.activeRuns.Add(-1) }
func (m *Metrics) IncReplanning()       { m.replanningTotal.Add(1) }

func (m *Metrics) RecordToolCall(_ string, succeeded bool) {
	m.toolCallsTotal.Add(1)
	if !succeeded {
		m.toolFailuresTotal.Add(1)
	}
}

func (m *Metrics) RecordOutcome(status schemas.AgentRunStatus) {
	m.lastRunFinishedUnix.Store(time.Now().UTC().UnixNano())
	switch status {
	case schemas.AgentRunStatusCompleted:
		m.completedTotal.Add(1)
	case schemas.AgentRunStatusNeedsInput:
		m.needsInputTotal.Add(1)
	case schemas.AgentRunStatusNeedsManualReview:
		m.needsManualReviewTotal.Add(1)
	case schemas.AgentRunStatusFailed:
		m.failedTotal.Add(1)
	}
}

// Snapshot returns a point-in-time aggregate snapshot safe for unauthenticated read.
func (m *Metrics) Snapshot() MetricsSnapshot {
	snap := MetricsSnapshot{
		StartedAt:              m.startedAt.Format(time.RFC3339),
		UptimeSeconds:          max(int64(time.Since(m.startedAt).Seconds()), 0),
		AcceptedAsyncTotal:     m.acceptedAsyncTotal.Load(),
		AcceptedSyncTotal:      m.acceptedSyncTotal.Load(),
		DuplicateSkippedTotal:  m.duplicateSkippedTotal.Load(),
		ActiveRuns:             m.activeRuns.Load(),
		CompletedTotal:         m.completedTotal.Load(),
		NeedsInputTotal:        m.needsInputTotal.Load(),
		NeedsManualReviewTotal: m.needsManualReviewTotal.Load(),
		FailedTotal:            m.failedTotal.Load(),
		ToolCallsTotal:         m.toolCallsTotal.Load(),
		ToolFailuresTotal:      m.toolFailuresTotal.Load(),
		ReplanningTotal:        m.replanningTotal.Load(),
	}
	if ns := m.lastRunFinishedUnix.Load(); ns > 0 {
		snap.LastRunFinishedAt = time.Unix(0, ns).UTC().Format(time.RFC3339)
	}
	return snap
}
