package voice

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func groqAudio(t *testing.T) string {
	t.Helper()
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)
	return audio
}

func TestTranscribeGroqRotatesOnRateLimit(t *testing.T) {
	audio := groqAudio(t)

	var mu sync.Mutex
	authorizations := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authorizations = append(authorizations, r.Header.Get("Authorization"))
		mu.Unlock()

		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("file audio tidak terkirim: %v", err)
		}
		if got := r.FormValue("model"); got != "whisper-large-v3" {
			t.Errorf("model = %q", got)
		}
		if got := r.FormValue("language"); got != "id" {
			t.Errorf("language = %q", got)
		}
		if got := r.FormValue("prompt"); got != "prompt uji" {
			t.Errorf("prompt = %q", got)
		}
		if got := r.FormValue("response_format"); got != "json" {
			t.Errorf("response_format = %q", got)
		}

		if r.Header.Get("Authorization") == "Bearer key-satu" {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"halo dunia"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	settings := Settings{
		STTEngine:   "groq",
		STTAPIKey:   "key-satu, key-dua",
		STTAPIURL:   server.URL,
		STTLanguage: "id",
		STTPrompt:   "prompt uji",
	}

	transcript, err := engine.Transcribe(context.Background(), settings, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "halo dunia" {
		t.Errorf("text = %q, want halo dunia", transcript.Text)
	}
	if transcript.Model != "whisper-large-v3" {
		t.Errorf("model = %q", transcript.Model)
	}
	if len(authorizations) != 2 {
		t.Fatalf("expected 2 percobaan, got %d", len(authorizations))
	}
	if authorizations[0] != "Bearer key-satu" || authorizations[1] != "Bearer key-dua" {
		t.Errorf("urutan rotasi salah: %v", authorizations)
	}

	available, total := engine.pool().candidates(settings.STTAPIKey, time.Now())
	if total != 2 || len(available) != 1 || available[0] != "key-dua" {
		t.Errorf("key yang kena 429 harus cooldown, got %v dari %d", available, total)
	}
}

func TestTranscribeGroqAuthCooldown(t *testing.T) {
	audio := groqAudio(t)

	var mu sync.Mutex
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Authorization"))
		mu.Unlock()

		if r.Header.Get("Authorization") == "Bearer key-satu" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"teks kedua"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	settings := Settings{
		STTEngine:   "groq",
		STTAPIKey:   "key-satu,key-dua",
		STTAPIURL:   server.URL,
		STTLanguage: "id",
	}

	transcript, err := engine.Transcribe(context.Background(), settings, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "teks kedua" {
		t.Errorf("text = %q", transcript.Text)
	}
	if len(keys) != 2 {
		t.Fatalf("expected rotasi ke key kedua, got %v", keys)
	}

	until := engine.pool().cooldownUntil("key-satu")
	if time.Until(until) < 9*time.Minute {
		t.Errorf("key tidak valid harus cooldown 10 menit, sisa %s", time.Until(until))
	}
}

func TestTranscribeGroqFallsBackToLocal(t *testing.T) {
	audio := groqAudio(t)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	runner := &fakeRunner{handle: func(recordedCall) ([]byte, []byte, error) {
		return []byte("teks lokal"), nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	settings := Settings{
		STTEngine:        "groq",
		STTAPIKey:        "key-satu",
		STTAPIURL:        server.URL,
		STTLanguage:      "id",
		STTInitialPrompt: "prompt uji",
		STTModelPath:     model,
	}

	transcript, err := engine.Transcribe(context.Background(), settings, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "teks lokal" {
		t.Errorf("fallback text = %q", transcript.Text)
	}
	if transcript.Model != filepath.Base(model) {
		t.Errorf("fallback model = %q", transcript.Model)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected whisper lokal sekali, got %d", len(runner.calls))
	}
	call := runner.calls[0]
	if value := argumentValue(call.arguments, "-l"); value != "id" {
		t.Errorf("language = %q", value)
	}
	if value := argumentValue(call.arguments, "--prompt"); value != "prompt uji" {
		t.Errorf("prompt = %q", value)
	}
}

func TestTranscribeGroqWithoutKeysFallsBackToLocal(t *testing.T) {
	audio := groqAudio(t)
	model := writeFixture(t, "ggml-base-q5_1.bin", []byte("model"))

	runner := &fakeRunner{handle: func(recordedCall) ([]byte, []byte, error) {
		return []byte("teks lokal"), nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	settings := Settings{
		STTEngine:    "groq",
		STTAPIKey:    " , ",
		STTModelPath: model,
	}

	transcript, err := engine.Transcribe(context.Background(), settings, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "teks lokal" {
		t.Errorf("fallback text = %q", transcript.Text)
	}
}

func TestTranscribeGroqSendsLanguageAndTechnicalPrompt(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)
	wantPrompt := defaultSTTPrompt

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("file audio tidak terkirim: %v", err)
		}
		if got := r.FormValue("model"); got != "whisper-large-v3" {
			t.Errorf("model = %q, want whisper-large-v3", got)
		}
		if got := r.FormValue("language"); got != "id" {
			t.Errorf("language = %q, want id", got)
		}
		if got := r.FormValue("prompt"); got != wantPrompt {
			t.Errorf("prompt = %q, want %q", got, wantPrompt)
		}
		if got := r.FormValue("temperature"); got != "0" {
			t.Errorf("temperature = %q, want 0", got)
		}
		if got := r.FormValue("response_format"); got != "json" {
			t.Errorf("response_format = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"halo"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	transcript, err := engine.Transcribe(context.Background(), Settings{
		STTEngine: "groq",
		STTAPIKey: "key-satu",
		STTAPIURL: server.URL,
	}, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if transcript.Text != "halo" {
		t.Errorf("text = %q", transcript.Text)
	}
	if transcript.Model != "whisper-large-v3" {
		t.Errorf("model = %q", transcript.Model)
	}
}

func TestTranscribeGroqFallsBackToDefaultLanguageAndPrompt(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if got := r.FormValue("language"); got != "id" {
			t.Errorf("language = %q, want id", got)
		}
		if got := r.FormValue("prompt"); got != defaultSTTPrompt {
			t.Errorf("prompt = %q, want %q", got, defaultSTTPrompt)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"halo"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	if _, err := engine.Transcribe(context.Background(), Settings{
		STTEngine:   "groq",
		STTAPIKey:   "key-satu",
		STTAPIURL:   server.URL,
		STTLanguage: " '' ",
		STTPrompt:   "   ",
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
}

func TestTranscribeGroqStripsQuotesFromLanguage(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if got := r.FormValue("language"); got != "id" {
			t.Errorf("language = %q, want id after stripping quotes", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"halo"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	if _, err := engine.Transcribe(context.Background(), Settings{
		STTEngine:   "groq",
		STTAPIKey:   "key-satu",
		STTAPIURL:   server.URL,
		STTLanguage: ` "id" `,
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
}

func TestTranscribeGroqUsesEnvModelFallback(t *testing.T) {
	t.Setenv("STT_MODEL", "whisper-env-model")
	audio := filepath.Join(t.TempDir(), "ucapan.wav")
	writeWAV(t, audio, 16000, 1, 16, 16000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if got := r.FormValue("model"); got != "whisper-env-model" {
			t.Errorf("model = %q, want whisper-env-model", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"halo"}`)
	}))
	defer server.Close()
	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	if _, err := engine.Transcribe(context.Background(), Settings{
		STTEngine: "groq",
		STTAPIKey: "key-satu",
		STTAPIURL: server.URL,
	}, audio); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
}

func TestTranscribeGroqIgnoresShortAudio(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "pendek.wav")
	writeWAV(t, audio, 16000, 1, 16, 1600)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"tidak boleh dipanggil"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	transcript, err := engine.Transcribe(context.Background(), Settings{
		STTEngine: "groq",
		STTAPIKey: "key-satu",
		STTAPIURL: server.URL,
	}, audio)
	if err != nil {
		t.Fatalf("short audio should be ignored without error: %v", err)
	}
	if transcript.Text != "" {
		t.Errorf("short audio should yield empty transcript, got %q", transcript.Text)
	}
	if requests != 0 {
		t.Errorf("Groq API must not be called for short audio, got %d requests", requests)
	}
}

func TestTranscribeGroqIgnoresEmptyAudio(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "kosong.wav")
	writeWAV(t, audio, 16000, 1, 16, 0)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"tidak boleh dipanggil"}`)
	}))
	defer server.Close()

	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	transcript, err := engine.Transcribe(context.Background(), Settings{
		STTEngine: "groq",
		STTAPIKey: "key-satu",
		STTAPIURL: server.URL,
	}, audio)
	if err != nil {
		t.Fatalf("empty audio should be ignored without error: %v", err)
	}
	if transcript.Text != "" {
		t.Errorf("empty audio should yield empty transcript, got %q", transcript.Text)
	}
	if requests != 0 {
		t.Errorf("Groq API must not be called for empty audio, got %d requests", requests)
	}
}

func TestParseAPIKeys(t *testing.T) {
	keys := parseAPIKeys(" gsk-satu , ,gsk-dua,   gsk-tiga ")
	expected := []string{"gsk-satu", "gsk-dua", "gsk-tiga"}
	if len(keys) != len(expected) {
		t.Fatalf("keys = %v", keys)
	}
	for index, key := range expected {
		if keys[index] != key {
			t.Fatalf("keys = %v, want %v", keys, expected)
		}
	}
	if got := parseAPIKeys(""); len(got) != 0 {
		t.Fatalf("empty config should yield no keys, got %v", got)
	}
}

func TestRetryAfterDelay(t *testing.T) {
	fallback := 60 * time.Second
	if got := retryAfterDelay("", fallback); got != fallback {
		t.Errorf("empty = %s", got)
	}
	if got := retryAfterDelay("15", fallback); got != 15*time.Second {
		t.Errorf("seconds = %s", got)
	}
	if got := retryAfterDelay("2.5", fallback); got != 2500*time.Millisecond {
		t.Errorf("float seconds = %s", got)
	}
	if got := retryAfterDelay("0", fallback); got != fallback {
		t.Errorf("zero = %s", got)
	}
	if got := retryAfterDelay("bukan-angka", fallback); got != fallback {
		t.Errorf("invalid = %s", got)
	}
}
