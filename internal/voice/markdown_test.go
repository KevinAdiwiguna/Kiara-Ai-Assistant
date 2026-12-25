package voice

import (
	"strings"
	"testing"
)

func TestSanitizeMarkdownRemovesFormatting(t *testing.T) {
	input := "# Judul Besar\n\n" +
		"Ini **penting** dan *miring* serta ~~coret~~ dengan `kode`.\n\n" +
		"- poin satu\n" +
		"- [tautan](https://example.com/halaman)\n" +
		"- kunjungi https://example.com/docs\n\n" +
		"> kutipan malam\n\n" +
		"```go\nfunc main() {}\n```\n\n" +
		"![gambar](https://example.com/gambar.png) dan <b>tebal html</b>\n\n" +
		"| kolom | nilai |\n| --- | --- |\n"

	cleaned := SanitizeMarkdown(input)
	if cleaned == "" {
		t.Fatal("cleaned text should not be empty")
	}
	for _, forbidden := range []string{"*", "#", "`", "~~", "https://", "![", "<b>", "|", "func main"} {
		if strings.Contains(cleaned, forbidden) {
			t.Errorf("cleaned text still contains %q: %s", forbidden, cleaned)
		}
	}
	for _, expected := range []string{"Judul Besar", "penting", "miring", "coret", "kode", "poin satu", "tautan", "kutipan malam", "gambar", "tebal html"} {
		if !strings.Contains(cleaned, expected) {
			t.Errorf("cleaned text should contain %q: %s", expected, cleaned)
		}
	}
	if strings.Contains(cleaned, "\n") {
		t.Errorf("cleaned text should be a single line: %q", cleaned)
	}
}

func TestSanitizeMarkdownEmpty(t *testing.T) {
	cases := []string{"", "   ", "#", "***", "```\ncode\n```", "<div></div>"}
	for _, input := range cases {
		if cleaned := SanitizeMarkdown(input); cleaned != "" {
			t.Errorf("expected empty result for %q, got %q", input, cleaned)
		}
	}
}

func TestSanitizeMarkdownKeepsPlainText(t *testing.T) {
	input := "Halo, apa kabar? Saya sedang menguji suara."
	if cleaned := SanitizeMarkdown(input); cleaned != input {
		t.Errorf("plain text should be unchanged, got %q", cleaned)
	}
}
