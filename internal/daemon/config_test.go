package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestConfigGetRevealReturnsRawValues(t *testing.T) {
	h := newHarness(t, "", "")
	ctx := context.Background()

	secret := "sk-rahasia-123456789"
	if _, err := h.service.cfg.Set(ctx, config.KeyLLMAPIKey, secret); err != nil {
		t.Fatalf("set api key: %v", err)
	}

	revealed, err := h.client.Call(ctx, ipc.TypeConfigGet, ipc.ConfigGetRequest{
		Keys:   []string{config.KeyLLMAPIKey},
		Reveal: true,
	}, nil)
	if err != nil {
		t.Fatalf("revealed get: %v", err)
	}
	var raw ipc.ConfigList
	if err := revealed.Decode(&raw); err != nil {
		t.Fatalf("decode revealed: %v", err)
	}
	if len(raw.Entries) != 1 {
		t.Fatalf("expected one entry, got %d", len(raw.Entries))
	}
	if raw.Entries[0].Value != secret {
		t.Errorf("reveal should return the raw value, got %q", raw.Entries[0].Value)
	}

	maskedMessage, err := h.client.Call(ctx, ipc.TypeConfigGet, ipc.ConfigGetRequest{
		Keys: []string{config.KeyLLMAPIKey},
	}, nil)
	if err != nil {
		t.Fatalf("masked get: %v", err)
	}
	var masked ipc.ConfigList
	if err := maskedMessage.Decode(&masked); err != nil {
		t.Fatalf("decode masked: %v", err)
	}
	if masked.Entries[0].Value == secret {
		t.Error("default config_get must mask sensitive values")
	}
	if !strings.Contains(masked.Entries[0].Value, "…") {
		t.Errorf("masked value should contain an ellipsis: %q", masked.Entries[0].Value)
	}
}
