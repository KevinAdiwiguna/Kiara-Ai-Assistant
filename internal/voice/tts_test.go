package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSynthesizeEdgeDefaults(t *testing.T) {
	var mediaPath string
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			mediaPath = argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(mediaPath, []byte("mp3-data"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
			return nil, nil, nil
		}
		output := call.arguments[len(call.arguments)-1]
		if err := os.WriteFile(output, buildWAV(24000, 1, 16, 24000), 0o644); err != nil {
			t.Errorf("write converted wav: %v", err)
		}
		return nil, nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	defer engine.Close()

	speech, err := engine.Synthesize(context.Background(), Settings{
		Engine: "edge",
	}, "Halo **dunia**, kunjungi https://example.com", "")
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if speech.Engine != engineEdge {
		t.Errorf("unexpected engine: %s", speech.Engine)
	}
	if speech.Voice != defaultEdgeVoice {
		t.Errorf("unexpected voice: %s", speech.Voice)
	}
	if speech.SampleRate != 24000 || speech.AudioMS != 1000 {
		t.Errorf("unexpected audio metadata: %+v", speech)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("expected edge-tts and ffmpeg calls, got %d", len(runner.calls))
	}

	edgeCall := runner.calls[0]
	if filepath.Base(edgeCall.binary) != "edge-tts" {
		t.Errorf("unexpected binary: %s", edgeCall.binary)
	}
	if argumentValue(edgeCall.arguments, "--voice") != "id-ID-GadisNeural" {
		t.Errorf("unexpected voice argument: %v", edgeCall.arguments)
	}
	if argumentValue(edgeCall.arguments, "--rate") != "+8%" {
		t.Errorf("unexpected rate argument: %v", edgeCall.arguments)
	}
	if argumentValue(edgeCall.arguments, "--pitch") != "+4Hz" {
		t.Errorf("unexpected pitch argument: %v", edgeCall.arguments)
	}
	if argumentValue(edgeCall.arguments, "--text") != "Halo dunia, kunjungi" {
		t.Errorf("unexpected text argument: %v", edgeCall.arguments)
	}

	convertCall := runner.calls[1]
	if filepath.Base(convertCall.binary) != "ffmpeg" {
		t.Errorf("unexpected converter: %s", convertCall.binary)
	}
	if argumentValue(convertCall.arguments, "-ar") != "24000" || argumentValue(convertCall.arguments, "-ac") != "1" {
		t.Errorf("conversion should target 24000 mono: %v", convertCall.arguments)
	}
	if argumentValue(convertCall.arguments, "-c:a") != "pcm_s16le" {
		t.Errorf("conversion should produce PCM wav: %v", convertCall.arguments)
	}
	if argumentValue(convertCall.arguments, "-i") != mediaPath {
		t.Errorf("conversion should read the edge mp3: %v", convertCall.arguments)
	}
	if _, err := os.Stat(mediaPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("edge mp3 should be removed, stat err: %v", err)
	}
}

func TestSynthesizeEdgeCustomSettings(t *testing.T) {
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			media := argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(media, []byte("mp3"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
			return nil, nil, nil
		}
		output := call.arguments[len(call.arguments)-1]
		if err := os.WriteFile(output, buildWAV(24000, 1, 16, 12000), 0o644); err != nil {
			t.Errorf("write wav: %v", err)
		}
		return nil, nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	defer engine.Close()

	speech, err := engine.Synthesize(context.Background(), Settings{
		Engine:    "edge",
		EdgeVoice: "id-ID-ArdiNeural",
		EdgeRate:  "+12%",
		EdgePitch: "-2Hz",
	}, "Halo dunia", "")
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if speech.Voice != "id-ID-ArdiNeural" {
		t.Errorf("unexpected voice: %s", speech.Voice)
	}
	edgeCall := runner.calls[0]
	if argumentValue(edgeCall.arguments, "--voice") != "id-ID-ArdiNeural" {
		t.Errorf("custom voice not forwarded: %v", edgeCall.arguments)
	}
	if argumentValue(edgeCall.arguments, "--rate") != "+12%" {
		t.Errorf("custom rate not forwarded: %v", edgeCall.arguments)
	}
	if argumentValue(edgeCall.arguments, "--pitch") != "-2Hz" {
		t.Errorf("custom pitch not forwarded: %v", edgeCall.arguments)
	}
}

func TestSynthesizeEdgeFailureDoesNotRunLocalEngines(t *testing.T) {
	var warnings bytes.Buffer
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) != "edge-tts" {
			t.Errorf("local engine must not run after edge failure: %s %v", call.binary, call.arguments)
		}
		return nil, []byte("Tidak bisa menghubungi server edge"), errors.New("exit status 1")
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath, logger: log.New(&warnings, "", 0)}
	defer engine.Close()

	speech, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "Halo dunia", "")
	if err == nil {
		t.Fatalf("expected edge failure, got %+v", speech)
	}
	if len(runner.calls) != 1 {
		t.Errorf("only edge-tts should be invoked, got %+v", runner.calls)
	}
	if !strings.Contains(err.Error(), "edge-tts gagal") {
		t.Errorf("unexpected error: %v", err)
	}
	if !strings.Contains(warnings.String(), "edge-tts gagal") {
		t.Errorf("expected warning log, got %q", warnings.String())
	}
}

func TestSynthesizeEdgeConversionFailure(t *testing.T) {
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			media := argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(media, []byte("mp3"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
			return nil, nil, nil
		}
		return nil, []byte("Invalid data found when processing input"), errors.New("exit status 1")
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	defer engine.Close()

	_, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "Halo dunia", "")
	if err == nil {
		t.Fatal("expected ffmpeg failure")
	}
	if !strings.Contains(err.Error(), "ffmpeg gagal") {
		t.Errorf("unexpected error: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Errorf("expected edge-tts and ffmpeg only, got %d", len(runner.calls))
	}
}

func TestSynthesizeValidation(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		engine   string
		settings Settings
		keyword  string
	}{
		{"empty text", "   ", "", Settings{Engine: "edge"}, "kosong"},
		{"markdown only", "***", "", Settings{Engine: "edge"}, "kosong"},
		{"unsupported piper", "halo", "", Settings{Engine: "piper"}, "tts_engine"},
		{"unsupported instabox", "halo", "", Settings{Engine: "instabox"}, "tts_engine"},
		{"unsupported override", "halo", "kokoro", Settings{Engine: "edge"}, "tts_engine"},
		{"too long", strings.Repeat("a", maxSpeechRunes+1), "", Settings{Engine: "edge"}, "terlalu panjang"},
	}

	runner := &fakeRunner{}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	defer engine.Close()

	for _, item := range cases {
		_, err := engine.Synthesize(context.Background(), item.settings, item.text, item.engine)
		if err == nil {
			t.Errorf("%s: expected error", item.name)
			continue
		}
		if !strings.Contains(err.Error(), item.keyword) {
			t.Errorf("%s: error should mention %q: %v", item.name, item.keyword, err)
		}
	}
	if len(runner.calls) != 0 {
		t.Errorf("no binaries should run for invalid requests, got %d calls", len(runner.calls))
	}
}

func TestSynthesizeReportsMissingEdgeBinary(t *testing.T) {
	engine := &Engine{runner: &fakeRunner{}, lookPath: missingLookPath}
	defer engine.Close()

	_, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "halo", "")
	if err == nil {
		t.Fatal("expected binary error")
	}
	if !strings.Contains(err.Error(), "edge-tts") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSynthesizeReportsMissingFFmpeg(t *testing.T) {
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			media := argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(media, []byte("mp3"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
		}
		return nil, nil, nil
	}}
	engine := &Engine{
		runner: runner,
		lookPath: func(name string) (string, error) {
			if name == "ffmpeg" {
				return "", errors.New("tidak ada")
			}
			return "/usr/bin/" + name, nil
		},
	}
	defer engine.Close()

	_, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "halo", "")
	if err == nil {
		t.Fatal("expected ffmpeg error")
	}
	if !strings.Contains(err.Error(), "ffmpeg") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSynthesizeRequiresOutputFile(t *testing.T) {
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			media := argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(media, []byte("mp3"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
		}
		return nil, nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}
	defer engine.Close()

	_, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "halo", "")
	if err == nil {
		t.Fatal("expected missing output error")
	}
	if !strings.Contains(err.Error(), "tidak menghasilkan") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSynthesizeCleansUpOnClose(t *testing.T) {
	runner := &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) == "edge-tts" {
			media := argumentValue(call.arguments, "--write-media")
			if err := os.WriteFile(media, []byte("mp3"), 0o644); err != nil {
				t.Errorf("write edge mp3: %v", err)
			}
			return nil, nil, nil
		}
		output := call.arguments[len(call.arguments)-1]
		if err := os.WriteFile(output, buildWAV(24000, 1, 16, 2400), 0o644); err != nil {
			t.Errorf("write wav: %v", err)
		}
		return nil, nil, nil
	}}
	engine := &Engine{runner: runner, lookPath: stubLookPath}

	speech, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "halo dunia", "")
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	dir := filepath.Dir(speech.Path)

	if err := engine.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp dir should be removed, stat err: %v", err)
	}
	if err := engine.Close(); err != nil {
		t.Errorf("second close should be a no-op: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func elevenAudioRunner(t *testing.T) *fakeRunner {
	t.Helper()
	return &fakeRunner{handle: func(call recordedCall) ([]byte, []byte, error) {
		if filepath.Base(call.binary) != "ffmpeg" {
			t.Errorf("unexpected binary for elevenlabs: %s %v", call.binary, call.arguments)
		}
		if argumentValue(call.arguments, "-ar") != "44100" {
			t.Errorf("elevenlabs conversion should use 44100 Hz: %v", call.arguments)
		}
		output := call.arguments[len(call.arguments)-1]
		if err := os.WriteFile(output, buildWAV(44100, 1, 16, 44100), 0o644); err != nil {
			t.Errorf("write converted wav: %v", err)
		}
		return nil, nil, nil
	}}
}

func TestSynthesizeElevenLabs(t *testing.T) {
	var method, requestURL, apiKey, contentType, rawBody string
	var body elevenLabsRequest
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		method = request.Method
		requestURL = request.URL.String()
		apiKey = request.Header.Get("xi-api-key")
		contentType = request.Header.Get("Content-Type")
		data, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		rawBody = string(data)
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"audio/mpeg"}},
			Body:       io.NopCloser(bytes.NewReader([]byte("mp3-audio"))),
			Request:    request,
		}, nil
	})
	runner := elevenAudioRunner(t)
	engine := &Engine{
		runner:       runner,
		lookPath:     stubLookPath,
		elevenClient: &http.Client{Transport: transport},
	}

	speech, err := engine.Synthesize(context.Background(), Settings{
		Engine:             "elevenlabs",
		ElevenLabsAPIKey:   "key-rahasia",
		ElevenLabsVoiceID:  "voice-123",
		ElevenLabsLanguage: " '' ",
	}, "Halo dunia", "")
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if method != http.MethodPost {
		t.Errorf("method = %s", method)
	}
	if requestURL != "https://api.elevenlabs.io/v1/text-to-speech/voice-123?output_format=mp3_44100_128" {
		t.Errorf("url = %s", requestURL)
	}
	if apiKey != "key-rahasia" {
		t.Errorf("xi-api-key = %q", apiKey)
	}
	if contentType != "application/json" {
		t.Errorf("content-type = %q", contentType)
	}
	if body.Text != "Halo dunia" {
		t.Errorf("text = %q", body.Text)
	}
	if body.ModelID != "eleven_flash_v2_5" {
		t.Errorf("model_id = %q", body.ModelID)
	}
	if strings.Contains(rawBody, `"language_code"`) {
		t.Errorf("language_code should be omitted when empty: %s", rawBody)
	}
	if body.VoiceSettings.Stability != 0.45 || body.VoiceSettings.SimilarityBoost != 0.8 || body.VoiceSettings.Speed != 1.05 {
		t.Errorf("unexpected voice settings: %+v", body.VoiceSettings)
	}
	if body.VoiceSettings.Style != 0 {
		t.Errorf("default style = %v, want 0", body.VoiceSettings.Style)
	}
	if !body.VoiceSettings.UseSpeakerBoost {
		t.Error("use_speaker_boost should be true")
	}
	if !strings.Contains(rawBody, `"use_speaker_boost":true`) || !strings.Contains(rawBody, `"style":0`) {
		t.Errorf("body should include speaker boost and style: %s", rawBody)
	}
	if speech.Engine != engineElevenLabs {
		t.Errorf("engine = %s", speech.Engine)
	}
	if speech.Voice != "voice-123" {
		t.Errorf("voice = %s", speech.Voice)
	}
	if speech.SampleRate != 44100 || speech.AudioMS != 1000 {
		t.Errorf("unexpected speech metadata: %+v", speech)
	}
	if len(runner.calls) != 1 || filepath.Base(runner.calls[0].binary) != "ffmpeg" {
		t.Errorf("expected only ffmpeg conversion, got %+v", runner.calls)
	}
}

func TestSynthesizeElevenLabsCustomSettings(t *testing.T) {
	var body elevenLabsRequest
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader([]byte("mp3"))),
			Request:    request,
		}, nil
	})
	engine := &Engine{
		runner:       elevenAudioRunner(t),
		lookPath:     stubLookPath,
		elevenClient: &http.Client{Transport: transport},
	}
	if _, err := engine.Synthesize(context.Background(), Settings{
		Engine:               "elevenlabs",
		ElevenLabsAPIKey:     "key",
		ElevenLabsVoiceID:    "voice",
		ElevenLabsModel:      "eleven_turbo_v2_5",
		ElevenLabsStability:  "0.6",
		ElevenLabsSimilarity: "0.9",
		ElevenLabsSpeed:      "1.2",
		ElevenLabsStyle:      "0.3",
		ElevenLabsLanguage:   ` "id" `,
	}, "Halo", ""); err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if body.ModelID != "eleven_turbo_v2_5" {
		t.Errorf("model_id = %q", body.ModelID)
	}
	if body.LanguageCode != "id" {
		t.Errorf("language_code = %q", body.LanguageCode)
	}
	if body.VoiceSettings.Stability != 0.6 || body.VoiceSettings.SimilarityBoost != 0.9 || body.VoiceSettings.Speed != 1.2 {
		t.Errorf("unexpected voice settings: %+v", body.VoiceSettings)
	}
	if body.VoiceSettings.Style != 0.3 || !body.VoiceSettings.UseSpeakerBoost {
		t.Errorf("unexpected style/boost: %+v", body.VoiceSettings)
	}
}

func TestSynthesizeElevenLabsOmitsLanguageForMultilingualModel(t *testing.T) {
	var rawBody string
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		data, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		rawBody = string(data)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader([]byte("mp3"))),
			Request:    request,
		}, nil
	})
	engine := &Engine{
		runner:       elevenAudioRunner(t),
		lookPath:     stubLookPath,
		elevenClient: &http.Client{Transport: transport},
	}
	if _, err := engine.Synthesize(context.Background(), Settings{
		Engine:             "elevenlabs",
		ElevenLabsAPIKey:   "key",
		ElevenLabsVoiceID:  "voice",
		ElevenLabsModel:    "eleven_multilingual_v2",
		ElevenLabsLanguage: "id",
	}, "Halo", ""); err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if strings.Contains(rawBody, `"language_code"`) {
		t.Errorf("eleven_multilingual_v2 must omit language_code: %s", rawBody)
	}
}

func TestSynthesizeElevenLabsValidationAndErrors(t *testing.T) {
	engine := &Engine{runner: &fakeRunner{}, lookPath: stubLookPath}
	valid := Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice"}

	cases := []struct {
		name     string
		settings Settings
		keyword  string
	}{
		{"missing api key", Settings{Engine: "elevenlabs", ElevenLabsVoiceID: "voice"}, "tts_elevenlabs_api_key"},
		{"missing voice id", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key"}, "tts_elevenlabs_voice_id"},
		{"invalid stability", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice", ElevenLabsStability: "1.5"}, "tts_elevenlabs_stability"},
		{"invalid similarity", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice", ElevenLabsSimilarity: "-0.1"}, "tts_elevenlabs_similarity"},
		{"invalid speed low", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice", ElevenLabsSpeed: "0.6"}, "tts_elevenlabs_speed"},
		{"invalid speed high", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice", ElevenLabsSpeed: "1.3"}, "tts_elevenlabs_speed"},
		{"invalid style", Settings{Engine: "elevenlabs", ElevenLabsAPIKey: "key", ElevenLabsVoiceID: "voice", ElevenLabsStyle: "1.5"}, "tts_elevenlabs_style"},
	}
	for _, item := range cases {
		_, err := engine.Synthesize(context.Background(), item.settings, "Halo", "")
		if err == nil {
			t.Errorf("%s: expected error", item.name)
			continue
		}
		if !strings.Contains(err.Error(), item.keyword) {
			t.Errorf("%s: error should mention %q: %v", item.name, item.keyword, err)
		}
	}

	statusCases := []struct {
		status  int
		keyword string
	}{
		{http.StatusUnauthorized, "API key"},
		{http.StatusPaymentRequired, "kuota habis"},
		{http.StatusForbidden, "kuota habis"},
		{http.StatusTooManyRequests, "kuota habis"},
	}
	for _, item := range statusCases {
		status := item.status
		transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"detail":"error"}`)),
				Request:    request,
			}, nil
		})
		engine.elevenClient = &http.Client{Transport: transport}
		_, err := engine.Synthesize(context.Background(), valid, "Halo", "")
		if err == nil {
			t.Errorf("status %d: expected error", item.status)
			continue
		}
		if !strings.Contains(err.Error(), item.keyword) {
			t.Errorf("status %d: error should mention %q: %v", item.status, item.keyword, err)
		}
	}
}
