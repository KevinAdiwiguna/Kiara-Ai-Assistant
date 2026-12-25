package daemon

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadHeartbeatConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("HEARTBEAT_ENABLED", "")
	t.Setenv("HEARTBEAT_SCREEN_ENABLED", "")
	t.Setenv("HEARTBEAT_AUTO_JOIN_ENABLED", "")
	t.Setenv("HEARTBEAT_MIN_MINUTES", "")
	t.Setenv("HEARTBEAT_MAX_MINUTES", "")
	t.Setenv("KIARA_BRIDGE_URL", "")
	defaults := LoadHeartbeatConfig()
	if !defaults.Enabled || !defaults.ScreenEnabled || !defaults.AutoJoinEnabled || defaults.MinMinutes != 20 || defaults.MaxMinutes != 30 {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}
	if defaults.BridgeURL != "http://127.0.0.1:7985" {
		t.Errorf("unexpected bridge URL: %q", defaults.BridgeURL)
	}
	if defaults.IdleThreshold != 15*time.Minute {
		t.Errorf("unexpected idle threshold: %s", defaults.IdleThreshold)
	}

	t.Setenv("HEARTBEAT_ENABLED", "false")
	t.Setenv("HEARTBEAT_SCREEN_ENABLED", "false")
	t.Setenv("HEARTBEAT_AUTO_JOIN_ENABLED", "false")
	t.Setenv("HEARTBEAT_MIN_MINUTES", "35")
	t.Setenv("HEARTBEAT_MAX_MINUTES", "40")
	t.Setenv("KIARA_BRIDGE_URL", "http://127.0.0.1:9000/")
	custom := LoadHeartbeatConfig()
	if custom.Enabled || custom.ScreenEnabled || custom.AutoJoinEnabled || custom.MinMinutes != 35 || custom.MaxMinutes != 40 || custom.BridgeURL != "http://127.0.0.1:9000" {
		t.Errorf("unexpected custom config: %+v", custom)
	}
}

func TestRandomHeartbeatDelayWithinRange(t *testing.T) {
	for index := 0; index < 100; index++ {
		delay := randomHeartbeatDelay(20, 30)
		if delay < 20*time.Minute || delay > 30*time.Minute {
			t.Fatalf("delay out of range: %s", delay)
		}
		if delay%time.Minute != 0 {
			t.Fatalf("delay should be whole minutes: %s", delay)
		}
	}
}

func TestParseHeartbeatTimestamp(t *testing.T) {
	if _, ok := parseHeartbeatTimestamp(""); ok {
		t.Error("empty timestamp should not parse")
	}
	if parsed, ok := parseHeartbeatTimestamp("2026-12-16T03:00:00Z"); !ok || parsed.IsZero() {
		t.Errorf("RFC3339 timestamp should parse: %v %v", parsed, ok)
	}
	if parsed, ok := parseHeartbeatTimestamp("1797380400000"); !ok || parsed.Year() < 2026 {
		t.Errorf("millisecond timestamp should parse: %v %v", parsed, ok)
	}
}

func statusBridge(t *testing.T, status bridgeVoiceStatus, proactive *[]string, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/voice/status":
			_ = json.NewEncoder(writer).Encode(status)
		case request.Method == http.MethodPost && request.URL.Path == "/voice/proactive":
			var payload proactiveSpeechRequest
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				http.Error(writer, err.Error(), http.StatusBadRequest)
				return
			}
			if proactive != nil {
				mu.Lock()
				*proactive = append(*proactive, payload.Text)
				mu.Unlock()
			}
			_ = json.NewEncoder(writer).Encode(proactiveSpeechResponse{OK: true, Sent: true, Message: "diputar"})
		default:
			http.NotFound(writer, request)
		}
	}))
}

func TestHeartbeatPreflightSkipsWithoutLLMCall(t *testing.T) {
	recent := time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)
	cases := []struct {
		name   string
		status bridgeVoiceStatus
	}{
		{name: "owner not in voice", status: bridgeVoiceStatus{OwnerInVoice: false, IsSpeaking: false}},
		{name: "speaking", status: bridgeVoiceStatus{OwnerInVoice: true, IsSpeaking: true}},
		{name: "recent activity", status: bridgeVoiceStatus{OwnerInVoice: true, LastOwnerActivityAt: recent}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			fake := &fakeLLM{respond: func(fakeRequest, int) []string {
				return contentChunks("tidak boleh dipanggil")
			}}
			llmServer := fake.start(t)
			defer llmServer.Close()
			bridge := statusBridge(t, item.status, nil, nil)
			defer bridge.Close()
			h := newHarness(t, llmServer.URL, "test-key")
			err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
				Enabled:       true,
				MinMinutes:    20,
				MaxMinutes:    30,
				BridgeURL:     bridge.URL,
				IdleThreshold: 15 * time.Minute,
			})
			if err != nil {
				t.Fatalf("cycle: %v", err)
			}
			if fake.count() != 0 {
				t.Errorf("LLM should not be called on skipped preflight, got %d", fake.count())
			}
		})
	}
}

func TestHeartbeatSendsProactiveMessageAndStoresIt(t *testing.T) {
	memoryPath := filepath.Join(t.TempDir(), "MEMORY.md")
	if err := os.WriteFile(memoryPath, []byte("# MEMORY.md\n\n## Owner Profile (Kevin)\n\n- Kevin suka kopi tubruk dan sering ngoding malam.\n"), 0600); err != nil {
		t.Fatalf("write MEMORY.md: %v", err)
	}
	t.Setenv("KIARA_MEMORY_FILE", memoryPath)

	var capturedPrompt string
	var capturedSystem string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		for _, message := range request.Messages {
			if message.Role == "system" {
				capturedSystem = message.Content
			}
			if message.Role == "user" {
				capturedPrompt = message.Content
			}
		}
		return contentChunks("Udah lama ngoding nih, istirahat minum dulu yuk.")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()

	var proactive []string
	var mu sync.Mutex
	bridge := statusBridge(t, bridgeVoiceStatus{
		OwnerInVoice:           true,
		GuildID:                "guild-1",
		ChannelID:              "voice-1",
		IsSpeaking:             false,
		LastOwnerActivityAt:    time.Now().Add(-32 * time.Minute).UTC().Format(time.RFC3339),
		SessionDurationMinutes: 45,
		SessionID:              "discord-heartbeat-room",
	}, &proactive, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
		Enabled:       true,
		MinMinutes:    20,
		MaxMinutes:    30,
		BridgeURL:     bridge.URL,
		IdleThreshold: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("cycle: %v", err)
	}
	mu.Lock()
	sent := append([]string(nil), proactive...)
	mu.Unlock()
	if len(sent) != 1 || sent[0] != "Udah lama ngoding nih, istirahat minum dulu yuk." {
		t.Fatalf("unexpected proactive messages: %v", sent)
	}
	if !strings.Contains(capturedSystem, "Kevin suka kopi tubruk") || !strings.Contains(capturedSystem, "[SILENT]") {
		t.Errorf("heartbeat system prompt missing profile or silent instruction:\n%s", capturedSystem)
	}
	if !strings.Contains(capturedPrompt, "[Heartbeat Check-in: Sudah sekitar 32 menit") {
		t.Errorf("heartbeat prompt missing elapsed time:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "durasi sesi: 45 menit") || !strings.Contains(capturedPrompt, "balas HANYA dengan: [SILENT]]") {
		t.Errorf("heartbeat prompt missing session/silent instruction:\n%s", capturedPrompt)
	}
	history, err := h.service.mem.RecentMessages(context.Background(), "discord-heartbeat-room", 10)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	if len(history) != 1 || history[0].Role != "assistant" || history[0].Content != sent[0] {
		t.Errorf("proactive message should be stored once as assistant: %+v", history)
	}
}

func TestHeartbeatSilentDoesNotPost(t *testing.T) {
	fake := &fakeLLM{respond: func(fakeRequest, int) []string {
		return contentChunks("[SILENT]")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()
	var proactive []string
	var mu sync.Mutex
	bridge := statusBridge(t, bridgeVoiceStatus{
		OwnerInVoice:        true,
		GuildID:             "guild-1",
		ChannelID:           "voice-1",
		LastOwnerActivityAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
	}, &proactive, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
		Enabled:       true,
		MinMinutes:    20,
		MaxMinutes:    30,
		BridgeURL:     bridge.URL,
		IdleThreshold: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("cycle: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(proactive) != 0 {
		t.Errorf("[SILENT] should not post proactive speech: %v", proactive)
	}
}

func writeHeartbeatScreenFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "screen.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create screen fixture: %v", err)
	}
	defer file.Close()
	picture := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			picture.SetRGBA(x, y, color.RGBA{R: 30, G: 110, B: 200, A: 255})
		}
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatalf("encode screen fixture: %v", err)
	}
	return path
}

func installHeartbeatScreenBinaries(t *testing.T, fixture string) {
	t.Helper()
	binDir := t.TempDir()
	originalPath := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+originalPath)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
	t.Setenv("HEARTBEAT_FIXTURE", fixture)

	hyprctlScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"monitors\" ]; then printf '%s' '[{\"name\":\"eDP-1\",\"focused\":true}]'; exit 0; fi\n" +
		"if [ \"$1\" = \"activewindow\" ]; then printf '%s' '{\"class\":\"kitty\",\"title\":\"opencode\"}'; exit 0; fi\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "hyprctl"), []byte(hyprctlScript), 0o755); err != nil {
		t.Fatalf("write fake hyprctl: %v", err)
	}
	grimScript := "#!/bin/sh\nfor last in \"$@\"; do :; done\ncat \"$HEARTBEAT_FIXTURE\" > \"$last\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "grim"), []byte(grimScript), 0o755); err != nil {
		t.Fatalf("write fake grim: %v", err)
	}
}

func TestHeartbeatLooksAtScreenOnceAndComparesWithVisualMemory(t *testing.T) {
	t.Setenv("KIARA_VISUAL_MEMORY_DIR", filepath.Join(t.TempDir(), "visual-memory"))
	fixture := writeHeartbeatScreenFixture(t)
	installHeartbeatScreenBinaries(t, fixture)

	var visionImageCounts []int
	var visionPrompts []string
	var heartbeatPrompts []string
	var heartbeatSystems []string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if !request.Stream {
			count := 0
			prompt := ""
			if len(request.Messages) > 0 {
				count = len(request.Messages[0].Images)
				prompt = request.Messages[0].Content
			}
			visionImageCounts = append(visionImageCounts, count)
			visionPrompts = append(visionPrompts, prompt)
			return contentChunks("Terlihat terminal dengan error berulang di layar.")
		}
		for _, message := range request.Messages {
			if message.Role == "system" {
				heartbeatSystems = append(heartbeatSystems, message.Content)
			}
			if message.Role == "user" {
				heartbeatPrompts = append(heartbeatPrompts, message.Content)
			}
		}
		return contentChunks("Layar kamu error terus tuh, cek terminal ya.")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()

	var proactive []string
	var mu sync.Mutex
	bridge := statusBridge(t, bridgeVoiceStatus{
		OwnerInVoice:        true,
		GuildID:             "guild-1",
		ChannelID:           "voice-1",
		LastOwnerActivityAt: time.Now().Add(-32 * time.Minute).UTC().Format(time.RFC3339),
		SessionID:           "discord-heartbeat-room",
	}, &proactive, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	cfg := HeartbeatConfig{
		Enabled:       true,
		ScreenEnabled: true,
		MinMinutes:    20,
		MaxMinutes:    30,
		BridgeURL:     bridge.URL,
		IdleThreshold: 15 * time.Minute,
	}
	if err := h.service.runHeartbeatCycle(context.Background(), cfg); err != nil {
		t.Fatalf("first heartbeat cycle: %v", err)
	}
	if len(visionImageCounts) != 1 || visionImageCounts[0] != 1 {
		t.Fatalf("expected one single-image vision call on first cycle, got %v", visionImageCounts)
	}
	if len(heartbeatPrompts) != 1 || !strings.Contains(heartbeatPrompts[0], "[Observasi Layar Heartbeat]") || !strings.Contains(heartbeatPrompts[0], "error berulang") {
		t.Fatalf("heartbeat prompt should include screen observation: %v", heartbeatPrompts)
	}
	if !strings.Contains(heartbeatSystems[0], "snapshot layar Kevin") || !strings.Contains(heartbeatSystems[0], "[SILENT]") {
		t.Fatalf("heartbeat system guidance missing: %s", heartbeatSystems[0])
	}
	records, err := h.service.visual.Recent(context.Background(), "screen", 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("expected one visual memory after first cycle, got %+v err=%v", records, err)
	}
	if records[0].Source != "screen" || !strings.Contains(records[0].SourceLabel, "eDP-1") || records[0].SessionID != "discord-heartbeat-room" {
		t.Fatalf("unexpected visual memory record: %+v", records[0])
	}
	if _, err := os.Stat(records[0].ImagePath); err != nil {
		t.Fatalf("stored heartbeat screenshot missing: %v", err)
	}

	if err := h.service.runHeartbeatCycle(context.Background(), cfg); err != nil {
		t.Fatalf("second heartbeat cycle: %v", err)
	}
	if len(visionImageCounts) != 2 || visionImageCounts[1] != 2 {
		t.Fatalf("second cycle should compare current screen with previous memory, counts=%v", visionImageCounts)
	}
	if len(visionPrompts) != 2 || !strings.Contains(visionPrompts[1], "ingatan visual #1") {
		t.Fatalf("second vision prompt should reference visual memory #1: %v", visionPrompts)
	}
	if len(heartbeatPrompts) != 2 || !strings.Contains(heartbeatPrompts[1], "[Ingatan Visual Sebelumnya] #1") {
		t.Fatalf("second heartbeat prompt should include previous visual memory: %v", heartbeatPrompts)
	}
	records, err = h.service.visual.Recent(context.Background(), "screen", 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("expected two visual memories after second cycle, got %+v err=%v", records, err)
	}
	mu.Lock()
	sentCount := len(proactive)
	mu.Unlock()
	if sentCount != 2 {
		t.Fatalf("expected proactive speech on both cycles, got %d", sentCount)
	}
}

func TestHeartbeatScreenFailureFallsBackToText(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var capturedPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if !request.Stream {
			t.Errorf("vision model should not be called when screenshot fails")
		}
		for _, message := range request.Messages {
			if message.Role == "user" {
				capturedPrompt = message.Content
			}
		}
		return contentChunks("Istirahat sebentar yuk.")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()
	var proactive []string
	var mu sync.Mutex
	bridge := statusBridge(t, bridgeVoiceStatus{
		OwnerInVoice:        true,
		GuildID:             "guild-1",
		ChannelID:           "voice-1",
		LastOwnerActivityAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
	}, &proactive, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
		Enabled:       true,
		ScreenEnabled: true,
		MinMinutes:    20,
		MaxMinutes:    30,
		BridgeURL:     bridge.URL,
		IdleThreshold: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("heartbeat should fall back when screen capture fails: %v", err)
	}
	if strings.Contains(capturedPrompt, "[Observasi Layar Heartbeat]") {
		t.Fatalf("failed screen capture should not inject screen observation: %s", capturedPrompt)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(proactive) != 1 {
		t.Fatalf("expected text-only proactive message, got %v", proactive)
	}
}

func autoJoinBridge(t *testing.T, initialJoined bool, proactive *[]string, events *[]string, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/voice/status":
			_ = json.NewEncoder(writer).Encode(bridgeVoiceStatus{
				OwnerInVoice:        true,
				BotInVoice:          initialJoined,
				BotInOwnerVoice:     initialJoined,
				OwnerVoiceGuildID:   "guild-1",
				OwnerVoiceChannelID: "voice-1",
				GuildID:             "guild-1",
				ChannelID:           "voice-1",
				IsSpeaking:          false,
				LastOwnerActivityAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
				SessionID:           "voice:guild-1",
			})
		case request.Method == http.MethodPost && request.URL.Path == "/voice/auto-join":
			*events = append(*events, "auto-join")
			initialJoined = true
			_ = json.NewEncoder(writer).Encode(autoJoinResponse{
				OK: true, Joined: true, GuildID: "guild-1", ChannelID: "voice-1", Message: "bergabung",
			})
		case request.Method == http.MethodPost && request.URL.Path == "/voice/proactive":
			if !initialJoined {
				http.Error(writer, "belum bergabung", http.StatusConflict)
				return
			}
			*events = append(*events, "proactive")
			var payload proactiveSpeechRequest
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				http.Error(writer, err.Error(), http.StatusBadRequest)
				return
			}
			*proactive = append(*proactive, payload.Text)
			_ = json.NewEncoder(writer).Encode(proactiveSpeechResponse{OK: true, Sent: true, Message: "diputar"})
		default:
			http.NotFound(writer, request)
		}
	}))
}

func TestHeartbeatAutoJoinsOwnerVoiceThenSendsProactive(t *testing.T) {
	var systemPrompt, userPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		for _, message := range request.Messages {
			if message.Role == "system" {
				systemPrompt = message.Content
			}
			if message.Role == "user" {
				userPrompt = message.Content
			}
		}
		return contentChunks("Mampir dulu ya.")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()

	var mu sync.Mutex
	var proactive []string
	var events []string
	bridge := autoJoinBridge(t, false, &proactive, &events, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
		Enabled:         true,
		ScreenEnabled:   false,
		AutoJoinEnabled: true,
		MinMinutes:      20,
		MaxMinutes:      30,
		BridgeURL:       bridge.URL,
		IdleThreshold:   15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("heartbeat cycle: %v", err)
	}
	mu.Lock()
	eventCopy := append([]string(nil), events...)
	messageCopy := append([]string(nil), proactive...)
	mu.Unlock()
	if len(eventCopy) != 2 || eventCopy[0] != "auto-join" || eventCopy[1] != "proactive" {
		t.Fatalf("expected auto-join before proactive speech, got %v", eventCopy)
	}
	if len(messageCopy) != 1 || messageCopy[0] != "Mampir dulu ya." {
		t.Fatalf("unexpected proactive messages: %v", messageCopy)
	}
	if !strings.Contains(systemPrompt, "baru saja masuk sendiri ke voice channel Kevin") || !strings.Contains(systemPrompt, "[SILENT]") {
		t.Errorf("heartbeat system prompt missing auto-join context: %s", systemPrompt)
	}
	if !strings.Contains(userPrompt, "[Heartbeat Check-in: Sudah sekitar 30 menit") {
		t.Errorf("unexpected heartbeat prompt: %s", userPrompt)
	}
}

func TestHeartbeatSkipsWhenAutoJoinDisabledAndBotNotInVoice(t *testing.T) {
	fake := &fakeLLM{respond: func(fakeRequest, int) []string {
		return contentChunks("tidak boleh dipanggil")
	}}
	llmServer := fake.start(t)
	defer llmServer.Close()

	var mu sync.Mutex
	var proactive []string
	var events []string
	bridge := autoJoinBridge(t, false, &proactive, &events, &mu)
	defer bridge.Close()

	h := newHarness(t, llmServer.URL, "test-key")
	err := h.service.runHeartbeatCycle(context.Background(), HeartbeatConfig{
		Enabled:         true,
		ScreenEnabled:   false,
		AutoJoinEnabled: false,
		MinMinutes:      20,
		MaxMinutes:      30,
		BridgeURL:       bridge.URL,
		IdleThreshold:   15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("heartbeat cycle should skip cleanly: %v", err)
	}
	if fake.count() != 0 {
		t.Fatalf("LLM should not be called when auto-join disabled and bot not in voice, got %d", fake.count())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 0 {
		t.Fatalf("no auto-join or proactive event expected, got %v", events)
	}
}
