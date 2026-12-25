package daemon

import (
	"strings"
	"unicode/utf8"
)

func normalizeSystemHint(hint string) string {
	trimmed := strings.TrimSpace(hint)
	if trimmed == "" {
		return ""
	}
	if utf8.RuneCountInString(trimmed) <= maxSystemHintLen {
		return trimmed
	}
	runes := []rune(trimmed)
	return strings.TrimSpace(string(runes[:maxSystemHintLen]))
}
