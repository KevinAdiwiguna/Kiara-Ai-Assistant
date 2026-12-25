package voice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	sttTimeout           = 10 * time.Minute
	maxAudioBytes        = 512 << 20
	defaultSTTLanguage   = "id"
	sttEngineLocal       = "local"
	sttMinGroqDurationMS = 400
	defaultSTTPrompt     = "Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI."
)

type Transcript struct {
	Text      string `json:"text"`
	Model     string `json:"model,omitempty"`
	AudioMS   int64  `json:"audio_ms,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms,omitempty"`
}

var (
	nonSpeechPattern   = regexp.MustCompile(`(?i)\[(?:blank_audio|music|silence|inaudible|noise|applause)\]`)
	sttLanguagePattern = regexp.MustCompile(`^[a-z]{2,3}$`)
)

func normalizeSTTLanguage(raw string) string {
	value := strings.ToLower(normalizeSettingValue(raw))
	value = strings.ReplaceAll(value, "_", "-")
	if separator := strings.IndexByte(value, '-'); separator > 0 {
		value = value[:separator]
	}
	switch value {
	case "", "auto", "detect", "default", "indonesia", "indonesian", "bahasa":
		return defaultSTTLanguage
	case "english":
		return "en"
	}
	if !sttLanguagePattern.MatchString(value) {
		return defaultSTTLanguage
	}
	return value
}

func (e *Engine) Transcribe(ctx context.Context, settings Settings, rawPath string) (Transcript, error) {
	path, err := resolveInputPath(rawPath)
	if err != nil {
		return Transcript{}, err
	}

	stat, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Transcript{}, fmt.Errorf("berkas audio tidak ditemukan: %s", path)
		}
		return Transcript{}, fmt.Errorf("tidak bisa membaca berkas audio: %w", err)
	}
	if stat.IsDir() {
		return Transcript{}, fmt.Errorf("%s adalah direktori, bukan berkas audio", path)
	}
	if stat.Size() > maxAudioBytes {
		return Transcript{}, fmt.Errorf("berkas audio terlalu besar (maksimal %d MB)", maxAudioBytes/(1<<20))
	}

	info, err := inspectWAV(path)
	if err != nil {
		return Transcript{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := info.requireSpeechInput(); err != nil {
		return Transcript{}, err
	}

	language := normalizeSTTLanguage(settings.STTLanguage)
	engine := strings.ToLower(strings.TrimSpace(settings.STTEngine))
	if engine == sttEngineGroq {
		if info.DataBytes <= 0 || info.durationMS() < sttMinGroqDurationMS {
			return Transcript{Text: "", AudioMS: info.durationMS()}, nil
		}
		prompt := normalizeSettingValue(settings.STTPrompt)
		if prompt == "" {
			prompt = defaultSTTPrompt
		}
		transcript, apiErr := e.transcribeGroq(ctx, settings, path, info, language, prompt)
		if apiErr == nil {
			return transcript, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Transcript{}, ctxErr
		}
		e.warnf("Groq gagal, memakai whisper-cli lokal: %v", apiErr)
	} else if engine != "" && engine != sttEngineLocal {
		e.warnf("stt_engine %q tidak dikenal, memakai whisper-cli lokal", engine)
	}

	return e.transcribeLocal(ctx, settings, path, info, language, strings.TrimSpace(settings.STTInitialPrompt))
}

func (e *Engine) transcribeLocal(ctx context.Context, settings Settings, path string, info wavInfo, language, prompt string) (Transcript, error) {
	model, err := resolveModelPath(settings.STTModelPath, "stt_model_path")
	if err != nil {
		return Transcript{}, err
	}
	binary, err := e.resolveBinary(settings.STTBinPath, defaultSTTBinary, "instal whisper.cpp atau atur stt_bin_path")
	if err != nil {
		return Transcript{}, err
	}

	runCtx, cancel := context.WithTimeout(ctx, sttTimeout)
	defer cancel()

	arguments := []string{
		"-m", model,
		"-f", path,
		"-l", language,
		"-nt",
		"--no-prints",
	}
	if prompt != "" {
		arguments = append(arguments, "--prompt", prompt)
	}

	started := time.Now()
	stdout, stderr, runErr := e.runner.Run(runCtx, binary, arguments, "")
	elapsed := time.Since(started)

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return Transcript{}, fmt.Errorf("whisper melewati batas waktu %s", sttTimeout)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Transcript{}, ctxErr
	}
	if runErr != nil {
		return Transcript{}, runFailure("whisper", runErr, stderr)
	}

	return Transcript{
		Text:      cleanTranscript(string(stdout)),
		Model:     filepath.Base(model),
		AudioMS:   info.durationMS(),
		ElapsedMS: elapsed.Milliseconds(),
	}, nil
}

func cleanTranscript(raw string) string {
	cleaned := nonSpeechPattern.ReplaceAllString(raw, " ")
	return strings.Join(strings.Fields(cleaned), " ")
}
