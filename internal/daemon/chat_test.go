package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type fakeRequest struct {
	Model           string        `json:"model"`
	Messages        []llm.Message `json:"messages"`
	Stream          bool          `json:"stream"`
	Tools           []llm.Tool    `json:"tools"`
	ReasoningEffort string        `json:"reasoning_effort"`
	SessionHeader   string        `json:"-"`
	ClientHeader    string        `json:"-"`
}

type fakeLLM struct {
	mu       sync.Mutex
	requests int
	respond  func(request fakeRequest, call int) []string
}

func (f *fakeLLM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func (f *fakeLLM) start(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/chat/completions" {
			http.NotFound(writer, request)
			return
		}
		var body fakeRequest
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		body.SessionHeader = request.Header.Get("x-opencode-session")
		body.ClientHeader = request.Header.Get("x-opencode-client")

		f.mu.Lock()
		f.requests++
		call := f.requests
		f.mu.Unlock()

		chunks := f.respond(body, call)
		if !body.Stream {
			var content strings.Builder
			for _, line := range chunks {
				var chunk struct {
					Choices []struct {
						Delta struct {
							Content string `json:"content"`
						} `json:"delta"`
					} `json:"choices"`
				}
				if json.Unmarshal([]byte(line), &chunk) != nil {
					continue
				}
				for _, choice := range chunk.Choices {
					content.WriteString(choice.Delta.Content)
				}
			}
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message":       map[string]any{"role": "assistant", "content": content.String()},
					"finish_reason": "stop",
				}},
			})
			return
		}

		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
		flusher, _ := writer.(http.Flusher)
		for _, line := range chunks {
			fmt.Fprintf(writer, "data: %s\n\n", line)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
}

func contentChunks(text string) []string {
	var chunks []string
	for _, word := range strings.Fields(text) {
		payload, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta": map[string]any{"content": word + " "},
			}},
		})
		chunks = append(chunks, string(payload))
	}
	finish, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}},
	})
	return append(chunks, string(finish))
}

func toolCallChunks(id, name, arguments string) []string {
	call, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index":    0,
					"id":       id,
					"type":     "function",
					"function": map[string]any{"name": name, "arguments": arguments},
				}},
			},
		}},
	})
	finish, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
	})
	return []string{string(call), string(finish)}
}

func toolCallCount(messages []llm.Message) int {
	count := 0
	for _, message := range messages {
		if len(message.ToolCalls) > 0 {
			count++
		}
	}
	return count
}

type harness struct {
	service *Service
	client  *ipc.Client
	cancel  context.CancelFunc
}

func newHarness(t *testing.T, llmURL, apiKey string) *harness {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	socket := filepath.Join(t.TempDir(), "agent.sock")
	service, err := NewService(ctx, database, socket, "test")
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	t.Cleanup(func() { service.Close() })
	if llmURL != "" {
		if _, err := service.cfg.Set(ctx, config.KeyLLMBaseURL, llmURL); err != nil {
			t.Fatalf("set base url: %v", err)
		}
	}
	if apiKey != "" {
		if _, err := service.cfg.Set(ctx, config.KeyLLMAPIKey, apiKey); err != nil {
			t.Fatalf("set api key: %v", err)
		}
	}

	server := ipc.NewServer(socket, service.Handle)
	service.SetBroadcast(server.Broadcast)
	go func() {
		if err := server.Serve(ctx); err != nil && ctx.Err() == nil {
			t.Errorf("serve: %v", err)
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("unix", socket, 100*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("socket not ready: %v", dialErr)
		}
		time.Sleep(20 * time.Millisecond)
	}

	client, err := ipc.Dial(socket)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { client.Close() })

	return &harness{service: service, client: client, cancel: cancel}
}

func (h *harness) session(t *testing.T, cwd string) string {
	t.Helper()
	message, err := h.client.Call(context.Background(), ipc.TypeSessionNew, ipc.SessionNewRequest{
		Name:   "uji",
		Cwd:    cwd,
		Source: "cli",
	}, nil)
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	var payload ipc.SessionPayload
	if err := message.Decode(&payload); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	return payload.Session.ID
}

func (h *harness) chat(t *testing.T, sessionID, content string) (ipc.ChatResult, []ipc.Message) {
	t.Helper()
	return h.chatWith(t, ipc.ChatRequest{SessionID: sessionID, Content: content})
}

func (h *harness) chatWith(t *testing.T, request ipc.ChatRequest) (ipc.ChatResult, []ipc.Message) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var events []ipc.Message
	message, err := h.client.Call(ctx, ipc.TypeChat, request, func(event ipc.Message) {
		events = append(events, event)
	})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	var result ipc.ChatResult
	if err := message.Decode(&result); err != nil {
		t.Fatalf("decode chat result: %v", err)
	}
	return result, events
}

func countType(events []ipc.Message, typ string) int {
	count := 0
	for _, event := range events {
		if event.Type == typ {
			count++
		}
	}
	return count
}

func managedTestDir(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home dir: %v", err)
	}
	dir, err := os.MkdirTemp(home, ".kiara-daemon-test-*")
	if err != nil {
		t.Fatalf("create managed test dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestChatExecutesFilesystemTool(t *testing.T) {
	cwd := managedTestDir(t)
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_fs", "fs_manage", `{"action":"write","path":"hasil.txt","content":"dibuat oleh agen"}`)
		}
		return contentChunks("Berkas sudah dibuat.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, cwd)

	result, events := h.chat(t, sessionID, "buatkan berkas hasil.txt")

	if !strings.Contains(result.Content, "sudah dibuat") {
		t.Errorf("unexpected final content: %q", result.Content)
	}
	if countType(events, ipc.TypeChatTool) != 1 {
		t.Errorf("expected one tool event, got %d", countType(events, ipc.TypeChatTool))
	}
	if countType(events, ipc.TypeChatDelta) == 0 {
		t.Error("expected streamed deltas")
	}
	content, err := os.ReadFile(filepath.Join(cwd, "hasil.txt"))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(content) != "dibuat oleh agen" {
		t.Errorf("unexpected file content: %q", content)
	}

	history, err := h.service.mem.RecentMessages(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	if len(history) != 2 {
		t.Errorf("expected user and assistant messages only, got %d", len(history))
	}
}

func TestChatSavesLongTermMemory(t *testing.T) {
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_mem", "memory_save", `{"fact":"pengguna memakai Hyprland","category":"environment"}`)
		}
		return contentChunks("Fakta tersimpan.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())

	h.chat(t, sessionID, "ingat bahwa saya memakai Hyprland")

	memories, err := h.service.mem.Memories(context.Background(), 10)
	if err != nil {
		t.Fatalf("load memories: %v", err)
	}
	found := false
	for _, memory := range memories {
		if strings.Contains(memory.Fact, "Hyprland") && memory.Category == "environment" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected memory to be stored, got %+v", memories)
	}
}

func TestChatStopsAfterFiveToolRounds(t *testing.T) {
	t.Setenv("AGENT_MAX_STEPS", "5")
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Tools) == 0 {
			return contentChunks("Batas iterasi tercapai.")
		}
		return toolCallChunks("call_list", "fs_manage", `{"action":"list","path":"."}`)
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, managedTestDir(t))

	result, events := h.chat(t, sessionID, "selalu panggil tool")
	if !strings.Contains(result.Content, "Batas iterasi") {
		t.Errorf("unexpected final content: %q", result.Content)
	}
	if countType(events, ipc.TypeChatTool) != 5 {
		t.Errorf("expected 5 tool events, got %d", countType(events, ipc.TypeChatTool))
	}
	if fake.count() != 6 {
		t.Errorf("expected 6 llm calls, got %d", fake.count())
	}
}

func TestChatRetriesEmptyResponse(t *testing.T) {
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return contentChunks("")
		}
		if len(request.Tools) != 0 {
			t.Errorf("retry should not send tools, got %d", len(request.Tools))
		}
		if len(request.Messages) == 0 || !strings.Contains(request.Messages[0].Content, finalAnswerHint) {
			t.Errorf("retry should include final answer hint")
		}
		return contentChunks("Jawaban pulih.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	result, _ := h.chat(t, sessionID, "halo")
	if result.Content != "Jawaban pulih." {
		t.Errorf("unexpected retry content: %q", result.Content)
	}
	if fake.count() != 2 {
		t.Errorf("expected 2 llm calls, got %d", fake.count())
	}
}

func TestChatFallsBackWhenAnswerOnlyDSML(t *testing.T) {
	dsml := `<｜DSML｜ calls><｜DSML｜ invoke name="linux_exec">{"command":"curl"}</｜DSML｜ invoke></｜DSML｜ calls>`
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		return contentChunks(dsml)
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	result, _ := h.chat(t, sessionID, "coba search")
	if result.Content != emptyAnswerReply {
		t.Errorf("expected fallback reply, got %q", result.Content)
	}
	if strings.Contains(result.Content, "DSML") {
		t.Errorf("fallback should not leak DSML: %q", result.Content)
	}
	if fake.count() != 3 {
		t.Errorf("expected initial call, summary retry, and strict retry, got %d", fake.count())
	}
	messages, err := h.service.mem.RecentMessages(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	foundFallback := false
	for _, message := range messages {
		if message.Role == "assistant" && message.Content == emptyAnswerReply {
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Errorf("fallback assistant message should be stored: %+v", messages)
	}
}

func TestChatRecoversWithStrictFinalRetryAfterDSML(t *testing.T) {
	dsml := "<|" + "DSML" + "|calls><|" + "DSML" + "|invoke name=\"linux_exec\">{\"command\":\"curl\"}</|" + "DSML" + "|invoke></|" + "DSML" + "|calls>"
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call <= 2 {
			return contentChunks(dsml)
		}
		if len(request.Messages) == 0 || !strings.Contains(request.Messages[0].Content, strictFinalHint) {
			t.Errorf("strict retry should include strictFinalHint")
		}
		return contentChunks("Ringkasan pulih.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	result, _ := h.chat(t, sessionID, "coba search")
	if result.Content != "Ringkasan pulih." {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if fake.count() != 3 {
		t.Errorf("expected three llm calls, got %d", fake.count())
	}
}

func TestChatWithoutAPIKeyReturnsSetupNotice(t *testing.T) {
	h := newHarness(t, "", "")
	sessionID := h.session(t, t.TempDir())

	result, _ := h.chat(t, sessionID, "halo")
	if !result.Notice {
		t.Error("expected notice flag")
	}
	for _, expected := range []string{"/config set llm_api_key", "/config set llm_model"} {
		if !strings.Contains(result.Content, expected) {
			t.Errorf("notice should mention %q: %s", expected, result.Content)
		}
	}
}

func TestChatRejectsEmptyMessage(t *testing.T) {
	h := newHarness(t, "", "")
	sessionID := h.session(t, t.TempDir())

	_, err := h.client.Call(context.Background(), ipc.TypeChat, ipc.ChatRequest{SessionID: sessionID, Content: "  "}, nil)
	if err == nil {
		t.Fatal("expected error for empty message")
	}
}

func TestChatCreatesExternalSession(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("Halo dari Discord")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chat(t, "discord-dm", "halo")

	if !strings.Contains(result.Content, "Discord") {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if result.SessionID != "discord-dm" {
		t.Errorf("unexpected session id: %s", result.SessionID)
	}

	session, err := h.service.mem.Session(context.Background(), "discord-dm")
	if err != nil {
		t.Fatalf("external session should exist: %v", err)
	}
	if session.Source != "discord" {
		t.Errorf("unexpected session source: %s", session.Source)
	}
	if !strings.Contains(systemPrompt, "tidak terikat") {
		t.Errorf("prompt should handle external sessions without cwd: %s", systemPrompt)
	}
}

func TestChatSendsOpenCodeHeaders(t *testing.T) {
	headers := make(chan [2]string, 4)
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		headers <- [2]string{request.SessionHeader, request.ClientHeader}
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())

	h.chat(t, sessionID, "halo")
	first := <-headers
	if first[0] != sessionID {
		t.Errorf("session header = %q, want active session %q", first[0], sessionID)
	}
	if first[1] != "cli" {
		t.Errorf("client header = %q, want cli", first[1])
	}

	h.chat(t, "discord-dm", "halo")
	second := <-headers
	if second[0] != "discord-dm" {
		t.Errorf("session header = %q, want discord-dm", second[0])
	}
}

func TestChatAppliesSystemHint(t *testing.T) {
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("siap")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	hint := "Balasan akan dibacakan lewat suara. Jawab singkat."

	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:  sessionID,
		Content:    "halo",
		SystemHint: hint,
	})
	if result.Content != "siap" {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if !strings.HasSuffix(systemPrompt, hint) {
		t.Errorf("system prompt should end with the hint: %q", systemPrompt)
	}
	if strings.Count(systemPrompt, hint) != 1 {
		t.Errorf("hint should appear exactly once")
	}
}

func TestChatCancelPropagatesToLLM(t *testing.T) {
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			select {
			case canceled <- struct{}{}:
			default:
			}
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := h.client.Call(ctx, ipc.TypeChat, ipc.ChatRequest{SessionID: sessionID, Content: "halo"}, nil); err == nil {
		t.Fatal("expected canceled chat call error")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("LLM handler never started")
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("LLM request context was not canceled after IPC cancel")
	}
}

func TestChatForwardsVoiceReasoningEffortAndToolTotal(t *testing.T) {
	var receivedReasoning string
	var mu sync.Mutex
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		mu.Lock()
		if request.ReasoningEffort != "" {
			receivedReasoning = request.ReasoningEffort
		}
		mu.Unlock()
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_tool", "shell_exec", `{"command":"sleep 0.05; printf ok"}`)
		}
		return contentChunks("Selesai.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "discord-voice-reasoning",
		Content:         "cek",
		UserID:          "111",
		UserName:        "Kevin",
		IsOwner:         true,
		ReasoningEffort: "none",
	})
	mu.Lock()
	reasoning := receivedReasoning
	mu.Unlock()
	if reasoning != "none" {
		t.Errorf("reasoning_effort = %q, want none", reasoning)
	}
	if result.ToolTotalMS < 40 {
		t.Errorf("tool_total_ms = %d, want >= 40", result.ToolTotalMS)
	}
}
