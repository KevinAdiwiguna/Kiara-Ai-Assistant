package config_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
)

func openStore(t *testing.T) (*config.Store, *sql.DB) {
	t.Helper()
	ctx := context.Background()

	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	store := config.NewStore(database)
	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	return store, database
}

func TestSeedCreatesAllStandardKeys(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	entries, err := store.All(ctx)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	if len(entries) != 40 {
		t.Fatalf("expected 40 config keys, got %d", len(entries))
	}

	expected := []string{
		"llm_base_url", "llm_api_key", "llm_model", "llm_temperature", "voice_llm_model",
		"vision_base_url", "vision_api_key", "vision_model", "system_persona",
		"discord_token", "discord_allowed_user_id", "discord_allowed_user_ids",
		"discord_allowed_channel_ids",
		"stt_bin_path", "stt_model_path",
		"stt_model", "stt_language", "stt_initial_prompt", "stt_prompt", "stt_engine", "stt_api_key",
		"stt_api_url", "stt_api_model",
		"tts_engine", "tts_edge_voice", "tts_edge_rate", "tts_edge_pitch",
		"tts_elevenlabs_api_key", "tts_elevenlabs_voice_id", "tts_elevenlabs_model",
		"tts_elevenlabs_stability", "tts_elevenlabs_similarity", "tts_elevenlabs_speed",
		"tts_elevenlabs_style", "tts_elevenlabs_language",
		"tts_cartesia_api_key", "tts_cartesia_voice_id", "tts_cartesia_model",
		"tts_cartesia_language", "tts_cartesia_speed",
	}
	for _, key := range expected {
		if !config.IsKnown(key) {
			t.Errorf("key %q should be known", key)
		}
		if _, err := store.Get(ctx, key); err != nil {
			t.Errorf("key %q should exist after seed: %v", key, err)
		}
	}

	if apiKey, _ := store.Get(ctx, config.KeyLLMAPIKey); apiKey != "" {
		t.Fatalf("llm_api_key should start empty, got %q", apiKey)
	}

	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed should be idempotent: %v", err)
	}
}

func TestVoiceDefaults(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	expected := map[string]string{
		config.KeySTTBinPath:           "whisper-cli",
		config.KeySTTModel:             "whisper-large-v3",
		config.KeySTTLanguage:          "id",
		config.KeySTTInitialPrompt:     "Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI.",
		config.KeySTTPrompt:            "Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI.",
		config.KeySTTEngine:            "local",
		config.KeyVoiceLLMModel:        "",
		config.KeySTTAPIURL:            "https://api.groq.com/openai/v1/audio/transcriptions",
		config.KeySTTAPIModel:          "whisper-large-v3",
		config.KeyTTSEngine:            "edge",
		config.KeyTTSEdgeVoice:         "id-ID-GadisNeural",
		config.KeyTTSEdgeRate:          "+8%",
		config.KeyTTSEdgePitch:         "+4Hz",
		config.KeyTTSElevenLabsAPIKey:  "",
		config.KeyTTSElevenLabsVoiceID: "",
		config.KeyTTSElevenLabsModel:   "eleven_flash_v2_5",
		config.KeyTTSElevenLabsStab:    "0.45",
		config.KeyTTSElevenLabsSim:     "0.80",
		config.KeyTTSElevenLabsSpeed:   "1.05",
		config.KeyTTSElevenLabsStyle:   "0.0",
		config.KeyTTSElevenLabsLang:    "",
		config.KeyTTSCartesiaAPIKey:    "",
		config.KeyTTSCartesiaVoiceID:   "",
		config.KeyTTSCartesiaModel:     "sonic-3.6",
		config.KeyTTSCartesiaLanguage:  "id",
		config.KeyTTSCartesiaSpeed:     "1.0",
	}
	for key, want := range expected {
		value, err := store.Get(ctx, key)
		if err != nil {
			t.Fatalf("get %s: %v", key, err)
		}
		if value != want {
			t.Errorf("%s default = %q, want %q", key, value, want)
		}
	}

	model, err := store.Get(ctx, config.KeySTTModelPath)
	if err != nil {
		t.Fatalf("get stt model: %v", err)
	}
	for _, suffix := range []string{"ggml-base-q5_1.bin", "ggml-small-q5_1.bin"} {
		if strings.HasSuffix(model, suffix) {
			return
		}
	}
	t.Errorf("stt_model_path should point to a quantized whisper model, got %q", model)
}

func TestCartesiaValidation(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	valid := []string{"0.6", "1.0", "1.5"}
	for _, value := range valid {
		if _, err := store.Set(ctx, config.KeyTTSCartesiaSpeed, value); err != nil {
			t.Errorf("set valid Cartesia speed %q: %v", value, err)
		}
	}
	for _, value := range []string{"0.5", "1.6", "cepat", "0", "-1"} {
		if _, err := store.Set(ctx, config.KeyTTSCartesiaSpeed, value); err == nil {
			t.Errorf("set invalid Cartesia speed %q should fail", value)
		}
	}
	if _, err := store.Set(ctx, config.KeyTTSCartesiaAPIKey, "sk_car_satu, sk_car_dua"); err != nil {
		t.Fatalf("set Cartesia API keys: %v", err)
	}
	if !config.IsSensitive(config.KeyTTSCartesiaAPIKey) {
		t.Fatal("tts_cartesia_api_key should be sensitive")
	}
}

func TestElevenLabsValidation(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	valid := map[string][]string{
		config.KeyTTSElevenLabsStab:  {"0", "0.45", "1"},
		config.KeyTTSElevenLabsSim:   {"0", "0.8", "1.0"},
		config.KeyTTSElevenLabsSpeed: {"0.7", "1.05", "1.2"},
		config.KeyTTSElevenLabsStyle: {"0", "0.0", "0.5", "1.0"},
	}
	for key, values := range valid {
		for _, value := range values {
			if _, err := store.Set(ctx, key, value); err != nil {
				t.Errorf("set valid %s=%q: %v", key, value, err)
			}
		}
	}
	invalid := map[string][]string{
		config.KeyTTSElevenLabsStab:  {"-0.1", "1.1", "tinggi"},
		config.KeyTTSElevenLabsSim:   {"-0.1", "1.1", "mirip"},
		config.KeyTTSElevenLabsSpeed: {"0.69", "1.21", "cepat"},
		config.KeyTTSElevenLabsStyle: {"-0.1", "1.1", "gaya"},
	}
	for key, values := range invalid {
		for _, value := range values {
			if _, err := store.Set(ctx, key, value); err == nil {
				t.Errorf("%s=%q should be rejected", key, value)
			}
		}
	}
}

func TestDiscordAllowedUsersMigration(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	if _, err := store.Set(ctx, config.KeyDiscordAllowedUsers, "111111111111111111"); err != nil {
		t.Fatalf("set allowed users: %v", err)
	}
	if _, err := store.Set(ctx, config.KeyDiscordAllowedUser, "123456789012345678"); err != nil {
		t.Fatalf("set legacy allowed user: %v", err)
	}
	t.Setenv("DISCORD_ALLOWED_USER_ID", "987654321098765432")

	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed migration: %v", err)
	}
	value, err := store.Get(ctx, config.KeyDiscordAllowedUsers)
	if err != nil {
		t.Fatalf("get allowed users: %v", err)
	}
	want := "111111111111111111, 123456789012345678, 987654321098765432"
	if value != want {
		t.Errorf("migrated list = %q, want %q", value, want)
	}
	legacy, err := store.Get(ctx, config.KeyDiscordAllowedUser)
	if err != nil {
		t.Fatalf("get legacy key: %v", err)
	}
	if legacy != "" {
		t.Errorf("legacy key should be cleared after migration, got %q", legacy)
	}

	if err := store.Seed(ctx); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	value, _ = store.Get(ctx, config.KeyDiscordAllowedUsers)
	if value != want {
		t.Errorf("repeated migration changed list: %q", value)
	}
}

func TestDiscordUserIDValidation(t *testing.T) {
	valid := []string{"12345678901234567", "123456789012345678", "12345678901234567890"}
	for _, id := range valid {
		if !config.ValidDiscordUserID(id) {
			t.Errorf("expected valid user ID %q", id)
		}
	}
	invalid := []string{"1234567890123456", "123456789012345678901", "12345678901234567a", "abc", ""}
	for _, id := range invalid {
		if config.ValidDiscordUserID(id) {
			t.Errorf("expected invalid user ID %q", id)
		}
	}
	parsed := config.ParseDiscordAllowedUsers(" 111 , 222,111,, 333 ")
	if config.JoinDiscordAllowedUsers(parsed) != "111, 222, 333" {
		t.Errorf("unexpected parse/dedupe: %v", parsed)
	}
}

func TestNormalizeConfigValueQuotes(t *testing.T) {
	cases := map[string]string{
		"":                  "",
		"   ":               "",
		"''":                "",
		" \"\" ":            "",
		" 'id' ":            "id",
		` "en" `:            "en",
		"  Percakapan ok  ": "Percakapan ok",
		`'campur "kutip"'`:  "campur \"kutip\"",
	}
	for input, want := range cases {
		if got := config.NormalizeValue(input); got != want {
			t.Errorf("NormalizeValue(%q) = %q, want %q", input, got, want)
		}
	}

	store, database := openStore(t)
	ctx := context.Background()
	entry, err := store.Set(ctx, config.KeySTTLanguage, " '' ")
	if err != nil {
		t.Fatalf("set quoted empty: %v", err)
	}
	if entry.Value != "" {
		t.Errorf("stored value should be empty, got %q", entry.Value)
	}
	value, err := store.Get(ctx, config.KeySTTLanguage)
	if err != nil || value != "" {
		t.Errorf("Get after Set quoted empty = %q, err %v", value, err)
	}

	if _, err := database.ExecContext(ctx, `UPDATE configs SET value = ? WHERE key = ?`, " 'id' ", config.KeySTTLanguage); err != nil {
		t.Fatalf("raw update: %v", err)
	}
	value, err = store.Get(ctx, config.KeySTTLanguage)
	if err != nil || value != "id" {
		t.Errorf("Get should normalize raw quotes, got %q, err %v", value, err)
	}
	entries, err := store.Entries(ctx, []string{config.KeySTTLanguage})
	if err != nil || len(entries) != 1 || entries[0].Value != "id" {
		t.Errorf("Entries should normalize raw quotes: %+v, err %v", entries, err)
	}
}

func TestLLMTemperature(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	if runtime := store.Runtime(ctx); runtime.Temperature != 0.8 {
		t.Fatalf("default temperature = %v, want 0.8", runtime.Temperature)
	}

	cases := []struct {
		value string
		want  float64
	}{
		{value: "1.2", want: 1.2},
		{value: " 0.4 ", want: 0.4},
		{value: "0", want: 0.8},
		{value: "-1", want: 0.8},
		{value: "3", want: 0.8},
		{value: "panas", want: 0.8},
		{value: "", want: 0.8},
	}
	for _, testCase := range cases {
		if _, err := store.Set(ctx, config.KeyLLMTemperature, testCase.value); err != nil {
			t.Fatalf("set temperature %q: %v", testCase.value, err)
		}
		if got := store.Runtime(ctx).Temperature; got != testCase.want {
			t.Errorf("temperature %q = %v, want %v", testCase.value, got, testCase.want)
		}
	}
}

func TestSetGetAndRuntime(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	if _, err := store.Set(ctx, config.KeyLLMAPIKey, "sk-rahasia-123456789"); err != nil {
		t.Fatalf("set api key: %v", err)
	}
	entry, err := store.Set(ctx, config.KeyLLMModel, "model-baru")
	if err != nil {
		t.Fatalf("set model: %v", err)
	}
	if entry.Value != "model-baru" || entry.UpdatedAt == "" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	runtime := store.Runtime(ctx)
	if runtime.APIKey != "sk-rahasia-123456789" {
		t.Errorf("unexpected api key: %q", runtime.APIKey)
	}
	if runtime.Model != "model-baru" {
		t.Errorf("unexpected model: %q", runtime.Model)
	}
	if runtime.BaseURL != "https://api.openai.com/v1" {
		t.Errorf("unexpected base url: %q", runtime.BaseURL)
	}

	if _, err := store.Set(ctx, "key_tidak_dikenal", "x"); err == nil {
		t.Fatal("expected error for unknown key")
	}
	if _, err := store.Get(ctx, "key_tidak_dikenal"); err == nil {
		t.Fatal("expected error reading unknown key")
	}
	if _, err := store.Entries(ctx, []string{"key_tidak_dikenal"}); err == nil {
		t.Fatal("expected error for unknown key in entries")
	}
}

func TestEntriesReturnsMaskingMetadata(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	if _, err := store.Set(ctx, config.KeyDiscordToken, "discord-token-value"); err != nil {
		t.Fatalf("set discord token: %v", err)
	}

	entries, err := store.Entries(ctx, []string{config.KeyDiscordToken, config.KeyLLMModel})
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if !entries[0].Sensitive {
		t.Error("discord_token should be marked sensitive")
	}
	if entries[0].Value != "discord-token-value" {
		t.Error("store should return raw values for callers to mask")
	}
	if entries[1].Sensitive {
		t.Error("llm_model should not be marked sensitive")
	}
}

func TestMask(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{name: "long secret", key: config.KeyLLMAPIKey, value: "sk-1234567890abcdef", want: "sk-1…cdef"},
		{name: "short secret", key: config.KeyLLMAPIKey, value: "short", want: "•••••"},
		{name: "empty secret", key: config.KeyDiscordToken, value: "", want: ""},
		{name: "plain value", key: config.KeyLLMModel, value: "gpt-4o-mini", want: "gpt-4o-mini"},
		{name: "multi key secret", key: config.KeySTTAPIKey, value: "gsk-1234567890abcdef, gsk-abcdef1234567890", want: "gsk-…cdef, gsk-…7890"},
		{name: "multi key short", key: config.KeySTTAPIKey, value: "abc,de", want: "•••, ••"},
		{name: "multi key empties", key: config.KeySTTAPIKey, value: "gsk-1234567890abcdef, ,", want: "gsk-…cdef, , "},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := config.Mask(testCase.key, testCase.value); got != testCase.want {
				t.Fatalf("Mask(%q, %q) = %q, want %q", testCase.key, testCase.value, got, testCase.want)
			}
		})
	}

	if config.IsSensitive(config.KeySTTBinPath) {
		t.Error("stt_bin_path should not be treated as sensitive")
	}
	if !config.IsSensitive(config.KeySTTAPIKey) {
		t.Error("stt_api_key should be treated as sensitive")
	}
	if !config.IsSensitive(config.KeyVisionAPIKey) {
		t.Error("vision_api_key should be treated as sensitive")
	}
	if !strings.Contains(config.Mask(config.KeyDiscordToken, "abcdefghijklmnop"), "…") {
		t.Error("masked secret should hide the middle of the value")
	}
}
