package voice

import (
	"strings"
	"testing"
)

func TestSplitSentencesSplitsOnPunctuation(t *testing.T) {
	text := "Aku baru selesai memasak makan malam. Apakah kamu sudah makan siang hari ini? Nanti kita ngobrol lagi ya!"
	got := SplitSentences(text)
	if len(got) != 3 {
		t.Fatalf("expected 3 sentences, got %d: %v", len(got), got)
	}
	if got[0] != "Aku baru selesai memasak makan malam." {
		t.Errorf("sentence 0 = %q", got[0])
	}
	if got[1] != "Apakah kamu sudah makan siang hari ini?" {
		t.Errorf("sentence 1 = %q", got[1])
	}
	if got[2] != "Nanti kita ngobrol lagi ya!" {
		t.Errorf("sentence 2 = %q", got[2])
	}
}

func TestSplitSentencesMergesShortFragments(t *testing.T) {
	got := SplitSentences("Halo. Aku sedang di rumah sekarang.")
	if len(got) != 1 {
		t.Fatalf("leading short fragment should merge forward, got %v", got)
	}
	if got[0] != "Halo. Aku sedang di rumah sekarang." {
		t.Errorf("unexpected merged sentence: %q", got[0])
	}
}

func TestSplitSentencesMergesMiddleAndTrailingShortFragments(t *testing.T) {
	text := "Ini kalimat pertama yang cukup panjang. Benar. Ini kalimat ketiga yang juga panjang. Ya."
	got := SplitSentences(text)
	if len(got) != 2 {
		t.Fatalf("expected 2 sentences, got %d: %v", len(got), got)
	}
	if got[0] != "Ini kalimat pertama yang cukup panjang." {
		t.Errorf("unexpected first sentence: %q", got[0])
	}
	want := "Benar. Ini kalimat ketiga yang juga panjang. Ya."
	if got[1] != want {
		t.Errorf("short fragments should merge, got %q want %q", got[1], want)
	}
}

func TestSplitSentencesKeepsMultiplePunctuationAndQuotes(t *testing.T) {
	got := SplitSentences("Kamu benar-benar serius dengan semua ini?! Aku tidak percaya. \"Tunggu sebentar,\" katanya pelan sekali.")
	if len(got) != 2 {
		t.Fatalf("expected 2 sentences, got %d: %v", len(got), got)
	}
	if got[0] != "Kamu benar-benar serius dengan semua ini?!" {
		t.Errorf("unexpected first sentence: %q", got[0])
	}
	if !strings.HasPrefix(got[1], "Aku tidak percaya. \"Tunggu sebentar,\"") {
		t.Errorf("quote punctuation should stay with sentence: %q", got[1])
	}
}

func TestSplitSentencesDoesNotSplitDecimals(t *testing.T) {
	got := SplitSentences("Versi 3.5 sudah rilis minggu ini.")
	if len(got) != 1 {
		t.Fatalf("decimal should not split sentence, got %v", got)
	}
	if got[0] != "Versi 3.5 sudah rilis minggu ini." {
		t.Errorf("unexpected sentence: %q", got[0])
	}
}

func TestSplitSentencesHandlesEmptyAndNewlines(t *testing.T) {
	if got := SplitSentences("   \n\t "); len(got) != 0 {
		t.Fatalf("empty text should yield no sentences, got %v", got)
	}
	got := SplitSentences("Kalimat pertama yang cukup panjang.\nKalimat kedua juga cukup panjang.")
	if len(got) != 2 {
		t.Fatalf("newline should separate sentences, got %v", got)
	}
	if got[0] != "Kalimat pertama yang cukup panjang." || got[1] != "Kalimat kedua juga cukup panjang." {
		t.Errorf("unexpected sentences: %v", got)
	}
}

func TestSplitSentencesSingleSentenceWithoutPunctuation(t *testing.T) {
	got := SplitSentences("  halo   dunia  ")
	if len(got) != 1 || got[0] != "halo dunia" {
		t.Fatalf("unexpected result: %v", got)
	}
}
