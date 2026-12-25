package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

func TestAnalyzeVisionSendsImageToMultimodalModel(t *testing.T) {
	var receivedModel string
	var receivedStream bool
	var receivedMaxTokens int
	var receivedMessages []llm.Message
	var acceptHeader, sessionHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acceptHeader = r.Header.Get("Accept")
		sessionHeader = r.Header.Get("x-opencode-session")
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model     string        `json:"model"`
			Stream    bool          `json:"stream"`
			MaxTokens int           `json:"max_tokens"`
			Messages  []llm.Message `json:"messages"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode vision request: %v", err)
		}
		receivedModel = payload.Model
		receivedStream = payload.Stream
		receivedMaxTokens = payload.MaxTokens
		receivedMessages = payload.Messages
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Kiara melihat karakter anime berambut biru."},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	if _, err := h.service.cfg.Set(context.Background(), config.KeyLLMModel, "deepseek-v4.1-flash"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	output, err := h.service.analyzeVision(context.Background(), tools.VisionRequest{
		ImageDataURL: "data:image/jpeg;base64,YWJj",
		Question:     "Apa yang digambarkan?",
		Source:       "wallpaper aktif kiara-final.jpg",
	})
	if err != nil {
		t.Fatalf("analyzeVision: %v", err)
	}
	if !strings.Contains(output, "karakter anime") {
		t.Fatalf("unexpected output: %s", output)
	}
	if receivedModel != "deepseek-v4.1-flash" || receivedStream || receivedMaxTokens != visionMaxTokens {
		t.Fatalf("unexpected request payload model=%q stream=%v max_tokens=%d", receivedModel, receivedStream, receivedMaxTokens)
	}
	if acceptHeader != "application/json" || sessionHeader != "vision-look" {
		t.Fatalf("unexpected headers accept=%q session=%q", acceptHeader, sessionHeader)
	}
	if len(receivedMessages) != 1 || len(receivedMessages[0].Images) != 1 {
		t.Fatalf("image was not sent: %+v", receivedMessages)
	}
	if receivedMessages[0].Images[0].DataURL != "data:image/jpeg;base64,YWJj" {
		t.Fatalf("unexpected image data URL: %q", receivedMessages[0].Images[0].DataURL)
	}
	prompt := receivedMessages[0].Content
	for _, expected := range []string{"Apa yang digambarkan?", "wallpaper aktif kiara-final.jpg", "jangan mengarang detail"} {
		if !strings.Contains(prompt, expected) {
			t.Errorf("vision prompt missing %q: %s", expected, prompt)
		}
	}
}

func TestAnalyzeVisionRequiresConfiguration(t *testing.T) {
	h := newHarness(t, "", "")
	_, err := h.service.analyzeVision(context.Background(), tools.VisionRequest{ImageDataURL: "data:image/jpeg;base64,YWJj"})
	if err == nil || !strings.Contains(err.Error(), "llm_api_key") {
		t.Fatalf("expected missing api key error, got %v", err)
	}
}

func TestBuildVisionPromptDefaultDescription(t *testing.T) {
	prompt := buildVisionPrompt("", "screenshot monitor eDP-1")
	for _, expected := range []string{"deskripsi visual", "bahasa Indonesia", "screenshot monitor eDP-1"} {
		if !strings.Contains(prompt, expected) {
			t.Errorf("default vision prompt missing %q: %s", expected, prompt)
		}
	}
}

func TestAnalyzeVisionComparisonSendsReferenceImageAndPrompt(t *testing.T) {
	var received []llm.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Messages []llm.Message `json:"messages"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		received = payload.Messages
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Error yang sama masih ada."},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	output, err := h.service.analyzeVision(context.Background(), tools.VisionRequest{
		ImageDataURL:          "data:image/jpeg;base64,YWJj",
		ReferenceImageDataURL: "data:image/jpeg;base64,cmVm",
		Question:              "Apa yang berubah?",
		Source:                "screenshot monitor eDP-1",
		ReferenceSource:       "screenshot monitor eDP-1 (ingatan visual #4, 2026-12-17T21:00:00Z)",
	})
	if err != nil {
		t.Fatalf("analyzeVision compare: %v", err)
	}
	if !strings.Contains(output, "Error yang sama") {
		t.Fatalf("unexpected output: %s", output)
	}
	if len(received) != 1 || len(received[0].Images) != 2 {
		t.Fatalf("expected two images, got %+v", received)
	}
	if received[0].Images[0].DataURL != "data:image/jpeg;base64,YWJj" || received[0].Images[1].DataURL != "data:image/jpeg;base64,cmVm" {
		t.Fatalf("unexpected image order: %+v", received[0].Images)
	}
	prompt := received[0].Content
	for _, expected := range []string{"membandingkan dua gambar", "Gambar referensi", "ingatan visual #4", "Apa yang berubah?", "persamaan, perbedaan penting", "jangan mengarang detail"} {
		if !strings.Contains(prompt, expected) {
			t.Errorf("comparison prompt missing %q: %s", expected, prompt)
		}
	}
}

func TestAnalyzeVisionUsesSeparateProviderConfig(t *testing.T) {
	var receivedModel, receivedAuth, receivedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedModel = ""
		receivedAuth = r.Header.Get("Authorization")
		receivedPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &payload)
		receivedModel = payload.Model
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Layar menampilkan editor kode."},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	h := newHarness(t, "https://main.example.invalid/v1", "main-key")
	ctx := context.Background()
	for key, value := range map[string]string{
		config.KeyLLMModel:      "main-model",
		config.KeyVisionBaseURL: server.URL + "/v1",
		config.KeyVisionAPIKey:  "vision-key",
		config.KeyVisionModel:   "vision-fast-model",
	} {
		if _, err := h.service.cfg.Set(ctx, key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	output, err := h.service.analyzeVision(ctx, tools.VisionRequest{
		ImageDataURL: "data:image/jpeg;base64,YWJj",
		Question:     "Apa yang terlihat?",
	})
	if err != nil {
		t.Fatalf("analyzeVision: %v", err)
	}
	if !strings.Contains(output, "editor kode") {
		t.Fatalf("unexpected output: %s", output)
	}
	if receivedModel != "vision-fast-model" || receivedAuth != "Bearer vision-key" || receivedPath != "/v1/chat/completions" {
		t.Fatalf("unexpected provider request model=%q auth=%q path=%q", receivedModel, receivedAuth, receivedPath)
	}
}

func TestAnalyzeVisionRefusesDifferentHostWithoutSeparateKey(t *testing.T) {
	h := newHarness(t, "https://main.example.invalid/v1", "main-key")
	ctx := context.Background()
	for key, value := range map[string]string{
		config.KeyLLMModel:      "main-model",
		config.KeyVisionBaseURL: "https://vision.example.invalid/v1",
	} {
		if _, err := h.service.cfg.Set(ctx, key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	_, err := h.service.analyzeVision(ctx, tools.VisionRequest{ImageDataURL: "data:image/jpeg;base64,YWJj"})
	if err == nil || !strings.Contains(err.Error(), "vision_api_key wajib diisi") {
		t.Fatalf("expected separate key error, got %v", err)
	}
}

func TestAnalyzeVisionRejectsCredentialInBaseURL(t *testing.T) {
	h := newHarness(t, "https://main.example.invalid/v1", "main-key")
	ctx := context.Background()
	for key, value := range map[string]string{
		config.KeyVisionBaseURL: "https://user:secret@vision.example.invalid/v1",
		config.KeyVisionAPIKey:  "vision-key",
		config.KeyVisionModel:   "vision-fast-model",
	} {
		if _, err := h.service.cfg.Set(ctx, key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	_, err := h.service.analyzeVision(ctx, tools.VisionRequest{ImageDataURL: "data:image/jpeg;base64,YWJj"})
	if err == nil || !strings.Contains(err.Error(), "tidak boleh berisi kredensial") {
		t.Fatalf("expected credential URL error, got %v", err)
	}
}
