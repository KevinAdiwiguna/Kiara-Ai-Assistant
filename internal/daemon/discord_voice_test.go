package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestChatDiscordVoiceJoinBroadcastsCommand(t *testing.T) {
	var toolNames []string
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		toolNames = nil
		for _, tool := range request.Tools {
			toolNames = append(toolNames, tool.Function.Name)
		}
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_voice", "discord_voice", `{"action":"join"}`)
		}
		return contentChunks("Sudah masuk voice.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	var events []ipc.DiscordVoiceCommand
	h.service.SetBroadcast(func(typ string, payload any) {
		if typ != ipc.TypeDiscordVoice {
			return
		}
		command, ok := payload.(ipc.DiscordVoiceCommand)
		if !ok {
			return
		}
		events = append(events, command)
	})

	result, chatEvents := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-dm",
		Content:   "ayo call",
		DiscordContext: &ipc.DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	})

	if !strings.Contains(result.Content, "Sudah masuk") {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if countType(chatEvents, ipc.TypeChatTool) != 1 {
		t.Errorf("expected one tool event, got %d", countType(chatEvents, ipc.TypeChatTool))
	}
	if !containsString(toolNames, "discord_voice") {
		t.Errorf("discord_voice definition missing: %v", toolNames)
	}
	if !strings.Contains(systemPrompt, "Discord Voice Channel") {
		t.Errorf("system prompt should describe voice presence: %s", systemPrompt)
	}
	if len(events) != 1 {
		t.Fatalf("expected one voice event, got %d", len(events))
	}
	expected := ipc.DiscordVoiceCommand{
		Action:         "join",
		GuildID:        "guild-1",
		TextChannelID:  "text-1",
		VoiceChannelID: "voice-1",
	}
	if events[0] != expected {
		t.Errorf("unexpected voice command: %+v", events[0])
	}
}

func TestChatDiscordVoiceJoinWithoutChannel(t *testing.T) {
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_voice", "discord_voice", `{"action":"join"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Silakan masuk voice dulu.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	broadcasts := 0
	h.service.SetBroadcast(func(typ string, _ any) {
		if typ == ipc.TypeDiscordVoice {
			broadcasts++
		}
	})

	result, chatEvents := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-dm",
		Content:   "masuk room deh",
		DiscordContext: &ipc.DiscordContext{
			GuildID:   "guild-1",
			ChannelID: "text-1",
		},
	})

	if !strings.Contains(result.Content, "Silakan masuk") {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if countType(chatEvents, ipc.TypeChatTool) != 1 {
		t.Errorf("expected one tool event, got %d", countType(chatEvents, ipc.TypeChatTool))
	}
	if broadcasts != 0 {
		t.Errorf("voice command should not broadcast without a voice channel, got %d", broadcasts)
	}
	if !strings.Contains(toolOutput, "belum masuk") {
		t.Errorf("tool should report missing voice channel, got %q", toolOutput)
	}
}

func TestChatCliSessionHidesDiscordVoiceTool(t *testing.T) {
	var toolNames []string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		toolNames = nil
		for _, tool := range request.Tools {
			toolNames = append(toolNames, tool.Function.Name)
		}
		return contentChunks("halo")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	h.chat(t, sessionID, "halo")

	if containsString(toolNames, "discord_voice") {
		t.Errorf("discord_voice should only be exposed to discord sessions: %v", toolNames)
	}
	if !containsString(toolNames, "fs_manage") {
		t.Errorf("base tools missing: %v", toolNames)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
