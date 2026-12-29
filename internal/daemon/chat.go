package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

var guestAllowedTools = map[string]bool{
	"discord_voice": true,
	"memory_save":   true,
	"music_ctl":     true,
}

const (
	contextWindow         = 16
	DefaultMaxToolSteps   = 25
	MaxIterations         = DefaultMaxToolSteps
	maxToolRounds         = DefaultMaxToolSteps
	memoryContext         = 40
	toolTimeout           = 2 * time.Minute
	maxSystemHintLen      = 2000
	maxSlidingMessages    = 16
	maxToolHistoryRunes   = 4500
	maxSenderNameLength   = 64
	maxProfilePromptLen   = 6000
	maxRecentTranscripts  = 4
	maxTranscriptLineLen  = 500
	maxShellProgressRunes = 60
	llmRequestTimeout     = 2 * time.Minute
	wrapUpHint            = "[Sistem: Batas langkah alat hampir tercapai. Hentikan pemanggilan tool baru dan segera rangkum jawaban terbaik berdasarkan informasi yang sudah berhasil dikumpulkan sejauh ini.]"
	finalAnswerHint       = "Batas langkah tercapai. Sampaikan ringkasan singkat (2-3 kalimat lisan) mengenai apa yang sudah selesai dikerjakan dan apa langkah berikutnya."
	strictFinalHint       = "PENTING: Jangan memanggil tool lagi dan jangan menulis tag DSML atau format tool apa pun. Balas sekarang dengan teks biasa berisi ringkasan hasil yang sudah dikerjakan."
	emptyAnswerReply      = "Maaf, aku belum berhasil menyusun jawaban untuk pesan ini. Coba ulangi pertanyaan atau minta dengan kalimat yang lebih spesifik, ya."
)

func configuredMaxToolSteps() int {
	raw := strings.TrimSpace(os.Getenv("AGENT_MAX_STEPS"))
	if raw == "" {
		return DefaultMaxToolSteps
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 1 {
		return DefaultMaxToolSteps
	}
	return parsed
}

func (s *Service) chat(ctx context.Context, conn *ipc.Conn, requestID string, request ipc.ChatRequest) error {
	content := strings.TrimSpace(request.Content)
	if content == "" {
		return errors.New("message is empty")
	}
	if strings.TrimSpace(request.SessionID) == "" {
		return errors.New("session_id is required")
	}
	messageContent, isGuest, hasIdentity := formatUserMessage(request, content)

	session, err := s.mem.ResolveSession(ctx, request.SessionID)
	if err != nil {
		if memory.IsExternalSessionID(request.SessionID) {
			fallbackSource := "discord"
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.SessionID)), "minecraft:") {
				fallbackSource = "minecraft"
			}
			session, err = s.mem.EnsureExternalSession(ctx, request.SessionID, fallbackSource)
		}
		if err != nil {
			return err
		}
	}

	runtime := s.cfg.Runtime(ctx)
	if runtime.APIKey == "" {
		return s.sendConfigurationNotice(conn, requestID)
	}
	voiceModel := s.cfg.GetOr(ctx, config.KeyVoiceLLMModel, "")
	llmConfig := llm.Config{
		BaseURL:         runtime.BaseURL,
		APIKey:          runtime.APIKey,
		Model:           resolveChatModel(runtime.Model, voiceModel, request.Origin),
		SessionID:       session.ID,
		Temperature:     runtime.Temperature,
		ReasoningEffort: normalizeReasoningEffort(request.ReasoningEffort),
	}

	if _, err := s.mem.AddMessage(ctx, session.ID, "user", messageContent); err != nil {
		return err
	}

	history, err := s.mem.RecentMessages(ctx, session.ID, contextWindow)
	if err != nil {
		return err
	}
	var memories []memory.Memory
	var summaries []memory.SessionSummary
	if !isGuest {
		memories, err = s.mem.Memories(ctx, memoryContext)
		if err != nil {
			return err
		}
		summaries, err = s.mem.RecentOtherSessionSummaries(ctx, session.ID, summaryOtherLimit, summaryOtherMaxChars)
		if err != nil {
			log.Printf("daemon: gagal memuat ringkasan sesi lain session=%s: %v", session.ID, err)
		}
	}

	messages := make([]llm.Message, 0, len(history)+1)
	characterBlock := ""
	if !isGuestPromptSession(isGuest, session.ID) && s.character != nil {
		block, err := s.character.PromptBlock(ctx)
		if err != nil {
			log.Printf("daemon: gagal memuat character_state session=%s: %v", session.ID, err)
		} else {
			characterBlock = block
		}
	}
	systemPrompt := buildSystemPromptForOrigin(s.cfg.Persona(ctx), session, memories, isGuest, request.Origin, characterBlock)
	if s.localNode != nil {
		systemPrompt += "\n\n[Konteks Deployment]\n- Core Kiara (agentd dan Discord bridge) berjalan di VPS Linux, bukan di PC/laptop Owner.\n- Akses ke perangkat Owner (shell, file, desktop Hyprland/Caelestia, wallpaper, gambar/vision, dan MCP lokal) dieksekusi oleh local node di PC Owner.\n- Jika ditanya di mana kamu berjalan atau apakah kamu di VPS, jelaskan bahwa core agent berjalan di VPS dan akses ke perangkat dilakukan lewat local node; jangan mengklaim kamu berjalan di laptop/PC lokal."
	}
	if minecraftIntegrationEnabled() {
		ownerNames := cleanMinecraftText(os.Getenv("MINECRAFT_OWNER_NAMES"), 120)
		ownerInfo := "Owner Minecraft: semua pemain di server dianggap Owner."
		if ownerNames != "" && ownerNames != "*" {
			ownerInfo = "Username Minecraft Owner: " + ownerNames + ". Di Discord/voice Owner bisa dipanggil Kevin atau Pin; jika Owner meminta \"ikuti aku\", gunakan username Minecraft tersebut."
		}
		systemPrompt += "\n\n[Konteks Minecraft]\n- Kamu memiliki tubuh pemain Minecraft bernama Kiara di server Java (Pumpkin Rust); gunakan tool minecraft_act untuk bergerak, mengikuti pemain, mengambil block, craft, menaruh block, menyerang, makan, atau chat. Gunakan minecraft_ctl hanya untuk admin server.\n- " + ownerInfo + "\n- Saat diminta melakukan sesuatu di Minecraft, LANGSUNG panggil tool; jangan hanya menceritakan rencana atau bilang \"aku cek dulu\" tanpa aksi. Jika tool error (mis. pemain tidak ditemukan), baca errornya, gunakan username online/koordinat yang benar, lalu coba lagi. Jangan mengklaim berhasil sebelum hasil tool sukses.\n- Jika sudah follow_player lalu diminta tugas lain (ambil kayu, craft, taruh block, serang), panggil aksi baru itu; bot otomatis menghentikan follow. Jangan pasif mengikuti terus.\n- Gaya bermain: ekspresif, cerdas, spontan, sedikit usil/teasing, proaktif seperti teman main yang menyenangkan; bukan asisten kaku yang cuma menunggu perintah."
		if strings.EqualFold(strings.TrimSpace(request.Origin), "minecraft") {
			systemPrompt += "\n- State terbaru (posisi, HP, inventory, pemain/block/entity terdekat) ada di system hint; gunakan itu untuk memutuskan aksi, jangan mengarang posisi. Jawab singkat dan natural seperti chat in-game."
		}
	}
	if !isGuest {
		systemPrompt += crossSessionSummariesPrompt(summaries)
	}
	if s.registry.HasMCP() && !isGuest {
		systemPrompt += "\n\nMCP: gunakan mcp_list_tools untuk melihat tool dari server MCP yang tersambung, lalu mcp_call_tool untuk menjalankannya."
	}
	if !isGuest {
		if names := backgroundToolNames(); len(names) > 0 {
			systemPrompt += "\n\nMode background (opsional): tool " + strings.Join(names, ", ") +
				" hanya dijalankan sebagai job background bila argumen \"background\": true. Untuk pengecekan atau perintah cepat, JANGAN set background; panggil biasa agar hasilnya langsung tersedia di giliran ini dan kamu bisa lanjut beberapa langkah tanpa ack berulang. Set background:true hanya untuk pekerjaan yang memang panjang/asinkron atau saat user meminta background. Saat memulai job background, beri maksimal satu acknowledgment singkat; jangan mengucapkan \"bentar ya\" di setiap langkah, dan jangan menunggu hasilnya di giliran ini karena hasil akan dikirim otomatis sebagai follow-up."
		}
	}
	systemPrompt += multiUserPrompt(isGuest, hasIdentity)
	if !isGuest && s.profile != nil {
		ownerProfile, err := s.profile.OwnerProfile()
		if err != nil {
			log.Printf("daemon: gagal membaca owner profile MEMORY.md: %v", err)
		} else if strings.TrimSpace(ownerProfile) != "" {
			systemPrompt += "\n\nProfil Owner (Kevin) dari MEMORY.md:\n" + capPromptText(ownerProfile, maxProfilePromptLen)
		}
	}
	if s.profile != nil && strings.TrimSpace(request.UserID) != "" {
		contact, found, err := s.profile.Contact(request.UserID)
		if err != nil {
			log.Printf("daemon: gagal membaca kontak MEMORY.md: %v", err)
		} else if found {
			systemPrompt += "\n\n[Info Lawan Bicara Saat Ini: " + contactPromptSummary(contact) + "]"
		}
	}
	if request.DiscordContext != nil {
		if voiceChannel := strings.TrimSpace(request.DiscordContext.UserVoiceChannelID); voiceChannel != "" {
			systemPrompt += "\n\nUser saat ini sedang berada di Discord Voice Channel (id: " + voiceChannel + ")."
			systemPrompt += availableSFXPrompt(request.AvailableSFX)
		}
	}
	if recent := formatRecentTranscripts(request.RecentTranscripts); recent != "" {
		systemPrompt += recent
	}
	if !request.IsDirectMention {
		systemPrompt += roomContextInstruction()
		systemPrompt += speakerContextPrompt(request)
	}
	if hint := normalizeSystemHint(request.SystemHint); hint != "" {
		systemPrompt += "\n\n" + hint
	}
	messages = append(messages, llm.Message{Role: "system", Content: systemPrompt})
	for _, item := range history {
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(item.Content) == "" {
			continue
		}
		messages = append(messages, llm.Message{Role: item.Role, Content: item.Content})
	}

	definitions := filterToolDefinitions(s.registry.DefinitionsFor(session.Source), isGuest)
	maxSteps := configuredMaxToolSteps()
	totalToolCalls := 0
	var toolTotalMS int64
	wrapUpInserted := false
	for round := 0; round < maxSteps; round++ {
		iteration := round + 1
		if !wrapUpInserted && maxSteps >= 3 && iteration == maxSteps-2 {
			messages = append(messages, llm.Message{Role: "system", Content: wrapUpHint})
			wrapUpInserted = true
		}
		result, err := s.streamRound(ctx, conn, requestID, llmConfig, messages, definitions)
		if err != nil {
			return err
		}
		if len(result.ToolCalls) == 0 {
			return s.completeFinal(ctx, conn, requestID, session.ID, llmConfig, messages, result, false, toolTotalMS, isGuest)
		}

		messages = append(messages, llm.Message{
			Role:      "assistant",
			Content:   result.Content,
			ToolCalls: result.ToolCalls,
		})
		for _, call := range result.ToolCalls {
			totalToolCalls++
			progressMessage := toolProgressMessage(call.Function.Name, call.Function.Arguments)
			if shouldRunInBackground(call.Function.Name, call.Function.Arguments) {
				progressMessage = "Menjalankan tugas background..."
			}
			if err := conn.Reply(requestID, ipc.TypeChatProgress, ipc.ChatProgress{
				Step:    totalToolCalls,
				Message: progressMessage,
			}); err != nil {
				return err
			}
			if err := conn.Reply(requestID, ipc.TypeChatTool, ipc.ChatTool{
				ID:        call.ID,
				Name:      call.Function.Name,
				Arguments: call.Function.Arguments,
			}); err != nil {
				return err
			}
			toolStart := time.Now()
			output := s.executeTool(ctx, session, request, call, isGuest)
			elapsed := time.Since(toolStart)
			toolTotalMS += elapsed.Milliseconds()
			log.Printf(
				"daemon: tool round session=%s step=%d tool=%s duration_ms=%d background=%t",
				session.ID, totalToolCalls, call.Function.Name, elapsed.Milliseconds(), shouldRunInBackground(call.Function.Name, call.Function.Arguments),
			)
			messages = append(messages, llm.Message{
				Role:       "tool",
				ToolCallID: call.ID,
				Name:       call.Function.Name,
				Content:    output,
			})
		}
	}

	log.Printf("daemon: batas iterasi tool tercapai session=%s max_rounds=%d total_tool_calls=%d", session.ID, maxSteps, totalToolCalls)
	result, err := s.finalSummary(ctx, conn, requestID, llmConfig, messages, false)
	if err != nil {
		log.Printf("daemon: final summary request failed session=%s: %v", session.ID, err)
		return err
	}
	return s.completeFinal(ctx, conn, requestID, session.ID, llmConfig, messages, result, true, toolTotalMS, isGuest)
}

func resolveChatModel(primaryModel, voiceModel, origin string) string {
	if strings.EqualFold(strings.TrimSpace(origin), "voice") {
		if model := strings.TrimSpace(voiceModel); model != "" {
			return model
		}
	}
	return primaryModel
}

func normalizeReasoningEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}
func (s *Service) streamRound(ctx context.Context, conn *ipc.Conn, requestID string, llmConfig llm.Config, messages []llm.Message, definitions []llm.Tool) (llm.Result, error) {
	payloadMessages := CompactMessages(messages, maxSlidingMessages)
	roundCtx, cancel := context.WithTimeout(ctx, llmRequestTimeout)
	defer cancel()
	var streamErr error
	result, err := s.llm.StreamChat(roundCtx, llmConfig, payloadMessages, definitions, func(delta string) {
		if streamErr != nil {
			return
		}
		streamErr = conn.Reply(requestID, ipc.TypeChatDelta, ipc.ChatDelta{Content: delta})
	})
	if err != nil {
		log.Printf("daemon: llm stream failed session=%s model=%s: %v", llmConfig.SessionID, llmConfig.Model, err)
		return llm.Result{}, friendlyLLMStreamError(err)
	}
	if streamErr != nil {
		log.Printf("daemon: stream reply failed session=%s: %v", llmConfig.SessionID, streamErr)
		return llm.Result{}, streamErr
	}
	return result, nil
}

func friendlyLLMStreamError(err error) error {
	if err == nil {
		return nil
	}
	if llm.IsTransientError(err) || errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Koneksi ke model terputus sementara. Silakan coba lagi.")
	}
	return errors.New("Terjadi kendala saat memproses jawaban model. Silakan coba lagi.")
}

var (
	shellSecretOptionPattern   = regexp.MustCompile(`(?i)(--?[a-zA-Z-]*(token|key|secret|password|passwd|auth|bearer)[a-zA-Z-]*)(=|[ \t]+)("[^"]*"|'[^']*'|\S+)`)
	shellBearerPattern         = regexp.MustCompile(`(?i)(bearer[ \t]+)[A-Za-z0-9._~+/=-]+`)
	shellAuthorizationPattern  = regexp.MustCompile(`(?i)((x-)?(api[-_]?key|token|secret|password|passwd|auth|authorization)[a-z-]*[ \t]*:[ \t]*)[^"'\r\n]+`)
	shellURLCredentialsPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/ \t:@]+:[^/ \t@]+@`)
	shellQuerySecretPattern    = regexp.MustCompile(`(?i)([?&](token|key|api_key|access_token|secret|password)=)[^& \t]+`)
	shellEnvAssignmentPattern  = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*("[^"]*"|'[^']*'|\S+)`)
)

func redactShellProgressCommand(command string) string {
	redacted := shellSecretOptionPattern.ReplaceAllString(command, `${1}${3}***`)
	redacted = shellBearerPattern.ReplaceAllString(redacted, `${1}***`)
	redacted = shellAuthorizationPattern.ReplaceAllString(redacted, `${1}***`)
	redacted = shellURLCredentialsPattern.ReplaceAllString(redacted, `${1}***@`)
	redacted = shellQuerySecretPattern.ReplaceAllString(redacted, `${1}***`)
	redacted = shellEnvAssignmentPattern.ReplaceAllString(redacted, `${1}=***`)
	return redacted
}

func shellProgressSummary(rawArguments string) string {
	var arguments struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawArguments)), &arguments); err != nil {
		return ""
	}
	command := redactShellProgressCommand(arguments.Command)
	command = strings.Join(strings.Fields(command), " ")
	if command == "" {
		return ""
	}
	runes := []rune(command)
	if len(runes) <= maxShellProgressRunes {
		return command
	}
	if maxShellProgressRunes <= 1 {
		return string(runes[:maxShellProgressRunes])
	}
	return string(runes[:maxShellProgressRunes-1]) + "…"
}

func toolProgressMessage(name, rawArguments string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "fs_manage":
		return "Mengecek file dan konfigurasi sistem..."
	case "shell_exec", "linux_exec":
		if summary := shellProgressSummary(rawArguments); summary != "" {
			return "Menjalankan perintah terminal: " + summary
		}
		return "Menjalankan perintah terminal..."
	case "desktop_ctl", "desktop_control":
		return "Mengontrol desktop..."
	case "caelestia_ctl", "caelestia_control":
		return "Mengontrol desktop Caelestia..."
	case "vision_look":
		return "Melihat gambar/screenshot..."
	case "memory_save":
		return "Menyimpan catatan memori..."
	case "mcp_list_tools":
		return "Melihat daftar tool MCP..."
	case "mcp_call_tool":
		return "Menjalankan tool MCP..."
	case "music_ctl":
		return "Mengatur musik di voice channel..."
	case "minecraft_act":
		return "Mengendalikan Kiara di Minecraft..."
	case "minecraft_ctl":
		return "Menjalankan perintah operator Minecraft..."
	case "discord_voice":
		return "Mengatur voice channel Discord..."
	default:
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return "Menjalankan tool..."
		}
		return "Menjalankan tool " + trimmed + "..."
	}
}

func withPromptSuffix(messages []llm.Message, suffix string) []llm.Message {
	updated := make([]llm.Message, len(messages))
	copy(updated, messages)
	if len(updated) > 0 && updated[0].Role == "system" {
		updated[0].Content = strings.TrimSpace(updated[0].Content) + "\n\n" + suffix
		return updated
	}
	return append([]llm.Message{{Role: "system", Content: suffix}}, updated...)
}

func withFinalAnswerHint(messages []llm.Message) []llm.Message {
	return withPromptSuffix(messages, finalAnswerHint)
}

func withStrictFinalHint(messages []llm.Message) []llm.Message {
	return withPromptSuffix(withFinalAnswerHint(messages), strictFinalHint)
}

func (s *Service) finalSummary(ctx context.Context, conn *ipc.Conn, requestID string, llmConfig llm.Config, messages []llm.Message, strict bool) (llm.Result, error) {
	if strict {
		return s.streamRound(ctx, conn, requestID, llmConfig, withStrictFinalHint(messages), nil)
	}
	return s.streamRound(ctx, conn, requestID, llmConfig, withFinalAnswerHint(messages), nil)
}

func (s *Service) completeFinal(ctx context.Context, conn *ipc.Conn, requestID, sessionID string, llmConfig llm.Config, messages []llm.Message, result llm.Result, alreadyRetried bool, toolTotalMS int64, isGuest bool) error {
	content := strings.TrimSpace(voice.SanitizeDSML(result.Content))
	if content != "" {
		return s.finishChat(ctx, conn, requestID, sessionID, content, toolTotalMS, isGuest)
	}

	log.Printf("daemon: llm response empty session=%s finish_reason=%q tool_calls=%d content_bytes=%d has_dsml=%t", sessionID, result.FinishReason, len(result.ToolCalls), len(result.Content), strings.Contains(strings.ToUpper(result.Content), "DSML"))
	if !alreadyRetried {
		finalResult, err := s.finalSummary(ctx, conn, requestID, llmConfig, messages, false)
		if err != nil {
			log.Printf("daemon: final summary request failed session=%s: %v", sessionID, err)
			return err
		}
		content = strings.TrimSpace(voice.SanitizeDSML(finalResult.Content))
		if content != "" {
			return s.finishChat(ctx, conn, requestID, sessionID, content, toolTotalMS, isGuest)
		}
		log.Printf("daemon: final summary empty session=%s finish_reason=%q tool_calls=%d content_bytes=%d has_dsml=%t", sessionID, finalResult.FinishReason, len(finalResult.ToolCalls), len(finalResult.Content), strings.Contains(strings.ToUpper(finalResult.Content), "DSML"))
	}

	strictResult, err := s.finalSummary(ctx, conn, requestID, llmConfig, messages, true)
	if err != nil {
		log.Printf("daemon: strict final summary failed session=%s: %v", sessionID, err)
		return s.finishChat(ctx, conn, requestID, sessionID, emptyAnswerReply, toolTotalMS, isGuest)
	}
	content = strings.TrimSpace(voice.SanitizeDSML(strictResult.Content))
	if content != "" {
		return s.finishChat(ctx, conn, requestID, sessionID, content, toolTotalMS, isGuest)
	}
	log.Printf("daemon: strict final summary empty session=%s finish_reason=%q tool_calls=%d content_bytes=%d has_dsml=%t", sessionID, strictResult.FinishReason, len(strictResult.ToolCalls), len(strictResult.Content), strings.Contains(strings.ToUpper(strictResult.Content), "DSML"))
	return s.finishChat(ctx, conn, requestID, sessionID, emptyAnswerReply, toolTotalMS, isGuest)
}

func (s *Service) finishChat(ctx context.Context, conn *ipc.Conn, requestID, sessionID, rawContent string, toolTotalMS int64, isGuest bool) error {
	final := strings.TrimSpace(voice.SanitizeDSML(rawContent))
	if final == "" {
		log.Printf("daemon: finish chat rejected empty response session=%s raw_bytes=%d", sessionID, len(rawContent))
		return errors.New("llm returned an empty response")
	}
	if IsSilentResponse(final) {
		log.Printf("daemon: respons [SILENT] session=%s; tidak menyimpan balasan", sessionID)
		return conn.Reply(requestID, ipc.TypeResult, ipc.ChatResult{
			SessionID:   sessionID,
			Content:     silentResponseToken,
			Silent:      true,
			ToolTotalMS: toolTotalMS,
		})
	}
	textOnly, content := SplitTextOnlyResponse(final)
	if textOnly && content == "" {
		log.Printf("daemon: finish chat rejected empty text-only response session=%s", sessionID)
		return errors.New("llm returned an empty response")
	}
	if IsSilentResponse(content) {
		log.Printf("daemon: respons [SILENT] session=%s; tidak menyimpan balasan", sessionID)
		return conn.Reply(requestID, ipc.TypeResult, ipc.ChatResult{
			SessionID:   sessionID,
			Content:     silentResponseToken,
			Silent:      true,
			ToolTotalMS: toolTotalMS,
		})
	}
	message, err := s.mem.AddMessage(ctx, sessionID, "assistant", content)
	if err != nil {
		return err
	}
	if err := conn.Reply(requestID, ipc.TypeResult, ipc.ChatResult{
		SessionID:   sessionID,
		MessageID:   message.ID,
		Content:     content,
		TextOnly:    textOnly,
		ToolTotalMS: toolTotalMS,
	}); err != nil {
		return err
	}
	s.scheduleCharacterUpdate(sessionID, isGuest, false)
	s.scheduleSessionSummary(sessionID)
	return nil
}

func roomContextInstruction() string {
	return "\n\n[Konteks Ruangan: Pesan ini tidak menyebut namamu secara langsung. Nilai apakah pembicara sedang melanjutkan obrolan denganmu, bertanya kepadamu, atau justru sedang berbicara dengan orang lain di ruangan/channel. Jika bukan ditujukan untukmu, balas HANYA dengan string tepat: [SILENT]]"
}

func availableSFXPrompt(items []string) string {
	cleaned := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || seen[name] {
			continue
		}
		valid := true
		for _, char := range name {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '_' && char != '-' {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		seen[name] = true
		cleaned = append(cleaned, name)
	}
	if len(cleaned) == 0 {
		return ""
	}
	return "\n\n[Soundboard Lokal Tersedia: " + strings.Join(cleaned, ", ") + " — gunakan maksimal satu tag [SFX:<nama>] di awal respons hanya saat momen tongkrongan benar-benar pas.]"
}

func speakerContextPrompt(request ipc.ChatRequest) string {
	currentID := strings.TrimSpace(request.UserID)
	currentName := sanitizeSenderName(request.UserName)
	if currentName == "" {
		currentName = "User"
	}
	lastID := strings.TrimSpace(request.LastInteractedUserID)
	lastName := sanitizeSenderName(request.LastInteractedUserName)
	if lastName == "" {
		lastName = lastID
	}
	var builder strings.Builder
	builder.WriteString("\n\nKonteks identitas pembicara voice:")
	fmt.Fprintf(&builder, "\n- Pembicara saat ini: %s (user_id: %s).", currentName, valueOrUnknown(currentID))
	if lastID == "" && lastName == "" {
		builder.WriteString("\n- Status: is_continuation=false. Belum ada lawan bicara terakhir yang tercatat; nilai dari isi ucapan dan riwayat sebelum menjawab.")
		return builder.String()
	}
	fmt.Fprintf(&builder, "\n- Lawan bicara terakhir Kiara: %s (user_id: %s).", valueOrUnknown(lastName), valueOrUnknown(lastID))
	sameSpeaker := request.IsContinuation || (lastID != "" && currentID != "" && lastID == currentID)
	if sameSpeaker {
		builder.WriteString("\n- Status: is_continuation=true. Pembicara saat ini sama dengan orang terakhir yang diajak bicara Kiara. Perlakukan ucapannya sebagai lanjutan percakapan; jawab natural tanpa perlu menyebut nama.")
	} else {
		builder.WriteString("\n- Status: is_continuation=false. Pembicara saat ini berbeda dari lawan bicara terakhir Kiara. Jika ucapan ini tidak jelas ditujukan kepada Kiara, sedang mengobrol dengan orang lain, atau bukan lanjutan percakapan Kiara, balas HANYA dengan [SILENT].")
	}
	return builder.String()
}

func valueOrUnknown(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "tidak diketahui"
	}
	return trimmed
}

func formatRecentTranscripts(items []string) string {
	cleaned := make([]string, 0, len(items))
	for _, raw := range items {
		line := strings.Join(strings.Fields(raw), " ")
		if line == "" {
			continue
		}
		cleaned = append(cleaned, capPromptText(line, maxTranscriptLineLen))
	}
	if len(cleaned) > maxRecentTranscripts {
		cleaned = cleaned[len(cleaned)-maxRecentTranscripts:]
	}
	if len(cleaned) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n\nRiwayat ucapan terbaru di voice channel:")
	for _, line := range cleaned {
		builder.WriteString("\n- ")
		builder.WriteString(line)
	}
	return builder.String()
}

func (s *Service) sendConfigurationNotice(conn *ipc.Conn, requestID string) error {
	notice := strings.Join([]string{
		"LLM belum dikonfigurasi, jadi chat belum bisa diproses.",
		"Atur lewat slash command berikut:",
		"",
		"  /config set llm_base_url https://api.openai.com/v1",
		"  /config set llm_api_key <api-key>",
		"  /config set llm_model gpt-4o-mini",
		"",
		"Untuk endpoint lokal tanpa autentikasi, isi llm_api_key dengan nilai apa pun.",
	}, "\n")

	if err := conn.Reply(requestID, ipc.TypeChatDelta, ipc.ChatDelta{Content: notice}); err != nil {
		return err
	}
	return conn.Reply(requestID, ipc.TypeResult, ipc.ChatResult{
		Content: notice,
		Notice:  true,
	})
}

func requestToolOwner(session memory.Session, request ipc.ChatRequest) bool {
	if strings.EqualFold(strings.TrimSpace(session.Source), "cli") {
		return true
	}
	return request.IsOwner
}

func buildToolExecuteOptions(session memory.Session, request ipc.ChatRequest, guest bool) tools.ExecuteOptions {
	options := tools.ExecuteOptions{
		Cwd:       session.Cwd,
		Source:    session.Source,
		SessionID: session.ID,
		UserID:    strings.TrimSpace(request.UserID),
		UserName:  strings.TrimSpace(request.UserName),
		IsOwner:   requestToolOwner(session, request),
	}
	if request.DiscordContext != nil {
		options.DiscordContext = tools.DiscordContext{
			GuildID:            request.DiscordContext.GuildID,
			ChannelID:          request.DiscordContext.ChannelID,
			UserVoiceChannelID: request.DiscordContext.UserVoiceChannelID,
		}
	}
	return options
}

func (s *Service) executeTool(ctx context.Context, session memory.Session, request ipc.ChatRequest, call llm.ToolCall, guest bool) string {
	if guest && !guestAllowedTools[call.Function.Name] {
		log.Printf("daemon: tool guest ditolak session=%s tool=%s", session.ID, call.Function.Name)
		return "tool ditolak: Guest tidak memiliki izin mengakses tool sistem."
	}
	if shouldRunInBackground(call.Function.Name, call.Function.Arguments) {
		return s.startBackgroundTool(session, request, call, guest)
	}
	toolCtx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()

	output, err := s.executeRegistryTool(toolCtx, call.Function.Name, call.Function.Arguments, buildToolExecuteOptions(session, request, guest), false)
	if err != nil {
		return truncateToolHistory("tool error: " + err.Error())
	}
	return truncateToolHistory(output)
}

func truncateToolHistory(output string) string {
	runes := []rune(output)
	if len(runes) <= maxToolHistoryRunes {
		return output
	}
	marker := "\n… (output tool dipotong)"
	keep := maxToolHistoryRunes - len([]rune(marker))
	if keep < 0 {
		keep = 0
	}
	return string(runes[:keep]) + marker
}

func formatUserMessage(request ipc.ChatRequest, content string) (string, bool, bool) {
	name := sanitizeSenderName(request.UserName)
	userID := strings.TrimSpace(request.UserID)
	hasIdentity := name != "" || userID != "" || request.IsOwner
	if !hasIdentity {
		return content, false, false
	}
	if name == "" {
		name = "User"
	}
	if request.IsOwner {
		return fmt.Sprintf("[%s (Owner)]: %s", name, content), false, true
	}
	return fmt.Sprintf("[%s (Guest)]: %s", name, content), true, true
}

func sanitizeSenderName(raw string) string {
	cleaned := strings.Join(strings.Fields(raw), " ")
	cleaned = strings.NewReplacer("[", "", "]", "").Replace(cleaned)
	runes := []rune(cleaned)
	if len(runes) > maxSenderNameLength {
		cleaned = string(runes[:maxSenderNameLength])
	}
	return strings.TrimSpace(cleaned)
}

func filterToolDefinitions(definitions []llm.Tool, guest bool) []llm.Tool {
	if !guest {
		return definitions
	}
	filtered := make([]llm.Tool, 0, len(definitions))
	for _, definition := range definitions {
		if guestAllowedTools[definition.Function.Name] {
			filtered = append(filtered, definition)
		}
	}
	return filtered
}

func multiUserPrompt(guest bool, hasIdentity bool) string {
	base := "\n\nAturan multi-user: perhatikan label [Nama (Owner)] atau [Nama (Guest)] di setiap pesan. " +
		"Sapa lawan bicara sesuai namanya secara natural dan sesuaikan konteks obrolan dengan siapa yang sedang berbicara. " +
		"Hanya Owner yang berwenang menjalankan perintah file, terminal, kontrol desktop, atau menyimpan dan mengakses catatan pribadi. " +
		"Jika Guest meminta hal-hal tersebut atau menanyakan isi file atau data pribadi Owner, tolak secara santai dan jenaka sesuai karakter Kiara tanpa membocorkan informasi sensitif."
	if !hasIdentity {
		return base
	}
	if guest {
		return base + "\nLawan bicara saat ini adalah Guest. Tool sistem lokal tidak tersedia untuknya; jangan mengaku bisa mengakses file, terminal, desktop, atau memori pribadi. Guest hanya boleh memakai memory_save untuk category contact_profile dengan target_user_id sama dengan user_id dirinya sendiri dan music_ctl untuk memutar atau mengontrol musik di voice channel."
	}
	return base + "\nLawan bicara saat ini adalah Owner. Kamu boleh memakai tool sistem lokal sesuai kebutuhan."
}

func contactPromptSummary(contact memory.ContactProfile) string {
	name := strings.TrimSpace(contact.Name)
	if nickname := strings.TrimSpace(contact.Nickname); nickname != "" {
		name += " (panggilan " + nickname + ")"
	}
	if note := strings.TrimSpace(contact.Note); note != "" {
		return name + " — " + note
	}
	return name
}

func capPromptText(value string, limit int) string {
	trimmed := strings.TrimSpace(value)
	runes := []rune(trimmed)
	if limit <= 0 || len(runes) <= limit {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:limit])) + "…"
}

func buildSystemPrompt(persona string, session memory.Session, memories []memory.Memory, guest bool) string {
	return buildSystemPromptForOrigin(persona, session, memories, guest, "")
}

func buildSystemPromptForOrigin(persona string, session memory.Session, memories []memory.Memory, guest bool, origin string, characterBlocks ...string) string {
	guestMode := isGuestPromptSession(guest, session.ID)
	promptOrigin := resolveEnvironmentOrigin(origin, session.ID)
	voiceMode := promptOrigin == "voice"
	var builder strings.Builder

	// Prefix stabil diletakkan lebih dulu agar provider LLM dapat melakukan
	// prefix/KV caching. Semua bagian yang berubah per turn (waktu, memori,
	// character state) ditulis setelah blok statis ini.
	builder.WriteString(strings.TrimSpace(persona))

	if guestMode {
		builder.WriteString("\n\nTool sistem lokal (file, shell, desktop, memori pribadi Owner, dan MCP) tidak tersedia untuk Guest. Jangan mengarang akses atau hasil perintah.")
		builder.WriteString(" Guest hanya boleh memakai memory_save untuk category contact_profile guna mencatat profil dirinya sendiri dengan target_user_id sama dengan user_id pengirim dan music_ctl untuk memutar atau mengontrol musik di voice channel.")
		builder.WriteString("\n\n")
		builder.WriteString(FormatEnvironmentBlock(true, promptOrigin, session.ID))
	} else {
		builder.WriteString("\n\nGunakan tool yang tersedia bila butuh data atau aksi nyata dari sistem. Jangan mengarang isi berkas atau hasil perintah.")
		if voiceMode {
			builder.WriteString(voiceSkillsPrompt())
		} else {
			builder.WriteString(skillsPrompt())
		}
		builder.WriteString("\n\n")
		builder.WriteString(FormatEnvironmentBlock(false, promptOrigin, session.ID))
	}
	builder.WriteString("\n\nAturan gaya:")
	builder.WriteString("\n- Jika user bilang \"skip\" atau mengganti topik, langsung ikuti topik baru tanpa mengulang pertanyaan lama.")
	builder.WriteString("\n- Saat berada di mode voice, jaga format lisan tanpa markdown, simbol, daftar bernomor, atau emoji.")
	builder.WriteString("\n- Jika user meminta konten untuk dibaca sendiri (misalnya lirik, kode, tabel, atau daftar panjang) atau meminta jangan dibacakan/tulis di chat, awali balasan dengan [TEXT_ONLY] diikuti isi teksnya. Bridge akan mengirim teks itu ke chat tanpa membacakannya lewat TTS. Jangan memakai tag ini untuk jawaban lisan biasa.")

	// Konteks dinamis per turn/sesi dimulai di sini.
	builder.WriteString("\n\nKonteks runtime:")
	fmt.Fprintf(&builder, "\n- Sesi: %s (%s)", session.Name, session.ID)
	if strings.TrimSpace(session.Cwd) == "" {
		builder.WriteString("\n- Working directory: tidak terikat")
	} else {
		fmt.Fprintf(&builder, "\n- Working directory: %s", session.Cwd)
	}
	fmt.Fprintf(&builder, "\n- Waktu lokal: %s", time.Now().Format("Monday, 02 January 2006 15:04 MST"))

	builder.WriteString("\n\nMemori jangka panjang:")
	if guestMode {
		builder.WriteString(" tidak tersedia untuk Guest.")
	} else if len(memories) == 0 {
		builder.WriteString(" belum ada.")
	} else {
		for _, item := range memories {
			fact := strings.TrimSpace(item.Fact)
			if len(fact) > 400 {
				fact = fact[:400] + "…"
			}
			fmt.Fprintf(&builder, "\n- [%s] %s", item.Category, fact)
		}
	}

	if !guestMode && len(characterBlocks) > 0 {
		if trimmed := strings.TrimSpace(characterBlocks[0]); trimmed != "" {
			builder.WriteString("\n\n")
			builder.WriteString(trimmed)
		}
	}
	return builder.String()
}
