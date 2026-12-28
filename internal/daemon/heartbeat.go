package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

const (
	defaultHeartbeatMinMinutes   = 20
	defaultHeartbeatMaxMinutes   = 30
	defaultHeartbeatBridgeURL    = "http://127.0.0.1:7985"
	heartbeatStatusTimeout       = 5 * time.Second
	heartbeatLLMTimeout          = 60 * time.Second
	heartbeatProactiveTimeout    = 60 * time.Second
	heartbeatIdleThreshold       = 15 * time.Minute
	heartbeatActiveWindowTimeout = 2 * time.Second
	heartbeatVisionTimeout       = 45 * time.Second
	heartbeatAutoJoinTimeout     = 30 * time.Second
	heartbeatRecentMessages      = 8
	heartbeatMaxWindowRunes      = 200
	heartbeatMaxResponseBytes    = 1024 * 1024
	heartbeatScreenQuestion      = "Ini tangkapan layar desktop Kevin saat heartbeat. Jelaskan singkat apa yang terlihat, jendela atau aktivitas yang sedang berjalan, dan terutama apakah ada pesan error, peringatan, dialog gagal, stack trace, atau masalah lain yang terlihat menumpuk. Kutip teks error penting secara singkat bila terbaca. Jangan mengarang."
)

type HeartbeatConfig struct {
	Enabled         bool
	ScreenEnabled   bool
	AutoJoinEnabled bool
	MinMinutes      int
	MaxMinutes      int
	BridgeURL       string
	IdleThreshold   time.Duration
}

type bridgeVoiceStatus struct {
	OwnerInVoice           bool   `json:"owner_in_voice"`
	BotInVoice             bool   `json:"bot_in_voice"`
	BotInOwnerVoice        bool   `json:"bot_in_owner_voice"`
	OwnerVoiceGuildID      string `json:"owner_voice_guild_id"`
	OwnerVoiceChannelID    string `json:"owner_voice_channel_id"`
	GuildID                string `json:"guild_id"`
	ChannelID              string `json:"channel_id"`
	IsSpeaking             bool   `json:"is_speaking"`
	LastOwnerActivityAt    string `json:"last_owner_activity_at"`
	SessionDurationMinutes int    `json:"session_duration_minutes"`
	SessionID              string `json:"session_id"`
}

type proactiveSpeechRequest struct {
	Text    string `json:"text"`
	GuildID string `json:"guild_id"`
}

type proactiveSpeechResponse struct {
	OK      bool   `json:"ok"`
	Sent    bool   `json:"sent"`
	Message string `json:"message"`
}

type autoJoinResponse struct {
	OK        bool   `json:"ok"`
	Joined    bool   `json:"joined"`
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
	Message   string `json:"message"`
}

func LoadHeartbeatConfig() HeartbeatConfig {
	minimum := heartbeatEnvInt("HEARTBEAT_MIN_MINUTES", defaultHeartbeatMinMinutes)
	maximum := heartbeatEnvInt("HEARTBEAT_MAX_MINUTES", defaultHeartbeatMaxMinutes)
	if minimum > maximum {
		minimum, maximum = maximum, minimum
	}
	bridgeURL := strings.TrimRight(strings.TrimSpace(os.Getenv("KIARA_BRIDGE_URL")), "/")
	if bridgeURL == "" {
		bridgeURL = defaultHeartbeatBridgeURL
	}
	return HeartbeatConfig{
		Enabled:         heartbeatEnvEnabled("HEARTBEAT_ENABLED", true),
		ScreenEnabled:   heartbeatEnvEnabled("HEARTBEAT_SCREEN_ENABLED", true),
		AutoJoinEnabled: heartbeatEnvEnabled("HEARTBEAT_AUTO_JOIN_ENABLED", true),
		MinMinutes:      minimum,
		MaxMinutes:      maximum,
		BridgeURL:       bridgeURL,
		IdleThreshold:   heartbeatIdleThreshold,
	}
}

func heartbeatEnvInt(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return fallback
	}
	return value
}

func heartbeatEnvEnabled(name string, fallback bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	if raw == "" {
		return fallback
	}
	switch raw {
	case "false", "0", "no", "off":
		return false
	default:
		return true
	}
}

func randomHeartbeatDelay(minMinutes, maxMinutes int) time.Duration {
	if minMinutes < 1 {
		minMinutes = defaultHeartbeatMinMinutes
	}
	if maxMinutes < minMinutes {
		maxMinutes = minMinutes
	}
	minutes := minMinutes + rand.Intn(maxMinutes-minMinutes+1)
	return time.Duration(minutes) * time.Minute
}

func StartHeartbeatWorker(ctx context.Context, service *Service, bridgeURL string) {
	if service == nil {
		return
	}
	cfg := LoadHeartbeatConfig()
	if override := strings.TrimRight(strings.TrimSpace(bridgeURL), "/"); override != "" {
		cfg.BridgeURL = override
	}
	if !cfg.Enabled {
		log.Printf("heartbeat: nonaktif via HEARTBEAT_ENABLED")
		return
	}
	log.Printf("heartbeat: aktif interval %d-%d menit bridge=%s screen_peek=%t auto_join=%t", cfg.MinMinutes, cfg.MaxMinutes, cfg.BridgeURL, cfg.ScreenEnabled, cfg.AutoJoinEnabled)
	go service.heartbeatLoop(ctx, cfg)
}

func (s *Service) heartbeatLoop(ctx context.Context, cfg HeartbeatConfig) {
	for {
		delay := randomHeartbeatDelay(cfg.MinMinutes, cfg.MaxMinutes)
		log.Printf("heartbeat: siklus berikutnya dalam %s", delay.Round(time.Second))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Printf("heartbeat: berhenti")
			return
		case <-timer.C:
		}
		if err := s.runHeartbeatCycle(ctx, cfg); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("heartbeat: siklus gagal: %v", err)
		}
	}
}

func (s *Service) runHeartbeatCycle(ctx context.Context, cfg HeartbeatConfig) error {
	status, err := fetchBridgeVoiceStatus(ctx, cfg.BridgeURL)
	if err != nil {
		return fmt.Errorf("ambil status bridge: %w", err)
	}
	if !status.OwnerInVoice {
		log.Printf("heartbeat: skip owner_in_voice=false")
		return nil
	}
	if status.IsSpeaking {
		log.Printf("heartbeat: skip is_speaking=true")
		return nil
	}
	now := time.Now()
	lastActivity, hasLastActivity := parseHeartbeatTimestamp(status.LastOwnerActivityAt)
	if hasLastActivity {
		elapsed := now.Sub(lastActivity)
		if elapsed < cfg.IdleThreshold {
			log.Printf("heartbeat: skip interaksi terakhir %.1f menit lalu", elapsed.Minutes())
			return nil
		}
	}
	runtime := s.cfg.Runtime(ctx)
	if strings.TrimSpace(runtime.APIKey) == "" {
		log.Printf("heartbeat: skip llm_api_key kosong")
		return nil
	}

	autoJoined := false
	if status.OwnerVoiceChannelID != "" && !status.BotInOwnerVoice {
		if !cfg.AutoJoinEnabled {
			log.Printf("heartbeat: skip bot belum bergabung ke voice channel Owner (auto-join nonaktif)")
			return nil
		}
		joined, message, err := postAutoJoinOwner(ctx, cfg.BridgeURL)
		if err != nil {
			return fmt.Errorf("auto-join voice Owner: %w", err)
		}
		if !joined {
			log.Printf("heartbeat: auto-join voice Owner gagal: %s", message)
			return nil
		}
		autoJoined = true
		updated, err := fetchBridgeVoiceStatus(ctx, cfg.BridgeURL)
		if err != nil {
			log.Printf("heartbeat: gagal refresh status setelah auto-join: %v", err)
			status.BotInOwnerVoice = true
		} else {
			status = updated
			if !status.BotInOwnerVoice {
				log.Printf("heartbeat: auto-join selesai tapi bot belum terdeteksi di voice channel Owner; heartbeat skip")
				return nil
			}
		}
		log.Printf("heartbeat: otomatis bergabung ke voice channel Owner (%s)", message)
	}

	sessionID := strings.TrimSpace(status.SessionID)
	session, history := s.heartbeatSessionContext(ctx, sessionID)
	ownerProfile, err := s.ownerProfileForHeartbeat()
	if err != nil {
		log.Printf("heartbeat: gagal membaca Owner Profile: %v", err)
	}
	activeWindow := activeWindowSummary(ctx)
	sessionMinutes := status.SessionDurationMinutes
	if sessionMinutes < 0 {
		sessionMinutes = 0
	}
	sinceMinutes := 0
	if hasLastActivity {
		if elapsed := now.Sub(lastActivity); elapsed > 0 {
			sinceMinutes = int(elapsed.Minutes())
		}
	}
	if !hasLastActivity || sinceMinutes <= 0 {
		sinceMinutes = sessionMinutes
		if sinceMinutes <= 0 {
			sinceMinutes = cfg.MinMinutes
		}
	}

	visualContext := ""
	if cfg.ScreenEnabled {
		visualContext = s.heartbeatScreenObservation(ctx, sessionID)
	}
	systemPrompt := buildHeartbeatSystemPrompt(s.cfg.Persona(ctx), ownerProfile)
	if autoJoined {
		systemPrompt += heartbeatAutoJoinGuidance()
	}
	if visualContext != "" {
		systemPrompt += heartbeatVisualGuidance()
	}
	userPrompt := buildHeartbeatPrompt(sinceMinutes, activeWindow, sessionMinutes)
	if visualContext != "" {
		userPrompt += "\n\n" + visualContext
	}
	messages := make([]llm.Message, 0, len(history)+2)
	messages = append(messages, llm.Message{Role: "system", Content: systemPrompt})
	messages = append(messages, history...)
	messages = append(messages, llm.Message{Role: "user", Content: userPrompt})

	llmConfig := llm.Config{
		BaseURL:     runtime.BaseURL,
		APIKey:      runtime.APIKey,
		Model:       runtime.Model,
		SessionID:   sessionID,
		Temperature: runtime.Temperature,
	}
	if strings.TrimSpace(llmConfig.SessionID) == "" {
		llmConfig.SessionID = "heartbeat"
	}
	llmCtx, cancel := context.WithTimeout(ctx, heartbeatLLMTimeout)
	defer cancel()
	result, err := s.llm.StreamChat(llmCtx, llmConfig, messages, nil, nil)
	if err != nil {
		return fmt.Errorf("llm heartbeat: %w", err)
	}
	content := strings.TrimSpace(voice.SanitizeDSML(result.Content))
	if content == "" {
		log.Printf("heartbeat: respons llm kosong")
		return nil
	}
	if IsSilentResponse(content) {
		log.Printf("heartbeat: [SILENT] session=%s", sessionID)
		return nil
	}
	sent, message, err := postProactiveSpeech(ctx, cfg.BridgeURL, status.GuildID, content)
	if err != nil {
		return fmt.Errorf("kirim proactive speech: %w", err)
	}
	if !sent {
		log.Printf("heartbeat: bridge tidak memutar proactive speech: %s", message)
		return nil
	}
	if sessionID != "" {
		if _, err := s.mem.AddMessage(ctx, sessionID, "assistant", content); err != nil {
			log.Printf("heartbeat: gagal menyimpan proactive message session=%s: %v", sessionID, err)
		}
	}
	log.Printf("heartbeat: proactive terkirim session=%s: %s", session.ID, content)
	return nil
}

func (s *Service) heartbeatScreenObservation(ctx context.Context, sessionID string) string {
	var previous memory.VisualMemory
	hasPrevious := false
	if s.visual != nil {
		if record, found, err := s.visual.LatestBySource(ctx, "screen"); err != nil {
			log.Printf("heartbeat: gagal membaca ingatan visual sebelumnya: %v", err)
		} else if found {
			if info, statErr := os.Stat(record.ImagePath); statErr == nil && !info.IsDir() && info.Size() > 0 {
				previous = record
				hasPrevious = true
			}
		}
	}

	arguments := map[string]any{
		"action":   "screen",
		"question": heartbeatScreenQuestion,
	}
	if hasPrevious {
		arguments["compare_with"] = strconv.FormatInt(previous.ID, 10)
	}
	rawArguments, err := json.Marshal(arguments)
	if err != nil {
		log.Printf("heartbeat: gagal membuat argumen snapshot layar: %v", err)
		return ""
	}
	visionCtx, cancel := context.WithTimeout(ctx, heartbeatVisionTimeout)
	defer cancel()
	output, err := s.executeRegistryTool(visionCtx, "vision_look", string(rawArguments), tools.ExecuteOptions{
		Source:    "heartbeat",
		SessionID: sessionID,
		IsOwner:   true,
	}, false)
	if err != nil {
		log.Printf("heartbeat: snapshot layar dilewati: %v", err)
		return ""
	}
	output = strings.TrimSpace(output)
	if output == "" {
		log.Printf("heartbeat: observasi layar kosong; heartbeat lanjut tanpa visual")
		return ""
	}
	var builder strings.Builder
	builder.WriteString("[Observasi Layar Heartbeat]\n")
	builder.WriteString(capPromptText(output, 3500))
	if hasPrevious {
		fmt.Fprintf(&builder, "\n\n[Ingatan Visual Sebelumnya] #%d (%s, %s)", previous.ID, previous.CreatedAt, previous.SourceLabel)
		if snippet := capPromptText(previous.Description, 600); snippet != "" {
			builder.WriteString("\nRingkasan sebelumnya: ")
			builder.WriteString(snippet)
		}
	}
	log.Printf("heartbeat: observasi layar selesai chars=%d dibandingkan_dengan=%d", len(output), previous.ID)
	return builder.String()
}

func heartbeatAutoJoinGuidance() string {
	return "\n- Kamu baru saja masuk sendiri ke voice channel Kevin karena heartbeat; sapa dengan santai hanya jika natural, atau balas HANYA dengan: [SILENT] jika tidak perlu."
}

func heartbeatVisualGuidance() string {
	return "\n- Pada heartbeat ini kamu baru saja melihat satu snapshot layar Kevin (lihat [Observasi Layar Heartbeat] di pesan user). Jangan mengulang deskripsi layar secara mentah; gunakan hanya jika relevan." +
		"\n- Nyeletuklah secara natural jika terlihat error atau peringatan yang menumpuk/berulang di layar, atau jika Kevin sudah terlalu lama diam di jendela yang sama. Jika layar normal dan tidak ada hal penting untuk dikatakan, balas HANYA dengan: [SILENT]"
}

func (s *Service) heartbeatSessionContext(ctx context.Context, sessionID string) (memory.Session, []llm.Message) {
	if sessionID == "" {
		return memory.Session{}, nil
	}
	session, err := s.mem.ResolveSession(ctx, sessionID)
	if err != nil && memory.IsExternalSessionID(sessionID) {
		session, err = s.mem.EnsureExternalSession(ctx, sessionID, "discord")
	}
	if err != nil {
		log.Printf("heartbeat: gagal memuat session %s: %v", sessionID, err)
		return memory.Session{ID: sessionID}, nil
	}
	recent, err := s.mem.RecentMessages(ctx, session.ID, heartbeatRecentMessages)
	if err != nil {
		log.Printf("heartbeat: gagal memuat riwayat session %s: %v", session.ID, err)
		return session, nil
	}
	history := make([]llm.Message, 0, len(recent))
	for _, item := range recent {
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		history = append(history, llm.Message{Role: item.Role, Content: content})
	}
	return session, history
}

func (s *Service) ownerProfileForHeartbeat() (string, error) {
	if s.profile == nil {
		return "", nil
	}
	profile, err := s.profile.OwnerProfile()
	if err != nil {
		return "", err
	}
	return profile, nil
}

func buildHeartbeatSystemPrompt(persona, ownerProfile string) string {
	var builder strings.Builder
	builder.WriteString(strings.TrimSpace(persona))
	builder.WriteString("\n\nKamu sedang melakukan proactive heartbeat check-in di voice channel Discord bersama Kevin (Owner).")
	builder.WriteString("\n- Kamu boleh berinisiatif menyapa atau menanyakan sesuatu yang natural dan relevan dengan kondisi Kevin saat ini.")
	builder.WriteString("\n- Jawab maksimal 1-2 kalimat lisan singkat, tanpa markdown, daftar, atau emoji.")
	builder.WriteString("\n- Jangan terdengar seperti alarm robot atau pengumuman sistem; jadilah teman yang peduli secara natural.")
	builder.WriteString("\n- Jika tidak ada hal yang benar-benar natural untuk dikatakan, balas HANYA dengan: [SILENT]")
	if profile := strings.TrimSpace(ownerProfile); profile != "" {
		builder.WriteString("\n\nProfil Owner (Kevin) dari MEMORY.md:\n")
		builder.WriteString(capPromptText(profile, maxProfilePromptLen))
	}
	return builder.String()
}

func buildHeartbeatPrompt(sinceMinutes int, activeWindow string, sessionMinutes int) string {
	return fmt.Sprintf("[Heartbeat Check-in: Sudah sekitar %d menit sejak interaksi terakhir. Kondisi saat ini: Kevin sedang di voice channel, jendela aktif: %s, durasi sesi: %d menit. Jika memang ada hal natural untuk diceletukkan—misalnya mengingatkan istirahat/minum kalau sudah kelamaan ngoding, menanyakan progres aplikasi yang lagi dibuka, atau inisiatif obrolan ringan sesuai SOUL.md—ucapkan maksimal 1-2 kalimat lisan singkat (tanpa markdown). Jika tidak ada yang perlu dikatakan, balas HANYA dengan: [SILENT]]", sinceMinutes, activeWindow, sessionMinutes)
}

func fetchBridgeVoiceStatus(ctx context.Context, baseURL string) (bridgeVoiceStatus, error) {
	requestCtx, cancel := context.WithTimeout(ctx, heartbeatStatusTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/voice/status", nil)
	if err != nil {
		return bridgeVoiceStatus{}, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return bridgeVoiceStatus{}, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, heartbeatMaxResponseBytes))
	if err != nil {
		return bridgeVoiceStatus{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return bridgeVoiceStatus{}, fmt.Errorf("bridge HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	var status bridgeVoiceStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return bridgeVoiceStatus{}, fmt.Errorf("decode status bridge: %w", err)
	}
	return status, nil
}

func parseHeartbeatTimestamp(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed, true
		}
	}
	if numeric, err := strconv.ParseInt(trimmed, 10, 64); err == nil && numeric > 0 {
		if numeric > 1_000_000_000_000 {
			return time.UnixMilli(numeric), true
		}
		return time.Unix(numeric, 0), true
	}
	return time.Time{}, false
}

func postAutoJoinOwner(ctx context.Context, baseURL string) (bool, string, error) {
	requestCtx, cancel := context.WithTimeout(ctx, heartbeatAutoJoinTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/voice/auto-join", nil)
	if err != nil {
		return false, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false, "", err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, heartbeatMaxResponseBytes))
	if err != nil {
		return false, "", err
	}
	var result autoJoinResponse
	if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return false, "", fmt.Errorf("bridge HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
		}
		return false, "", decodeErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if result.Message != "" {
			return false, result.Message, nil
		}
		return false, "", errors.New("bridge menolak auto-join voice Owner")
	}
	return result.OK && result.Joined, result.Message, nil
}

func postProactiveSpeech(ctx context.Context, baseURL, guildID, text string) (bool, string, error) {
	payload, err := json.Marshal(proactiveSpeechRequest{Text: text, GuildID: guildID})
	if err != nil {
		return false, "", err
	}
	requestCtx, cancel := context.WithTimeout(ctx, heartbeatProactiveTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/voice/proactive", bytes.NewReader(payload))
	if err != nil {
		return false, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false, "", err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, heartbeatMaxResponseBytes))
	if err != nil {
		return false, "", err
	}
	var result proactiveSpeechResponse
	if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return false, "", fmt.Errorf("bridge HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
		}
		return false, "", decodeErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if result.Message != "" {
			return false, result.Message, nil
		}
		return false, "", errors.New("bridge menolak proactive speech")
	}
	return result.OK && result.Sent, result.Message, nil
}

func activeWindowSummary(ctx context.Context) string {
	callCtx, cancel := context.WithTimeout(ctx, heartbeatActiveWindowTimeout)
	defer cancel()
	command := exec.CommandContext(callCtx, "hyprctl", "activewindow", "-j")
	output, err := command.Output()
	if err != nil {
		return "tidak tersedia"
	}
	var window struct {
		Class        string `json:"class"`
		InitialClass string `json:"initialClass"`
		Title        string `json:"title"`
	}
	if err := json.Unmarshal(output, &window); err != nil {
		return "tidak tersedia"
	}
	class := strings.TrimSpace(window.Class)
	if class == "" {
		class = strings.TrimSpace(window.InitialClass)
	}
	title := strings.Join(strings.Fields(window.Title), " ")
	if len([]rune(title)) > heartbeatMaxWindowRunes {
		title = string([]rune(title)[:heartbeatMaxWindowRunes]) + "…"
	}
	switch {
	case class != "" && title != "":
		return class + " — " + title
	case class != "":
		return class
	case title != "":
		return title
	default:
		return "tidak tersedia"
	}
}
