package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

const (
	defaultLyricsSearchURL = "https://lrclib.net/api/search"
	lyricsHTTPTimeout      = 15 * time.Second
	lyricsMaxResponseBytes = 2 << 20
	lyricsMaxOutputRunes   = 4200
)

type lyricsArguments struct {
	Query  string `json:"query"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

type lrclibResult struct {
	ID           int64  `json:"id"`
	TrackName    string `json:"trackName"`
	ArtistName   string `json:"artistName"`
	AlbumName    string `json:"albumName"`
	Duration     any    `json:"duration"`
	Instrumental bool   `json:"instrumental"`
	PlainLyrics  string `json:"plainLyrics"`
	SyncedLyrics string `json:"syncedLyrics"`
}

var syncedTimestampPattern = regexp.MustCompile(`\[[0-9]+:[0-9]+(?:\.[0-9]+)?\]\s*`)

var lyricsLookupDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "lyrics_lookup",
		Description: "Cari lirik lagu dari LRCLIB (Owner-only). Gunakan saat user meminta lirik sebuah lagu. " +
			"Jika user sedang memutar lagu, pakai judul dan artis lagu tersebut; atau isi query dengan judul/artis. " +
			"Hasil lirik harus ditampilkan sebagai teks ke user dengan awalan [TEXT_ONLY] di awal balasan supaya tidak dibacakan lewat TTS, " +
			"dan jangan mengarang lirik jika tidak ditemukan.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"query": {"type": "string", "description": "Judul dan/atau artis lagu yang dicari, misalnya 'sombr undressed'."},
				"title": {"type": "string", "description": "Judul lagu (opsional, lebih spesifik bila digabung dengan artist)."},
				"artist": {"type": "string", "description": "Nama artis (opsional)."}
			}
		}`),
	},
}

func (r *Registry) lyricsLookup(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool lyrics_lookup hanya tersedia untuk Owner")
	}
	var arguments lyricsArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	title := strings.TrimSpace(arguments.Title)
	artist := strings.TrimSpace(arguments.Artist)
	query := strings.TrimSpace(arguments.Query)
	if query == "" {
		query = strings.TrimSpace(title + " " + artist)
	}
	if query == "" {
		return "", errors.New("query atau title lirik wajib diisi")
	}
	endpoint := strings.TrimSpace(os.Getenv("KIARA_LYRICS_API_URL"))
	if endpoint == "" {
		endpoint = defaultLyricsSearchURL
	}
	parsedEndpoint, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("URL lyrics API tidak valid: %w", err)
	}
	values := parsedEndpoint.Query()
	values.Set("q", query)
	parsedEndpoint.RawQuery = values.Encode()

	requestCtx, cancel := context.WithTimeout(ctx, lyricsHTTPTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, parsedEndpoint.String(), nil)
	if err != nil {
		return "", fmt.Errorf("gagal membuat request lirik: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "kiara-agent/0.1 (https://github.com/KevinAdiwiguna/Kiara-Ai-Assistant)")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("pencarian lirik melewati batas waktu %s", lyricsHTTPTimeout)
		}
		return "", fmt.Errorf("gagal menghubungi layanan lirik: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		message := strings.TrimSpace(string(detail))
		if message == "" {
			message = response.Status
		}
		return "", fmt.Errorf("layanan lirik mengembalikan status %d: %s", response.StatusCode, message)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, lyricsMaxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("gagal membaca respons lirik: %w", err)
	}
	var results []lrclibResult
	if err := json.Unmarshal(body, &results); err != nil {
		return "", fmt.Errorf("respons layanan lirik tidak valid: %w", err)
	}
	if len(results) == 0 {
		return fmt.Sprintf("Lirik untuk %q tidak ditemukan di LRCLIB.", query), nil
	}

	var chosen *lrclibResult
	for index := range results {
		item := &results[index]
		if item.Instrumental || strings.TrimSpace(item.PlainLyrics) != "" || strings.TrimSpace(item.SyncedLyrics) != "" {
			chosen = item
			break
		}
	}
	if chosen == nil {
		chosen = &results[0]
	}
	if chosen.Instrumental {
		return fmt.Sprintf("Lagu %s oleh %s adalah lagu instrumental; tidak ada lirik.", chosen.TrackName, chosen.ArtistName), nil
	}
	lyrics := strings.TrimSpace(chosen.PlainLyrics)
	if lyrics == "" {
		lyrics = strings.TrimSpace(syncedTimestampPattern.ReplaceAllString(chosen.SyncedLyrics, ""))
	}
	if lyrics == "" {
		return fmt.Sprintf("Lirik untuk %s oleh %s tidak tersedia di LRCLIB.", chosen.TrackName, chosen.ArtistName), nil
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "Lirik dari LRCLIB:\nJudul: %s\nArtis: %s", chosen.TrackName, chosen.ArtistName)
	if album := strings.TrimSpace(chosen.AlbumName); album != "" {
		fmt.Fprintf(&builder, "\nAlbum: %s", album)
	}
	builder.WriteString("\n\n")
	builder.WriteString(lyrics)
	output := builder.String()
	runes := []rune(output)
	if len(runes) > lyricsMaxOutputRunes {
		output = string(runes[:lyricsMaxOutputRunes]) + "\n… (lirik dipotong karena terlalu panjang)"
	}
	return output, nil
}
