package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ttsTimeout                 = 2 * time.Minute
	edgeTimeout                = 10 * time.Second
	elevenLabsTimeout          = 30 * time.Second
	maxSpeechRunes             = 5000
	defaultEdgeVoice           = "id-ID-GadisNeural"
	defaultEdgeRate            = "+8%"
	defaultEdgePitch           = "+4Hz"
	defaultElevenLabsModel     = "eleven_flash_v2_5"
	defaultElevenLabsStability = 0.45
	defaultElevenSimilarity    = 0.80
	defaultElevenLabsSpeed     = 1.05
	defaultElevenLabsStyle     = 0.0
	edgeAudioPattern           = "edge-*.mp3"
	elevenAudioPattern         = "eleven-*.mp3"
	edgeSampleRate             = 24000
	elevenLabsSampleRate       = 44100
	edgeChannels               = 1
	elevenMaxAudioBytes        = 64 << 20
	elevenErrorDetailBytes     = 512
	defaultFFmpegCommand       = "ffmpeg"
	elevenLabsEndpoint         = "https://api.elevenlabs.io/v1/text-to-speech/"
)

type Speech struct {
	Path       string `json:"path"`
	Engine     string `json:"engine"`
	Voice      string `json:"voice,omitempty"`
	AudioMS    int64  `json:"audio_ms,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
}

func (e *Engine) Synthesize(ctx context.Context, settings Settings, text, engineOverride string) (speech Speech, err error) {
	cleaned := SanitizeMarkdown(text)
	if cleaned == "" {
		return Speech{}, errors.New("teks kosong setelah pembersihan markdown")
	}
	if utf8.RuneCountInString(cleaned) > maxSpeechRunes {
		return Speech{}, fmt.Errorf("teks terlalu panjang untuk disintesis (maksimal %d karakter)", maxSpeechRunes)
	}

	engine, err := selectEngine(settings, engineOverride)
	if err != nil {
		return Speech{}, err
	}

	output, err := e.tempOutput()
	if err != nil {
		return Speech{}, err
	}
	defer func() {
		if err != nil {
			os.Remove(output)
		}
	}()

	var voice string
	switch engine {
	case engineEdge:
		voice, err = e.synthesizeEdge(ctx, settings, cleaned, output)
	case engineElevenLabs:
		voice, err = e.synthesizeElevenLabs(ctx, settings, cleaned, output)
	case engineCartesia:
		voice, err = e.synthesizeCartesia(ctx, settings, cleaned, output)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Speech{}, ctxErr
		}
		e.warnf("%s gagal: %v", engine, err)
		return Speech{}, err
	}

	info, inspectErr := inspectWAV(output)
	if inspectErr != nil {
		err = fmt.Errorf("hasil audio tidak valid: %w", inspectErr)
		return Speech{}, err
	}

	return Speech{
		Path:       output,
		Engine:     engine,
		Voice:      voice,
		AudioMS:    info.durationMS(),
		SampleRate: info.SampleRate,
	}, nil
}

func selectEngine(settings Settings, override string) (string, error) {
	source := strings.TrimSpace(override)
	if source == "" {
		source = settings.Engine
	}
	return normalizeEngine(source)
}

func (e *Engine) synthesizeEdge(ctx context.Context, settings Settings, text, output string) (string, error) {
	binary, err := e.resolveBinary("", defaultEdgeBinary, "instal edge-tts (pipx install edge-tts) atau pastikan perintah edge-tts ada di PATH")
	if err != nil {
		return "", err
	}

	voice := strings.TrimSpace(settings.EdgeVoice)
	if voice == "" {
		voice = defaultEdgeVoice
	}
	rate := strings.TrimSpace(settings.EdgeRate)
	if rate == "" {
		rate = defaultEdgeRate
	}
	pitch := strings.TrimSpace(settings.EdgePitch)
	if pitch == "" {
		pitch = defaultEdgePitch
	}

	media, err := e.tempFile(edgeAudioPattern)
	if err != nil {
		return "", err
	}
	defer os.Remove(media)

	runCtx, cancel := context.WithTimeout(ctx, edgeTimeout)
	defer cancel()

	arguments := []string{
		"--voice", voice,
		"--rate", rate,
		"--pitch", pitch,
		"--text", text,
		"--write-media", media,
	}

	_, stderr, runErr := e.runner.Run(runCtx, binary, arguments, "")
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("edge-tts melewati batas waktu %s", edgeTimeout)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if runErr != nil {
		return "", runFailure("edge-tts", runErr, stderr)
	}
	if err := ensureOutput(media); err != nil {
		return "", err
	}
	if err := e.convertToWAV(ctx, media, output, edgeSampleRate); err != nil {
		return "", err
	}
	return voice, nil
}

type elevenLabsVoiceSettings struct {
	Stability       float64 `json:"stability"`
	SimilarityBoost float64 `json:"similarity_boost"`
	Style           float64 `json:"style"`
	UseSpeakerBoost bool    `json:"use_speaker_boost"`
	Speed           float64 `json:"speed"`
}

type elevenLabsRequest struct {
	Text          string                  `json:"text"`
	ModelID       string                  `json:"model_id"`
	LanguageCode  string                  `json:"language_code,omitempty"`
	VoiceSettings elevenLabsVoiceSettings `json:"voice_settings"`
}

type elevenLabsParameters struct {
	APIKey     string
	VoiceID    string
	Model      string
	Language   string
	Stability  float64
	Similarity float64
	Style      float64
	Speed      float64
}

func parseBoundedSetting(raw, key string, fallback, minimum, maximum float64, minimumLabel, maximumLabel string) (float64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || value < minimum || value > maximum {
		return 0, fmt.Errorf("%s harus berupa angka antara %s dan %s", key, minimumLabel, maximumLabel)
	}
	return value, nil
}

func resolveElevenLabsParameters(settings Settings) (elevenLabsParameters, error) {
	apiKey := strings.TrimSpace(settings.ElevenLabsAPIKey)
	if apiKey == "" {
		return elevenLabsParameters{}, errors.New("tts_elevenlabs_api_key belum diatur")
	}
	voiceID := strings.TrimSpace(settings.ElevenLabsVoiceID)
	if voiceID == "" {
		return elevenLabsParameters{}, errors.New("tts_elevenlabs_voice_id belum diatur")
	}
	model := strings.TrimSpace(settings.ElevenLabsModel)
	if model == "" {
		model = defaultElevenLabsModel
	}
	stability, err := parseBoundedSetting(settings.ElevenLabsStability, "tts_elevenlabs_stability", defaultElevenLabsStability, 0, 1, "0.0", "1.0")
	if err != nil {
		return elevenLabsParameters{}, err
	}
	similarity, err := parseBoundedSetting(settings.ElevenLabsSimilarity, "tts_elevenlabs_similarity", defaultElevenSimilarity, 0, 1, "0.0", "1.0")
	if err != nil {
		return elevenLabsParameters{}, err
	}
	speed, err := parseBoundedSetting(settings.ElevenLabsSpeed, "tts_elevenlabs_speed", defaultElevenLabsSpeed, 0.7, 1.2, "0.7", "1.2")
	if err != nil {
		return elevenLabsParameters{}, err
	}
	style, err := parseBoundedSetting(settings.ElevenLabsStyle, "tts_elevenlabs_style", defaultElevenLabsStyle, 0, 1, "0.0", "1.0")
	if err != nil {
		return elevenLabsParameters{}, err
	}
	language := normalizeSettingValue(settings.ElevenLabsLanguage)
	if strings.EqualFold(model, "eleven_multilingual_v2") {
		language = ""
	}
	return elevenLabsParameters{
		APIKey:     apiKey,
		VoiceID:    voiceID,
		Model:      model,
		Language:   language,
		Stability:  stability,
		Similarity: similarity,
		Style:      style,
		Speed:      speed,
	}, nil
}

func elevenLabsStatusError(status int, body []byte) error {
	detail := strings.TrimSpace(string(body))
	if len(detail) > elevenErrorDetailBytes {
		detail = detail[:elevenErrorDetailBytes]
	}
	switch status {
	case http.StatusUnauthorized:
		return errors.New("ElevenLabs API key tidak valid (status 401)")
	case http.StatusPaymentRequired, http.StatusForbidden:
		return fmt.Errorf("ElevenLabs API key tidak diizinkan atau kuota habis (status %d)", status)
	case http.StatusTooManyRequests:
		return errors.New("ElevenLabs rate limit atau kuota habis (status 429)")
	case http.StatusNotFound:
		return errors.New("ElevenLabs voice ID tidak ditemukan (status 404)")
	default:
		if detail == "" {
			return fmt.Errorf("ElevenLabs mengembalikan status %d", status)
		}
		return fmt.Errorf("ElevenLabs mengembalikan status %d: %s", status, detail)
	}
}

func (e *Engine) synthesizeElevenLabs(ctx context.Context, settings Settings, text, output string) (string, error) {
	parameters, err := resolveElevenLabsParameters(settings)
	if err != nil {
		return "", err
	}

	payload, err := json.Marshal(elevenLabsRequest{
		Text:         text,
		ModelID:      parameters.Model,
		LanguageCode: parameters.Language,
		VoiceSettings: elevenLabsVoiceSettings{
			Stability:       parameters.Stability,
			SimilarityBoost: parameters.Similarity,
			Style:           parameters.Style,
			UseSpeakerBoost: true,
			Speed:           parameters.Speed,
		},
	})
	if err != nil {
		return "", fmt.Errorf("encode permintaan ElevenLabs: %w", err)
	}

	endpoint := elevenLabsEndpoint + url.PathEscape(parameters.VoiceID) + "?output_format=mp3_44100_128"
	requestCtx, cancel := context.WithTimeout(ctx, elevenLabsTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, strings.NewReader(string(payload)))
	if err != nil {
		return "", fmt.Errorf("buat permintaan ElevenLabs: %w", err)
	}
	request.Header.Set("xi-api-key", parameters.APIKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "audio/mpeg")

	started := time.Now()
	response, err := e.elevenHTTPClient().Do(request)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("permintaan ElevenLabs melewati batas waktu %s", elevenLabsTimeout)
		}
		return "", fmt.Errorf("permintaan ElevenLabs gagal: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, elevenErrorDetailBytes))
		return "", elevenLabsStatusError(response.StatusCode, detail)
	}

	audio, err := io.ReadAll(io.LimitReader(response.Body, elevenMaxAudioBytes+1))
	if err != nil {
		return "", fmt.Errorf("baca audio ElevenLabs: %w", err)
	}
	if len(audio) == 0 {
		return "", errors.New("ElevenLabs mengembalikan audio kosong")
	}
	if len(audio) > elevenMaxAudioBytes {
		return "", errors.New("audio ElevenLabs terlalu besar")
	}

	media, err := e.tempFile(elevenAudioPattern)
	if err != nil {
		return "", err
	}
	defer os.Remove(media)
	if err := os.WriteFile(media, audio, 0o600); err != nil {
		return "", fmt.Errorf("simpan audio ElevenLabs: %w", err)
	}
	if err := e.convertToWAV(ctx, media, output, elevenLabsSampleRate); err != nil {
		return "", err
	}
	e.logf("elevenlabs selesai dalam %s", time.Since(started).Round(time.Millisecond))
	return parameters.VoiceID, nil
}

func (e *Engine) convertToWAV(ctx context.Context, input, output string, sampleRate int) error {
	binary, err := e.resolveBinary("", defaultFFmpegCommand, "instal ffmpeg untuk konversi audio edge-tts")
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithTimeout(ctx, ttsTimeout)
	defer cancel()

	arguments := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-i", input,
		"-ar", strconv.Itoa(sampleRate),
		"-ac", strconv.Itoa(edgeChannels),
		"-c:a", "pcm_s16le",
		output,
	}

	_, stderr, runErr := e.runner.Run(runCtx, binary, arguments, "")
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		os.Remove(output)
		return fmt.Errorf("ffmpeg melewati batas waktu %s", ttsTimeout)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		os.Remove(output)
		return ctxErr
	}
	if runErr != nil {
		os.Remove(output)
		return runFailure("ffmpeg", runErr, stderr)
	}
	if err := ensureOutput(output); err != nil {
		os.Remove(output)
		return err
	}
	return nil
}
