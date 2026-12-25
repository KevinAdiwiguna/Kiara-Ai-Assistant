package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	cartesiaTimeout           = 30 * time.Second
	cartesiaVersion           = "2026-08-14"
	cartesiaEndpoint          = "https://api.cartesia.ai/tts/bytes"
	defaultCartesiaModel      = "sonic-3.6"
	defaultCartesiaLanguage   = "id"
	defaultCartesiaSpeed      = 1.0
	cartesiaSampleRate        = 44100
	cartesiaMaxAudioBytes     = 64 << 20
	cartesiaErrorDetailBytes  = 512
	cartesiaRateLimitCooldown = 60 * time.Second
	cartesiaAuthCooldown      = 10 * time.Minute
)

var (
	errCartesiaRateLimited  = errors.New("cartesia rate limit")
	errCartesiaUnauthorized = errors.New("cartesia key tidak valid")
	errCartesiaQuota        = errors.New("cartesia kuota habis")
)

type cartesiaOutputFormat struct {
	Container  string `json:"container"`
	Encoding   string `json:"encoding"`
	SampleRate int    `json:"sample_rate"`
}

type cartesiaGenerationConfig struct {
	Speed float64 `json:"speed"`
}

type cartesiaRequest struct {
	ModelID          string                   `json:"model_id"`
	Transcript       string                   `json:"transcript"`
	Voice            string                   `json:"voice"`
	Language         string                   `json:"language,omitempty"`
	OutputFormat     cartesiaOutputFormat     `json:"output_format"`
	GenerationConfig cartesiaGenerationConfig `json:"generation_config"`
}

type cartesiaParameters struct {
	APIKey   string
	VoiceID  string
	Model    string
	Language string
	Speed    float64
}

func resolveCartesiaParameters(settings Settings) (cartesiaParameters, error) {
	apiKey := strings.TrimSpace(settings.CartesiaAPIKey)
	if apiKey == "" {
		return cartesiaParameters{}, errors.New("tts_cartesia_api_key belum diatur")
	}
	voiceID := strings.TrimSpace(settings.CartesiaVoiceID)
	if voiceID == "" {
		return cartesiaParameters{}, errors.New("tts_cartesia_voice_id belum diatur")
	}
	model := strings.TrimSpace(settings.CartesiaModel)
	if model == "" {
		model = defaultCartesiaModel
	}
	language := normalizeSettingValue(settings.CartesiaLanguage)
	if language == "" {
		language = defaultCartesiaLanguage
	}
	speed, err := parseBoundedSetting(settings.CartesiaSpeed, "tts_cartesia_speed", defaultCartesiaSpeed, 0.6, 1.5, "0.6", "1.5")
	if err != nil {
		return cartesiaParameters{}, err
	}
	return cartesiaParameters{
		APIKey:   apiKey,
		VoiceID:  voiceID,
		Model:    model,
		Language: language,
		Speed:    speed,
	}, nil
}

func cartesiaStatusError(status int, body []byte) error {
	detail := strings.TrimSpace(string(body))
	if len(detail) > cartesiaErrorDetailBytes {
		detail = detail[:cartesiaErrorDetailBytes]
	}
	suffix := ""
	if detail != "" {
		suffix = ": " + detail
	}
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: API key Cartesia tidak valid (status 401)", errCartesiaUnauthorized)
	case http.StatusPaymentRequired:
		return fmt.Errorf("%w: kuota Cartesia habis (status 402)", errCartesiaQuota)
	case http.StatusForbidden:
		return fmt.Errorf("%w: akses atau kuota Cartesia ditolak (status 403)%s", errCartesiaQuota, suffix)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: rate limit atau kuota Cartesia habis (status 429)%s", errCartesiaRateLimited, suffix)
	case http.StatusNotFound:
		return fmt.Errorf("voice ID Cartesia tidak ditemukan (status 404)%s", suffix)
	default:
		if detail == "" {
			return fmt.Errorf("Cartesia mengembalikan status %d", status)
		}
		return fmt.Errorf("Cartesia mengembalikan status %d: %s", status, detail)
	}
}

func (e *Engine) callCartesia(ctx context.Context, key string, payload []byte) ([]byte, time.Duration, error) {
	requestCtx, cancel := context.WithTimeout(ctx, cartesiaTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, cartesiaEndpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, fmt.Errorf("buat permintaan Cartesia: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Cartesia-Version", cartesiaVersion)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "audio/wav")

	response, err := e.cartesiaHTTPClient().Do(request)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return nil, 0, fmt.Errorf("permintaan Cartesia melewati batas waktu %s", cartesiaTimeout)
		}
		return nil, 0, fmt.Errorf("permintaan Cartesia gagal: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, cartesiaErrorDetailBytes))
		retryAfter := time.Duration(0)
		if response.StatusCode == http.StatusTooManyRequests {
			retryAfter = retryAfterDelay(response.Header.Get("Retry-After"), cartesiaRateLimitCooldown)
		}
		return nil, retryAfter, cartesiaStatusError(response.StatusCode, detail)
	}

	audio, err := io.ReadAll(io.LimitReader(response.Body, cartesiaMaxAudioBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("baca audio Cartesia: %w", err)
	}
	if len(audio) == 0 {
		return nil, 0, errors.New("Cartesia mengembalikan audio kosong")
	}
	if len(audio) > cartesiaMaxAudioBytes {
		return nil, 0, errors.New("audio Cartesia terlalu besar")
	}
	return audio, 0, nil
}

// Cartesia /tts/bytes mengembalikan WAV streaming dengan ukuran RIFF/data
// 0xFFFFFFFF. Isi ukuran sebenarnya agar lolos validasi WAV dan playback lokal.
func normalizeCartesiaWAVSizes(audio []byte) []byte {
	if len(audio) < 12 || string(audio[0:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return audio
	}
	normalized := append([]byte(nil), audio...)
	binary.LittleEndian.PutUint32(normalized[4:8], uint32(len(normalized)-8))
	position := 12
	for position+8 <= len(normalized) {
		identifier := string(normalized[position : position+4])
		size := binary.LittleEndian.Uint32(normalized[position+4 : position+8])
		if identifier == "data" {
			dataOffset := position + 8
			if size == 0xFFFFFFFF || int64(dataOffset)+int64(size) > int64(len(normalized)) {
				binary.LittleEndian.PutUint32(normalized[position+4:position+8], uint32(len(normalized)-dataOffset))
			}
			break
		}
		if size == 0xFFFFFFFF {
			break
		}
		next := int64(position) + 8 + int64(size) + int64(size%2)
		if next > int64(len(normalized)) || next <= int64(position) {
			break
		}
		position = int(next)
	}
	return normalized
}

func (e *Engine) synthesizeCartesia(ctx context.Context, settings Settings, text, output string) (string, error) {
	parameters, err := resolveCartesiaParameters(settings)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(cartesiaRequest{
		ModelID:    parameters.Model,
		Transcript: text,
		Voice:      parameters.VoiceID,
		Language:   parameters.Language,
		OutputFormat: cartesiaOutputFormat{
			Container:  "wav",
			Encoding:   "pcm_s16le",
			SampleRate: cartesiaSampleRate,
		},
		GenerationConfig: cartesiaGenerationConfig{Speed: parameters.Speed},
	})
	if err != nil {
		return "", fmt.Errorf("encode permintaan Cartesia: %w", err)
	}

	pool := e.keyPoolForCartesia()
	keys, total := pool.candidates(parameters.APIKey, time.Now())
	if total == 0 {
		return "", errors.New("tts_cartesia_api_key belum diatur")
	}
	if len(keys) == 0 {
		return "", errors.New("semua API key Cartesia sedang cooldown")
	}

	var lastErr error
	for _, key := range keys {
		started := time.Now()
		audio, retryAfter, err := e.callCartesia(ctx, key, payload)
		if err == nil {
			audio = normalizeCartesiaWAVSizes(audio)
			if err := os.WriteFile(output, audio, 0o600); err != nil {
				return "", fmt.Errorf("simpan audio Cartesia: %w", err)
			}
			e.logf("cartesia selesai dalam %s", time.Since(started).Round(time.Millisecond))
			return parameters.VoiceID, nil
		}

		switch {
		case errors.Is(err, errCartesiaRateLimited):
			if retryAfter <= 0 {
				retryAfter = cartesiaRateLimitCooldown
			}
			pool.cooldown(key, time.Now().Add(retryAfter))
			e.warnf("API key Cartesia kena rate limit, cooldown %s", retryAfter.Round(time.Second))
			lastErr = err
			continue
		case errors.Is(err, errCartesiaUnauthorized), errors.Is(err, errCartesiaQuota):
			pool.cooldown(key, time.Now().Add(cartesiaAuthCooldown))
			e.warnf("API key Cartesia tidak valid atau kuota habis, cooldown %s", cartesiaAuthCooldown)
			lastErr = err
			continue
		default:
			return "", err
		}
	}

	if lastErr == nil {
		lastErr = errors.New("tidak ada API key Cartesia yang berhasil")
	}
	return "", fmt.Errorf("semua API key Cartesia gagal: %w", lastErr)
}
