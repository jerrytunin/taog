package api

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const maxJobHistory = 50

var (
	ErrJobConflict   = errors.New("job already running")
	ErrJobNotFound   = errors.New("job not found")
	ErrJobNotRunning = errors.New("job is not running")
)

const (
	JobStatusRunning   = "running"
	JobStatusCompleted = "completed"
	JobStatusFailed    = "failed"
	JobStatusCancelled = "cancelled"
)

// Job describes a running or recently finished background/engine operation.
type Job struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	SourceID   int64  `json:"source_id"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
	Result     any    `json:"result,omitempty"`
}

type runningJob struct {
	job       Job
	startedAt time.Time
	cancel    context.CancelFunc
}

// JobManager coordinates mutually-exclusive background jobs and tracks recent history.
type JobManager struct {
	mu      sync.Mutex
	seq     atomic.Uint64
	running map[string]*runningJob
	history []Job
	wg      sync.WaitGroup
}

func NewJobManager() *JobManager {
	return &JobManager{running: make(map[string]*runningJob)}
}

func jobConflicts(aKind string, aSource int64, bKind string, bSource int64) bool {
	if aKind != bKind {
		return false
	}
	if aKind == "scan" {
		return aSource == bSource
	}
	return aSource == bSource || aSource == 0 || bSource == 0
}

// Start registers a job if no conflicting job is active. Callers must invoke finish once.
func (m *JobManager) Start(parent context.Context, kind string, sourceID int64) (Job, context.Context, func(result any, msg string, err error) Job, error) {
	m.mu.Lock()
	for _, cur := range m.running {
		if jobConflicts(cur.job.Kind, cur.job.SourceID, kind, sourceID) {
			m.mu.Unlock()
			return Job{}, nil, nil, ErrJobConflict
		}
	}
	now := time.Now().UTC()
	id := strconv.FormatUint(m.seq.Add(1), 10)
	ctx, cancel := context.WithCancel(parent)
	j := Job{
		ID:        id,
		Kind:      kind,
		SourceID:  sourceID,
		Status:    JobStatusRunning,
		StartedAt: now.Format(time.RFC3339),
	}
	m.running[id] = &runningJob{job: j, startedAt: now, cancel: cancel}
	m.wg.Add(1)
	m.mu.Unlock()

	var once sync.Once
	finish := func(result any, msg string, err error) Job {
		var finalized Job
		once.Do(func() {
			defer m.wg.Done()
			cancel()
			finished := time.Now().UTC()
			status := JobStatusCompleted
			errText := ""
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
					status = JobStatusCancelled
				} else {
					status = JobStatusFailed
				}
				errText = err.Error()
			}
			m.mu.Lock()
			rj := m.running[id]
			delete(m.running, id)
			start := now
			if rj != nil {
				start = rj.startedAt
			}
			finalized = Job{
				ID:         id,
				Kind:       kind,
				SourceID:   sourceID,
				Status:     status,
				StartedAt:  start.Format(time.RFC3339),
				FinishedAt: finished.Format(time.RFC3339),
				DurationMS: finished.Sub(start).Milliseconds(),
				Message:    msg,
				Error:      errText,
				Result:     result,
			}
			m.history = append([]Job{finalized}, m.history...)
			if len(m.history) > maxJobHistory {
				m.history = m.history[:maxJobHistory]
			}
			m.mu.Unlock()
		})
		return finalized
	}
	return j, ctx, finish, nil
}

// Cancel requests cancellation of a running job by ID.
func (m *JobManager) Cancel(id string) (Job, error) {
	m.mu.Lock()
	if rj, ok := m.running[id]; ok {
		cancel := rj.cancel
		snapshot := rj.job
		m.mu.Unlock()
		cancel()
		return snapshot, nil
	}
	for _, h := range m.history {
		if h.ID == id {
			m.mu.Unlock()
			return h, ErrJobNotRunning
		}
	}
	m.mu.Unlock()
	return Job{}, ErrJobNotFound
}

// CancelScan requests cancellation of an active scan for sourceID.
func (m *JobManager) CancelScan(sourceID int64) (Job, bool) {
	m.mu.Lock()
	for _, rj := range m.running {
		if rj.job.Kind == "scan" && rj.job.SourceID == sourceID {
			cancel := rj.cancel
			snapshot := rj.job
			m.mu.Unlock()
			cancel()
			return snapshot, true
		}
	}
	m.mu.Unlock()
	return Job{}, false
}

// HasRunningForSource reports whether any running job targets sourceID or runs globally across sources.
func (m *JobManager) HasRunningForSource(sourceID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rj := range m.running {
		if rj.job.SourceID == sourceID || (rj.job.Kind != "scan" && rj.job.SourceID == 0) {
			return true
		}
	}
	return false
}

// List returns active jobs followed by recent completed/failed/cancelled jobs.
func (m *JobManager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.running)+len(m.history))
	for _, rj := range m.running {
		out = append(out, rj.job)
	}
	// Sort running jobs newest ID first without extra imports by insertion order fallback via numeric compare.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			a, _ := strconv.ParseUint(out[i].ID, 10, 64)
			b, _ := strconv.ParseUint(out[j].ID, 10, 64)
			if b > a {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	out = append(out, m.history...)
	return out
}

// Shutdown cancels every running job and waits up to timeout for workers to exit.
func (m *JobManager) Shutdown(timeout time.Duration) error {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.running))
	for _, rj := range m.running {
		cancels = append(cancels, rj.cancel)
	}
	m.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("timed out waiting for %d background jobs", len(cancels))
	}
}
