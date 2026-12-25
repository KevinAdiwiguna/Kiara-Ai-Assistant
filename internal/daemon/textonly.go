package daemon

import (
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

const textOnlyResponseToken = "[TEXT_ONLY]"

// SplitTextOnlyResponse memisahkan penanda [TEXT_ONLY] di awal balasan dari isi teksnya.
// Penanda membuat bridge mengirim balasan ke channel tanpa membacakannya lewat TTS.
func SplitTextOnlyResponse(raw string) (bool, string) {
	cleaned := strings.TrimSpace(voice.SanitizeDSML(raw))
	if len(cleaned) < len(textOnlyResponseToken) {
		return false, cleaned
	}
	prefix := cleaned[:len(textOnlyResponseToken)]
	if !strings.EqualFold(prefix, textOnlyResponseToken) {
		return false, cleaned
	}
	return true, strings.TrimSpace(cleaned[len(textOnlyResponseToken):])
}
