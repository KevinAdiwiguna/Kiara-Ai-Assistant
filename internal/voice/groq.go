package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sttEngineGroq         = "groq"
	sttAPITimeout         = 15 * time.Second
	sttRateLimitCooldown  = 60 * time.Second
	sttAuthCooldown       = 10 * time.Minute
	sttAPIResponseLimit   = 1 << 20
	defaultSTTAPIURL      = "https://api.groq.com/openai/v1/audio/transcriptions"
	defaultSTTAPIModel    = "whisper-large-v3"
	sttAPIErrorDetailSize = 512
)

var (
	errGroqRateLimited  = errors.New("groq rate limit")
	errGroqUnauthorized = errors.New("groq key tidak valid")
)

type keyPool struct {
	mu        sync.Mutex
	keys      []string
	cooldowns map[string]time.Time
	next      int
	loaded    string
}

func parseAPIKeys(raw string) []string {
	parts := strings.FieldsFunc(raw, func(char rune) bool {
		switch char {
		case ',', ';', ' ', '\t', '\n', '\r':
			return true
		default:
			return false
		}
	})
	keys := make([]string, 0, len(parts))
	for _, part := range parts {
		if key := strings.TrimSpace(part); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

func (p *keyPool) candidates(raw string, now time.Time) ([]string, int) {
	configured := parseAPIKeys(raw)
	signature := strings.Join(configured, "\x00")

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cooldowns == nil {
		p.cooldowns = make(map[string]time.Time)
	}
	if p.loaded != signature || p.keys == nil {
		p.keys = configured
		p.loaded = signature
		p.next = 0
		kept := make(map[string]time.Time, len(configured))
		for _, key := range configured {
			if until, ok := p.cooldowns[key]; ok {
				kept[key] = until
			}
		}
		p.cooldowns = kept
	}

	total := len(p.keys)
	if total == 0 {
		return nil, 0
	}

	available := make([]string, 0, total)
	for offset := 0; offset < total; offset++ {
		index := (p.next + offset) % total
		key := p.keys[index]
		if p.cooldowns[key].After(now) {
			continue
		}
		available = append(available, key)
	}
	p.next = (p.next + 1) % total
	return available, total
}

func (p *keyPool) cooldown(key string, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cooldowns == nil {
		p.cooldowns = make(map[string]time.Time)
	}
	p.cooldowns[key] = until
}

func (p *keyPool) cooldownUntil(key string) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cooldowns[key]
}

func (e *Engine) transcribeGroq(ctx context.Context, settings Settings, path string, info wavInfo, language, prompt string) (Transcript, error) {
	pool := e.pool()
	keys, total := pool.candidates(settings.STTAPIKey, time.Now())
	if total == 0 {
		return Transcript{}, errors.New("stt_api_key kosong")
	}
	if len(keys) == 0 {
		return Transcript{}, errors.New("semua API key Groq sedang cooldown")
	}

	endpoint := strings.TrimSpace(settings.STTAPIURL)
	if endpoint == "" {
		endpoint = defaultSTTAPIURL
	}
	model := strings.TrimSpace(os.Getenv("STT_MODEL"))
	if model == "" {
		model = strings.TrimSpace(settings.STTModel)
	}
	if model == "" {
		model = strings.TrimSpace(settings.STTAPIModel)
	}
	if model == "" {
		model = defaultSTTAPIModel
	}

	var lastErr error
	for _, key := range keys {
		started := time.Now()
		text, retryAfter, err := e.callGroq(ctx, endpoint, key, model, path, language, prompt)
		elapsed := time.Since(started)
		if err == nil {
			return Transcript{
				Text:      cleanTranscript(text),
				Model:     model,
				AudioMS:   info.durationMS(),
				ElapsedMS: elapsed.Milliseconds(),
			}, nil
		}

		switch {
		case errors.Is(err, errGroqRateLimited):
			pool.cooldown(key, time.Now().Add(retryAfter))
			e.warnf("API key Groq kena rate limit, cooldown %s", retryAfter.Round(time.Second))
			lastErr = err
			continue
		case errors.Is(err, errGroqUnauthorized):
			pool.cooldown(key, time.Now().Add(sttAuthCooldown))
			e.warnf("API key Groq tidak valid, cooldown %s", sttAuthCooldown)
			lastErr = err
			continue
		default:
			return Transcript{}, err
		}
	}

	if lastErr == nil {
		lastErr = errors.New("tidak ada API key Groq yang berhasil")
	}
	return Transcript{}, fmt.Errorf("semua API key Groq gagal: %w", lastErr)
}

func (e *Engine) callGroq(ctx context.Context, endpoint, key, model, path, language, prompt string) (string, time.Duration, error) {
	body, contentType, err := buildGroqBody(path, model, language, prompt)
	if err != nil {
		return "", 0, err
	}

	requestCtx, cancel := context.WithTimeout(ctx, sttAPITimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, body)
	if err != nil {
		return "", 0, fmt.Errorf("buat permintaan Groq: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept", "application/json")

	response, err := e.client().Do(request)
	if err != nil {
		return "", 0, fmt.Errorf("permintaan Groq gagal: %w", err)
	}
	defer response.Body.Close()

	switch {
	case response.StatusCode == http.StatusOK:
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, sttAPIResponseLimit)).Decode(&payload); err != nil {
			return "", 0, fmt.Errorf("baca respons Groq: %w", err)
		}
		return payload.Text, 0, nil
	case response.StatusCode == http.StatusTooManyRequests:
		return "", retryAfterDelay(response.Header.Get("Retry-After"), sttRateLimitCooldown), errGroqRateLimited
	case response.StatusCode == http.StatusUnauthorized, response.StatusCode == http.StatusForbidden:
		return "", 0, errGroqUnauthorized
	default:
		detail, _ := io.ReadAll(io.LimitReader(response.Body, sttAPIErrorDetailSize))
		message := strings.TrimSpace(string(detail))
		if message == "" {
			return "", 0, fmt.Errorf("Groq mengembalikan status %d", response.StatusCode)
		}
		return "", 0, fmt.Errorf("Groq mengembalikan status %d: %s", response.StatusCode, message)
	}
}

func buildGroqBody(path, model, language, prompt string) (*bytes.Buffer, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", fmt.Errorf("buka audio untuk Groq: %w", err)
	}
	defer file.Close()

	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return nil, "", fmt.Errorf("siapkan multipart Groq: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, "", fmt.Errorf("baca audio untuk Groq: %w", err)
	}
	fields := map[string]string{
		"model":           model,
		"response_format": "json",
		"temperature":     "0",
	}
	if trimmed := strings.TrimSpace(language); trimmed != "" {
		fields["language"] = trimmed
	}
	if trimmed := strings.TrimSpace(prompt); trimmed != "" {
		fields["prompt"] = trimmed
	}
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			return nil, "", fmt.Errorf("tulis field Groq %s: %w", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", fmt.Errorf("tutup multipart Groq: %w", err)
	}
	return body, writer.FormDataContentType(), nil
}

func retryAfterDelay(value string, fallback time.Duration) time.Duration {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}
	if seconds, err := strconv.ParseFloat(trimmed, 64); err == nil {
		if seconds <= 0 {
			return fallback
		}
		return time.Duration(seconds * float64(time.Second))
	}
	if when, err := http.ParseTime(trimmed); err == nil {
		if delay := time.Until(when); delay > 0 {
			return delay
		}
	}
	return fallback
}
