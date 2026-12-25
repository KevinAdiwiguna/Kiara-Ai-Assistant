package voice

import "testing"

func TestDominantLanguage(t *testing.T) {
	cases := []struct {
		text     string
		expected string
	}{
		{"Halo, tolong jelaskan cara memakai konfigurasi ini", languageIndonesian},
		{"Please explain how this works with the new configuration", languageEnglish},
		{"Halo, can you explain the difference between these files", languageEnglish},
		{"Saya sedang mengerjakan proyek di Linux", languageIndonesian},
		{"12345", languageIndonesian},
		{"", languageIndonesian},
		{"the the", languageEnglish},
		{"halo halo", languageIndonesian},
	}
	for _, item := range cases {
		if result := DominantLanguage(item.text); result != item.expected {
			t.Errorf("DominantLanguage(%q) = %s, want %s", item.text, result, item.expected)
		}
	}
}
