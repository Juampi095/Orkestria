package execution

import (
	"fmt"
	"testing"
	"time"
)

// transitionTable recorre todos los pares (desde, hacia) y compara con el
// conjunto permitido, así una transición agregada por error también falla.
func transitionTable[S ~string](t *testing.T, all []S, allowed map[string]bool, can func(from, to S) bool) {
	t.Helper()
	for _, from := range all {
		for _, to := range all {
			key := fmt.Sprintf("%s->%s", from, to)
			if got := can(from, to); got != allowed[key] {
				t.Errorf("%s: got %v, want %v", key, got, allowed[key])
			}
		}
	}
}

func TestExecutionTransitions(t *testing.T) {
	all := []Status{StatusQueued, StatusRunning, StatusCancelRequested, StatusSucceeded, StatusFailed, StatusCancelled}
	allowed := map[string]bool{
		"QUEUED->RUNNING":             true,
		"QUEUED->CANCELLED":           true,
		"RUNNING->SUCCEEDED":          true,
		"RUNNING->FAILED":             true,
		"RUNNING->CANCEL_REQUESTED":   true,
		"CANCEL_REQUESTED->CANCELLED": true,
	}
	transitionTable(t, all, allowed, func(from, to Status) bool { return from.CanTransition(to) })

	terminal := map[Status]bool{StatusSucceeded: true, StatusFailed: true, StatusCancelled: true}
	for _, s := range all {
		if s.Terminal() != terminal[s] {
			t.Errorf("%s.Terminal() = %v", s, s.Terminal())
		}
	}
	if Status("BOGUS").Terminal() {
		t.Error("an unknown status must not be terminal")
	}
}

func TestNodeTransitions(t *testing.T) {
	all := []NodeStatus{NodeQueued, NodeRunning, NodeRetryWait, NodeSucceeded, NodeFailed, NodeCancelled}
	allowed := map[string]bool{
		"QUEUED->RUNNING":       true,
		"QUEUED->CANCELLED":     true,
		"RUNNING->SUCCEEDED":    true,
		"RUNNING->FAILED":       true,
		"RUNNING->RETRY_WAIT":   true,
		"RUNNING->CANCELLED":    true,
		"RETRY_WAIT->RUNNING":   true,
		"RETRY_WAIT->CANCELLED": true,
	}
	transitionTable(t, all, allowed, func(from, to NodeStatus) bool { return from.CanTransition(to) })

	terminal := map[NodeStatus]bool{NodeSucceeded: true, NodeFailed: true, NodeCancelled: true}
	for _, s := range all {
		if s.Terminal() != terminal[s] {
			t.Errorf("%s.Terminal() = %v", s, s.Terminal())
		}
	}
}

func TestJobTransitions(t *testing.T) {
	all := []JobStatus{JobQueued, JobRunning, JobCompleted, JobDead}
	allowed := map[string]bool{
		"QUEUED->RUNNING":    true,
		"QUEUED->COMPLETED":  true,
		"RUNNING->COMPLETED": true,
		"RUNNING->DEAD":      true,
		"RUNNING->QUEUED":    true,
	}
	transitionTable(t, all, allowed, func(from, to JobStatus) bool { return from.CanTransition(to) })

	terminal := map[JobStatus]bool{JobCompleted: true, JobDead: true}
	for _, s := range all {
		if s.Terminal() != terminal[s] {
			t.Errorf("%s.Terminal() = %v", s, s.Terminal())
		}
	}
}

func TestShouldRetry(t *testing.T) {
	retryable := RetryableError("timeout", "upstream timed out")
	permanent := PermanentError("bad_request", "upstream rejected the request")
	tests := []struct {
		name    string
		err     *NodeError
		attempt int
		want    bool
	}{
		{"retryable first attempt", retryable, 1, true},
		{"retryable second attempt", retryable, 2, true},
		{"retryable last attempt", retryable, DefaultMaxAttempts, false},
		{"permanent never", permanent, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShouldRetry(tt.err, tt.attempt, DefaultMaxAttempts); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	if ShouldRetry(retryable, 1, 1) {
		t.Error("max_attempts 1 means no retries")
	}
}

func TestRetryDelay(t *testing.T) {
	tests := []struct {
		attempt  int
		min, max time.Duration
	}{
		{0, 500 * time.Millisecond, time.Second},
		{1, 500 * time.Millisecond, time.Second},
		{2, time.Second, 2 * time.Second},
		{3, 2 * time.Second, 4 * time.Second},
		{5, 8 * time.Second, 16 * time.Second},
		{6, 15 * time.Second, 30 * time.Second},
		{100, 15 * time.Second, 30 * time.Second},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("attempt %d", tt.attempt), func(t *testing.T) {
			if got := RetryDelay(tt.attempt, 0); got != tt.min {
				t.Errorf("no jitter: got %v, want %v", got, tt.min)
			}
			if got := RetryDelay(tt.attempt, 0.999999); got < tt.min || got > tt.max {
				t.Errorf("max jitter: got %v, want within [%v, %v]", got, tt.min, tt.max)
			}
		})
	}
	if got := RetryDelay(1, 7); got != time.Second {
		t.Errorf("jitter above 1 must be clamped: got %v", got)
	}
	if got := RetryDelay(1, -3); got != 500*time.Millisecond {
		t.Errorf("negative jitter must be clamped: got %v", got)
	}
}

func TestNodeErrorMessage(t *testing.T) {
	err := PermanentError("type_mismatch", "trim requires a string, got %s", "number")
	if got, want := err.Error(), "permanent error type_mismatch: trim requires a string, got number"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
