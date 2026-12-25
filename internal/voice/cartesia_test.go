package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSynthesizeCartesiaRotatesKeysAndSendsExpectedRequest(t *testing.T) {
	var mutex sync.Mutex
	var authorizations []string
	var bodies []cartesiaRequest
	var headers []http.Header
	var urls []string
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		mutex.Lock()
		authorizations = append(authorizations, request.Header.Get("Authorization"))
		headers = append(headers, request.Header.Clone())
		urls = append(urls, request.URL.String())
		data, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read Cartesia body: %v", err)
		}
		var body cartesiaRequest
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("decode Cartesia body: %v", err)
		}
		bodies = append(bodies, body)
		call := len(authorizations)
		mutex.Unlock()

		if call == 1 {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"12"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":"rate limited"}`)),
				Request:    request,
			}, nil
		}
		wav := buildWAV(cartesiaSampleRate, 1, 16, cartesiaSampleRate)
		// Simulasikan WAV streaming Cartesia: ukuran RIFF dan data = 0xFFFFFFFF.
		binary.LittleEndian.PutUint32(wav[4:8], 0xFFFFFFFF)
		if dataIndex := bytes.Index(wav, []byte("data")); dataIndex >= 0 && dataIndex+8 <= len(wav) {
			binary.LittleEndian.PutUint32(wav[dataIndex+4:dataIndex+8], 0xFFFFFFFF)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"audio/wav"}},
			Body:       io.NopCloser(bytes.NewReader(wav)),
			Request:    request,
		}, nil
	})
	engine := &Engine{
		cartesiaClient: &http.Client{Transport: transport},
	}
	defer engine.Close()

	settings := Settings{
		Engine:          "cartesia",
		CartesiaAPIKey:  "key-satu\nkey-dua",
		CartesiaVoiceID: "voice-cartesia",
		CartesiaSpeed:   "1.1",
	}
	speech, err := engine.Synthesize(context.Background(), settings, "Halo **dunia**", "")
	if err != nil {
		t.Fatalf("synthesize Cartesia: %v", err)
	}
	if speech.Engine != engineCartesia || speech.Voice != "voice-cartesia" || speech.SampleRate != cartesiaSampleRate || speech.AudioMS != 1000 {
		t.Fatalf("unexpected Cartesia speech: %+v", speech)
	}

	mutex.Lock()
	gotAuths := append([]string{}, authorizations...)
	gotBodies := append([]cartesiaRequest{}, bodies...)
	gotHeaders := append([]http.Header{}, headers...)
	gotURLs := append([]string{}, urls...)
	mutex.Unlock()

	if len(gotAuths) != 2 || gotAuths[0] != "Bearer key-satu" || gotAuths[1] != "Bearer key-dua" {
		t.Fatalf("expected rotation key-satu then key-dua, got %v", gotAuths)
	}
	if gotURLs[0] != cartesiaEndpoint {
		t.Errorf("endpoint = %q, want %q", gotURLs[0], cartesiaEndpoint)
	}
	if gotHeaders[0].Get("Cartesia-Version") != cartesiaVersion {
		t.Errorf("Cartesia-Version = %q, want %q", gotHeaders[0].Get("Cartesia-Version"), cartesiaVersion)
	}
	if gotHeaders[0].Get("Content-Type") != "application/json" || gotHeaders[0].Get("Accept") != "audio/wav" {
		t.Errorf("unexpected headers: %v", gotHeaders[0])
	}
	body := gotBodies[1]
	if body.ModelID != "sonic-3.6" || body.Transcript != "Halo dunia" || body.Voice != "voice-cartesia" || body.Language != "id" {
		t.Errorf("unexpected Cartesia request body: %+v", body)
	}
	if body.OutputFormat.Container != "wav" || body.OutputFormat.Encoding != "pcm_s16le" || body.OutputFormat.SampleRate != cartesiaSampleRate {
		t.Errorf("unexpected output format: %+v", body.OutputFormat)
	}
	if body.GenerationConfig.Speed != 1.1 {
		t.Errorf("speed = %v, want 1.1", body.GenerationConfig.Speed)
	}
	until := engine.keyPoolForCartesia().cooldownUntil("key-satu")
	if time.Until(until) < 8*time.Second || time.Until(until) > 20*time.Second {
		t.Errorf("Retry-After cooldown unexpected: %s remaining", time.Until(until))
	}

	// Key pertama masih cooldown; pemanggilan berikutnya harus memakai key kedua saja.
	if _, err := engine.Synthesize(context.Background(), settings, "Halo lagi", ""); err != nil {
		t.Fatalf("second synthesize: %v", err)
	}
	mutex.Lock()
	gotAuths = append([]string{}, authorizations...)
	mutex.Unlock()
	if len(gotAuths) != 3 || gotAuths[2] != "Bearer key-dua" {
		t.Fatalf("cooled down key should be skipped, got %v", gotAuths)
	}
}

func TestSynthesizeCartesiaAuthErrorsCooldownAllKeys(t *testing.T) {
	var mutex sync.Mutex
	calls := 0
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		mutex.Lock()
		calls++
		call := calls
		mutex.Unlock()
		status := http.StatusUnauthorized
		if call == 2 {
			status = http.StatusForbidden
		}
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"error":"auth"}`)),
			Request:    request,
		}, nil
	})
	engine := &Engine{cartesiaClient: &http.Client{Transport: transport}}
	defer engine.Close()
	settings := Settings{
		Engine:          "cartesia",
		CartesiaAPIKey:  "key-satu, key-dua",
		CartesiaVoiceID: "voice",
	}
	_, err := engine.Synthesize(context.Background(), settings, "Halo", "")
	if err == nil || !strings.Contains(err.Error(), "semua API key Cartesia gagal") {
		t.Fatalf("expected all-keys failure, got %v", err)
	}
	if time.Until(engine.keyPoolForCartesia().cooldownUntil("key-satu")) < 9*time.Minute {
		t.Error("401 key should be cooled down for about 10 minutes")
	}
	if time.Until(engine.keyPoolForCartesia().cooldownUntil("key-dua")) < 9*time.Minute {
		t.Error("403 key should be cooled down for about 10 minutes")
	}
	_, err = engine.Synthesize(context.Background(), settings, "Halo", "")
	if err == nil || !strings.Contains(err.Error(), "semua API key Cartesia sedang cooldown") {
		t.Fatalf("expected all-cooldown error, got %v", err)
	}
	mutex.Lock()
	gotCalls := calls
	mutex.Unlock()
	if gotCalls != 2 {
		t.Fatalf("cooldown keys should not be requested again, calls=%d", gotCalls)
	}
}

func TestSynthesizeCartesiaValidationAndFallback(t *testing.T) {
	engine := &Engine{}
	defer engine.Close()
	cases := []struct {
		name     string
		settings Settings
		keyword  string
	}{
		{
			name:     "missing api key",
			settings: Settings{Engine: "cartesia", CartesiaVoiceID: "voice"},
			keyword:  "tts_cartesia_api_key",
		},
		{
			name:     "missing voice id",
			settings: Settings{Engine: "cartesia", CartesiaAPIKey: "key"},
			keyword:  "tts_cartesia_voice_id",
		},
		{
			name:     "invalid speed low",
			settings: Settings{Engine: "cartesia", CartesiaAPIKey: "key", CartesiaVoiceID: "voice", CartesiaSpeed: "0.5"},
			keyword:  "tts_cartesia_speed",
		},
		{
			name:     "invalid speed high",
			settings: Settings{Engine: "cartesia", CartesiaAPIKey: "key", CartesiaVoiceID: "voice", CartesiaSpeed: "1.6"},
			keyword:  "tts_cartesia_speed",
		},
	}
	for _, item := range cases {
		if _, err := engine.Synthesize(context.Background(), item.settings, "Halo", ""); err == nil || !strings.Contains(err.Error(), item.keyword) {
			t.Errorf("%s: expected %q error, got %v", item.name, item.keyword, err)
		}
	}

	if _, err := engine.Synthesize(context.Background(), Settings{Engine: "edge"}, "Halo", "cartesia"); err == nil {
		t.Fatal("cartesia override without key should still validate credentials")
	}
}
