package daemon

import (
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

const (
	defaultMaxKeepMessages = 16
	maxOldToolContentRunes = 250
	oldToolTrimMarker      = "\n...[output tool lama dipangkas]"
	recentTurnsKept        = 3
)

func CompactMessages(messages []llm.Message, maxKeep int) []llm.Message {
	if maxKeep <= 0 {
		maxKeep = defaultMaxKeepMessages
	}

	var system *llm.Message
	rest := messages
	if len(messages) > 0 && messages[0].Role == "system" {
		copied := messages[0]
		system = &copied
		rest = messages[1:]
	}

	if len(rest) > maxKeep {
		rest = rest[len(rest)-maxKeep:]
	}

	compacted := make([]llm.Message, 0, len(rest)+1)
	if system != nil {
		compacted = append(compacted, *system)
	}
	for _, message := range rest {
		copied := message
		copied.ToolCalls = append([]llm.ToolCall(nil), message.ToolCalls...)
		compacted = append(compacted, copied)
	}

	cutoff := len(compacted)
	turns := 0
	for index := len(compacted) - 1; index >= 0; index-- {
		role := compacted[index].Role
		if role != "user" && role != "assistant" {
			continue
		}
		turns++
		if turns >= recentTurnsKept {
			cutoff = index
			break
		}
	}

	for index := range compacted {
		if compacted[index].Role != "tool" || index >= cutoff {
			continue
		}
		compacted[index].Content = trimOldToolContent(compacted[index].Content)
	}
	return compacted
}

func trimOldToolContent(content string) string {
	runes := []rune(content)
	if len(runes) <= maxOldToolContentRunes {
		return content
	}
	return strings.TrimRight(string(runes[:maxOldToolContentRunes]), "\n") + oldToolTrimMarker
}
