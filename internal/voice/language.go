package voice

import (
	"strings"
	"unicode"
)

const (
	languageIndonesian = "id"
	languageEnglish    = "en"
)

var indonesianMarkers = markerSet(`
	yang dan di ke dari untuk dengan saya aku kamu anda kita mereka ini itu
	tidak bukan ada adalah bisa dapat akan sudah belum juga atau karena kalau
	jika saat ketika bagaimana apa siapa mengapa dimana kapan halo hai terima
	kasih tolong mau ingin sedang oleh pada sebagai lebih paling sangat sekali
	saja juga masih hanya saja begitu seperti setelah sebelum sekarang nanti
	punya buat bikin jadi tak nya lah kah dong sih deh
`)

var englishMarkers = markerSet(`
	the and you your is are was were be been being to of in on for with at by
	from this that these those it not no do does did can could should would
	will just have has had what how why when where who please thanks thank
	hello hi want need my me we they he she there here about into over after
	before very really because while until without between through
`)

func markerSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

func DominantLanguage(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(char rune) bool {
		return !unicode.IsLetter(char) && char != '\''
	})

	indonesian := 0
	english := 0
	for _, word := range words {
		word = strings.Trim(word, "'")
		if indonesianMarkers[word] {
			indonesian++
		}
		if englishMarkers[word] {
			english++
		}
	}

	if english >= 2 && english > indonesian {
		return languageEnglish
	}
	return languageIndonesian
}
