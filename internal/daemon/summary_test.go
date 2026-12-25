package daemon

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestChatInjectsOtherSessionSummaryOnlyForOwner(t *testing.T) {
	var mu sync.Mutex
	prompts := make(map[string]string)
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) == 0 {
			return contentChunks("ok")
		}
		lastUser := ""
		for _, message := range request.Messages {
			if message.Role == "user" {
				lastUser = message.Content
			}
		}
		mu.Lock()
		switch {
		case strings.Contains(lastUser, "halo owner"):
			prompts["owner"] = request.Messages[0].Content
		case strings.Contains(lastUser, "halo guest"):
			prompts["guest"] = request.Messages[0].Content
		}
		mu.Unlock()
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	ctx := context.Background()
	other, err := h.service.mem.CreateSession(ctx, "sesi lain", "/tmp/lain", "cli")
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	if err := h.service.mem.UpsertSessionSummary(ctx, other.ID, "cli", "RAHASIA_RINGKASAN_SESI_LAIN sedang mengerjakan proyek A", 10); err != nil {
		t.Fatalf("upsert summary: %v", err)
	}

	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-owner-summary-check",
		Content:   "halo owner",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
	})
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "voice-guest:999:222",
		Content:   "halo guest",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
	})

	mu.Lock()
	ownerPrompt := prompts["owner"]
	guestPrompt := prompts["guest"]
	mu.Unlock()

	if !strings.Contains(ownerPrompt, "[Konteks Sesi Lain Terbaru]") {
		t.Errorf("owner prompt missing session summary header: %s", ownerPrompt)
	}
	if !strings.Contains(ownerPrompt, "RAHASIA_RINGKASAN_SESI_LAIN") {
		t.Errorf("owner prompt missing other session summary: %s", ownerPrompt)
	}
	if !strings.Contains(ownerPrompt, "[cli]") {
		t.Errorf("owner prompt missing summary source: %s", ownerPrompt)
	}
	if strings.Contains(guestPrompt, "RAHASIA_RINGKASAN_SESI_LAIN") {
		t.Errorf("guest prompt leaked other session summary: %s", guestPrompt)
	}
	if strings.Contains(guestPrompt, "[Konteks Sesi Lain Terbaru]") {
		t.Errorf("guest prompt should not include session summaries block: %s", guestPrompt)
	}
}

func TestParseSummaryOutputHandlesJSONFenceAndFallback(t *testing.T) {
	fenced := "```json\n" + `{"summary":"Satu. Dua. Tiga. Empat. Lima.","new_facts":["Fakta A"," fakta a ","Fakta B","Fakta C"]}` + "\n```"
	parsed, ok := parseSummaryOutput(fenced)
	if !ok {
		t.Fatal("expected fenced JSON to parse")
	}
	if parsed.Summary != "Satu. Dua. Tiga. Empat." {
		t.Errorf("summary should be limited to 4 sentences, got %q", parsed.Summary)
	}
	if len(parsed.NewFacts) != 2 || parsed.NewFacts[0] != "Fakta A" || parsed.NewFacts[1] != "Fakta B" {
		t.Errorf("new facts should be deduplicated and limited to 2, got %+v", parsed.NewFacts)
	}

	fallback, ok := parseSummaryOutput("Ringkasan bebas tanpa JSON")
	if ok {
		t.Fatal("plain text should be treated as fallback")
	}
	if fallback.Summary != "Ringkasan bebas tanpa JSON" || len(fallback.NewFacts) != 0 {
		t.Errorf("unexpected fallback result: %+v", fallback)
	}

	malformed, ok := parseSummaryOutput(`{"summary": "rusak"`)
	if ok || malformed.Summary != "" || len(malformed.NewFacts) != 0 {
		t.Errorf("malformed JSON should fall back safely to empty result: %+v ok=%t", malformed, ok)
	}
}

func TestSummaryWorkerTriggersAfterSixMessagesAndDeduplicatesFacts(t *testing.T) {
	const summaryJSON = `{"summary":"Topik aktif proyek. Keputusan selesai. Tindak lanjut besok.","new_facts":["kevin MEMAKAI hyprland","Proyek baru Kiara","Fakta ketiga diabaikan"]}`
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if !request.Stream {
			if len(request.Tools) != 0 {
				t.Errorf("summary request should not include tools: %d", len(request.Tools))
			}
			return contentChunks(summaryJSON)
		}
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	h.service.summary.debounce = 15 * time.Millisecond
	h.service.summary.idle = time.Hour
	ctx := context.Background()
	if _, err := h.service.mem.AddMemory(ctx, "Kevin memakai Hyprland", "environment"); err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	sessionID := h.session(t, t.TempDir())
	for index := 1; index <= 3; index++ {
		result, _ := h.chat(t, sessionID, fmt.Sprintf("pesan %d", index))
		if result.Content != "ok" {
			t.Fatalf("unexpected chat result: %+v", result)
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	var stored memory.SessionSummary
	found := false
	var memories []memory.Memory
	for time.Now().Before(deadline) {
		var err error
		stored, found, err = h.service.mem.SessionSummary(ctx, sessionID)
		if err != nil {
			t.Fatalf("load summary: %v", err)
		}
		if found {
			memories, err = h.service.mem.Memories(ctx, 10)
			if err != nil {
				t.Fatalf("list memories: %v", err)
			}
			if len(memories) == 2 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !found {
		t.Fatal("expected auto-summary to be stored")
	}
	if stored.Source != "cli" || stored.MessageCount != 6 || !strings.Contains(stored.Summary, "Topik aktif proyek.") {
		t.Errorf("unexpected stored summary: %+v", stored)
	}
	if len(memories) != 2 {
		t.Fatalf("expected 2 memories after dedupe, got %d: %+v", len(memories), memories)
	}
	counts := make(map[string]int, len(memories))
	for _, item := range memories {
		counts[strings.ToLower(strings.TrimSpace(item.Fact))]++
	}
	if counts["kevin memakai hyprland"] != 1 {
		t.Errorf("duplicate fact should not be inserted: %+v", memories)
	}
	if counts["proyek baru kiara"] != 1 {
		t.Errorf("new fact should be inserted once: %+v", memories)
	}
	if counts["fakta ketiga diabaikan"] != 0 {
		t.Errorf("facts beyond limit should be ignored: %+v", memories)
	}
}

func TestSummaryWorkerSkipsGuestSessions(t *testing.T) {
	h := newHarness(t, "", "")
	h.service.summary.debounce = 5 * time.Millisecond
	h.service.summary.idle = time.Hour
	h.service.scheduleSessionSummary("voice-guest:123456:789012")
	time.Sleep(30 * time.Millisecond)
	h.service.summary.mu.Lock()
	states := len(h.service.summary.states)
	h.service.summary.mu.Unlock()
	if states != 0 {
		t.Fatalf("guest session should not be scheduled, states=%d", states)
	}
}
