package daemon

import (
	"strings"
	"unicode"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

const silentResponseToken = "[SILENT]"

func IsSilentResponse(raw string) bool {
	cleaned := strings.TrimSpace(voice.SanitizeDSML(raw))
	if cleaned == "" {
		return false
	}
	cleaned = strings.Trim(cleaned, "`\"'*_~ \t\r\n")
	cleaned = strings.TrimRight(cleaned, ".!?…")
	if strings.EqualFold(cleaned, silentResponseToken) {
		return true
	}
	upper := strings.ToUpper(cleaned)
	if !strings.Contains(upper, silentResponseToken) {
		return false
	}
	remainder := strings.ReplaceAll(upper, silentResponseToken, "")
	for _, char := range remainder {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			return false
		}
	}
	return true
}
