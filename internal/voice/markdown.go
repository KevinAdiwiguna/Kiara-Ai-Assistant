package voice

import (
	"regexp"
	"strings"
)

var (
	fencedCodePattern = regexp.MustCompile("(?s)```.*?```")
	inlineCodePattern = regexp.MustCompile("`([^`]*)`")
	imagePattern      = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkPattern       = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	urlPattern        = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	htmlPattern       = regexp.MustCompile(`<[^>]+>`)
	headingPattern    = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s*`)
	quotePattern      = regexp.MustCompile(`(?m)^\s*>\s?`)
	bulletPattern     = regexp.MustCompile(`(?m)^\s*[-+*]\s+`)
	rulePattern       = regexp.MustCompile(`(?m)^\s*(?:[-*_]\s*){3,}$`)
	emphasisPattern   = regexp.MustCompile(`[*_~]`)
	whitespacePattern = regexp.MustCompile(`\s+`)
)

func SanitizeMarkdown(text string) string {
	cleaned := SanitizeDSML(text)
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	cleaned = rulePattern.ReplaceAllString(cleaned, "")
	cleaned = fencedCodePattern.ReplaceAllString(cleaned, " ")
	cleaned = imagePattern.ReplaceAllString(cleaned, "$1")
	cleaned = linkPattern.ReplaceAllString(cleaned, "$1")
	cleaned = urlPattern.ReplaceAllString(cleaned, " ")
	cleaned = htmlPattern.ReplaceAllString(cleaned, " ")
	cleaned = inlineCodePattern.ReplaceAllString(cleaned, "$1")
	cleaned = headingPattern.ReplaceAllString(cleaned, "")
	cleaned = quotePattern.ReplaceAllString(cleaned, "")
	cleaned = bulletPattern.ReplaceAllString(cleaned, "")
	cleaned = emphasisPattern.ReplaceAllString(cleaned, "")
	cleaned = strings.ReplaceAll(cleaned, "|", " ")
	cleaned = whitespacePattern.ReplaceAllString(cleaned, " ")
	return strings.TrimSpace(cleaned)
}
