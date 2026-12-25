package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestChatPreservesSoundboardTagForBridge(t *testing.T) {
	fake := &fakeLLM{respond: func(fakeRequest, int) []string {
		return contentChunks("[SFX:vine-boom]")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-sfx-tag",
		Content:         "plot twist",
		UserID:          "111",
		UserName:        "Kevin",
		IsOwner:         true,
		IsDirectMention: true,
	})
	if result.Silent {
		t.Error("SFX tag should not be treated as [SILENT]")
	}
	if result.Content != "[SFX:vine-boom]" {
		t.Errorf("agentd should preserve SFX tag for bridge, got %q", result.Content)
	}
}

func TestChatInjectsAvailableSFXOnlyInVoiceMode(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("siap")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-sfx-available",
		Content:         "eh bonk",
		UserID:          "111",
		UserName:        "Kevin",
		IsOwner:         true,
		IsDirectMention: true,
		AvailableSFX:    []string{"vine-boom", "bruh", "bonk", "slap", "rizz", "among-us", "fah", "hidup-jokowi"},
		DiscordContext: &ipc.DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	})
	expected := "[Soundboard Lokal Tersedia: vine-boom, bruh, bonk, slap, rizz, among-us, fah, hidup-jokowi — gunakan maksimal satu tag [SFX:<nama>] di awal respons hanya saat momen tongkrongan benar-benar pas.]"
	if !strings.Contains(systemPrompt, expected) {
		t.Errorf("available SFX prompt missing:\n%s", systemPrompt)
	}

	systemPrompt = ""
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-sfx-text-channel",
		Content:         "halo",
		UserID:          "111",
		UserName:        "Kevin",
		IsOwner:         true,
		IsDirectMention: true,
		AvailableSFX:    []string{"vine-boom", "bonk"},
	})
	if strings.Contains(systemPrompt, "Soundboard Lokal Tersedia") {
		t.Errorf("text chat should not inject available SFX prompt:\n%s", systemPrompt)
	}
}
