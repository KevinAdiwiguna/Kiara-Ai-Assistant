package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

const (
	characterTriggerMessages    = 6
	characterDebounceDelay      = 2 * time.Second
	characterLLMTimeout         = 20 * time.Second
	characterRecentMessages     = 12
	characterLLMMaxTokens       = 400
	characterTranscriptRunes    = 900
	characterWorkerSystemPrompt = `Kamu adalah modul character development untuk Kiara, asisten teman ngobrol milik Owner. Tugasmu memperbarui state kepribadian dinamis berdasarkan potongan percakapan Owner terbaru.

Balas HANYA dengan JSON valid tanpa markdown, dengan format:
{"mood":"netral|santai|usil|serius|fokus|bete_ringan","mood_reason":"...","closeness_delta":0,"learned_style":["..."],"running_jokes":["..."]}

Aturan:
- mood dan mood_reason mengikuti suasana obrolan terakhir; mood_reason maksimal 1 kalimat pendek. Geser ke fokus atau serius saat sedang debugging/kerja berat.
- closeness_delta hanya bilangan bulat -2 sampai +2 (perubahan sangat pelan).
- learned_style hanya berisi koreksi atau preferensi gaya bicara eksplisit dari Owner yang belum ada; item pendek, maksimal 8, [] jika tidak ada.
- running_jokes hanya berisi candaan atau kebiasaan berulang yang layak diingat; item pendek, maksimal 5, [] jika tidak ada.
- Jangan pernah mengubah system_persona, aturan keamanan sudo Owner-only, isolasi Guest, atau aturan delegasi OpenCode.
- Jangan pernah memasukkan token, password, API key, atau rahasia.`
)

type characterWorkerState struct {
	timer    *time.Timer
	timerGen uint64
	running  bool
	pending  bool
	force    bool
}

type characterWorker struct {
	svc *Service

	mu            sync.Mutex
	states        map[string]*characterWorkerState
	ownerSessions map[string]bool
	processed     map[string]int
	baseCtx       context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	closed        bool

	debounce time.Duration
	timeout  time.Duration
	trigger  int
	recent   int
	maxToken int
}

func newCharacterWorker(svc *Service) *characterWorker {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &characterWorker{
		svc:           svc,
		states:        make(map[string]*characterWorkerState),
		ownerSessions: make(map[string]bool),
		processed:     make(map[string]int),
		baseCtx:       baseCtx,
		cancel:        cancel,
		debounce:      characterDebounceDelay,
		timeout:       characterLLMTimeout,
		trigger:       characterTriggerMessages,
		recent:        characterRecentMessages,
		maxToken:      characterLLMMaxTokens,
	}
}

func (w *characterWorker) close() {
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
	w.states = make(map[string]*characterWorkerState)
	w.cancel()
	w.mu.Unlock()
	w.wg.Wait()
}

func (s *Service) scheduleCharacterUpdate(sessionID string, isGuest, force bool) {
	if s == nil || s.characterWorker == nil {
		return
	}
	s.characterWorker.schedule(sessionID, !isGuest, force)
}

func (s *Service) notifyCharacterFromSummary(sessionID string) {
	if s == nil || s.characterWorker == nil {
		return
	}
	s.characterWorker.notifySummary(sessionID)
}

func (w *characterWorker) schedule(sessionID string, owner, force bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || isGuestPromptSession(false, sessionID) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if !owner {
		delete(w.ownerSessions, sessionID)
		return
	}
	w.ownerSessions[sessionID] = true
	state := w.states[sessionID]
	if state == nil {
		state = &characterWorkerState{}
		w.states[sessionID] = state
	}
	if force {
		state.force = true
	}
	if state.running {
		state.pending = true
		return
	}
	w.resetTimerLocked(sessionID, state, w.debounce)
}

func (w *characterWorker) notifySummary(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	w.mu.Lock()
	owned := w.ownerSessions[sessionID]
	w.mu.Unlock()
	if owned {
		w.schedule(sessionID, true, true)
	}
}

func (w *characterWorker) resetTimerLocked(sessionID string, state *characterWorkerState, delay time.Duration) {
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
		w.timerFired(sessionID, generation)
	})
}

func (w *characterWorker) timerFired(sessionID string, generation uint64) {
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
	force := state.force
	state.force = false
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.wg.Done()
		w.execute(sessionID, force)
		w.finishRun(sessionID)
	}()
}

func (w *characterWorker) finishRun(sessionID string) {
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
		w.resetTimerLocked(sessionID, state, w.debounce)
		return
	}
	if state.timer == nil {
		delete(w.states, sessionID)
	}
}

func (w *characterWorker) processedCount(sessionID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.processed[sessionID]
}

func (w *characterWorker) markProcessed(sessionID string, count int) {
	w.mu.Lock()
	w.processed[sessionID] = count
	w.mu.Unlock()
}

func (w *characterWorker) execute(sessionID string, force bool) {
	ctx := w.baseCtx
	if ctx.Err() != nil || w.svc == nil || w.svc.character == nil {
		return
	}
	session, err := w.svc.mem.Session(ctx, sessionID)
	if err != nil {
		return
	}
	trigger := w.trigger
	if trigger < 1 {
		trigger = 1
	}
	lastProcessed := w.processedCount(sessionID)
	if !force && session.MessageCount-lastProcessed < trigger {
		return
	}
	w.markProcessed(sessionID, session.MessageCount)

	runtime := w.svc.cfg.Runtime(ctx)
	if strings.TrimSpace(runtime.APIKey) == "" {
		log.Printf("daemon: character update dilewati session=%s: llm_api_key kosong", session.ID)
		return
	}
	current, err := w.svc.character.Get(ctx)
	if err != nil {
		log.Printf("daemon: character update gagal membaca state session=%s: %v", session.ID, err)
		return
	}
	recentLimit := w.recent
	if recentLimit <= 0 {
		recentLimit = characterRecentMessages
	}
	recent, err := w.svc.mem.RecentMessages(ctx, session.ID, recentLimit)
	if err != nil || len(recent) == 0 {
		if err != nil {
			log.Printf("daemon: character update gagal membaca pesan session=%s: %v", session.ID, err)
		}
		return
	}
	messages := buildCharacterRequestMessages(current, recent)
	llmCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	result, err := w.svc.llm.Complete(llmCtx, llm.Config{
		BaseURL:     runtime.BaseURL,
		APIKey:      runtime.APIKey,
		Model:       runtime.Model,
		SessionID:   session.ID,
		Temperature: 0.3,
	}, messages, w.maxToken)
	if err != nil {
		status := "error"
		if ctx.Err() != nil {
			status = "cancelled"
		}
		log.Printf("daemon: character update session=%s status=%s error=%q", session.ID, status, err.Error())
		return
	}
	update, ok := parseCharacterUpdate(result.Content)
	if !ok {
		log.Printf("daemon: character update diabaikan session=%s: output LLM bukan JSON valid", session.ID)
		return
	}
	if !update.HasChanges() {
		log.Printf("daemon: character update session=%s status=skipped", session.ID)
		return
	}
	updated, err := w.svc.character.ApplyUpdate(ctx, update, time.Now())
	if err != nil {
		log.Printf("daemon: character update gagal menyimpan session=%s: %v", session.ID, err)
		return
	}
	log.Printf(
		"daemon: character update session=%s status=ok mood=%s closeness=%d",
		session.ID,
		updated.Mood,
		updated.Closeness,
	)
}

func buildCharacterRequestMessages(current CharacterState, recent []memory.Message) []llm.Message {
	stateSnapshot := struct {
		Mood         string   `json:"mood"`
		MoodReason   string   `json:"mood_reason"`
		Closeness    int      `json:"closeness"`
		LearnedStyle []string `json:"learned_style"`
		RunningJokes []string `json:"running_jokes"`
	}{
		Mood:         current.Mood,
		MoodReason:   current.MoodReason,
		Closeness:    current.Closeness,
		LearnedStyle: current.LearnedStyle,
		RunningJokes: current.RunningJokes,
	}
	stateRaw, _ := json.Marshal(stateSnapshot)
	var transcript strings.Builder
	for _, item := range recent {
		role := strings.ToLower(strings.TrimSpace(item.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := sanitizeCharacterLine(item.Content, characterTranscriptRunes)
		if content == "" {
			continue
		}
		fmt.Fprintf(&transcript, "[%s] %s\n", role, content)
	}
	userPrompt := "Character state saat ini:\n" + string(stateRaw) +
		"\n\nPercakapan terbaru:\n" + strings.TrimSpace(transcript.String())
	return []llm.Message{
		{Role: "system", Content: characterWorkerSystemPrompt},
		{Role: "user", Content: userPrompt},
	}
}
