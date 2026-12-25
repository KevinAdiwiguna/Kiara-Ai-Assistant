package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestChatFormatsOwnerMessageAndKeepsTools(t *testing.T) {
	var toolNames []string
	var userMessage string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		toolNames = nil
		for _, tool := range request.Tools {
			toolNames = append(toolNames, tool.Function.Name)
		}
		for _, message := range request.Messages {
			if message.Role == "user" {
				userMessage = message.Content
			}
		}
		return contentChunks("siap")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-owner-room",
		Content:   "halo Kiara",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
	})
	if result.Content != "siap" {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if userMessage != "[Kevin (Owner)]: halo Kiara" {
		t.Errorf("unexpected formatted owner message: %q", userMessage)
	}
	for _, required := range []string{"fs_manage", "shell_exec", "desktop_ctl", "caelestia_ctl", "vision_look", "lyrics_lookup", "background_status", "memory_save", "discord_voice", "music_ctl", "image_edit", "set_wallpaper"} {
		if !containsString(toolNames, required) {
			t.Errorf("owner tool %q missing: %v", required, toolNames)
		}
	}
}

func TestChatFormatsGuestMessageAndFiltersTools(t *testing.T) {
	var toolNames []string
	var userMessage string
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		toolNames = nil
		for _, tool := range request.Tools {
			toolNames = append(toolNames, tool.Function.Name)
		}
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		for _, message := range request.Messages {
			if message.Role == "user" {
				userMessage = message.Content
			}
		}
		return contentChunks("halo juga")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	if _, err := h.service.mem.AddMemory(context.Background(), "rahasia pribadi Kevin di folder arsip", "identity"); err != nil {
		t.Fatalf("add memory: %v", err)
	}
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-guest-room",
		Content:   "halo Kiara",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
	})
	if result.Content != "halo juga" {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if userMessage != "[Budi (Guest)]: halo Kiara" {
		t.Errorf("unexpected formatted guest message: %q", userMessage)
	}
	for _, blocked := range []string{"fs_manage", "shell_exec", "linux_exec", "desktop_ctl", "desktop_control", "caelestia_ctl", "caelestia_control", "vision_look", "lyrics_lookup", "background_status", "mcp_list_tools", "mcp_call_tool", "image_edit", "set_wallpaper"} {
		if containsString(toolNames, blocked) {
			t.Errorf("guest should not receive tool %q: %v", blocked, toolNames)
		}
	}
	for _, allowed := range []string{"discord_voice", "memory_save", "music_ctl"} {
		if !containsString(toolNames, allowed) {
			t.Errorf("guest should still receive safe tool %q: %v", allowed, toolNames)
		}
	}
	if strings.Contains(systemPrompt, "rahasia pribadi Kevin") {
		t.Error("guest system prompt leaked private memory")
	}
	if !strings.Contains(systemPrompt, "Lawan bicara saat ini adalah Guest") {
		t.Errorf("guest guardrail missing from system prompt")
	}
}

func TestChatBlocksGuestToolExecution(t *testing.T) {
	cwd := managedTestDir(t)
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_fs", "fs_manage", `{"action":"write","path":"guest.txt","content":"jangan dibuat"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Maaf, itu nggak bisa.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-guest-tool",
		Content:   "tulis file",
		UserID:    "333",
		UserName:  "Budi",
		IsOwner:   false,
	})
	if !strings.Contains(result.Content, "Maaf") {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if !strings.Contains(toolOutput, "ditolak") {
		t.Errorf("expected guest tool denial, got %q", toolOutput)
	}
	if _, err := os.Stat(filepath.Join(cwd, "guest.txt")); !os.IsNotExist(err) {
		t.Errorf("guest tool should not write file, stat err=%v", err)
	}
}
