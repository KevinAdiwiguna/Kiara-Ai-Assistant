package voice

import (
	"regexp"
	"strings"
)

var (
	dsmlBlockPattern     = regexp.MustCompile(`(?is)<\s*[|｜]?\s*DSML[^>]*>.*?<\s*/\s*[|｜]?\s*DSML[^>]*>`)
	dsmlTagPattern       = regexp.MustCompile(`(?is)<\s*/?\s*[|｜]?\s*DSML[^>]*>`)
	dsmlSpacingPattern   = regexp.MustCompile(`[ \t]{2,}`)
	dsmlBlankLinePattern = regexp.MustCompile(`\n{3,}`)
)

func SanitizeDSML(text string) string {
	if !strings.Contains(strings.ToUpper(text), "DSML") {
		return strings.TrimSpace(text)
	}
	cleaned := dsmlBlockPattern.ReplaceAllString(text, " ")
	cleaned = dsmlTagPattern.ReplaceAllString(cleaned, " ")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	cleaned = dsmlSpacingPattern.ReplaceAllString(cleaned, " ")
	cleaned = dsmlBlankLinePattern.ReplaceAllString(cleaned, "\n\n")
	return strings.TrimSpace(cleaned)
}
