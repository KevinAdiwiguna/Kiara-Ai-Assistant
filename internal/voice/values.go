package voice

import "strings"

func normalizeSettingValue(value string) string {
	cleaned := strings.TrimSpace(value)
	for {
		if len(cleaned) >= 2 {
			first := cleaned[0]
			last := cleaned[len(cleaned)-1]
			if (first == '\'' && last == '\'') || (first == '"' && last == '"') {
				cleaned = strings.TrimSpace(cleaned[1 : len(cleaned)-1])
				continue
			}
		}
		if len(cleaned) == 1 && (cleaned[0] == '\'' || cleaned[0] == '"') {
			return ""
		}
		return cleaned
	}
}
