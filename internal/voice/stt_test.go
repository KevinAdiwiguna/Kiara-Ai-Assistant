package voice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recordedCall struct {
	binary    string
	arguments []string
	stdin     string
}

type fakeRunner struct {
	calls  []recordedCall
	handle func(call recordedCall) ([]byte, []byte, error)
}

func (f *fakeRunner) Run(_ context.Context, binary string, arguments []string, stdin string) ([]byte, []byte, error) {
	call := recordedCall{
		binary:    binary,
		arguments: append([]string(nil), arguments...),
		stdin:     stdin,
	}
	f.calls = append(f.calls, call)
	if f.handle == nil {
		return nil, nil, nil
	}
	return f.handle(call)
}

func stubLookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func missingLookPath(name string) (string, error) {
	return "", errors.New("binary tidak ditemukan")
}

func argumentValue(arguments []string, name string) string {
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == name {
			return arguments[index+1]
		}
	}
	return ""
}

func TestTranscribeSuccess(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	runner := &fakeRunner{handle: func(recordedCall) ([]byte, []byte, error) {
		return []byte("Halo dunia\n[BLANK_AUDIO]\n"), nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	transcript, err := engine.Transcribe(context.Background(), Settings{
		STTBinPath:   "whisper-cli",
		STTModelPath: model,
	}, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "Halo dunia" {
		t.Errorf("unexpected text: %q", transcript.Text)
	}
	if transcript.AudioMS != 1000 {
		t.Errorf("unexpected audio duration: %d", transcript.AudioMS)
	}
	if transcript.Model != "ggml-base-q5_1.bin" {
		t.Errorf("unexpected model: %s", transcript.Model)
	}

	if len(runner.calls) != 1 {
		t.Fatalf("expected one call, got %d", len(runner.calls))
	}
	call := runner.calls[0]
	if call.binary != "/usr/bin/whisper-cli" {
		t.Errorf("unexpected binary: %s", call.binary)
	}
	expected := []string{"-m", model, "-f", audio, "-l", "id", "-nt", "--no-prints"}
	if strings.Join(call.arguments, " ") != strings.Join(expected, " ") {
		t.Errorf("unexpected arguments: %v", call.arguments)
	}
	if call.stdin != "" {
		t.Errorf("whisper should not receive stdin, got %q", call.stdin)
	}
}

func TestTranscribeUsesLanguageAndPrompt(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	prompt := "Percakapan santai bahasa Indonesia dan istilah teknis pemrograman."

	if _, err := engine.Transcribe(context.Background(), Settings{
		STTModelPath:     model,
		STTLanguage:      "id",
		STTInitialPrompt: prompt,
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	call := runner.calls[0]
	if value := argumentValue(call.arguments, "-l"); value != "id" {
		t.Errorf("language = %q, want id", value)
	}
	if value := argumentValue(call.arguments, "--prompt"); value != prompt {
		t.Errorf("prompt = %q, want %q", value, prompt)
	}
	if strings.Contains(strings.Join(call.arguments, " "), "auto") {
		t.Errorf("whisper must not use auto language detection: %v", call.arguments)
	}
}

func TestTranscribeSkipsEmptyPrompt(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	if _, err := engine.Transcribe(context.Background(), Settings{
		STTModelPath: model,
		STTLanguage:  "  ",
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	call := runner.calls[0]
	if value := argumentValue(call.arguments, "-l"); value != "id" {
		t.Errorf("blank language should fall back to id, got %q", value)
	}
	if strings.Contains(strings.Join(call.arguments, " "), "--prompt") {
		t.Errorf("empty prompt should not be sent: %v", call.arguments)
	}
}

func TestTranscribeDefaultsBinary(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "ggml-small-q5_1.bin", []byte("model"))

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	if _, err := engine.Transcribe(context.Background(), Settings{STTModelPath: model}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if runner.calls[0].binary != "/usr/bin/whisper-cli" {
		t.Errorf("unexpected binary: %s", runner.calls[0].binary)
	}
}

func TestTranscribeRejectsWrongAudioFormat(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "stereo.wav")
	writeWAV(t, audio, 48000, 2, 16, 4800)
	model := writeFixture(t, "model.bin", []byte("model"))

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	_, err := engine.Transcribe(context.Background(), Settings{STTModelPath: model}, audio)
	if err == nil {
		t.Fatal("expected format error")
	}
	if !strings.Contains(err.Error(), "16 kHz") {
		t.Errorf("unexpected error: %v", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("whisper should not run for invalid audio")
	}
}

func TestTranscribeRejectsMissingFiles(t *testing.T) {
	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)

	if _, err := engine.Transcribe(context.Background(), Settings{STTModelPath: filepath.Join(t.TempDir(), "hilang.bin")}, audio); err == nil {
		t.Fatal("expected missing model error")
	} else if !strings.Contains(err.Error(), "stt_model_path") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := engine.Transcribe(context.Background(), Settings{STTModelPath: writeFixture(t, "m.bin", []byte("m"))}, filepath.Join(t.TempDir(), "tidak-ada.wav")); err == nil {
		t.Fatal("expected missing audio error")
	}

	if _, err := engine.Transcribe(context.Background(), Settings{STTModelPath: ""}, audio); err == nil {
		t.Fatal("expected empty model error")
	}
}

func TestTranscribeReportsRunnerFailure(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "model.bin", []byte("model"))

	runner := &fakeRunner{handle: func(recordedCall) ([]byte, []byte, error) {
		return nil, []byte("error: model tidak cocok\nbaris kedua"), errors.New("exit status 1")
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	_, err := engine.Transcribe(context.Background(), Settings{STTModelPath: model}, audio)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "whisper gagal") || !strings.Contains(err.Error(), "model tidak cocok") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestTranscribeReportsMissingBinary(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "model.bin", []byte("model"))

	engine := &Engine{runner: &fakeRunner{}, lookPath: missingLookPath}
	_, err := engine.Transcribe(context.Background(), Settings{STTModelPath: model}, audio)
	if err == nil {
		t.Fatal("expected binary error")
	}
	if !strings.Contains(err.Error(), "stt_bin_path") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestNormalizeSTTLanguage(t *testing.T) {
	cases := map[string]string{
		"":            "id",
		"  ":          "id",
		"auto":        "id",
		" AUTO ":      "id",
		"detect":      "id",
		"indonesia":   "id",
		"id-ID":       "id",
		` "id" `:      "id",
		"en-US":       "en",
		"english":     "en",
		"jv":          "jv",
		"tidak valid": "id",
	}
	for input, expected := range cases {
		if got := normalizeSTTLanguage(input); got != expected {
			t.Errorf("normalizeSTTLanguage(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestTranscribeLocksAutoLanguageToIndonesian(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	if _, err := engine.Transcribe(context.Background(), Settings{
		STTModelPath: model,
		STTLanguage:  "auto",
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if value := argumentValue(runner.calls[0].arguments, "-l"); value != "id" {
		t.Errorf("language = %q, want id", value)
	}
}

func TestCleanTranscript(t *testing.T) {
	cases := map[string]string{
		"  Halo   dunia \n":            "Halo dunia",
		"[MUSIC] halo [silence] dunia": "halo dunia",
		"baris satu\nbaris dua\n":      "baris satu baris dua",
		"[BLANK_AUDIO]":                "",
	}
	for input, expected := range cases {
		if result := cleanTranscript(input); result != expected {
			t.Errorf("cleanTranscript(%q) = %q, want %q", input, result, expected)
		}
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	expanded, err := expandHome("~/model.bin")
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	if expanded != filepath.Join(home, "model.bin") {
		t.Errorf("unexpected expansion: %s", expanded)
	}
	if _, err := expandHome("~lain/model.bin"); err == nil {
		t.Error("expected error for ~user expansion")
	}

	file := writeFixture(t, "berkas.txt", []byte("x"))
	info, err := os.Stat(file)
	if err != nil || info.Size() != 1 {
		t.Fatalf("fixture: %v", err)
	}
}
