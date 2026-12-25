package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestChatAddsRoomContextAndRecentTranscripts(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("[SILENT]")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-voice-room",
		Content:         "eh rom lu udah makan?",
		UserID:          "123456789",
		UserName:        "Romi",
		IsOwner:         false,
		IsDirectMention: false,
		RecentTranscripts: []string{
			"Kevin: satu",
			"Romi: dua",
			"Budi: tiga",
			"Kevin: empat",
			"Romi: lima",
		},
	})
	expectedInstruction := "[Konteks Ruangan: Pesan ini tidak menyebut namamu secara langsung. Nilai apakah pembicara sedang melanjutkan obrolan denganmu, bertanya kepadamu, atau justru sedang berbicara dengan orang lain di ruangan/channel. Jika bukan ditujukan untukmu, balas HANYA dengan string tepat: [SILENT]]"
	if !strings.Contains(systemPrompt, expectedInstruction) {
		t.Errorf("room context instruction missing:\n%s", systemPrompt)
	}
	for _, expected := range []string{"- Romi: dua", "- Budi: tiga", "- Kevin: empat", "- Romi: lima"} {
		if !strings.Contains(systemPrompt, expected) {
			t.Errorf("recent transcript %q missing:\n%s", expected, systemPrompt)
		}
	}
	if strings.Contains(systemPrompt, "- Kevin: satu") {
		t.Errorf("recent transcripts should be capped to last 4:\n%s", systemPrompt)
	}
}

func TestChatDirectMentionSkipsRoomContext(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("Halo!")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-voice-direct",
		Content:         "Kiara, tolong cek ini",
		UserID:          "123456789",
		UserName:        "Romi",
		IsOwner:         false,
		IsDirectMention: true,
	})
	if strings.Contains(systemPrompt, "[Konteks Ruangan:") {
		t.Errorf("direct mention should not include room context:\n%s", systemPrompt)
	}
}

func TestChatSilentResponseNotStored(t *testing.T) {
	fake := &fakeLLM{respond: func(fakeRequest, int) []string {
		return contentChunks("[SILENT]")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-silent-turn",
		Content:         "eh rom lu udah makan?",
		UserID:          "123456789",
		UserName:        "Romi",
		IsOwner:         false,
		IsDirectMention: false,
	})
	if !result.Silent {
		t.Error("expected silent flag on chat result")
	}
	if result.Content != "[SILENT]" {
		t.Errorf("unexpected silent content: %q", result.Content)
	}
	history, err := h.service.mem.RecentMessages(context.Background(), "discord-silent-turn", 10)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	if len(history) != 1 || history[0].Role != "user" {
		t.Errorf("silent response should not be stored as assistant message: %+v", history)
	}
}

func TestIsSilentResponse(t *testing.T) {
	silent := []string{"[SILENT]", "  [silent]  ", "`[SILENT]`", "[SILENT].", "[SILENT] [SILENT]", "**[SILENT]**"}
	for _, value := range silent {
		if !IsSilentResponse(value) {
			t.Errorf("expected silent for %q", value)
		}
	}
	normal := []string{"", "halo", "Maaf [SILENT]", "[SILENT] tapi aku di sini", "Kiara diam"}
	for _, value := range normal {
		if IsSilentResponse(value) {
			t.Errorf("expected not silent for %q", value)
		}
	}
}

func TestChatVoiceContinuationPrompt(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("lanjut")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:              "discord-voice-continuation",
		Content:                "maksud aku tadi gitu",
		UserID:                 "111",
		UserName:               "Kevin",
		IsOwner:                true,
		IsDirectMention:        false,
		LastInteractedUserID:   "111",
		LastInteractedUserName: "Kevin",
		IsContinuation:         true,
	})
	if !strings.Contains(systemPrompt, "Lawan bicara terakhir Kiara: Kevin (user_id: 111).") {
		t.Errorf("last interacted context missing:\n%s", systemPrompt)
	}
	if !strings.Contains(systemPrompt, "Status: is_continuation=true") {
		t.Errorf("continuation status missing:\n%s", systemPrompt)
	}
	if !strings.Contains(systemPrompt, "Pembicara saat ini: Kevin (user_id: 111).") {
		t.Errorf("current speaker context missing:\n%s", systemPrompt)
	}

	systemPrompt = ""
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID:              "discord-voice-other-speaker",
		Content:                "eh rom udah makan?",
		UserID:                 "222",
		UserName:               "Budi",
		IsOwner:                false,
		IsDirectMention:        false,
		LastInteractedUserID:   "111",
		LastInteractedUserName: "Kevin",
		IsContinuation:         false,
	})
	if !strings.Contains(systemPrompt, "Status: is_continuation=false") {
		t.Errorf("different speaker status missing:\n%s", systemPrompt)
	}
	if !strings.Contains(systemPrompt, "Pembicara saat ini berbeda dari lawan bicara terakhir Kiara") {
		t.Errorf("different speaker warning missing:\n%s", systemPrompt)
	}
}
