package config

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	KeyLLMBaseURL               = "llm_base_url"
	KeyLLMAPIKey                = "llm_api_key"
	KeyLLMModel                 = "llm_model"
	KeyLLMTemperature           = "llm_temperature"
	KeyVoiceLLMModel            = "voice_llm_model"
	KeyVisionBaseURL            = "vision_base_url"
	KeyVisionAPIKey             = "vision_api_key"
	KeyVisionModel              = "vision_model"
	KeySystemPersona            = "system_persona"
	KeyDiscordToken             = "discord_token"
	KeyDiscordAllowedUser       = "discord_allowed_user_id"
	KeyDiscordAllowedUsers      = "discord_allowed_user_ids"
	KeyDiscordAllowedChannelIDs = "discord_allowed_channel_ids"
	KeySTTBinPath               = "stt_bin_path"
	KeySTTModelPath             = "stt_model_path"
	KeySTTModel                 = "stt_model"
	KeySTTLanguage              = "stt_language"
	KeySTTInitialPrompt         = "stt_initial_prompt"
	KeySTTPrompt                = "stt_prompt"
	KeySTTEngine                = "stt_engine"
	KeySTTAPIKey                = "stt_api_key"
	KeySTTAPIURL                = "stt_api_url"
	KeySTTAPIModel              = "stt_api_model"
	KeyTTSEngine                = "tts_engine"
	KeyTTSEdgeVoice             = "tts_edge_voice"
	KeyTTSEdgeRate              = "tts_edge_rate"
	KeyTTSEdgePitch             = "tts_edge_pitch"
	KeyTTSElevenLabsAPIKey      = "tts_elevenlabs_api_key"
	KeyTTSElevenLabsVoiceID     = "tts_elevenlabs_voice_id"
	KeyTTSElevenLabsModel       = "tts_elevenlabs_model"
	KeyTTSElevenLabsStab        = "tts_elevenlabs_stability"
	KeyTTSElevenLabsSim         = "tts_elevenlabs_similarity"
	KeyTTSElevenLabsSpeed       = "tts_elevenlabs_speed"
	KeyTTSElevenLabsStyle       = "tts_elevenlabs_style"
	KeyTTSElevenLabsLang        = "tts_elevenlabs_language"
	KeyTTSCartesiaAPIKey        = "tts_cartesia_api_key"
	KeyTTSCartesiaVoiceID       = "tts_cartesia_voice_id"
	KeyTTSCartesiaModel         = "tts_cartesia_model"
	KeyTTSCartesiaLanguage      = "tts_cartesia_language"
	KeyTTSCartesiaSpeed         = "tts_cartesia_speed"
	defaultPersona              = "Kamu adalah Kiara, asisten AI pribadi yang berjalan sebagai daemon lokal di Arch Linux. Jawab dengan ringkas, akurat, dan praktis. Gunakan bahasa yang sama dengan pengguna. Simpan fakta penting tentang pengguna menggunakan tool memory_save ketika relevan."
	defaultLLMBaseURL           = "https://api.openai.com/v1"
	defaultLLMModel             = "gpt-4o-mini"
	defaultLLMTemperature       = 0.8
	defaultSTTBinPath           = "whisper-cli"
	defaultSTTModelPath         = "~/.local/share/kiara-agent/models/ggml-base-q5_1.bin"
	defaultSTTLanguage          = "id"
	defaultSTTModel             = "whisper-large-v3"
	defaultSTTInitialPrompt     = "Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI."
	defaultSTTPrompt            = "Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI."
	defaultSTTEngine            = "local"
	defaultSTTAPIURL            = "https://api.groq.com/openai/v1/audio/transcriptions"
	defaultSTTAPIModel          = "whisper-large-v3"
	defaultTTSEngine            = "edge"
	defaultEdgeVoice            = "id-ID-GadisNeural"
	defaultEdgeRate             = "+8%"
	defaultEdgePitch            = "+4Hz"
	defaultElevenModel          = "eleven_flash_v2_5"
	defaultElevenStability      = "0.45"
	defaultElevenSimilarity     = "0.80"
	defaultElevenSpeed          = "1.05"
	defaultElevenStyle          = "0.0"
	defaultCartesiaModel        = "sonic-3.6"
	defaultCartesiaLanguage     = "id"
	defaultCartesiaSpeed        = "1.0"
)

type Entry struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Sensitive bool   `json:"sensitive"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type Runtime struct {
	BaseURL     string
	APIKey      string
	Model       string
	Temperature float64
}

type Store struct {
	db *sql.DB
}

type definition struct {
	key       string
	value     string
	sensitive bool
}

var definitions = []definition{
	{key: KeyLLMBaseURL, value: defaultLLMBaseURL},
	{key: KeyLLMAPIKey, value: "", sensitive: true},
	{key: KeyLLMModel, value: defaultLLMModel},
	{key: KeyLLMTemperature, value: "0.8"},
	{key: KeyVoiceLLMModel, value: ""},
	{key: KeyVisionBaseURL, value: ""},
	{key: KeyVisionAPIKey, value: "", sensitive: true},
	{key: KeyVisionModel, value: ""},
	{key: KeySystemPersona, value: defaultPersona},
	{key: KeyDiscordToken, value: "", sensitive: true},
	{key: KeyDiscordAllowedUser, value: ""},
	{key: KeyDiscordAllowedUsers, value: ""},
	{key: KeyDiscordAllowedChannelIDs, value: ""},
	{key: KeySTTBinPath, value: defaultSTTBinPath},
	{key: KeySTTModelPath, value: defaultSTTModelPath},
	{key: KeySTTModel, value: defaultSTTModel},
	{key: KeySTTLanguage, value: defaultSTTLanguage},
	{key: KeySTTInitialPrompt, value: defaultSTTInitialPrompt},
	{key: KeySTTPrompt, value: defaultSTTPrompt},
	{key: KeySTTEngine, value: defaultSTTEngine},
	{key: KeySTTAPIKey, value: "", sensitive: true},
	{key: KeySTTAPIURL, value: defaultSTTAPIURL},
	{key: KeySTTAPIModel, value: defaultSTTAPIModel},
	{key: KeyTTSEngine, value: defaultTTSEngine},
	{key: KeyTTSEdgeVoice, value: defaultEdgeVoice},
	{key: KeyTTSEdgeRate, value: defaultEdgeRate},
	{key: KeyTTSEdgePitch, value: defaultEdgePitch},
	{key: KeyTTSElevenLabsAPIKey, value: "", sensitive: true},
	{key: KeyTTSElevenLabsVoiceID, value: ""},
	{key: KeyTTSElevenLabsModel, value: defaultElevenModel},
	{key: KeyTTSElevenLabsStab, value: defaultElevenStability},
	{key: KeyTTSElevenLabsSim, value: defaultElevenSimilarity},
	{key: KeyTTSElevenLabsSpeed, value: defaultElevenSpeed},
	{key: KeyTTSElevenLabsStyle, value: defaultElevenStyle},
	{key: KeyTTSElevenLabsLang, value: ""},
	{key: KeyTTSCartesiaAPIKey, value: "", sensitive: true},
	{key: KeyTTSCartesiaVoiceID, value: ""},
	{key: KeyTTSCartesiaModel, value: defaultCartesiaModel},
	{key: KeyTTSCartesiaLanguage, value: defaultCartesiaLanguage},
	{key: KeyTTSCartesiaSpeed, value: defaultCartesiaSpeed},
}

var known = func() map[string]definition {
	index := make(map[string]definition, len(definitions))
	for _, item := range definitions {
		index[item.key] = item
	}
	return index
}()

func Keys() []string {
	keys := make([]string, 0, len(definitions))
	for _, item := range definitions {
		keys = append(keys, item.key)
	}
	return keys
}

func IsKnown(key string) bool {
	_, ok := known[key]
	return ok
}

func IsSensitive(key string) bool {
	item, ok := known[key]
	if ok {
		return item.sensitive
	}
	lower := strings.ToLower(key)
	return strings.Contains(lower, "key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret")
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func ValidDiscordUserID(value string) bool {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 17 || len(trimmed) > 20 {
		return false
	}
	for _, char := range trimmed {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func ParseDiscordAllowedUsers(raw string) []string {
	parts := strings.FieldsFunc(raw, func(char rune) bool {
		return char == ',' || char == ';' || char == ' ' || char == '\t' || char == '\n' || char == '\r'
	})
	ids := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

func JoinDiscordAllowedUsers(ids []string) string {
	return strings.Join(ids, ", ")
}

func NormalizeValue(value string) string {
	cleaned := strings.TrimSpace(value)
	for {
		if len(cleaned) >= 2 {
			first := cleaned[0]
			last := cleaned[len(cleaned)-1]
			if (first == '\'' && last == '\'') || (first == '"' && last == '"') {
				cleaned = strings.TrimSpace(cleaned[1 : len(cleaned)-1])
				continue
			}
		}
		if len(cleaned) == 1 && (cleaned[0] == '\'' || cleaned[0] == '"') {
			return ""
		}
		return cleaned
	}
}

func mergeDiscordAllowedUsers(values ...string) []string {
	merged := make([]string, 0)
	seen := make(map[string]bool)
	for _, value := range values {
		for _, id := range ParseDiscordAllowedUsers(value) {
			if seen[id] {
				continue
			}
			seen[id] = true
			merged = append(merged, id)
		}
	}
	return merged
}

func (s *Store) migrateDiscordAllowedUsers(ctx context.Context) error {
	current := s.GetOr(ctx, KeyDiscordAllowedUsers, "")
	legacy := s.GetOr(ctx, KeyDiscordAllowedUser, "")
	environment := os.Getenv("DISCORD_ALLOWED_USER_ID")
	if strings.TrimSpace(legacy) == "" && strings.TrimSpace(environment) == "" {
		return nil
	}

	merged := mergeDiscordAllowedUsers(current, legacy, environment)
	mergedValue := JoinDiscordAllowedUsers(merged)
	if mergedValue != strings.TrimSpace(current) {
		if _, err := s.Set(ctx, KeyDiscordAllowedUsers, mergedValue); err != nil {
			return fmt.Errorf("migrate discord allowed users: %w", err)
		}
	}
	if strings.TrimSpace(legacy) != "" {
		if _, err := s.Set(ctx, KeyDiscordAllowedUser, ""); err != nil {
			return fmt.Errorf("clear legacy discord allowed user: %w", err)
		}
	}
	return nil
}

func (s *Store) Seed(ctx context.Context) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, item := range definitions {
		_, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO configs (key, value, updated_at) VALUES (?, ?, ?)`,
			item.key, item.value, now,
		)
		if err != nil {
			return fmt.Errorf("seed config %q: %w", item.key, err)
		}
	}
	return s.migrateDiscordAllowedUsers(ctx)
}

func (s *Store) Get(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM configs WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("unknown config key %q", key)
	}
	if err != nil {
		return "", fmt.Errorf("read config %q: %w", key, err)
	}
	return NormalizeValue(value), nil
}

func (s *Store) GetOr(ctx context.Context, key, fallback string) string {
	value, err := s.Get(ctx, key)
	if err != nil || strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func validateFloatSetting(key, raw string, minimum, maximum float64, minimumLabel, maximumLabel string) error {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || value < minimum || value > maximum {
		return fmt.Errorf("%s harus berupa angka antara %s dan %s", key, minimumLabel, maximumLabel)
	}
	return nil
}

func (s *Store) Set(ctx context.Context, key, value string) (Entry, error) {
	if !IsKnown(key) {
		return Entry{}, fmt.Errorf("unknown config key %q", key)
	}
	value = NormalizeValue(value)
	switch key {
	case KeyTTSElevenLabsStab, KeyTTSElevenLabsSim, KeyTTSElevenLabsStyle:
		if err := validateFloatSetting(key, value, 0, 1, "0.0", "1.0"); err != nil {
			return Entry{}, err
		}
	case KeyTTSElevenLabsSpeed:
		if err := validateFloatSetting(key, value, 0.7, 1.2, "0.7", "1.2"); err != nil {
			return Entry{}, err
		}
	case KeyTTSCartesiaSpeed:
		if err := validateFloatSetting(key, value, 0.6, 1.5, "0.6", "1.5"); err != nil {
			return Entry{}, err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO configs (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, now,
	)
	if err != nil {
		return Entry{}, fmt.Errorf("write config %q: %w", key, err)
	}
	return Entry{
		Key:       key,
		Value:     value,
		Sensitive: IsSensitive(key),
		UpdatedAt: now,
	}, nil
}

func (s *Store) All(ctx context.Context) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value, updated_at FROM configs ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("list config: %w", err)
	}
	defer rows.Close()

	found := make(map[string]Entry, len(definitions))
	for rows.Next() {
		var entry Entry
		var updated any
		if err := rows.Scan(&entry.Key, &entry.Value, &updated); err != nil {
			return nil, fmt.Errorf("scan config: %w", err)
		}
		entry.Value = NormalizeValue(entry.Value)
		entry.Sensitive = IsSensitive(entry.Key)
		entry.UpdatedAt = formatTimestamp(updated)
		found[entry.Key] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config: %w", err)
	}

	entries := make([]Entry, 0, len(definitions))
	for _, item := range definitions {
		entry, ok := found[item.key]
		if !ok {
			entry = Entry{Key: item.key, Value: item.value, Sensitive: item.sensitive}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (s *Store) Entries(ctx context.Context, keys []string) ([]Entry, error) {
	if len(keys) == 0 {
		return s.All(ctx)
	}

	entries := make([]Entry, 0, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if !IsKnown(key) {
			return nil, fmt.Errorf("unknown config key %q", key)
		}
		value, updated, err := s.getWithTimestamp(ctx, key)
		if err != nil {
			return nil, err
		}
		entries = append(entries, Entry{
			Key:       key,
			Value:     value,
			Sensitive: IsSensitive(key),
			UpdatedAt: formatTimestamp(updated),
		})
	}
	return entries, nil
}

func (s *Store) Persona(ctx context.Context) string {
	return s.GetOr(ctx, KeySystemPersona, defaultPersona)
}

func (s *Store) Runtime(ctx context.Context) Runtime {
	return Runtime{
		BaseURL:     s.GetOr(ctx, KeyLLMBaseURL, defaultLLMBaseURL),
		APIKey:      strings.TrimSpace(s.GetOr(ctx, KeyLLMAPIKey, "")),
		Model:       s.GetOr(ctx, KeyLLMModel, defaultLLMModel),
		Temperature: parseTemperature(s.GetOr(ctx, KeyLLMTemperature, "")),
	}
}

func parseTemperature(raw string) float64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultLLMTemperature
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || value <= 0 || value > 2 {
		return defaultLLMTemperature
	}
	return value
}

func (s *Store) getWithTimestamp(ctx context.Context, key string) (string, any, error) {
	var value string
	var updated any
	err := s.db.QueryRowContext(ctx, `SELECT value, updated_at FROM configs WHERE key = ?`, key).Scan(&value, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		item := known[key]
		return item.value, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("read config %q: %w", key, err)
	}
	return NormalizeValue(value), updated, nil
}

func Mask(key, value string) string {
	if !IsSensitive(key) {
		return value
	}
	if value == "" {
		return ""
	}
	if strings.Contains(value, ",") {
		parts := strings.Split(value, ",")
		masked := make([]string, 0, len(parts))
		for _, part := range parts {
			masked = append(masked, maskValue(strings.TrimSpace(part)))
		}
		return strings.Join(masked, ", ")
	}
	return maskValue(value)
}

func maskValue(value string) string {
	if value == "" {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= 10 {
		return strings.Repeat("•", len(runes))
	}
	return string(runes[:4]) + "…" + string(runes[len(runes)-4:])
}

func formatTimestamp(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case time.Time:
		return typed.UTC().Format(time.RFC3339)
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return fmt.Sprint(typed)
	}
}
