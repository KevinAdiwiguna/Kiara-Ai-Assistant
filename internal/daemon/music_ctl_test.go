package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestChatMusicCtlDispatchesToBridgeAndReturnsStatus(t *testing.T) {
	var toolOutput string
	var broadcasted ipc.DiscordMusicCommand
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_music", "music_ctl", `{"action":"play","query":"lagu uji"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Siap, lagu uji diputar.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	h.service.SetBroadcast(func(typ string, payload any) {
		if typ != ipc.TypeDiscordMusic {
			return
		}
		command, ok := payload.(ipc.DiscordMusicCommand)
		if !ok {
			t.Errorf("unexpected music payload type: %T", payload)
			return
		}
		broadcasted = command
		h.service.resolveMusicResult(ipc.DiscordMusicResult{
			RequestID: command.RequestID,
			OK:        true,
			Message:   "Memutar: Lagu Uji",
			Playing:   "Lagu Uji",
			Volume:    65,
		})
	})

	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-music-room",
		Content:         "putar lagu uji",
		UserID:          "222",
		UserName:        "Budi",
		IsOwner:         false,
		IsDirectMention: true,
		DiscordContext: &ipc.DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	})
	if !strings.Contains(result.Content, "diputar") {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if !strings.Contains(toolOutput, "Memutar: Lagu Uji") {
		t.Errorf("bridge status not returned to LLM: %q", toolOutput)
	}
	if broadcasted.Action != "play" || broadcasted.Query != "lagu uji" || broadcasted.VoiceChannelID != "voice-1" || broadcasted.GuildID != "guild-1" {
		t.Errorf("unexpected broadcast: %+v", broadcasted)
	}
	if broadcasted.RequestID == "" {
		t.Error("music broadcast missing request_id")
	}
}
