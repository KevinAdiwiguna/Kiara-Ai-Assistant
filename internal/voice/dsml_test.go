package voice

import (
	"strings"
	"testing"
)

func TestSanitizeDSMLRemovesLeakedToolBlocks(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "dsml block",
			input: `Halo <|DSML|calls><|DSML|invoke name="linux_exec">{"command":"ls"}</|DSML|invoke></|DSML|calls> apa kabar?`,
			want:  "Halo apa kabar?",
		},
		{
			name:  "spaced dsml block",
			input: "Halo < | DSML | calls > isi tool < / | DSML | calls > apa kabar?",
			want:  "Halo apa kabar?",
		},
		{
			name:  "stray tag",
			input: "Teks biasa <|DSML|function_calls> selesai",
			want:  "Teks biasa selesai",
		},
		{
			name:  "only dsml",
			input: `<|DSML|calls><|DSML|invoke>abc</|DSML|invoke></|DSML|calls>`,
			want:  "",
		},
		{
			name:  "normal text",
			input: "Halo, apa kabar hari ini?",
			want:  "Halo, apa kabar hari ini?",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got := SanitizeDSML(item.input)
			if got != item.want {
				t.Errorf("SanitizeDSML() = %q, want %q", got, item.want)
			}
			if strings.Contains(strings.ToUpper(got), "DSML") {
				t.Errorf("sanitized output still contains DSML: %q", got)
			}
		})
	}
}

func TestSanitizeMarkdownStripsDSMLBeforeTTS(t *testing.T) {
	input := `Halo **dunia**, <|DSML|calls>{"tool":"x"}</|DSML|calls> apa kabar?`
	got := SanitizeMarkdown(input)
	if got != "Halo dunia, apa kabar?" {
		t.Errorf("SanitizeMarkdown() = %q", got)
	}
}
