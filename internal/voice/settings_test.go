package voice

import "testing"

func TestNormalizeEngine(t *testing.T) {
	cases := map[string]string{
		"":           engineEdge,
		"edge":       engineEdge,
		" Edge ":     engineEdge,
		"elevenlabs": engineElevenLabs,
		"ElevenLabs": engineElevenLabs,
	}
	for input, expected := range cases {
		engine, err := normalizeEngine(input)
		if err != nil {
			t.Errorf("normalize %q: %v", input, err)
			continue
		}
		if engine != expected {
			t.Errorf("normalize %q = %s, want %s", input, engine, expected)
		}
	}
	for _, input := range []string{"piper", "kokoro", "instabox", "auto", "eleven"} {
		if _, err := normalizeEngine(input); err == nil {
			t.Errorf("expected error for unsupported engine %q", input)
		}
	}
}
