package daemon

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func openCharacterTestStore(t *testing.T) (*CharacterStore, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return NewCharacterStore(database), database
}

func TestCharacterStateMigrationAndCRUD(t *testing.T) {
	ctx := context.Background()
	store, database := openCharacterTestStore(t)

	rows, err := database.QueryContext(ctx, `PRAGMA table_info(character_state)`)
	if err != nil {
		t.Fatalf("inspect character_state schema: %v", err)
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			t.Fatalf("scan schema column: %v", err)
		}
		columns[name] = true
	}
	rows.Close()
	for _, expected := range []string{
		"scope", "mood", "mood_reason", "mood_updated_at", "closeness", "running_jokes", "learned_style", "updated_at",
	} {
		if !columns[expected] {
			t.Errorf("character_state missing column %q", expected)
		}
	}

	var ownerRows int
	if err := database.QueryRowContext(ctx, `SELECT COUNT(*) FROM character_state WHERE scope = 'owner'`).Scan(&ownerRows); err != nil {
		t.Fatalf("count owner character row: %v", err)
	}
	if ownerRows != 1 {
		t.Fatalf("owner character row count = %d, want 1", ownerRows)
	}

	now := time.Now().UTC().Truncate(time.Second)
	state, err := store.GetAt(ctx, now)
	if err != nil {
		t.Fatalf("get default character state: %v", err)
	}
	if state.Scope != "owner" || state.Mood != "netral" || state.MoodReason != "" || state.Closeness != 50 {
		t.Fatalf("unexpected default state: %+v", state)
	}
	if len(state.RunningJokes) != 0 || len(state.LearnedStyle) != 0 {
		t.Fatalf("default lists should be empty: %+v", state)
	}

	saved, err := store.Save(ctx, CharacterState{
		Mood:          "usil",
		MoodReason:    "lagi iseng ngobrol",
		MoodUpdatedAt: now.Add(-time.Hour),
		Closeness:     72,
		RunningJokes:  []string{"deploy Jumat", "kopi dulu"},
		LearnedStyle:  []string{"jawab singkat", "pakai bahasa santai"},
		UpdatedAt:     now.Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("save character state: %v", err)
	}
	if saved.Scope != "owner" || saved.Mood != "usil" || saved.Closeness != 72 {
		t.Fatalf("unexpected saved state: %+v", saved)
	}

	got, err := store.GetAt(ctx, now)
	if err != nil {
		t.Fatalf("reload character state: %v", err)
	}
	if got.Mood != "usil" || got.MoodReason != "lagi iseng ngobrol" || got.Closeness != 72 {
		t.Fatalf("unexpected reloaded state: %+v", got)
	}
	if !reflect.DeepEqual(got.RunningJokes, saved.RunningJokes) || !reflect.DeepEqual(got.LearnedStyle, saved.LearnedStyle) {
		t.Fatalf("lists did not round-trip: got %+v saved %+v", got, saved)
	}

	mood := "fokus"
	reason := "debugging"
	delta := 1
	updated, err := store.ApplyUpdate(ctx, CharacterUpdate{
		Mood:           &mood,
		MoodReason:     &reason,
		ClosenessDelta: &delta,
	}, now)
	if err != nil {
		t.Fatalf("apply character update: %v", err)
	}
	if updated.Mood != "fokus" || updated.MoodReason != "debugging" || updated.Closeness != 73 {
		t.Fatalf("unexpected updated state: %+v", updated)
	}
	if !updated.MoodUpdatedAt.Equal(now) || !updated.UpdatedAt.Equal(now) {
		t.Fatalf("timestamps not refreshed: %+v", updated)
	}
}

func TestCharacterMoodDecayAfterIdle(t *testing.T) {
	ctx := context.Background()
	store, _ := openCharacterTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if _, err := store.Save(ctx, CharacterState{
		Mood:          "fokus",
		MoodReason:    "debugging",
		MoodUpdatedAt: now.Add(-characterMoodDecay - time.Minute),
		Closeness:     64,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("save stale mood: %v", err)
	}
	decayed, err := store.GetAt(ctx, now)
	if err != nil {
		t.Fatalf("get decayed state: %v", err)
	}
	if decayed.Mood != "netral" || decayed.MoodReason != "" {
		t.Fatalf("stale mood should decay to netral: %+v", decayed)
	}
	if decayed.Closeness != 64 {
		t.Fatalf("decay should not alter closeness: %+v", decayed)
	}

	if _, err := store.Save(ctx, CharacterState{
		Mood:          "serius",
		MoodReason:    "bahas kerjaan",
		MoodUpdatedAt: now.Add(-characterMoodDecay + time.Minute),
		Closeness:     64,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("save fresh mood: %v", err)
	}
	fresh, err := store.GetAt(ctx, now)
	if err != nil {
		t.Fatalf("get fresh state: %v", err)
	}
	if fresh.Mood != "serius" || fresh.MoodReason != "bahas kerjaan" {
		t.Fatalf("fresh mood should be preserved: %+v", fresh)
	}

	formatted := FormatCharacterStateBlock(CharacterState{
		Mood:          "usil",
		MoodReason:    "jahil",
		MoodUpdatedAt: now.Add(-characterMoodDecay - time.Minute),
		Closeness:     60,
	}, now)
	if !strings.Contains(formatted, "Mood: netral") || strings.Contains(formatted, "jahil") {
		t.Fatalf("formatted stale state should use netral mood: %q", formatted)
	}
}

func TestCharacterPromptFormatOwnerOriginsAndLimit(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	state := CharacterState{
		Mood:          "santai",
		MoodReason:    "ngobrol santai",
		MoodUpdatedAt: now,
		Closeness:     64,
		LearnedStyle:  []string{"jawab singkat", "jangan bertele-tele"},
		RunningJokes:  []string{"deploy Jumat"},
	}
	block := FormatCharacterStateBlock(state, now)
	for _, expected := range []string{
		"[Character State]",
		"Mood: santai",
		"ngobrol santai",
		"Closeness: 64/100",
		"Gaya dipelajari: jawab singkat; jangan bertele-tele",
		"Running jokes: deploy Jumat",
	} {
		if !strings.Contains(block, expected) {
			t.Errorf("character block missing %q: %q", expected, block)
		}
	}
	if len([]rune(block)) > characterPromptMaxRunes {
		t.Errorf("character block length = %d, want <= %d", len([]rune(block)), characterPromptMaxRunes)
	}

	longState := state
	longState.LearnedStyle = nil
	for index := 0; index < 20; index++ {
		longState.LearnedStyle = append(longState.LearnedStyle, strings.Repeat("gaya", 60)+string(rune('a'+index)))
	}
	longState.RunningJokes = nil
	for index := 0; index < 20; index++ {
		longState.RunningJokes = append(longState.RunningJokes, strings.Repeat("joke", 50)+string(rune('a'+index)))
	}
	longBlock := FormatCharacterStateBlock(longState, now)
	if len([]rune(longBlock)) > characterPromptMaxRunes {
		t.Fatalf("long character block should be capped at %d runes, got %d", characterPromptMaxRunes, len([]rune(longBlock)))
	}

	origins := []struct {
		origin string
		id     string
		want   string
	}{
		{origin: "voice", id: "voice:123", want: "Bicara singkat"},
		{origin: "text", id: "text:123", want: "terstruktur"},
		{origin: "cli", id: "cli-session", want: "langsung ke inti"},
	}
	for _, testCase := range origins {
		env := FormatEnvironmentBlock(false, testCase.origin, testCase.id)
		if !strings.Contains(env, "[Konteks Lingkungan]") || !strings.Contains(env, testCase.want) {
			t.Errorf("environment block for %s unexpected: %q", testCase.origin, env)
		}
		prompt := buildSystemPromptForOrigin(
			"persona",
			memory.Session{Name: "uji", ID: testCase.id},
			nil,
			false,
			testCase.origin,
			block,
		)
		if !strings.Contains(prompt, "[Character State]") || !strings.Contains(prompt, "[Konteks Lingkungan]") {
			t.Errorf("owner %s prompt missing character/environment block", testCase.origin)
		}
		if !strings.Contains(prompt, testCase.want) {
			t.Errorf("owner %s prompt missing environment text %q", testCase.origin, testCase.want)
		}
	}
}

func TestGuestPromptIsolation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ownerBlock := FormatCharacterStateBlock(CharacterState{
		Mood:          "usil",
		MoodReason:    "RAHASIA_MOOD_OWNER",
		MoodUpdatedAt: now,
		Closeness:     88,
		LearnedStyle:  []string{"RAHASIA_GAYA_OWNER"},
		RunningJokes:  []string{"RAHASIA_JOKE_OWNER"},
	}, now)
	ownerMemory := []memory.Memory{{Fact: "RAHASIA_MEMORI_OWNER", Category: "general"}}

	cases := []struct {
		name    string
		guest   bool
		session memory.Session
		origin  string
	}{
		{
			name:    "guest flag",
			guest:   true,
			session: memory.Session{Name: "uji", ID: "text:123"},
			origin:  "text",
		},
		{
			name:    "voice guest session id",
			guest:   false,
			session: memory.Session{Name: "uji", ID: "voice-guest:123:456"},
			origin:  "voice",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			prompt := buildSystemPromptForOrigin(
				"persona",
				testCase.session,
				ownerMemory,
				testCase.guest,
				testCase.origin,
				ownerBlock,
			)
			for _, forbidden := range []string{
				"[Character State]",
				"RAHASIA_MOOD_OWNER",
				"RAHASIA_GAYA_OWNER",
				"RAHASIA_JOKE_OWNER",
				"RAHASIA_MEMORI_OWNER",
				"Gaya dipelajari",
				"Running jokes",
			} {
				if strings.Contains(prompt, forbidden) {
					t.Errorf("guest prompt leaked %q", forbidden)
				}
			}
			for _, required := range []string{
				"[Konteks Lingkungan]",
				"Guest",
				"ramah dan santai",
				"jaga jarak",
				"Jangan membocorkan konteks, memori, atau data Owner",
			} {
				if !strings.Contains(prompt, required) {
					t.Errorf("guest prompt missing %q", required)
				}
			}
		})
	}
}

func TestCharacterUpdateValidationAndClamping(t *testing.T) {
	raw := "```json\n" + `{
		"mood": "FOKUS",
		"mood_reason": "  debugging   berat  ",
		"closeness_delta": 9,
		"learned_style": ["jawab singkat", "Jawab Singkat", "", "  "],
		"running_jokes": ["deploy jumat"]
	}` + "\n```"
	update, ok := parseCharacterUpdate(raw)
	if !ok {
		t.Fatal("expected valid fenced JSON to parse")
	}
	if update.Mood == nil || *update.Mood != "fokus" {
		t.Fatalf("mood should be normalized, got %v", update.Mood)
	}
	if update.ClosenessDelta == nil || *update.ClosenessDelta != 9 {
		t.Fatalf("unexpected closeness delta: %v", update.ClosenessDelta)
	}
	if !update.HasChanges() {
		t.Fatal("update should be marked as having changes")
	}

	for _, invalid := range []string{"", "ini bukan json", `{"mood":`, `{"mood": 123}`} {
		if _, ok := parseCharacterUpdate(invalid); ok {
			t.Errorf("invalid output should be rejected: %q", invalid)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	moodReason := " debugging berat "
	delta := 9
	style := []string{"lama", "Baru", "baru", strings.Repeat("panjang", 40), "x3"}
	for index := 0; index < 10; index++ {
		style = append(style, "gaya-"+string(rune('a'+index)))
	}
	jokes := []string{"joke lama", "JOKE LAMA", "joke baru", "joke ketiga", "joke keempat", "joke kelima", "joke keenam"}
	base := CharacterState{
		Scope:         "owner",
		Mood:          "netral",
		Closeness:     50,
		LearnedStyle:  []string{"lama"},
		RunningJokes:  []string{"joke lama"},
		MoodUpdatedAt: now.Add(-time.Hour),
	}
	updated := applyCharacterUpdate(base, CharacterUpdate{
		Mood:           update.Mood,
		MoodReason:     &moodReason,
		ClosenessDelta: &delta,
		LearnedStyle:   style,
		RunningJokes:   jokes,
	}, now)
	if updated.Mood != "fokus" || updated.MoodReason != "debugging berat" || !updated.MoodUpdatedAt.Equal(now) {
		t.Fatalf("mood update not applied correctly: %+v", updated)
	}
	if updated.Closeness != 52 {
		t.Fatalf("closeness delta should clamp to +2: got %d", updated.Closeness)
	}
	if len(updated.LearnedStyle) != characterMaxLearnedStyle {
		t.Fatalf("learned style count = %d, want %d", len(updated.LearnedStyle), characterMaxLearnedStyle)
	}
	if len(updated.RunningJokes) != characterMaxRunningJokes {
		t.Fatalf("running jokes count = %d, want %d", len(updated.RunningJokes), characterMaxRunningJokes)
	}
	seenStyle := map[string]bool{}
	for _, item := range updated.LearnedStyle {
		if len([]rune(item)) > characterMaxStyleItemRunes {
			t.Errorf("learned style item too long: %d runes", len([]rune(item)))
		}
		key := strings.ToLower(item)
		if seenStyle[key] {
			t.Errorf("duplicate learned style item: %q", item)
		}
		seenStyle[key] = true
	}
	seenJokes := map[string]bool{}
	for _, item := range updated.RunningJokes {
		key := strings.ToLower(item)
		if seenJokes[key] {
			t.Errorf("duplicate running joke item: %q", item)
		}
		seenJokes[key] = true
	}

	negative := -99
	clampedLow := applyCharacterUpdate(CharacterState{Closeness: 1}, CharacterUpdate{ClosenessDelta: &negative}, now)
	if clampedLow.Closeness != 0 {
		t.Fatalf("closeness lower clamp failed: %d", clampedLow.Closeness)
	}
	positive := 99
	clampedHigh := applyCharacterUpdate(CharacterState{Closeness: 99}, CharacterUpdate{ClosenessDelta: &positive}, now)
	if clampedHigh.Closeness != 100 {
		t.Fatalf("closeness upper clamp failed: %d", clampedHigh.Closeness)
	}

	invalidMood := "marah_banget"
	unchanged := applyCharacterUpdate(base, CharacterUpdate{Mood: &invalidMood, MoodReason: &moodReason, ClosenessDelta: &delta}, now)
	if unchanged.Mood != "netral" || unchanged.MoodReason != "" {
		t.Fatalf("invalid mood should be ignored: %+v", unchanged)
	}
}

func TestCharacterIPCHandlersAndMoodValidation(t *testing.T) {
	h := newHarness(t, "", "")
	ctx := context.Background()

	decodeState := func(message ipc.Message) ipc.CharacterState {
		t.Helper()
		var state ipc.CharacterState
		if err := message.Decode(&state); err != nil {
			t.Fatalf("decode character state: %v", err)
		}
		return state
	}

	message, err := h.client.Call(ctx, ipc.TypeCharacterGet, nil, nil)
	if err != nil {
		t.Fatalf("character_get: %v", err)
	}
	initial := decodeState(message)
	if initial.Mood != "netral" || initial.MoodReason != "" || initial.Closeness != 50 {
		t.Fatalf("unexpected initial IPC state: %+v", initial)
	}
	if len(initial.RunningJokes) != 0 || len(initial.LearnedStyle) != 0 {
		t.Fatalf("initial lists should be empty: %+v", initial)
	}
	if initial.UpdatedAt == "" || initial.MoodUpdatedAt == "" {
		t.Fatalf("timestamps should be returned: %+v", initial)
	}

	message, err = h.client.Call(ctx, ipc.TypeCharacterSetMood, ipc.CharacterSetMoodRequest{
		Mood:       "fokus",
		MoodReason: "debugging",
	}, nil)
	if err != nil {
		t.Fatalf("character_set_mood valid: %v", err)
	}
	changed := decodeState(message)
	if changed.Mood != "fokus" || changed.MoodReason != "debugging" || changed.Closeness != 50 {
		t.Fatalf("unexpected state after set mood: %+v", changed)
	}
	stored, err := h.service.character.GetAt(ctx, time.Now())
	if err != nil {
		t.Fatalf("read stored character state: %v", err)
	}
	if stored.Mood != "fokus" || stored.MoodReason != "debugging" {
		t.Fatalf("store was not updated: %+v", stored)
	}

	_, err = h.client.Call(ctx, ipc.TypeCharacterSetMood, ipc.CharacterSetMoodRequest{
		Mood: "marah",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "mood tidak valid") {
		t.Fatalf("invalid mood should be rejected, got %v", err)
	}
	afterInvalid, err := h.service.character.GetAt(ctx, time.Now())
	if err != nil {
		t.Fatalf("read state after invalid mood: %v", err)
	}
	if afterInvalid.Mood != "fokus" {
		t.Fatalf("invalid mood should not change stored mood: %+v", afterInvalid)
	}

	if _, err := h.service.character.Save(ctx, CharacterState{
		Mood:          "serius",
		MoodReason:    "rapat",
		MoodUpdatedAt: time.Now().UTC().Add(-characterMoodDecay - time.Minute),
		Closeness:     65,
		UpdatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed stale mood: %v", err)
	}
	message, err = h.client.Call(ctx, ipc.TypeCharacterGet, nil, nil)
	if err != nil {
		t.Fatalf("character_get after stale mood: %v", err)
	}
	decayed := decodeState(message)
	if decayed.Mood != "netral" || decayed.MoodReason != "" || decayed.Closeness != 65 {
		t.Fatalf("character_get should expose decayed effective mood: %+v", decayed)
	}

	message, err = h.client.Call(ctx, ipc.TypeCharacterReset, nil, nil)
	if err != nil {
		t.Fatalf("character_reset: %v", err)
	}
	reset := decodeState(message)
	if reset.Mood != "netral" || reset.MoodReason != "" || reset.Closeness != 50 {
		t.Fatalf("unexpected reset state: %+v", reset)
	}
	if len(reset.RunningJokes) != 0 || len(reset.LearnedStyle) != 0 {
		t.Fatalf("reset lists should be empty: %+v", reset)
	}
	resetStored, err := h.service.character.GetAt(ctx, time.Now())
	if err != nil {
		t.Fatalf("read reset state: %v", err)
	}
	if resetStored.Closeness != 50 || resetStored.Mood != "netral" {
		t.Fatalf("reset was not persisted: %+v", resetStored)
	}
}

func TestChatPromptInjectsOwnerCharacterStateAndIsolatesGuest(t *testing.T) {
	var mu sync.Mutex
	prompts := make(map[string]string)
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			lastUser := ""
			for _, message := range request.Messages {
				if message.Role == "user" {
					lastUser = message.Content
				}
			}
			mu.Lock()
			switch {
			case strings.Contains(lastUser, "owner-char"):
				prompts["owner"] = request.Messages[0].Content
			case strings.Contains(lastUser, "guest-char"):
				prompts["guest"] = request.Messages[0].Content
			}
			mu.Unlock()
		}
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()
	h := newHarness(t, server.URL, "test-key")
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := h.service.character.Save(context.Background(), CharacterState{
		Mood:          "usil",
		MoodReason:    "iseng ngobrol",
		MoodUpdatedAt: now,
		Closeness:     77,
		LearnedStyle:  []string{"RAHASIA_GAYA_CHAT"},
		RunningJokes:  []string{"RAHASIA_JOKE_CHAT"},
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("seed character state: %v", err)
	}
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "text:owner-char",
		Content:   "owner-char",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
		Origin:    "text",
	})
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "voice-guest:1:2",
		Content:   "guest-char",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
		Origin:    "voice",
	})
	mu.Lock()
	ownerPrompt := prompts["owner"]
	guestPrompt := prompts["guest"]
	mu.Unlock()
	for _, expected := range []string{
		"[Character State]",
		"Mood: usil",
		"iseng ngobrol",
		"Closeness: 77/100",
		"RAHASIA_GAYA_CHAT",
		"RAHASIA_JOKE_CHAT",
		"[Konteks Lingkungan]",
	} {
		if !strings.Contains(ownerPrompt, expected) {
			t.Errorf("owner chat prompt missing %q", expected)
		}
	}
	for _, forbidden := range []string{
		"[Character State]",
		"Mood: usil",
		"RAHASIA_GAYA_CHAT",
		"RAHASIA_JOKE_CHAT",
	} {
		if strings.Contains(guestPrompt, forbidden) {
			t.Errorf("guest chat prompt leaked %q", forbidden)
		}
	}
	if !strings.Contains(guestPrompt, "[Konteks Lingkungan]") || !strings.Contains(guestPrompt, "Guest") {
		t.Errorf("guest chat prompt missing guest environment block")
	}
}

func waitCharacterWorkerIdle(t *testing.T, h *harness, sessionID string, fake *fakeLLM, minProcessed int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.service.characterWorker.mu.Lock()
		processed := h.service.characterWorker.processed[sessionID]
		active := len(h.service.characterWorker.states)
		h.service.characterWorker.mu.Unlock()
		if processed >= minProcessed && fake.count() >= 2 && active == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("character worker did not finish in time")
}

func TestCharacterWorkerAppliesUpdateAndIgnoresInvalidJSON(t *testing.T) {
	t.Run("valid update", func(t *testing.T) {
		fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
			if !request.Stream {
				return contentChunks(`{"mood":"fokus","mood_reason":"debugging","closeness_delta":1,"learned_style":["jawab singkat"],"running_jokes":["deploy jumat"]}`)
			}
			return contentChunks("ok")
		}}
		server := fake.start(t)
		defer server.Close()
		h := newHarness(t, server.URL, "test-key")
		h.service.characterWorker.debounce = 10 * time.Millisecond
		h.service.characterWorker.trigger = 2
		h.service.characterWorker.timeout = time.Second
		sessionID := h.session(t, t.TempDir())
		if result, _ := h.chat(t, sessionID, "tolong debug ini"); result.Content != "ok" {
			t.Fatalf("unexpected chat result: %+v", result)
		}
		waitCharacterWorkerIdle(t, h, sessionID, fake, 2)
		state, err := h.service.character.GetAt(context.Background(), time.Now())
		if err != nil {
			t.Fatalf("load character state: %v", err)
		}
		if state.Mood != "fokus" || state.MoodReason != "debugging" || state.Closeness != 51 {
			t.Fatalf("worker update not applied: %+v", state)
		}
		if !reflect.DeepEqual(state.LearnedStyle, []string{"jawab singkat"}) {
			t.Fatalf("learned style not applied: %+v", state.LearnedStyle)
		}
		if !reflect.DeepEqual(state.RunningJokes, []string{"deploy jumat"}) {
			t.Fatalf("running jokes not applied: %+v", state.RunningJokes)
		}
	})

	t.Run("invalid json ignored", func(t *testing.T) {
		fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
			if !request.Stream {
				return contentChunks("ini bukan JSON valid")
			}
			return contentChunks("ok")
		}}
		server := fake.start(t)
		defer server.Close()
		h := newHarness(t, server.URL, "test-key")
		h.service.characterWorker.debounce = 10 * time.Millisecond
		h.service.characterWorker.trigger = 2
		h.service.characterWorker.timeout = time.Second
		before, err := h.service.character.GetAt(context.Background(), time.Now())
		if err != nil {
			t.Fatalf("load initial state: %v", err)
		}
		sessionID := h.session(t, t.TempDir())
		if result, _ := h.chat(t, sessionID, "halo"); result.Content != "ok" {
			t.Fatalf("unexpected chat result: %+v", result)
		}
		waitCharacterWorkerIdle(t, h, sessionID, fake, 2)
		after, err := h.service.character.GetAt(context.Background(), time.Now())
		if err != nil {
			t.Fatalf("load state after invalid worker output: %v", err)
		}
		if after.Mood != before.Mood || after.MoodReason != before.MoodReason || after.Closeness != before.Closeness {
			t.Fatalf("invalid JSON should not change state: before=%+v after=%+v", before, after)
		}
		if !reflect.DeepEqual(after.LearnedStyle, before.LearnedStyle) || !reflect.DeepEqual(after.RunningJokes, before.RunningJokes) {
			t.Fatalf("invalid JSON should not change lists: before=%+v after=%+v", before, after)
		}
	})
}
