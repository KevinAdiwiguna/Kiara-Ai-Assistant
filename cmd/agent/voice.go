package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

const (
	voiceSynthesizeTimeout = 3 * time.Minute
	voiceTranscribeTimeout = 5 * time.Minute
	playbackTimeout        = 3 * time.Minute
)

func (a *App) handleVoice(ctx context.Context, rest string) error {
	action, remainder := splitCommand(rest)
	switch action {
	case "", "help":
		a.printVoiceHelp()
		return nil

	case "test":
		text := unquote(remainder)
		if text == "" {
			return errors.New(`pakai: /voice test "teks"`)
		}
		return a.voiceTest(ctx, text)

	case "transcribe":
		path := unquote(remainder)
		if path == "" {
			return errors.New("pakai: /voice transcribe <berkas.wav 16 kHz mono>")
		}
		return a.voiceTranscribe(ctx, path)

	default:
		return fmt.Errorf("subcommand voice tidak dikenal: %s (pakai /voice test atau /voice transcribe)", action)
	}
}

func (a *App) voiceTest(ctx context.Context, text string) error {
	callCtx, cancel := context.WithTimeout(ctx, voiceSynthesizeTimeout)
	defer cancel()

	message, err := a.call(callCtx, ipc.TypeSynthesizeSpeech, ipc.SpeechRequest{Text: text})
	if err != nil {
		return err
	}
	var payload ipc.SpeechPayload
	if err := message.Decode(&payload); err != nil {
		return err
	}
	speech := payload.Speech

	details := []string{"engine " + speech.Engine}
	if speech.Voice != "" {
		details = append(details, "voice "+speech.Voice)
	}
	if speech.SampleRate > 0 {
		details = append(details, fmt.Sprintf("%d Hz", speech.SampleRate))
	}
	if speech.AudioMS > 0 {
		details = append(details, fmt.Sprintf("%.1f dtk", float64(speech.AudioMS)/1000))
	}

	a.printf("%s suara dibuat %s\n", a.green("✓"), a.dim("· "+strings.Join(details, " · ")))
	a.printf("%s\n", a.dim("  berkas "+abbreviateHome(speech.Path)))

	if err := a.playAudio(ctx, speech.Path); err != nil {
		return fmt.Errorf("%w · berkas tersimpan di %s", err, speech.Path)
	}
	return nil
}

func (a *App) voiceTranscribe(ctx context.Context, rawPath string) error {
	path, err := resolveCLIPath(rawPath)
	if err != nil {
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, voiceTranscribeTimeout)
	defer cancel()

	message, err := a.call(callCtx, ipc.TypeTranscribeAudio, ipc.TranscribeRequest{Path: path})
	if err != nil {
		return err
	}
	var payload ipc.TranscriptionPayload
	if err := message.Decode(&payload); err != nil {
		return err
	}
	transcript := payload.Transcript

	text := strings.TrimSpace(transcript.Text)
	if text == "" {
		text = a.dim("(tidak ada teks terdeteksi)")
	}
	a.printf("%s %s\n", a.dim("transkrip:"), text)

	if transcript.Model != "" || transcript.AudioMS > 0 || transcript.ElapsedMS > 0 {
		details := make([]string, 0, 3)
		if transcript.Model != "" {
			details = append(details, "model "+transcript.Model)
		}
		if transcript.AudioMS > 0 {
			details = append(details, fmt.Sprintf("audio %.1f dtk", float64(transcript.AudioMS)/1000))
		}
		if transcript.ElapsedMS > 0 {
			details = append(details, fmt.Sprintf("proses %.1f dtk", float64(transcript.ElapsedMS)/1000))
		}
		a.printf("%s\n", a.dim("  "+strings.Join(details, " · ")))
	}
	return nil
}

func (a *App) playAudio(ctx context.Context, path string) error {
	player, arguments, err := detectPlayer()
	if err != nil {
		return err
	}

	a.printf("%s memutar lewat %s\n", a.cyan("▶"), a.dim(filepath.Base(player)))

	playCtx, cancel := context.WithTimeout(ctx, playbackTimeout)
	defer cancel()

	output := &bytes.Buffer{}
	command := exec.CommandContext(playCtx, player, append(arguments, path)...)
	command.Stdout = output
	command.Stderr = output

	if err := command.Run(); err != nil {
		if errors.Is(playCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("pemutaran melebihi batas waktu %s", playbackTimeout)
		}
		detail := strings.TrimSpace(output.String())
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("%s gagal memutar audio: %s", filepath.Base(player), detail)
	}
	return nil
}

func detectPlayer() (string, []string, error) {
	if path, err := exec.LookPath("pw-play"); err == nil {
		return path, nil, nil
	}
	if path, err := exec.LookPath("aplay"); err == nil {
		return path, []string{"-q"}, nil
	}
	return "", nil, errors.New("pemutar audio tidak ditemukan; instal pipewire (pw-play) atau alsa-utils (aplay)")
}

func (a *App) printVoiceHelp() {
	lines := []struct {
		usage       string
		description string
	}{
		{`/voice test "teks"`, "sintesis suara lalu putar ke speaker lokal"},
		{`/voice transcribe <berkas>`, "transkripsi WAV 16 kHz mono memakai whisper.cpp"},
	}
	var builder strings.Builder
	builder.WriteString(a.dim("VOICE"))
	builder.WriteString("\n")
	for _, item := range lines {
		fmt.Fprintf(&builder, "  %-30s %s\n", item.usage, a.dim(item.description))
	}
	a.write(builder.String())
}

func unquote(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 2 {
		return trimmed
	}
	first := trimmed[0]
	if first != '"' && first != '\'' {
		return trimmed
	}
	if trimmed[len(trimmed)-1] != first {
		return trimmed
	}
	return strings.TrimSpace(trimmed[1 : len(trimmed)-1])
}

func resolveCLIPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("path berkas wajib diisi")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menyelesaikan path: %w", err)
	}
	return absolute, nil
}
