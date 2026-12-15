package execution

import (
	"fmt"
	"testing"
	"time"
)

// assertTerminal compara Terminal() de cada estado con el conjunto esperado.
// Las transiciones las hace cumplir el repositorio en SQL; acá solo se prueba
// qué estados son finales, que es lo que consume la aplicación.
func assertTerminal[S ~string](t *testing.T, all []S, terminal map[S]bool, isTerminal func(S) bool) {
	t.Helper()
	for _, s := range all {
		if got := isTerminal(s); got != terminal[s] {
			t.Errorf("%s.Terminal() = %v, want %v", s, got, terminal[s])
		}
	}
}

func TestTerminalStatuses(t *testing.T) {
	assertTerminal(t,
		[]Status{StatusQueued, StatusRunning, StatusCancelRequested, StatusSucceeded, StatusFailed, StatusCancelled, "BOGUS"},
		map[Status]bool{StatusSucceeded: true, StatusFailed: true, StatusCancelled: true},
		Status.Terminal)
	assertTerminal(t,
		[]NodeStatus{NodeQueued, NodeRunning, NodeRetryWait, NodeSucceeded, NodeFailed, NodeCancelled, "BOGUS"},
		map[NodeStatus]bool{NodeSucceeded: true, NodeFailed: true, NodeCancelled: true},
		NodeStatus.Terminal)
	assertTerminal(t,
		[]JobStatus{JobQueued, JobRunning, JobCompleted, JobDead, "BOGUS"},
		map[JobStatus]bool{JobCompleted: true, JobDead: true},
		JobStatus.Terminal)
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
