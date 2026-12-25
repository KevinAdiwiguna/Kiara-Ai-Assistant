package voice

import (
	"strings"
	"unicode"
)

const minimumSentenceWords = 4

func SplitSentences(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	runes := []rune(trimmed)
	raw := make([]string, 0)
	current := make([]rune, 0, 64)
	flush := func() {
		value := normalizeSentenceText(string(current))
		current = current[:0]
		if value != "" {
			raw = append(raw, value)
		}
	}

	for index := 0; index < len(runes); index++ {
		r := runes[index]
		if r == '\n' || r == '\r' {
			flush()
			continue
		}
		current = append(current, r)
		if r != '.' && r != '?' && r != '!' {
			continue
		}
		if r == '.' && index > 0 && index+1 < len(runes) && unicode.IsDigit(runes[index-1]) && unicode.IsDigit(runes[index+1]) {
			continue
		}
		for index+1 < len(runes) {
			next := runes[index+1]
			if next == '.' || next == '?' || next == '!' || next == '"' || next == '\'' || next == ')' || next == ']' || next == '”' || next == '’' {
				index++
				current = append(current, next)
				continue
			}
			break
		}
		flush()
	}
	flush()

	if len(raw) == 0 {
		return nil
	}

	merged := make([]string, 0, len(raw))
	pending := ""
	for index, part := range raw {
		if pending != "" {
			part = pending + " " + part
			pending = ""
		}
		if sentenceWordCount(part) < minimumSentenceWords && index < len(raw)-1 {
			pending = part
			continue
		}
		if sentenceWordCount(part) < minimumSentenceWords && len(merged) > 0 {
			merged[len(merged)-1] = merged[len(merged)-1] + " " + part
			continue
		}
		merged = append(merged, part)
	}
	if pending != "" {
		if len(merged) > 0 {
			merged[len(merged)-1] = merged[len(merged)-1] + " " + pending
		} else {
			merged = append(merged, pending)
		}
	}
	return merged
}

func normalizeSentenceText(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func sentenceWordCount(value string) int {
	return len(strings.Fields(value))
}
