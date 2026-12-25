package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestNormalizeSystemHint(t *testing.T) {
	if result := normalizeSystemHint("   "); result != "" {
		t.Errorf("empty hint should stay empty, got %q", result)
	}
	if result := normalizeSystemHint("  jawab singkat  "); result != "jawab singkat" {
		t.Errorf("unexpected normalization: %q", result)
	}

	long := strings.Repeat("a", maxSystemHintLen+50)
	result := normalizeSystemHint(long)
	if len([]rune(result)) != maxSystemHintLen {
		t.Errorf("hint should be capped at %d runes, got %d", maxSystemHintLen, len([]rune(result)))
	}
}

func TestSystemPromptKeepsStaticPrefixBeforeDynamicContext(t *testing.T) {
	session := memory.Session{Name: "uji", ID: "text:1", Cwd: "/tmp/proyek"}
	prompt := buildSystemPromptForOrigin(
		"PERSONA_STATIC",
		session,
		[]memory.Memory{{Fact: "MEMORI_DINAMIS", Category: "fact"}},
		false,
		"text",
		"[Character State]\n- Mood: santai",
	)
	markers := []string{
		"PERSONA_STATIC",
		"[Konteks Lingkungan]",
		"Aturan gaya:",
		"Konteks runtime:",
		"Waktu lokal:",
		"Memori jangka panjang:",
		"MEMORI_DINAMIS",
		"[Character State]",
	}
	positions := make([]int, len(markers))
	for index, marker := range markers {
		position := strings.Index(prompt, marker)
		if position < 0 {
			t.Fatalf("prompt missing marker %q", marker)
		}
		positions[index] = position
	}
	for index := 1; index < len(positions); index++ {
		if positions[index-1] >= positions[index] {
			t.Fatalf("marker %q (index %d) should appear before %q (index %d) for prefix caching", markers[index-1], positions[index-1], markers[index], positions[index])
		}
	}

	guestPrompt := buildSystemPromptForOrigin(
		"PERSONA_STATIC",
		session,
		nil,
		true,
		"text",
		"[Character State]\n- RAHASIA_OWNER",
	)
	if strings.Contains(guestPrompt, "RAHASIA_OWNER") {
		t.Fatalf("guest prompt should not include owner character state")
	}
}
