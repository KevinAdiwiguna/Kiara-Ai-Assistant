package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

const (
	summaryOtherLimit      = 3
	summaryOtherMaxChars   = 1200
	summaryTriggerMessages = 6
	summaryRecentMessages  = 16
	summaryDebounceDelay   = 2 * time.Second
	summaryIdleDelay       = 3 * time.Minute
	summaryLLMTimeout      = 25 * time.Second
	summaryLLMMaxTokens    = 512
	summaryFactCategory    = "general"
	summaryMaxFacts        = 2
	summaryMaxSummaryRunes = 600
	summaryMaxFactRunes    = 500
	summarySystemPrompt    = `Kamu adalah mesin ringkasan memori jangka panjang untuk asisten pribadi Kiara. Tugasmu merangkum sesi percakapan menjadi ringkasan singkat dan mengekstrak fakta jangka panjang penting tentang Owner atau proyek.

Balas HANYA dengan JSON valid tanpa markdown, dengan format persis:
{"summary":"...","new_facts":["..."]}

Aturan:
- "summary": maksimal 4 kalimat pendek Bahasa Indonesia berisi topik aktif, keputusan, dan tindak lanjut penting. Jangan menyalin mentah chat log.
- "new_facts": array berisi 0-2 string fakta jangka panjang penting tentang Owner atau proyek. Kosongkan jika tidak ada fakta baru. Jangan mengulang fakta yang sudah ada di ringkasan lama atau fakta sepele.
- Jangan pernah memasukkan rahasia, token, password, atau API key.`
)

type sessionSummaryState struct {
	timer        *time.Timer
	timerGen     uint64
	running      bool
	pending      bool
	lastActivity time.Time
}

type summaryWorker struct {
	svc *Service

	mu       sync.Mutex
	states   map[string]*sessionSummaryState
	baseCtx  context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	closed   bool
	debounce time.Duration
	idle     time.Duration
	timeout  time.Duration
	trigger  int
	recent   int
	maxToken int
}

func newSummaryWorker(svc *Service) *summaryWorker {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &summaryWorker{
		svc:      svc,
		states:   make(map[string]*sessionSummaryState),
		baseCtx:  baseCtx,
		cancel:   cancel,
		debounce: summaryDebounceDelay,
		idle:     summaryIdleDelay,
		timeout:  summaryLLMTimeout,
		trigger:  summaryTriggerMessages,
		recent:   summaryRecentMessages,
		maxToken: summaryLLMMaxTokens,
	}
}

func (w *summaryWorker) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	for _, state := range w.states {
		if state.timer != nil {
			state.timer.Stop()
			state.timer = nil
		}
	}
	w.states = make(map[string]*sessionSummaryState)
	w.cancel()
	w.mu.Unlock()
	w.wg.Wait()
}

func (s *Service) scheduleSessionSummary(sessionID string) {
	if s == nil || s.summary == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !isOwnerSummarySession(sessionID) {
		return
	}
	s.summary.schedule(sessionID)
}

func isOwnerSummarySession(sessionID string) bool {
	normalized := strings.ToLower(strings.TrimSpace(sessionID))
	return normalized != "" && !strings.HasPrefix(normalized, "voice-guest:")
}

func (w *summaryWorker) schedule(sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	state := w.states[sessionID]
	if state == nil {
		state = &sessionSummaryState{}
		w.states[sessionID] = state
	}
	state.lastActivity = time.Now()
	if state.running {
		state.pending = true
		return
	}
	w.resetTimerLocked(sessionID, state, w.debounce, false)
}

func (w *summaryWorker) resetTimerLocked(sessionID string, state *sessionSummaryState, delay time.Duration, idle bool) {
	if state.timer != nil {
		state.timer.Stop()
		state.timer = nil
	}
	if delay < 0 {
		delay = 0
	}
	state.timerGen++
	generation := state.timerGen
	state.timer = time.AfterFunc(delay, func() {
		w.timerFired(sessionID, generation, idle)
	})
}

func (w *summaryWorker) timerFired(sessionID string, generation uint64, idle bool) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	state := w.states[sessionID]
	if state == nil || state.timerGen != generation || state.running {
		w.mu.Unlock()
		return
	}
	state.timer = nil
	state.running = true
	state.pending = false
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.wg.Done()
		w.runCheck(sessionID, idle)
	}()
}

func (w *summaryWorker) runCheck(sessionID string, idle bool) {
	start := time.Now()
	ctx := w.baseCtx
	if ctx.Err() != nil {
		w.releaseCheck(sessionID, false, time.Time{})
		return
	}

	w.mu.Lock()
	lastActivity := time.Now()
	if state := w.states[sessionID]; state != nil {
		lastActivity = state.lastActivity
	}
	w.mu.Unlock()

	previous, hasPrevious, err := w.svc.mem.SessionSummary(ctx, sessionID)
	if err != nil {
		w.logSummaryError(sessionID, start, err)
		w.releaseCheck(sessionID, false, time.Time{})
		return
	}
	session, err := w.svc.mem.Session(ctx, sessionID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			w.logSummaryError(sessionID, start, err)
		}
		w.releaseCheck(sessionID, false, time.Time{})
		return
	}

	newMessages := session.MessageCount
	if hasPrevious {
		newMessages = session.MessageCount - previous.MessageCount
		if newMessages < 0 {
			newMessages = session.MessageCount
		}
	}
	shouldRun := false
	switch {
	case idle:
		shouldRun = newMessages > 0
	case newMessages >= w.trigger:
		shouldRun = true
	case newMessages > 0 && time.Since(lastActivity) >= w.idle:
		shouldRun = true
	}
	if !shouldRun {
		w.releaseCheck(sessionID, newMessages > 0, lastActivity)
		return
	}

	w.executeSummary(ctx, session, previous, hasPrevious)
	w.releaseCheck(sessionID, false, time.Time{})
}

func (w *summaryWorker) releaseCheck(sessionID string, rescheduleIdle bool, lastActivity time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := w.states[sessionID]
	if state == nil {
		return
	}
	state.running = false
	if w.closed {
		if state.timer != nil {
			state.timer.Stop()
			state.timer = nil
		}
		delete(w.states, sessionID)
		return
	}
	if state.pending {
		state.pending = false
		w.resetTimerLocked(sessionID, state, w.debounce, false)
		return
	}
	if rescheduleIdle {
		delay := w.idle - time.Since(lastActivity)
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		w.resetTimerLocked(sessionID, state, delay, true)
		return
	}
	if state.timer == nil {
		delete(w.states, sessionID)
	}
}

func (w *summaryWorker) executeSummary(ctx context.Context, session memory.Session, previous memory.SessionSummary, hasPrevious bool) {
	start := time.Now()
	runtime := w.svc.cfg.Runtime(ctx)
	if strings.TrimSpace(runtime.APIKey) == "" {
		w.logSummaryError(session.ID, start, errors.New("llm_api_key is not configured"))
		return
	}
	recentLimit := w.recent
	if recentLimit <= 0 {
		recentLimit = summaryRecentMessages
	}
	recent, err := w.svc.mem.RecentMessages(ctx, session.ID, recentLimit)
	if err != nil {
		w.logSummaryError(session.ID, start, err)
		return
	}
	if len(recent) == 0 {
		log.Printf("daemon: auto-summary session=%s status=skipped new_facts=0 duration_ms=%d", session.ID, time.Since(start).Milliseconds())
		return
	}
	oldSummary := ""
	if hasPrevious {
		oldSummary = previous.Summary
	}
	messages := buildSummaryRequestMessages(oldSummary, recent)
	llmCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	result, err := w.svc.llm.Complete(llmCtx, llm.Config{
		BaseURL:     runtime.BaseURL,
		APIKey:      runtime.APIKey,
		Model:       runtime.Model,
		SessionID:   session.ID,
		Temperature: runtime.Temperature,
	}, messages, w.maxToken)
	if err != nil {
		status := "error"
		if errors.Is(err, context.Canceled) {
			status = "cancelled"
		}
		log.Printf("daemon: auto-summary session=%s status=%s new_facts=0 duration_ms=%d error=%q", session.ID, status, time.Since(start).Milliseconds(), err.Error())
		return
	}

	parsed, parsedOK := parseSummaryOutput(result.Content)
	if parsed.Summary == "" && len(parsed.NewFacts) == 0 {
		w.logSummaryError(session.ID, start, errors.New("empty summary output"))
		return
	}
	if parsed.Summary != "" {
		if err := w.svc.mem.UpsertSessionSummary(ctx, session.ID, session.Source, parsed.Summary, session.MessageCount); err != nil {
			w.logSummaryError(session.ID, start, err)
			return
		}
	}
	newFacts := 0
	for _, fact := range parsed.NewFacts {
		_, inserted, err := w.svc.mem.AddMemoryIfUnique(ctx, fact, summaryFactCategory)
		if err != nil {
			log.Printf("daemon: auto-summary fact error session=%s error=%q", session.ID, err.Error())
			continue
		}
		if inserted {
			newFacts++
		}
	}
	w.svc.notifyCharacterFromSummary(session.ID)
	status := "ok"
	if !parsedOK {
		status = "fallback"
	}
	log.Printf("daemon: auto-summary session=%s status=%s new_facts=%d duration_ms=%d", session.ID, status, newFacts, time.Since(start).Milliseconds())
}

func (w *summaryWorker) logSummaryError(sessionID string, start time.Time, err error) {
	status := "error"
	if errors.Is(err, context.Canceled) {
		status = "cancelled"
	}
	log.Printf("daemon: auto-summary session=%s status=%s new_facts=0 duration_ms=%d error=%q", sessionID, status, time.Since(start).Milliseconds(), err.Error())
}

func buildSummaryRequestMessages(oldSummary string, recent []memory.Message) []llm.Message {
	var transcript strings.Builder
	for _, item := range recent {
		role := strings.ToLower(strings.TrimSpace(item.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		fmt.Fprintf(&transcript, "[%s] %s\n", role, content)
	}
	old := strings.TrimSpace(oldSummary)
	if old == "" {
		old = "(belum ada)"
	}
	user := "Ringkasan lama sesi ini:\n" + old + "\n\nPesan terbaru sesi:\n" + strings.TrimSpace(transcript.String())
	return []llm.Message{
		{Role: "system", Content: summarySystemPrompt},
		{Role: "user", Content: user},
	}
}

type summaryResult struct {
	Summary  string
	NewFacts []string
}

func parseSummaryOutput(raw string) (summaryResult, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return summaryResult{}, false
	}
	candidate := extractJSONObject(cleaned)
	if candidate != "" {
		var payload struct {
			Summary  string   `json:"summary"`
			NewFacts []string `json:"new_facts"`
		}
		if err := json.Unmarshal([]byte(candidate), &payload); err == nil {
			return normalizeSummaryResult(payload.Summary, payload.NewFacts), true
		}
	}
	fallback := stripCodeFence(cleaned)
	if fallback == "" || strings.HasPrefix(fallback, "{") || strings.HasPrefix(fallback, "[") {
		return summaryResult{}, false
	}
	return normalizeSummaryResult(fallback, nil), false
}

func extractJSONObject(raw string) string {
	cleaned := stripCodeFence(raw)
	start := strings.IndexByte(cleaned, '{')
	end := strings.LastIndexByte(cleaned, '}')
	if start < 0 || end <= start {
		return ""
	}
	return cleaned[start : end+1]
}

func stripCodeFence(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	trimmed = strings.TrimPrefix(trimmed, "```")
	if newline := strings.IndexByte(trimmed, '\n'); newline >= 0 {
		trimmed = trimmed[newline+1:]
	} else {
		return ""
	}
	trimmed = strings.TrimSpace(trimmed)
	trimmed = strings.TrimSuffix(trimmed, "```")
	return strings.TrimSpace(trimmed)
}

func normalizeSummaryResult(summary string, facts []string) summaryResult {
	cleaned := strings.Join(strings.Fields(summary), " ")
	cleaned = limitSummarySentences(cleaned, 4)
	cleaned = capPromptText(cleaned, summaryMaxSummaryRunes)
	result := summaryResult{Summary: cleaned}
	seen := make(map[string]bool, len(facts))
	for _, rawFact := range facts {
		if len(result.NewFacts) >= summaryMaxFacts {
			break
		}
		fact := strings.Join(strings.Fields(rawFact), " ")
		if fact == "" {
			continue
		}
		fact = capPromptText(fact, summaryMaxFactRunes)
		key := strings.ToLower(strings.TrimSpace(fact))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result.NewFacts = append(result.NewFacts, fact)
	}
	return result
}

func limitSummarySentences(value string, max int) string {
	if value == "" || max <= 0 {
		return value
	}
	runes := []rune(value)
	count := 0
	for index, char := range runes {
		if char != '.' && char != '!' && char != '?' {
			continue
		}
		if index < len(runes)-1 && runes[index+1] != ' ' {
			continue
		}
		count++
		if count >= max {
			return strings.TrimSpace(string(runes[:index+1]))
		}
	}
	return value
}

func crossSessionSummariesPrompt(summaries []memory.SessionSummary) string {
	if len(summaries) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n\n[Konteks Sesi Lain Terbaru]")
	added := 0
	for _, item := range summaries {
		summary := strings.Join(strings.Fields(item.Summary), " ")
		if summary == "" {
			continue
		}
		source := strings.TrimSpace(item.Source)
		if source == "" {
			source = "tidak diketahui"
		}
		builder.WriteString("\n- [")
		builder.WriteString(source)
		builder.WriteString("] ")
		if when := shortSummaryTime(item.UpdatedAt); when != "" {
			builder.WriteString(when)
			builder.WriteString(": ")
		}
		builder.WriteString(summary)
		added++
	}
	if added == 0 {
		return ""
	}
	return builder.String()
}

func shortSummaryTime(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.Local().Format("02 Jan 15:04")
		}
	}
	return trimmed
}
