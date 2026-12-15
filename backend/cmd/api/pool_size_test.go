package main

import "testing"

func TestPoolSize(t *testing.T) {
	tests := []struct{ workers, want int }{
		{0, 0},                     // sin workers, el default de pgx
		{2, 2 + 1 + httpPoolConns}, // workers + reaper + HTTP
		{8, 8 + 1 + httpPoolConns},
	}
	for _, tt := range tests {
		if got := poolSize(tt.workers); got != tt.want {
			t.Errorf("poolSize(%d) = %d, want %d", tt.workers, got, tt.want)
		}
	}
}
