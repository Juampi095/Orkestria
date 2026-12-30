package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
)

func TestNewAIProvider(t *testing.T) {
	const key = "test-key-not-real"
	tests := []struct {
		provider string
		want     appexec.AIModel
		wantWarn bool
	}{
		{config.AIProviderMock, appexec.AIModel{Provider: "mock", Model: "simulated"}, false},
		{config.AIProviderGemini, appexec.AIModel{Provider: "gemini", Model: "some-model"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			var logs bytes.Buffer
			cfg := config.Config{AIProvider: tt.provider, GeminiAPIKey: key, GeminiModel: "some-model"}
			provider := newAIProvider(cfg, slog.New(slog.NewJSONHandler(&logs, nil)))
			if got := provider.Info(); got != tt.want {
				t.Errorf("Info = %+v, want %+v", got, tt.want)
			}
			if warned := strings.Contains(logs.String(), `"level":"WARN"`); warned != tt.wantWarn {
				t.Errorf("warned = %v, want %v", warned, tt.wantWarn)
			}
			if strings.Contains(logs.String(), key) {
				t.Error("the log contains the API key")
			}
		})
	}
}
