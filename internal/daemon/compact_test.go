package daemon

import (
	"fmt"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

func TestCompactMessagesPreservesSystemAndWindow(t *testing.T) {
	messages := []llm.Message{{Role: "system", Content: "system prompt"}}
	for index := 0; index < 15; index++ {
		role := "user"
		if index%2 == 1 {
			role = "assistant"
		}
		messages = append(messages, llm.Message{Role: role, Content: fmt.Sprintf("message-%d", index)})
	}
	compacted := CompactMessages(messages, 12)
	if len(compacted) != 13 {
		t.Fatalf("expected system + 12 messages, got %d", len(compacted))
	}
	if compacted[0].Role != "system" || compacted[0].Content != "system prompt" {
		t.Errorf("system prompt should stay first and unchanged: %+v", compacted[0])
	}
	if compacted[1].Content != "message-3" {
		t.Errorf("expected sliding window to start at message-3, got %q", compacted[1].Content)
	}
	if compacted[12].Content != "message-14" {
		t.Errorf("expected last message to be message-14, got %q", compacted[12].Content)
	}
	if len(messages) != 16 || messages[1].Content != "message-0" {
		t.Error("CompactMessages must not mutate input")
	}
}

func TestCompactMessagesTrimsOldToolOutputs(t *testing.T) {
	long := strings.Repeat("x", 400)
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "start"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "1", Type: "function", Function: llm.FunctionCall{Name: "shell_exec", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "1", Content: long},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "2", Type: "function", Function: llm.FunctionCall{Name: "shell_exec", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "2", Content: long},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "3", Type: "function", Function: llm.FunctionCall{Name: "shell_exec", Arguments: "{}"}}}},
		{Role: "tool", ToolCallID: "3", Content: long},
		{Role: "assistant", Content: "done"},
	}
	compacted := CompactMessages(messages, 12)
	for _, message := range compacted {
		if message.Role != "tool" {
			continue
		}
		switch message.ToolCallID {
		case "1":
			if !strings.HasSuffix(message.Content, oldToolTrimMarker) {
				t.Errorf("old tool output should be marked: %q", message.Content)
			}
			if len(message.Content) > maxOldToolContentRunes+len(oldToolTrimMarker)+2 {
				t.Errorf("old tool output too long: %d", len(message.Content))
			}
		case "2", "3":
			if message.Content != long {
				t.Errorf("recent tool output %s should remain full", message.ToolCallID)
			}
		}
	}
}

func TestTruncateToolHistory(t *testing.T) {
	short := "halo"
	if got := truncateToolHistory(short); got != short {
		t.Errorf("short output changed: %q", got)
	}
	long := strings.Repeat("a", maxToolHistoryRunes+500)
	got := truncateToolHistory(long)
	if len([]rune(got)) > maxToolHistoryRunes {
		t.Errorf("truncated output should be at most %d runes, got %d", maxToolHistoryRunes, len([]rune(got)))
	}
	if !strings.Contains(got, "dipotong") {
		t.Errorf("truncated output missing marker")
	}
}
