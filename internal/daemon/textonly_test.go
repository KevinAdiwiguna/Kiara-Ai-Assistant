package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestSplitTextOnlyResponse(t *testing.T) {
	textOnly, content := SplitTextOnlyResponse("  [TEXT_ONLY]\n  Ini untuk dibaca sendiri.\n")
	if !textOnly {
		t.Fatal("expected text-only marker to be detected")
	}
	if content != "Ini untuk dibaca sendiri." {
		t.Fatalf("unexpected content: %q", content)
	}
	if textOnly, content := SplitTextOnlyResponse("[text_only]Halo"); !textOnly || content != "Halo" {
		t.Fatalf("case-insensitive marker failed: %v %q", textOnly, content)
	}
	if textOnly, content := SplitTextOnlyResponse("Jawaban biasa"); textOnly || content != "Jawaban biasa" {
		t.Fatalf("normal response misdetected: %v %q", textOnly, content)
	}
	if textOnly, _ := SplitTextOnlyResponse("[TEXT_ONLY]"); !textOnly {
		t.Fatal("empty marker should still be detected")
	}
}

func TestChatTextOnlyResponseStripsMarkerAndSetsFlag(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("[TEXT_ONLY]Ini teks untuk dibaca sendiri, bukan dibacakan.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-text-only",
		Content:         "Tolong tulis di chat saja",
		UserID:          "123456789",
		UserName:        "Kevin",
		IsOwner:         true,
		IsDirectMention: true,
	})
	if !result.TextOnly {
		t.Fatal("expected TextOnly flag on chat result")
	}
	if result.Silent {
		t.Fatal("text-only response must not be silent")
	}
	if result.Content != "Ini teks untuk dibaca sendiri, bukan dibacakan." {
		t.Fatalf("marker was not stripped from result: %q", result.Content)
	}
	if strings.Contains(systemPrompt, "[TEXT_ONLY]") == false {
		t.Fatalf("system prompt should explain [TEXT_ONLY] directive: %s", systemPrompt)
	}
	history, err := h.service.mem.RecentMessages(context.Background(), "discord-text-only", 10)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	last := history[len(history)-1]
	if last.Role != "assistant" || strings.Contains(last.Content, "[TEXT_ONLY]") {
		t.Fatalf("stored assistant message should not contain marker: %+v", last)
	}
}
