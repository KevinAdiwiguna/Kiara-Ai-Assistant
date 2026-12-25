package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func collectBackgroundEvents(t *testing.T, client *ipc.Client) <-chan ipc.BackgroundTaskEvent {
	t.Helper()
	ch := make(chan ipc.BackgroundTaskEvent, 64)
	client.SetEventHandler(func(message ipc.Message) {
		if message.Type != ipc.TypeBackgroundTask {
			return
		}
		var event ipc.BackgroundTaskEvent
		if err := message.Decode(&event); err != nil {
			return
		}
		ch <- event
	})
	return ch
}

func waitBackgroundEvent(t *testing.T, events <-chan ipc.BackgroundTaskEvent, match func(ipc.BackgroundTaskEvent) bool) ipc.BackgroundTaskEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-events:
			if match(event) {
				return event
			}
		case <-deadline:
			t.Fatal("timed out waiting for background event")
		}
	}
}

func extractJobID(t *testing.T, toolOutput string) string {
	t.Helper()
	var parsed struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(toolOutput), &parsed); err != nil {
		t.Fatalf("parse background tool output %q: %v", toolOutput, err)
	}
	if strings.TrimSpace(parsed.JobID) == "" {
		t.Fatalf("background tool output missing job_id: %q", toolOutput)
	}
	return parsed.JobID
}

func TestChatRunsShellToolInBackgroundAndBroadcastsResult(t *testing.T) {
	t.Setenv("AGENT_BACKGROUND_TOOLS", "")
	var mu sync.Mutex
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return toolCallChunks("call_bg", "shell_exec", `{"command":"sleep 0.2; printf halo-bg","background":true}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				mu.Lock()
				toolOutput = message.Content
				mu.Unlock()
			}
		}
		return contentChunks("Siap, sedang kukerjakan di background.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())

	started := time.Now()
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: sessionID,
		Content:   "jalankan tugas lama",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
		DiscordContext: &ipc.DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	})
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("chat should return before background job completes, took %s", elapsed)
	}
	if !strings.Contains(result.Content, "background") {
		t.Fatalf("unexpected result content: %q", result.Content)
	}
	mu.Lock()
	output := toolOutput
	mu.Unlock()
	jobID := extractJobID(t, output)

	completed := waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.JobID == jobID && event.Status == backgroundStatusCompleted
	})
	if !strings.Contains(completed.Output, "halo-bg") {
		t.Errorf("completed output missing command output: %q", completed.Output)
	}
	if completed.SessionID != sessionID || completed.UserID != "111" || completed.UserName != "Kevin" || !completed.IsOwner {
		t.Errorf("unexpected identity metadata: %+v", completed)
	}
	if completed.GuildID != "guild-1" || completed.TextChannelID != "text-1" || completed.VoiceChannelID != "voice-1" {
		t.Errorf("unexpected discord metadata: %+v", completed)
	}
	if completed.FinishedAt == "" {
		t.Error("finished_at should be set")
	}
	if completed.Origin != "text" {
		t.Errorf("default origin should be text, got %q", completed.Origin)
	}
	ackMessage, err := h.client.Call(context.Background(), ipc.TypeBackgroundAck, ipc.BackgroundAckRequest{JobIDs: []string{jobID}}, nil)
	if err != nil {
		t.Fatalf("ack background: %v", err)
	}
	var ackResult ipc.BackgroundAckResult
	if err := ackMessage.Decode(&ackResult); err != nil {
		t.Fatalf("decode ack: %v", err)
	}
	if ackResult.Acknowledged != 1 {
		t.Fatalf("expected 1 acknowledged job, got %+v", ackResult)
	}
	undeliveredMessage, err := h.client.Call(context.Background(), ipc.TypeBackgroundList, ipc.BackgroundListRequest{SessionID: sessionID, UndeliveredOnly: true}, nil)
	if err != nil {
		t.Fatalf("list undelivered: %v", err)
	}
	var undelivered ipc.BackgroundList
	if err := undeliveredMessage.Decode(&undelivered); err != nil {
		t.Fatalf("decode undelivered: %v", err)
	}
	if len(undelivered.Jobs) != 0 {
		t.Errorf("expected no undelivered jobs after ack, got %+v", undelivered.Jobs)
	}

	listMessage, err := h.client.Call(context.Background(), ipc.TypeBackgroundList, ipc.BackgroundListRequest{SessionID: sessionID}, nil)
	if err != nil {
		t.Fatalf("list background: %v", err)
	}
	var list ipc.BackgroundList
	if err := listMessage.Decode(&list); err != nil {
		t.Fatalf("decode background list: %v", err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].JobID != jobID || list.Jobs[0].Status != backgroundStatusCompleted {
		t.Errorf("unexpected background list: %+v", list.Jobs)
	}
}

func TestBackgroundJobSurvivesCancelledChatRequest(t *testing.T) {
	var callCount int
	var mu sync.Mutex
	secondStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body fakeRequest
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		callCount++
		call := callCount
		mu.Unlock()
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
		flusher, _ := writer.(http.Flusher)
		if call == 1 {
			for _, line := range toolCallChunks("call_bg", "shell_exec", `{"command":"sleep 0.4; printf survived","background":true}`) {
				fmt.Fprintf(writer, "data: %s\n\n", line)
				if flusher != nil {
					flusher.Flush()
				}
			}
			fmt.Fprint(writer, "data: [DONE]\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			return
		}
		select {
		case secondStarted <- struct{}{}:
		default:
		}
		<-request.Context().Done()
	}))
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.client.Call(ctx, ipc.TypeChat, ipc.ChatRequest{SessionID: sessionID, Content: "jalankan"}, nil)
		done <- err
	}()
	select {
	case <-secondStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("second LLM round never started")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancelled chat error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chat call did not return after cancel")
	}

	completed := waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.SessionID == sessionID && event.Status == backgroundStatusCompleted
	})
	if !strings.Contains(completed.Output, "survived") {
		t.Errorf("background job should finish after chat cancel, output=%q", completed.Output)
	}
}

func TestBackgroundCancelStopsRunningJob(t *testing.T) {
	var mu sync.Mutex
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return toolCallChunks("call_bg", "shell_exec", `{"command":"sleep 5; printf never","background":true}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				mu.Lock()
				toolOutput = message.Content
				mu.Unlock()
			}
		}
		return contentChunks("Oke, jalan di background.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	h.chat(t, sessionID, "jalankan tidur")
	mu.Lock()
	output := toolOutput
	mu.Unlock()
	jobID := extractJobID(t, output)

	waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.JobID == jobID && event.Status == backgroundStatusRunning
	})
	cancelMessage, err := h.client.Call(context.Background(), ipc.TypeBackgroundCancel, ipc.BackgroundCancelRequest{JobID: jobID}, nil)
	if err != nil {
		t.Fatalf("cancel background: %v", err)
	}
	var cancelResult ipc.BackgroundCancelResult
	if err := cancelMessage.Decode(&cancelResult); err != nil {
		t.Fatalf("decode cancel result: %v", err)
	}
	if cancelResult.Cancelled != 1 || len(cancelResult.JobIDs) != 1 || cancelResult.JobIDs[0] != jobID {
		t.Fatalf("unexpected cancel result: %+v", cancelResult)
	}
	cancelled := waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.JobID == jobID && event.Status == backgroundStatusCancelled
	})
	if cancelled.Error == "" {
		t.Error("cancelled job should include a reason")
	}
	activeMessage, err := h.client.Call(context.Background(), ipc.TypeBackgroundList, ipc.BackgroundListRequest{SessionID: sessionID, ActiveOnly: true}, nil)
	if err != nil {
		t.Fatalf("list active background: %v", err)
	}
	var active ipc.BackgroundList
	if err := activeMessage.Decode(&active); err != nil {
		t.Fatalf("decode active list: %v", err)
	}
	if len(active.Jobs) != 0 {
		t.Errorf("expected no active jobs after cancel, got %+v", active.Jobs)
	}
}

func TestBackgroundConcurrencyLimitQueuesExtraJobs(t *testing.T) {
	t.Setenv("AGENT_BACKGROUND_MAX_JOBS", "1")
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return toolCallChunks("call_a", "shell_exec", `{"command":"sleep 0.25; printf job-a","background":true}`)
		}
		if call == 2 {
			return toolCallChunks("call_b", "shell_exec", `{"command":"printf job-b","background":true}`)
		}
		return contentChunks("Dua tugas masuk antrean background.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	h.chat(t, sessionID, "dua tugas")

	var order []string
	outputs := map[string]string{}
	running := 0
	deadline := time.After(5 * time.Second)
	for len(order) < 2 {
		select {
		case event := <-events:
			if event.SessionID != sessionID {
				continue
			}
			switch event.Status {
			case backgroundStatusRunning:
				running++
				if running > 1 {
					t.Fatalf("more than one job running concurrently: %+v", event)
				}
			case backgroundStatusCompleted:
				running--
				outputs[event.JobID] = event.Output
				order = append(order, event.JobID)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for two jobs, got %d outputs", len(outputs))
		}
	}
	if len(outputs) != 2 {
		t.Fatalf("expected two completed jobs, got %d", len(outputs))
	}
	values := make([]string, 0, 2)
	for _, output := range outputs {
		values = append(values, output)
	}
	joined := strings.Join(values, "|")
	if !strings.Contains(joined, "job-a") || !strings.Contains(joined, "job-b") {
		t.Errorf("missing job outputs: %q", joined)
	}
}

func TestBackgroundDeniedForGuest(t *testing.T) {
	var mu sync.Mutex
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return toolCallChunks("call_bg", "shell_exec", `{"command":"printf bocor","background":true}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				mu.Lock()
				toolOutput = message.Content
				mu.Unlock()
			}
		}
		return contentChunks("Maaf, Guest tidak boleh menjalankan shell.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	h.chatWith(t, ipc.ChatRequest{
		SessionID: sessionID,
		Content:   "jalankan shell",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
	})
	mu.Lock()
	output := toolOutput
	mu.Unlock()
	if !strings.Contains(output, "tool ditolak") {
		t.Errorf("guest tool should be denied, got %q", output)
	}
	select {
	case event := <-events:
		if event.SessionID == sessionID && event.Tool == "shell_exec" {
			t.Errorf("guest should not create background job: %+v", event)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func TestBackgroundJobTimeoutFails(t *testing.T) {
	t.Setenv("AGENT_BACKGROUND_TIMEOUT_MS", "120")
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if call == 1 {
			return toolCallChunks("call_bg", "shell_exec", `{"command":"sleep 2; printf late","background":true}`)
		}
		return contentChunks("Kujalankan dulu ya.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	h.chat(t, sessionID, "tugas lama")
	failed := waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.SessionID == sessionID && event.Status == backgroundStatusFailed
	})
	if !strings.Contains(strings.ToLower(failed.Error), "timeout") {
		t.Errorf("timeout job should report timeout error, got %q", failed.Error)
	}
}

func TestChatRunsShellExecForegroundByDefault(t *testing.T) {
	t.Setenv("AGENT_BACKGROUND_TOOLS", "")
	var toolOutput string
	var calls int
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			calls++
			return toolCallChunks("call_fg", "shell_exec", `{"command":"printf fore-ground"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Sudah selesai dicek.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: sessionID,
		Content:   "cek cepat",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
	})
	if !strings.Contains(toolOutput, "fore-ground") || !strings.Contains(toolOutput, "exit_code: 0") {
		t.Fatalf("foreground shell_exec output should be returned in the same turn, got %q", toolOutput)
	}
	if !strings.Contains(result.Content, "selesai") {
		t.Errorf("unexpected final content: %q", result.Content)
	}
	if calls != 1 {
		t.Errorf("expected one foreground tool round, got %d", calls)
	}
	select {
	case event := <-events:
		if event.SessionID == sessionID && event.Tool == "shell_exec" {
			t.Errorf("foreground shell_exec must not create background event: %+v", event)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func TestBackgroundEventCarriesRequestOrigin(t *testing.T) {
	t.Setenv("AGENT_BACKGROUND_TOOLS", "")
	fake := &fakeLLM{respond: func(request fakeRequest, call int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_bg", "shell_exec", `{"command":"printf asal","background":true}`)
		}
		return contentChunks("Siap, dijalankan di background.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	events := collectBackgroundEvents(t, h.client)
	sessionID := h.session(t, t.TempDir())
	h.chatWith(t, ipc.ChatRequest{
		SessionID: sessionID,
		Content:   "jalankan",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
		Origin:    "voice",
	})
	completed := waitBackgroundEvent(t, events, func(event ipc.BackgroundTaskEvent) bool {
		return event.SessionID == sessionID && event.Status == backgroundStatusCompleted
	})
	if completed.Origin != "voice" {
		t.Errorf("origin = %q, want voice", completed.Origin)
	}
}
