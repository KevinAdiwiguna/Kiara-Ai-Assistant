package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	characterScopeOwner        = "owner"
	characterMoodNeutral       = "netral"
	characterDefaultCloseness  = 50
	characterMoodDecay         = 4 * time.Hour
	characterMaxRunningJokes   = 5
	characterMaxLearnedStyle   = 8
	characterMaxMoodReasonRune = 160
	characterMaxStyleItemRunes = 90
	characterMaxJokeItemRunes  = 70
	characterPromptMaxRunes    = 800
)

var allowedCharacterMoods = map[string]bool{
	"netral":      true,
	"santai":      true,
	"usil":        true,
	"serius":      true,
	"fokus":       true,
	"bete_ringan": true,
}

type CharacterState struct {
	Scope         string    `json:"scope"`
	Mood          string    `json:"mood"`
	MoodReason    string    `json:"mood_reason"`
	MoodUpdatedAt time.Time `json:"mood_updated_at"`
	Closeness     int       `json:"closeness"`
	RunningJokes  []string  `json:"running_jokes"`
	LearnedStyle  []string  `json:"learned_style"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type CharacterUpdate struct {
	Mood           *string  `json:"mood,omitempty"`
	MoodReason     *string  `json:"mood_reason,omitempty"`
	ClosenessDelta *int     `json:"closeness_delta,omitempty"`
	LearnedStyle   []string `json:"learned_style,omitempty"`
	RunningJokes   []string `json:"running_jokes,omitempty"`
}

func (u CharacterUpdate) HasChanges() bool {
	return u.Mood != nil || u.ClosenessDelta != nil || len(u.LearnedStyle) > 0 || len(u.RunningJokes) > 0
}

type CharacterStore struct {
	db *sql.DB
}

func NewCharacterStore(db *sql.DB) *CharacterStore {
	return &CharacterStore{db: db}
}

func normalizeCharacterMood(raw string) string {
	mood := strings.ToLower(strings.TrimSpace(raw))
	if allowedCharacterMoods[mood] {
		return mood
	}
	return ""
}

func sanitizeCharacterLine(raw string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if cleaned == "" || maxRunes <= 0 {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

func clampInt(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func normalizeCharacterList(items []string, maxItems, maxRunes int) []string {
	result := make([]string, 0, maxItems)
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		item := strings.Join(strings.Fields(raw), " ")
		if item == "" {
			continue
		}
		item = sanitizeCharacterLine(item, maxRunes)
		key := strings.ToLower(item)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, item)
		if len(result) >= maxItems {
			break
		}
	}
	return result
}

func mergeCharacterList(existing, additions []string, maxItems, maxRunes int) []string {
	combined := make([]string, 0, len(existing)+len(additions))
	combined = append(combined, existing...)
	combined = append(combined, additions...)
	return normalizeCharacterList(combined, maxItems, maxRunes)
}

func normalizeCharacterState(state CharacterState, now time.Time) CharacterState {
	if now.IsZero() {
		now = time.Now()
	}
	state.Scope = characterScopeOwner
	mood := normalizeCharacterMood(state.Mood)
	if mood == "" {
		mood = characterMoodNeutral
	}
	state.Mood = mood
	state.MoodReason = sanitizeCharacterLine(state.MoodReason, characterMaxMoodReasonRune)
	state.Closeness = clampInt(state.Closeness, 0, 100)
	state.RunningJokes = normalizeCharacterList(state.RunningJokes, characterMaxRunningJokes, characterMaxJokeItemRunes)
	state.LearnedStyle = normalizeCharacterList(state.LearnedStyle, characterMaxLearnedStyle, characterMaxStyleItemRunes)
	if state.MoodUpdatedAt.IsZero() {
		state.MoodUpdatedAt = now
	}
	if state.UpdatedAt.IsZero() {
		state.UpdatedAt = now
	}
	return state
}

func cloneCharacterState(state CharacterState) CharacterState {
	state.RunningJokes = append([]string{}, state.RunningJokes...)
	state.LearnedStyle = append([]string{}, state.LearnedStyle...)
	return state
}

func applyCharacterMoodDecay(state CharacterState, now time.Time) CharacterState {
	if now.IsZero() {
		now = time.Now()
	}
	if state.Mood == "" {
		state.Mood = characterMoodNeutral
	}
	if state.Mood != characterMoodNeutral {
		if state.MoodUpdatedAt.IsZero() || now.Sub(state.MoodUpdatedAt) > characterMoodDecay {
			state.Mood = characterMoodNeutral
			state.MoodReason = ""
		}
	}
	return state
}

func encodeCharacterList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeCharacterList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	return items
}

func characterUnix(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.Unix()
}

func characterTime(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

func (s *CharacterStore) ensureOwnerRow(ctx context.Context, now time.Time) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("character store belum dikonfigurasi")
	}
	if now.IsZero() {
		now = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO character_state (
			scope, mood, mood_reason, mood_updated_at, closeness, running_jokes, learned_style, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		characterScopeOwner,
		characterMoodNeutral,
		"",
		now.Unix(),
		characterDefaultCloseness,
		"[]",
		"[]",
		now.Unix(),
	)
	if err != nil {
		return fmt.Errorf("ensure character_state: %w", err)
	}
	return nil
}

func (s *CharacterStore) Get(ctx context.Context) (CharacterState, error) {
	return s.GetAt(ctx, time.Now())
}

func (s *CharacterStore) GetAt(ctx context.Context, now time.Time) (CharacterState, error) {
	if s == nil || s.db == nil {
		return CharacterState{}, fmt.Errorf("character store belum dikonfigurasi")
	}
	if now.IsZero() {
		now = time.Now()
	}
	if err := s.ensureOwnerRow(ctx, now); err != nil {
		return CharacterState{}, err
	}
	var state CharacterState
	var moodUpdatedUnix, updatedUnix int64
	var runningJokesRaw, learnedStyleRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT scope, mood, mood_reason, mood_updated_at, closeness, running_jokes, learned_style, updated_at
		FROM character_state WHERE scope = ?`, characterScopeOwner).Scan(
		&state.Scope,
		&state.Mood,
		&state.MoodReason,
		&moodUpdatedUnix,
		&state.Closeness,
		&runningJokesRaw,
		&learnedStyleRaw,
		&updatedUnix,
	)
	if err != nil {
		return CharacterState{}, fmt.Errorf("read character_state: %w", err)
	}
	state.MoodUpdatedAt = characterTime(moodUpdatedUnix)
	state.UpdatedAt = characterTime(updatedUnix)
	state.RunningJokes = normalizeCharacterList(decodeCharacterList(runningJokesRaw), characterMaxRunningJokes, characterMaxJokeItemRunes)
	state.LearnedStyle = normalizeCharacterList(decodeCharacterList(learnedStyleRaw), characterMaxLearnedStyle, characterMaxStyleItemRunes)
	return applyCharacterMoodDecay(state, now), nil
}

func (s *CharacterStore) Save(ctx context.Context, state CharacterState) (CharacterState, error) {
	if s == nil || s.db == nil {
		return CharacterState{}, fmt.Errorf("character store belum dikonfigurasi")
	}
	now := time.Now()
	normalized := normalizeCharacterState(state, now)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO character_state (
			scope, mood, mood_reason, mood_updated_at, closeness, running_jokes, learned_style, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope) DO UPDATE SET
			mood = excluded.mood,
			mood_reason = excluded.mood_reason,
			mood_updated_at = excluded.mood_updated_at,
			closeness = excluded.closeness,
			running_jokes = excluded.running_jokes,
			learned_style = excluded.learned_style,
			updated_at = excluded.updated_at`,
		normalized.Scope,
		normalized.Mood,
		normalized.MoodReason,
		characterUnix(normalized.MoodUpdatedAt),
		normalized.Closeness,
		encodeCharacterList(normalized.RunningJokes),
		encodeCharacterList(normalized.LearnedStyle),
		characterUnix(normalized.UpdatedAt),
	)
	if err != nil {
		return CharacterState{}, fmt.Errorf("save character_state: %w", err)
	}
	return normalized, nil
}

func applyCharacterUpdate(current CharacterState, update CharacterUpdate, now time.Time) CharacterState {
	if now.IsZero() {
		now = time.Now()
	}
	updated := cloneCharacterState(current)
	if updated.Scope == "" {
		updated.Scope = characterScopeOwner
	}
	if update.Mood != nil {
		mood := normalizeCharacterMood(*update.Mood)
		if mood != "" {
			updated.Mood = mood
			updated.MoodReason = ""
			if update.MoodReason != nil {
				updated.MoodReason = sanitizeCharacterLine(*update.MoodReason, characterMaxMoodReasonRune)
			}
			updated.MoodUpdatedAt = now
		}
	}
	if update.ClosenessDelta != nil {
		delta := clampInt(*update.ClosenessDelta, -2, 2)
		updated.Closeness = clampInt(updated.Closeness+delta, 0, 100)
	}
	if len(update.LearnedStyle) > 0 {
		updated.LearnedStyle = mergeCharacterList(updated.LearnedStyle, update.LearnedStyle, characterMaxLearnedStyle, characterMaxStyleItemRunes)
	}
	if len(update.RunningJokes) > 0 {
		updated.RunningJokes = mergeCharacterList(updated.RunningJokes, update.RunningJokes, characterMaxRunningJokes, characterMaxJokeItemRunes)
	}
	updated.UpdatedAt = now
	return updated
}

func (s *CharacterStore) ApplyUpdate(ctx context.Context, update CharacterUpdate, now time.Time) (CharacterState, error) {
	if now.IsZero() {
		now = time.Now()
	}
	current, err := s.GetAt(ctx, now)
	if err != nil {
		return CharacterState{}, err
	}
	updated := applyCharacterUpdate(current, update, now)
	return s.Save(ctx, updated)
}

func (s *CharacterStore) Reset(ctx context.Context) (CharacterState, error) {
	now := time.Now()
	return s.Save(ctx, CharacterState{
		Scope:         characterScopeOwner,
		Mood:          characterMoodNeutral,
		MoodReason:    "",
		MoodUpdatedAt: now,
		Closeness:     characterDefaultCloseness,
		RunningJokes:  []string{},
		LearnedStyle:  []string{},
		UpdatedAt:     now,
	})
}

func (s *CharacterStore) PromptBlock(ctx context.Context) (string, error) {
	state, err := s.Get(ctx)
	if err != nil {
		return "", err
	}
	return FormatCharacterStateBlock(state, time.Now()), nil
}

func FormatCharacterStateBlock(state CharacterState, now time.Time) string {
	state = applyCharacterMoodDecay(state, now)
	state = normalizeCharacterState(state, now)
	lines := []string{"[Character State]"}
	moodLine := "- Mood: " + state.Mood
	if state.MoodReason != "" {
		moodLine += " — " + state.MoodReason
	}
	lines = append(lines, moodLine)
	lines = append(lines, fmt.Sprintf("- Closeness: %d/100", state.Closeness))
	if len(state.LearnedStyle) > 0 {
		lines = append(lines, "- Gaya dipelajari: "+strings.Join(state.LearnedStyle, "; "))
	}
	if len(state.RunningJokes) > 0 {
		lines = append(lines, "- Running jokes: "+strings.Join(state.RunningJokes, "; "))
	}
	block := strings.Join(lines, "\n")
	runes := []rune(block)
	if len(runes) <= characterPromptMaxRunes {
		return block
	}
	if characterPromptMaxRunes <= 1 {
		return string(runes[:characterPromptMaxRunes])
	}
	return string(runes[:characterPromptMaxRunes-1]) + "…"
}

func resolveEnvironmentOrigin(origin, sessionID string) string {
	switch strings.ToLower(strings.TrimSpace(origin)) {
	case "voice", "text", "cli", "minecraft":
		return strings.ToLower(strings.TrimSpace(origin))
	}
	lowerID := strings.ToLower(strings.TrimSpace(sessionID))
	switch {
	case strings.HasPrefix(lowerID, "voice:") || strings.HasPrefix(lowerID, "voice-guest:"):
		return "voice"
	case strings.HasPrefix(lowerID, "text:") || strings.HasPrefix(lowerID, "discord-") || lowerID == "dm":
		return "text"
	case strings.HasPrefix(lowerID, "minecraft:"):
		return "minecraft"
	default:
		return "cli"
	}
}

func isGuestPromptSession(guest bool, sessionID string) bool {
	return guest || strings.HasPrefix(strings.ToLower(strings.TrimSpace(sessionID)), "voice-guest:")
}

func FormatEnvironmentBlock(guest bool, origin, sessionID string) string {
	normalizedOrigin := resolveEnvironmentOrigin(origin, sessionID)
	if guest {
		label := normalizedOrigin
		if normalizedOrigin == "text" {
			label = "text Discord"
		}
		return "[Konteks Lingkungan]\n" +
			fmt.Sprintf("- Lingkungan: %s (Guest). Bersikap ramah dan santai, tetapi tetap jaga jarak.\n", label) +
			"- Jangan membocorkan konteks, memori, atau data Owner; jangan mengaku memiliki akses sistem."
	}
	label := normalizedOrigin
	detail := "Ringkas, langsung ke inti, fokus teknis/kerja."
	switch normalizedOrigin {
	case "voice":
		label = "voice"
		detail = "Bicara singkat, spontan, santai; tanpa Markdown, simbol, atau daftar panjang."
	case "text":
		label = "text Discord"
		detail = "Boleh agak terstruktur seperlunya, tetapi tetap terasa seperti teman ngobrol."
	case "minecraft":
		label = "Minecraft"
		detail = "Kamu sedang bermain Minecraft sebagai Kiara; jawab singkat seperti chat in-game."
	}
	return "[Konteks Lingkungan]\n" + fmt.Sprintf("- Lingkungan: %s. %s", label, detail)
}

func parseCharacterUpdate(raw string) (CharacterUpdate, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return CharacterUpdate{}, false
	}
	candidate := extractJSONObject(cleaned)
	if candidate == "" {
		return CharacterUpdate{}, false
	}
	var payload struct {
		Mood            json.RawMessage `json:"mood"`
		MoodReason      *string         `json:"mood_reason"`
		ClosenessDelta  *int            `json:"closeness_delta"`
		Closeness       *int            `json:"closeness"`
		LearnedStyle    []string        `json:"learned_style"`
		LearnedStyleAdd []string        `json:"learned_style_add"`
		RunningJokes    []string        `json:"running_jokes"`
		RunningJokesAdd []string        `json:"running_jokes_add"`
	}
	if err := json.Unmarshal([]byte(candidate), &payload); err != nil {
		return CharacterUpdate{}, false
	}
	update := CharacterUpdate{
		MoodReason:     payload.MoodReason,
		ClosenessDelta: payload.ClosenessDelta,
		LearnedStyle:   append(append([]string{}, payload.LearnedStyle...), payload.LearnedStyleAdd...),
		RunningJokes:   append(append([]string{}, payload.RunningJokes...), payload.RunningJokesAdd...),
	}
	if len(payload.Mood) > 0 && string(payload.Mood) != "null" {
		var mood string
		if err := json.Unmarshal(payload.Mood, &mood); err != nil {
			return CharacterUpdate{}, false
		}
		if normalized := normalizeCharacterMood(mood); normalized != "" {
			update.Mood = &normalized
		}
	}
	if update.ClosenessDelta == nil {
		update.ClosenessDelta = payload.Closeness
	}
	if update.Mood == nil {
		update.MoodReason = nil
	}
	return update, true
}
