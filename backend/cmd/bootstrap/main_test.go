package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

func TestRunRejectsBadArgumentsBeforeAskingForThePassword(t *testing.T) {
	tests := map[string][]string{
		"no arguments":      nil,
		"missing workspace": {"-email", "ana@example.com"},
		"missing email":     {"-workspace", "Acme"},
		"unknown flag":      {"-email", "ana@example.com", "-workspace", "Acme", "-password", "x"},
		"extra argument":    {"-email", "ana@example.com", "-workspace", "Acme", "extra"},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			asked := false
			readPassword := func() (string, error) { asked = true; return "", nil }
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			if err := run(context.Background(), logger, args, io.Discard, readPassword); err == nil {
				t.Error("want error")
			}
			if asked {
				t.Error("password was requested despite invalid arguments")
			}
		})
	}
}

func TestReadPasswordLine(t *testing.T) {
	tooLong := strings.Repeat("ñ", identity.MaxPasswordLength+1)
	tests := []struct {
		name, input, want string
	}{
		{"LF", "secret password\nignored\n", "secret password"},
		{"CRLF", "secret password\r\n", "secret password"},
		{"no newline", "secret password", "secret password"},
		{"keeps surrounding spaces", "  spaced out  \n", "  spaced out  "},
		{"empty", "", ""},
		// Se lee lo suficiente para que la validación lo rechace por largo.
		{"too long stays too long", tooLong + "\n", tooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readPasswordLine(strings.NewReader(tt.input))
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}

	t.Run("input is bounded", func(t *testing.T) {
		got, err := readPasswordLine(strings.NewReader(strings.Repeat("a", 10*maxPasswordInput)))
		if err != nil || len(got) != maxPasswordInput {
			t.Errorf("read %d bytes, %v; want %d", len(got), err, maxPasswordInput)
		}
		if identity.ValidatePassword(got) == nil {
			t.Error("bounded input should still fail validation")
		}
	})
}
