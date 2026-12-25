package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const (
	visionMaxTokens = 4096
	visionTimeout   = 45 * time.Second
)

func (s *Service) analyzeVision(ctx context.Context, request tools.VisionRequest) (string, error) {
	llmConfig, err := s.resolveVisionLLMConfig(ctx)
	if err != nil {
		return "", err
	}
	images := []llm.ImageInput{{DataURL: request.ImageDataURL}}
	if strings.TrimSpace(request.ReferenceImageDataURL) != "" {
		images = append(images, llm.ImageInput{DataURL: request.ReferenceImageDataURL})
	}
	messages := []llm.Message{{
		Role:    "user",
		Content: buildVisionPromptWithReference(request.Question, request.Source, request.ReferenceSource),
		Images:  images,
	}}
	visionCtx, cancel := context.WithTimeout(ctx, visionTimeout)
	defer cancel()
	result, err := s.llm.Complete(visionCtx, llmConfig, messages, visionMaxTokens)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("panggilan model vision melewati batas waktu %s", visionTimeout)
		}
		return "", fmt.Errorf("panggilan model vision gagal: %w", err)
	}
	content := strings.TrimSpace(result.Content)
	if content == "" {
		if strings.EqualFold(result.FinishReason, "length") {
			return "", errors.New("model vision kehabisan token sebelum menghasilkan jawaban; coba pertanyaan yang lebih singkat")
		}
		return "", errors.New("model vision tidak mengembalikan jawaban")
	}
	return content, nil
}

func (s *Service) resolveVisionLLMConfig(ctx context.Context) (llm.Config, error) {
	runtime := s.cfg.Runtime(ctx)
	baseOverride := strings.TrimSpace(s.cfg.GetOr(ctx, config.KeyVisionBaseURL, ""))
	keyOverride := strings.TrimSpace(s.cfg.GetOr(ctx, config.KeyVisionAPIKey, ""))
	modelOverride := strings.TrimSpace(s.cfg.GetOr(ctx, config.KeyVisionModel, ""))

	// Tanpa override, pakai jalur LLM utama seperti sebelumnya.
	if baseOverride == "" && keyOverride == "" && modelOverride == "" {
		if strings.TrimSpace(runtime.APIKey) == "" {
			return llm.Config{}, errors.New("LLM belum dikonfigurasi untuk vision: isi llm_api_key")
		}
		if strings.TrimSpace(runtime.BaseURL) == "" || strings.TrimSpace(runtime.Model) == "" {
			return llm.Config{}, errors.New("LLM belum dikonfigurasi untuk vision: periksa llm_base_url dan llm_model")
		}
		return llm.Config{
			BaseURL:     runtime.BaseURL,
			APIKey:      runtime.APIKey,
			Model:       runtime.Model,
			SessionID:   "vision-look",
			Temperature: 0.2,
		}, nil
	}

	baseURL := runtime.BaseURL
	if baseOverride != "" {
		validated, err := validateVisionBaseURL(baseOverride)
		if err != nil {
			return llm.Config{}, err
		}
		baseURL = validated
	}
	if strings.TrimSpace(baseURL) == "" {
		return llm.Config{}, errors.New("vision belum dikonfigurasi: isi vision_base_url atau llm_base_url")
	}
	model := runtime.Model
	if modelOverride != "" {
		model = modelOverride
	}
	if strings.TrimSpace(model) == "" {
		return llm.Config{}, errors.New("vision belum dikonfigurasi: isi vision_model atau llm_model")
	}

	apiKey := keyOverride
	if apiKey == "" {
		mainHost, mainErr := baseURLHost(runtime.BaseURL)
		visionHost, visionErr := baseURLHost(baseURL)
		if mainErr != nil || visionErr != nil || mainHost != visionHost {
			return llm.Config{}, errors.New("vision_api_key wajib diisi bila vision_base_url berbeda host dari llm_base_url")
		}
		apiKey = strings.TrimSpace(runtime.APIKey)
	}
	if apiKey == "" {
		return llm.Config{}, errors.New("vision belum dikonfigurasi: isi vision_api_key")
	}

	return llm.Config{
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Model:       model,
		SessionID:   "vision-look",
		Temperature: 0.2,
	}, nil
}

func validateVisionBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("vision_base_url harus berupa URL http atau https yang valid")
	}
	if parsed.User != nil {
		return "", errors.New("vision_base_url tidak boleh berisi kredensial di URL")
	}
	return trimmed, nil
}

func baseURLHost(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("URL tidak valid")
	}
	return strings.ToLower(parsed.Host), nil
}

func buildVisionPrompt(question, source string) string {
	return buildVisionPromptWithReference(question, source, "")
}

func buildVisionPromptWithReference(question, source, referenceSource string) string {
	if reference := strings.TrimSpace(referenceSource); reference != "" {
		prompt := "Kamu sedang membandingkan dua gambar yang diberikan melalui tool vision_look: gambar saat ini dan gambar referensi dari ingatan visual. Analisis keduanya secara akurat dan jujur; jangan mengarang detail yang tidak terlihat."
		if sourceLine := strings.TrimSpace(source); sourceLine != "" {
			prompt += "\nGambar saat ini: " + sourceLine + "."
		}
		prompt += "\nGambar referensi: " + reference + "."
		if trimmed := strings.TrimSpace(question); trimmed != "" {
			return prompt + "\nFokus perbandingan dari Owner: " + trimmed + "\nJawab langsung dan spesifik dalam bahasa yang dipakai pertanyaan: sebutkan persamaan, perbedaan penting, perubahan teks/error/jendela, dan hal yang perlu diperhatikan. Ringkas, maksimal 4 kalimat. Jika ada bagian yang tidak terbaca atau tidak yakin, katakan terus terang."
		}
		return prompt + "\nBandingkan kedua gambar dalam bahasa Indonesia secara ringkas (maksimal 4 kalimat): sebutkan persamaan, perbedaan penting, perubahan teks/error/jendela, serta hal yang menonjol. Jika ada bagian yang tidak terbaca atau tidak yakin, katakan terus terang."
	}
	prompt := "Kamu sedang melihat gambar yang diberikan melalui tool vision_look. Analisis gambar secara akurat dan jujur; jangan mengarang detail yang tidak terlihat."
	if sourceLine := strings.TrimSpace(source); sourceLine != "" {
		prompt += "\nSumber gambar: " + sourceLine + "."
	}
	if trimmed := strings.TrimSpace(question); trimmed != "" {
		return prompt + "\nPertanyaan Owner: " + trimmed + "\nJawab langsung dan spesifik dalam bahasa yang dipakai pertanyaan. Ringkas, maksimal 4 kalimat; jika ada bagian yang tidak terbaca atau tidak yakin, katakan terus terang."
	}
	return prompt + "\nBerikan deskripsi visual yang ringkas dalam bahasa Indonesia (2-4 kalimat): hal utama yang terlihat, teks penting, dan konteks yang relevan. Jika ada teks pada gambar, kutip teksnya secara singkat."
}
