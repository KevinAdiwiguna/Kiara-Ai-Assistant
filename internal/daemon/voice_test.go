package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func buildVoiceWAV(sampleRate, channels, bitsPerSample, frames int) []byte {
	bytesPerSample := bitsPerSample / 8
	dataBytes := frames * channels * bytesPerSample
	buffer := make([]byte, 0, 44+dataBytes)

	buffer = append(buffer, []byte("RIFF")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(36+dataBytes))
	buffer = append(buffer, []byte("WAVE")...)
	buffer = append(buffer, []byte("fmt ")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, 16)
	buffer = binary.LittleEndian.AppendUint16(buffer, 1)
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(channels))
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(sampleRate))
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(sampleRate*channels*bytesPerSample))
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(channels*bytesPerSample))
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(bitsPerSample))
	buffer = append(buffer, []byte("data")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(dataBytes))
	buffer = append(buffer, make([]byte, dataBytes)...)
	return buffer
}

func writeVoiceFixture(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func writeVoiceScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write script %s: %v", name, err)
	}
	return path
}

func TestTranscribeAudioOverIPC(t *testing.T) {
	dir := t.TempDir()
	whisper := writeVoiceScript(t, dir, "whisper-cli", "printf 'Halo dari whisper\\n'")
	model := writeVoiceFixture(t, dir, "ggml-base-q5_1.bin", []byte("model"))
	audio := writeVoiceFixture(t, dir, "ucapan.wav", buildVoiceWAV(16000, 1, 16, 16000))

	h := newHarness(t, "", "")
	ctx := context.Background()
	if _, err := h.service.cfg.Set(ctx, config.KeySTTBinPath, whisper); err != nil {
		t.Fatalf("set stt bin: %v", err)
	}
	if _, err := h.service.cfg.Set(ctx, config.KeySTTModelPath, model); err != nil {
		t.Fatalf("set stt model: %v", err)
	}

	message, err := h.client.Call(ctx, ipc.TypeTranscribeAudio, ipc.TranscribeRequest{Path: audio}, nil)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	var payload ipc.TranscriptionPayload
	if err := message.Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Transcript.Text != "Halo dari whisper" {
		t.Errorf("unexpected transcript: %q", payload.Transcript.Text)
	}
	if payload.Transcript.AudioMS != 1000 {
		t.Errorf("unexpected audio duration: %d", payload.Transcript.AudioMS)
	}
	if payload.Transcript.Model != "ggml-base-q5_1.bin" {
		t.Errorf("unexpected model: %s", payload.Transcript.Model)
	}
}

func TestSynthesizeSpeechOverIPC(t *testing.T) {
	dir := t.TempDir()
	fixture := writeVoiceFixture(t, dir, "hasil.wav", buildVoiceWAV(24000, 1, 16, 24000))
	writeVoiceScript(t, dir, "edge-tts", fmt.Sprintf(`out=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --write-media) out="$2"; shift 2 ;;
    *) shift ;;
  esac
done
printf 'mp3' > "$out"`))
	writeVoiceScript(t, dir, "ffmpeg", fmt.Sprintf(`for last in "$@"; do :; done
cp '%s' "$last"`, fixture))

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	h := newHarness(t, "", "")
	ctx := context.Background()

	message, err := h.client.Call(ctx, ipc.TypeSynthesizeSpeech, ipc.SpeechRequest{Text: "# Halo **dunia**"}, nil)
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	var payload ipc.SpeechPayload
	if err := message.Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	speech := payload.Speech
	if speech.Engine != "edge" {
		t.Errorf("unexpected engine: %s", speech.Engine)
	}
	if speech.Voice != "id-ID-GadisNeural" {
		t.Errorf("unexpected voice: %s", speech.Voice)
	}
	if speech.SampleRate != 24000 || speech.AudioMS != 1000 {
		t.Errorf("unexpected audio metadata: %+v", speech)
	}

	generated, err := os.ReadFile(speech.Path)
	if err != nil {
		t.Fatalf("read synthesized file: %v", err)
	}
	expected, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !bytes.Equal(generated, expected) {
		t.Error("synthesized file should match the converted output")
	}
}

func TestVoiceEndpointsValidateRequests(t *testing.T) {
	h := newHarness(t, "", "")
	ctx := context.Background()

	notAudio := writeVoiceFixture(t, t.TempDir(), "catatan.txt", []byte("bukan audio"))

	cases := []struct {
		name    string
		typ     string
		payload any
		keyword string
	}{
		{"empty audio path", ipc.TypeTranscribeAudio, ipc.TranscribeRequest{}, "wajib"},
		{"missing audio", ipc.TypeTranscribeAudio, ipc.TranscribeRequest{Path: filepath.Join(t.TempDir(), "hilang.wav")}, "tidak ditemukan"},
		{"invalid audio", ipc.TypeTranscribeAudio, ipc.TranscribeRequest{Path: notAudio}, "WAV"},
		{"empty text", ipc.TypeSynthesizeSpeech, ipc.SpeechRequest{Text: "  "}, "wajib"},
		{"unknown engine", ipc.TypeSynthesizeSpeech, ipc.SpeechRequest{Text: "halo", Engine: "eleven"}, "tts_engine"},
	}

	for _, item := range cases {
		_, err := h.client.Call(ctx, item.typ, item.payload, nil)
		if err == nil {
			t.Errorf("%s: expected error", item.name)
			continue
		}
		if !strings.Contains(err.Error(), item.keyword) {
			t.Errorf("%s: error should mention %q: %v", item.name, item.keyword, err)
		}
	}
}

func TestVoiceDefaultsComeFromConfig(t *testing.T) {
	h := newHarness(t, "", "")
	ctx := context.Background()

	settings := h.service.voiceSettings(ctx)
	if settings.STTBinPath != "whisper-cli" {
		t.Errorf("unexpected stt bin default: %q", settings.STTBinPath)
	}
	if !strings.Contains(settings.STTModelPath, "ggml-base-q5_1.bin") {
		t.Errorf("unexpected stt model default: %q", settings.STTModelPath)
	}
	if settings.STTModel != "whisper-large-v3" {
		t.Errorf("unexpected stt groq model default: %q", settings.STTModel)
	}
	if settings.Engine != "edge" {
		t.Errorf("unexpected tts engine default: %q", settings.Engine)
	}
	if settings.EdgeVoice != "id-ID-GadisNeural" {
		t.Errorf("unexpected edge voice default: %q", settings.EdgeVoice)
	}
	if settings.EdgeRate != "+8%" {
		t.Errorf("unexpected edge rate default: %q", settings.EdgeRate)
	}
	if settings.EdgePitch != "+4Hz" {
		t.Errorf("unexpected edge pitch default: %q", settings.EdgePitch)
	}
}
