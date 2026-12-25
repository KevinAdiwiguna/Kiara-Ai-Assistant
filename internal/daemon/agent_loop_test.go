package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestAgentMaxStepsDefaultAndEnv(t *testing.T) {
	t.Setenv("AGENT_MAX_STEPS", "")
	if got := configuredMaxToolSteps(); got != 25 {
		t.Fatalf("default max steps = %d, want 25", got)
	}
	t.Setenv("AGENT_MAX_STEPS", "7")
	if got := configuredMaxToolSteps(); got != 7 {
		t.Fatalf("configured max steps = %d, want 7", got)
	}
	t.Setenv("AGENT_MAX_STEPS", "invalid")
	if got := configuredMaxToolSteps(); got != DefaultMaxToolSteps {
		t.Fatalf("invalid env should fallback to 25, got %d", got)
	}
	if maxToolHistoryRunes != 4500 {
		t.Fatalf("tool history cap = %d, want 4500", maxToolHistoryRunes)
	}
}

func TestChatWrapUpHintProgressAndTruncation(t *testing.T) {
	t.Setenv("AGENT_MAX_STEPS", "4")
	var wrapUpSeen bool
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		for _, message := range request.Messages {
			if message.Role == "system" && strings.Contains(message.Content, wrapUpHint) {
				wrapUpSeen = true
			}
		}
		if len(request.Tools) == 0 {
			return contentChunks("Ringkasan akhir yang berguna.")
		}
		return toolCallChunks("call_list", "fs_manage", `{"action":"list","path":"."}`)
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, managedTestDir(t))
	result, events := h.chat(t, sessionID, "kerjakan multi langkah")
	if !strings.Contains(result.Content, "Ringkasan akhir") {
		t.Errorf("unexpected final content: %q", result.Content)
	}
	if !wrapUpSeen {
		t.Error("wrap-up system instruction was not injected before the step limit")
	}
	if countType(events, ipc.TypeChatTool) != 4 {
		t.Errorf("expected 4 tool events, got %d", countType(events, ipc.TypeChatTool))
	}
	progressEvents := 0
	for _, event := range events {
		if event.Type != ipc.TypeChatProgress {
			continue
		}
		var progress ipc.ChatProgress
		if err := event.Decode(&progress); err != nil {
			t.Fatalf("decode progress: %v", err)
		}
		progressEvents++
		if progress.Step != progressEvents {
			t.Errorf("progress step = %d, want %d", progress.Step, progressEvents)
		}
		if strings.TrimSpace(progress.Message) == "" {
			t.Errorf("progress message should not be empty")
		}
	}
	if progressEvents != 4 {
		t.Errorf("expected 4 progress events, got %d", progressEvents)
	}
	if fake.count() != 5 {
		t.Errorf("expected 4 tool rounds and final summary, got %d llm calls", fake.count())
	}

	long := strings.Repeat("x", maxToolHistoryRunes+1000)
	truncated := truncateToolHistory(long)
	if len([]rune(truncated)) > maxToolHistoryRunes {
		t.Errorf("truncated output too long: %d runes", len([]rune(truncated)))
	}
	if !strings.Contains(truncated, "dipotong") {
		t.Errorf("truncated output should include marker: %q", truncated)
	}
}
