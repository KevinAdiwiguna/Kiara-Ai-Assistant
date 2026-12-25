package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestResolveChatModelPrefersVoiceModelOnlyForVoiceOrigin(t *testing.T) {
	cases := []struct {
		name    string
		primary string
		voice   string
		origin  string
		want    string
	}{
		{name: "voice uses voice model", primary: "main-model", voice: "hy4-flash", origin: "voice", want: "hy4-flash"},
		{name: "voice origin case and spaces", primary: "main-model", voice: "hy4-flash", origin: " VOICE ", want: "hy4-flash"},
		{name: "voice fallback when empty", primary: "main-model", voice: "", origin: "voice", want: "main-model"},
		{name: "voice fallback when whitespace", primary: "main-model", voice: "   ", origin: "voice", want: "main-model"},
		{name: "text keeps primary model", primary: "main-model", voice: "hy4-flash", origin: "text", want: "main-model"},
		{name: "cli empty origin keeps primary model", primary: "main-model", voice: "hy4-flash", origin: "", want: "main-model"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := resolveChatModel(testCase.primary, testCase.voice, testCase.origin); got != testCase.want {
				t.Fatalf("resolveChatModel(%q, %q, %q) = %q, want %q", testCase.primary, testCase.voice, testCase.origin, got, testCase.want)
			}
		})
	}
}

func TestVoicePromptIsSlimAndKeepsOwnerContextAndGuestIsolation(t *testing.T) {
	writeProfileFixture(t)
	var mu sync.Mutex
	prompts := make(map[string]string)
	models := make(map[string]string)
	reasoning := make(map[string]string)
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		lastUser := ""
		for _, message := range request.Messages {
			if message.Role == "user" {
				lastUser = message.Content
			}
		}
		key := ""
		switch {
		case strings.Contains(lastUser, "voice owner"):
			key = "voice_owner"
		case strings.Contains(lastUser, "text owner"):
			key = "text_owner"
		case strings.Contains(lastUser, "voice guest"):
			key = "voice_guest"
		}
		mu.Lock()
		if key != "" && len(request.Messages) > 0 {
			prompts[key] = request.Messages[0].Content
			models[key] = request.Model
			reasoning[key] = request.ReasoningEffort
		}
		mu.Unlock()
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	ctx := context.Background()
	if _, err := h.service.cfg.Set(ctx, config.KeyLLMModel, "deepseek-v4.1-flash"); err != nil {
		t.Fatalf("set main model: %v", err)
	}
	if _, err := h.service.cfg.Set(ctx, config.KeyVoiceLLMModel, "hy4-flash"); err != nil {
		t.Fatalf("set voice model: %v", err)
	}
	if _, err := h.service.mem.AddMemory(ctx, "FAKTA_MEMORI_OWNER_UNIK", "identity"); err != nil {
		t.Fatalf("add memory: %v", err)
	}
	other, err := h.service.mem.CreateSession(ctx, "sesi lain", "/tmp/lain", "cli")
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	if err := h.service.mem.UpsertSessionSummary(ctx, other.ID, "cli", "RAHASIA_RINGKASAN_SESI_LAIN", 10); err != nil {
		t.Fatalf("upsert summary: %v", err)
	}

	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-voice-speed-test",
		Content:         "voice owner",
		UserID:          "111",
		UserName:        "Kevin",
		IsOwner:         true,
		Origin:          "voice",
		ReasoningEffort: "none",
	})
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-text-speed-test",
		Content:   "text owner",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
		Origin:    "text",
	})
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "voice-guest:111:222",
		Content:   "voice guest",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
		Origin:    "voice",
	})

	mu.Lock()
	voicePrompt := prompts["voice_owner"]
	textPrompt := prompts["text_owner"]
	guestPrompt := prompts["voice_guest"]
	voiceModel := models["voice_owner"]
	textModel := models["text_owner"]
	guestModel := models["voice_guest"]
	voiceReasoning := reasoning["voice_owner"]
	mu.Unlock()

	if voiceModel != "hy4-flash" {
		t.Errorf("voice model = %q, want hy4-flash", voiceModel)
	}
	if textModel != "deepseek-v4.1-flash" {
		t.Errorf("text model = %q, want deepseek-v4.1-flash", textModel)
	}
	if guestModel != "hy4-flash" {
		t.Errorf("guest voice model = %q, want hy4-flash", guestModel)
	}
	if voiceReasoning != "none" {
		t.Errorf("voice reasoning_effort = %q, want none", voiceReasoning)
	}

	if !strings.Contains(voicePrompt, "Ringkasan kemampuan mode voice") {
		t.Errorf("voice prompt missing concise voice skills summary")
	}
	for _, required := range []string{"RAHASIA_OWNER_123", "FAKTA_MEMORI_OWNER_UNIK", "[Konteks Sesi Lain Terbaru]", "RAHASIA_RINGKASAN_SESI_LAIN"} {
		if !strings.Contains(voicePrompt, required) {
			t.Errorf("voice owner prompt missing %q", required)
		}
	}
	for _, forbidden := range []string{"# Daftar Kemampuan Kiara (Skills)", "Skill Khusus: Caelestia", "hl.dsp"} {
		if strings.Contains(voicePrompt, forbidden) {
			t.Errorf("voice prompt should not contain full skills content %q", forbidden)
		}
	}
	for _, required := range []string{"# Daftar Kemampuan Kiara (Skills)", "Skill Khusus: Caelestia", "hl.dsp"} {
		if !strings.Contains(textPrompt, required) {
			t.Errorf("text prompt should keep full skills content %q", required)
		}
	}
	if strings.Contains(textPrompt, "Ringkasan kemampuan mode voice") {
		t.Errorf("text prompt should not use voice skills summary")
	}
	if len(voicePrompt) >= len(textPrompt)-10000 {
		t.Errorf("voice prompt should be much shorter than full text prompt: voice=%d text=%d", len(voicePrompt), len(textPrompt))
	}
	for _, forbidden := range []string{"Ringkasan kemampuan mode voice", "# Daftar Kemampuan Kiara (Skills)", "Skill Khusus: Caelestia", "RAHASIA_OWNER_123", "FAKTA_MEMORI_OWNER_UNIK", "RAHASIA_RINGKASAN_SESI_LAIN"} {
		if strings.Contains(guestPrompt, forbidden) {
			t.Errorf("guest voice prompt leaked forbidden content %q", forbidden)
		}
	}
	if !strings.Contains(guestPrompt, "tidak tersedia untuk Guest") {
		t.Errorf("guest voice prompt should retain guest isolation")
	}
}
