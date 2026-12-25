package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestChatEndpoint(t *testing.T) {
	cases := []struct {
		base    string
		want    string
		wantErr bool
	}{
		{base: "https://api.openai.com/v1", want: "https://api.openai.com/v1/chat/completions"},
		{base: "https://api.openai.com/v1/", want: "https://api.openai.com/v1/chat/completions"},
		{base: "http://127.0.0.1:11434/v1", want: "http://127.0.0.1:11434/v1/chat/completions"},
		{base: "https://example.com/v1/chat/completions", want: "https://example.com/v1/chat/completions"},
		{base: "ftp://example.com/v1", wantErr: true},
		{base: "tidak valid", wantErr: true},
	}
	for _, testCase := range cases {
		got, err := chatEndpoint(testCase.base)
		if testCase.wantErr {
			if err == nil {
				t.Errorf("chatEndpoint(%q) expected error", testCase.base)
			}
			continue
		}
		if err != nil {
			t.Errorf("chatEndpoint(%q) error: %v", testCase.base, err)
			continue
		}
		if got != testCase.want {
			t.Errorf("chatEndpoint(%q) = %q, want %q", testCase.base, got, testCase.want)
		}
	}
}

func TestStreamChatContent(t *testing.T) {
	var received request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected authorization header %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("x-opencode-client") != "cli" {
			t.Errorf("unexpected client header %q", r.Header.Get("x-opencode-client"))
		}
		if r.Header.Get("x-opencode-session") != "ses_uji_123" {
			t.Errorf("unexpected session header %q", r.Header.Get("x-opencode-session"))
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &received); err != nil {
			t.Errorf("decode request: %v", err)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"role":"assistant","content":"Halo "}}]}`,
			`{"choices":[{"delta":{"content":"dunia"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		}
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	client := NewClient()
	var deltas []string
	result, err := client.StreamChat(context.Background(), Config{
		BaseURL:   server.URL + "/v1",
		APIKey:    "test-key",
		Model:     "model-uji",
		SessionID: "ses_uji_123",
	}, []Message{{Role: "user", Content: "halo"}}, []Tool{{
		Type: "function",
		Function: ToolFunction{
			Name:        "get_current_time",
			Description: "waktu",
			Parameters:  json.RawMessage(`{"type":"object"}`),
		},
	}}, func(delta string) {
		deltas = append(deltas, delta)
	})
	if err != nil {
		t.Fatalf("stream chat: %v", err)
	}
	if result.Content != "Halo dunia" {
		t.Errorf("unexpected content %q", result.Content)
	}
	if result.FinishReason != "stop" {
		t.Errorf("unexpected finish reason %q", result.FinishReason)
	}
	if strings.Join(deltas, "|") != "Halo |dunia" {
		t.Errorf("unexpected deltas %v", deltas)
	}
	if received.Model != "model-uji" || !received.Stream {
		t.Errorf("unexpected request payload: %+v", received)
	}
	if received.Temperature == nil || *received.Temperature != 0.8 {
		t.Errorf("temperature should default to 0.8, got %v", received.Temperature)
	}
	if len(received.Messages) != 1 || received.Messages[0].Content != "halo" {
		t.Errorf("unexpected messages: %+v", received.Messages)
	}
	if len(received.Tools) != 1 || received.Tools[0].Function.Name != "get_current_time" {
		t.Errorf("tools were not forwarded: %+v", received.Tools)
	}
}

func TestStreamChatTemperature(t *testing.T) {
	cases := []struct {
		name  string
		input float64
		want  float64
	}{
		{name: "custom", input: 1.2, want: 1.2},
		{name: "zero fallback", input: 0, want: 0.8},
		{name: "too high", input: 2.5, want: 0.8},
		{name: "negative", input: -0.5, want: 0.8},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var received request
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(body, &received); err != nil {
					t.Errorf("decode request: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()

			if _, err := NewClient().StreamChat(context.Background(), Config{
				BaseURL:     server.URL + "/v1",
				Model:       "model-uji",
				Temperature: testCase.input,
			}, []Message{{Role: "user", Content: "halo"}}, nil, nil); err != nil {
				t.Fatalf("stream chat: %v", err)
			}
			if received.Temperature == nil {
				t.Fatal("temperature tidak dikirim")
			}
			if *received.Temperature != testCase.want {
				t.Errorf("temperature = %v, want %v", *received.Temperature, testCase.want)
			}
		})
	}
}

func TestStreamChatSessionHeaderFallback(t *testing.T) {
	var sessionHeader, clientHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionHeader = r.Header.Get("x-opencode-session")
		clientHeader = r.Header.Get("x-opencode-client")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	_, err := NewClient().StreamChat(context.Background(), Config{
		BaseURL: server.URL,
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil)
	if err != nil {
		t.Fatalf("stream chat: %v", err)
	}
	if sessionHeader != defaultSessionID {
		t.Errorf("session header = %q, want %q", sessionHeader, defaultSessionID)
	}
	if clientHeader != "cli" {
		t.Errorf("client header = %q, want cli", clientHeader)
	}
}

func TestRequestSessionID(t *testing.T) {
	cases := map[string]string{
		"":              defaultSessionID,
		"   ":           defaultSessionID,
		"ses_uji_123":   "ses_uji_123",
		"  discord-dm ": "discord-dm",
	}
	for input, expected := range cases {
		if result := requestSessionID(input); result != expected {
			t.Errorf("requestSessionID(%q) = %q, want %q", input, result, expected)
		}
	}
}

func TestStreamChatToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_abc","type":"function","function":{"name":"read_file","arguments":""}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":\"hello"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":".txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		}
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	result, err := NewClient().StreamChat(context.Background(), Config{
		BaseURL: server.URL + "/v1",
		APIKey:  "test-key",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "baca berkas"}}, nil, nil)
	if err != nil {
		t.Fatalf("stream chat: %v", err)
	}
	if len(result.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(result.ToolCalls))
	}
	call := result.ToolCalls[0]
	if call.ID != "call_abc" || call.Type != "function" || call.Function.Name != "read_file" {
		t.Errorf("unexpected tool call: %+v", call)
	}
	if call.Function.Arguments != `{"path":"hello.txt"}` {
		t.Errorf("unexpected tool arguments: %q", call.Function.Arguments)
	}
	if result.FinishReason != "tool_calls" {
		t.Errorf("unexpected finish reason: %q", result.FinishReason)
	}
}

func TestStreamChatNonStreamingResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"jawaban lengkap"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	called := false
	result, err := NewClient().StreamChat(context.Background(), Config{
		BaseURL: server.URL + "/v1",
		APIKey:  "test-key",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, func(string) { called = true })
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if result.Content != "jawaban lengkap" {
		t.Errorf("unexpected content: %q", result.Content)
	}
	if called {
		t.Error("delta callback should not run for a non-streaming response")
	}
}

func TestStreamChatStatusError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Invalid API key","type":"invalid_request_error"}}`)
	}))
	defer server.Close()

	_, err := NewClient().StreamChat(context.Background(), Config{
		BaseURL: server.URL + "/v1",
		APIKey:  "bad-key",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil)
	if err == nil {
		t.Fatal("expected error for 401 response")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "Invalid API key") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestStreamChatContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	_, err := NewClient().StreamChat(ctx, Config{
		BaseURL: server.URL + "/v1",
		APIKey:  "test-key",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil)
	if err == nil {
		t.Fatal("expected error after context cancellation")
	}
}

func TestStreamChatEmptyConfiguration(t *testing.T) {
	client := NewClient()
	if _, err := client.StreamChat(context.Background(), Config{Model: "x"}, nil, nil, nil); err == nil {
		t.Fatal("expected error for missing base url")
	}
	if _, err := client.StreamChat(context.Background(), Config{BaseURL: "http://localhost"}, nil, nil, nil); err == nil {
		t.Fatal("expected error for missing model")
	}
}

func TestMessageImageContentRoundTrip(t *testing.T) {
	original := Message{
		Role:    "user",
		Content: "Apa isi gambar ini?",
		Images: []ImageInput{
			{DataURL: "data:image/jpeg;base64,YWJj", Detail: "auto"},
		},
	}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal raw wire: %v", err)
	}
	parts, ok := wire["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected multimodal content array of 2 parts, got %s", raw)
	}
	first, _ := parts[0].(map[string]any)
	second, _ := parts[1].(map[string]any)
	if first["type"] != "text" || first["text"] != "Apa isi gambar ini?" {
		t.Fatalf("unexpected text part: %v", first)
	}
	imageURL, _ := second["image_url"].(map[string]any)
	if second["type"] != "image_url" || imageURL["url"] != "data:image/jpeg;base64,YWJj" || imageURL["detail"] != "auto" {
		t.Fatalf("unexpected image part: %v", second)
	}
	var decoded Message
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal message: %v", err)
	}
	if decoded.Content != original.Content || len(decoded.Images) != 1 || decoded.Images[0].DataURL != original.Images[0].DataURL || decoded.Images[0].Detail != "auto" {
		t.Fatalf("round trip mismatch: %+v", decoded)
	}
}

func TestMessageTextOnlyStillMarshalsAsString(t *testing.T) {
	raw, err := json.Marshal(Message{Role: "user", Content: "halo"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if wire["content"] != "halo" {
		t.Fatalf("text-only content should stay a string, got %s", raw)
	}
	if _, exists := wire["images"]; exists {
		t.Fatalf("images field should not be serialized: %s", raw)
	}
}

func TestCompleteSendsMultimodalRequest(t *testing.T) {
	var received request
	var acceptHeader, clientHeader, sessionHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		acceptHeader = r.Header.Get("Accept")
		clientHeader = r.Header.Get("x-opencode-client")
		sessionHeader = r.Header.Get("x-opencode-session")
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected authorization header")
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &received); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Ada karakter anime berambut biru."},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	result, err := NewClient().Complete(context.Background(), Config{
		BaseURL:     server.URL + "/v1",
		APIKey:      "test-key",
		Model:       "model-vision",
		SessionID:   "vision-look",
		Temperature: 0.2,
	}, []Message{{
		Role:    "user",
		Content: "Jelaskan gambar ini",
		Images:  []ImageInput{{DataURL: "data:image/jpeg;base64,YWJj"}},
	}}, 2000)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.Content != "Ada karakter anime berambut biru." || result.FinishReason != "stop" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if received.Model != "model-vision" || received.Stream || received.MaxTokens != 2000 {
		t.Fatalf("unexpected payload: %+v", received)
	}
	if len(received.Messages) != 1 || received.Messages[0].Content != "Jelaskan gambar ini" {
		t.Fatalf("unexpected messages: %+v", received.Messages)
	}
	if len(received.Messages[0].Images) != 1 || received.Messages[0].Images[0].DataURL != "data:image/jpeg;base64,YWJj" {
		t.Fatalf("image part missing: %+v", received.Messages[0])
	}
	if acceptHeader != "application/json" || clientHeader != "cli" || sessionHeader != "vision-look" {
		t.Fatalf("unexpected headers accept=%q client=%q session=%q", acceptHeader, clientHeader, sessionHeader)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type dataThenErrorReader struct {
	data   []byte
	offset int
	err    error
}

func (r *dataThenErrorReader) Read(buffer []byte) (int, error) {
	if r.offset < len(r.data) {
		count := copy(buffer, r.data[r.offset:])
		r.offset += count
		return count, nil
	}
	return 0, r.err
}

func (r *dataThenErrorReader) Close() error {
	return nil
}

type contextWaitBody struct {
	ctx context.Context
}

func (b *contextWaitBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *contextWaitBody) Close() error {
	return nil
}

func sseResponse(request *http.Request, chunks ...string) *http.Response {
	body := strings.Join(chunks, "")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    request,
	}
}

func TestStreamChatRetriesConnectionResetBeforeContent(t *testing.T) {
	var mutex sync.Mutex
	attempts := 0
	client := NewClient()
	client.retryBaseDelay = time.Millisecond
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		mutex.Lock()
		attempts++
		attempt := attempts
		mutex.Unlock()
		if attempt == 1 {
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
		}
		return sseResponse(
			request,
			"data: {\"choices\":[{\"delta\":{\"content\":\"Halo\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n",
			"data: [DONE]\n\n",
		), nil
	})

	var deltas []string
	result, err := client.StreamChat(context.Background(), Config{
		BaseURL: "http://example.test/v1",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, func(delta string) {
		deltas = append(deltas, delta)
	})
	if err != nil {
		t.Fatalf("stream chat should recover from connection reset: %v", err)
	}
	mutex.Lock()
	gotAttempts := attempts
	mutex.Unlock()
	if gotAttempts != 2 {
		t.Fatalf("attempts = %d, want 2", gotAttempts)
	}
	if result.Content != "Halo" {
		t.Fatalf("content = %q, want Halo", result.Content)
	}
	if strings.Join(deltas, "|") != "Halo" {
		t.Fatalf("deltas = %v, want single Halo delta", deltas)
	}
}

func TestStreamChatDoesNotRetryAfterContentDelta(t *testing.T) {
	attempts := 0
	client := NewClient()
	client.retryBaseDelay = time.Millisecond
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: &dataThenErrorReader{
				data: []byte("data: {\"choices\":[{\"delta\":{\"content\":\"Sebagian\"}}]}\n\n"),
				err:  &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
			},
			Request: request,
		}, nil
	})

	var deltas []string
	_, err := client.StreamChat(context.Background(), Config{
		BaseURL: "http://example.test/v1",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, func(delta string) {
		deltas = append(deltas, delta)
	})
	if err == nil {
		t.Fatal("expected stream error after reset")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (no retry after content delta)", attempts)
	}
	if len(deltas) != 1 || deltas[0] != "Sebagian" {
		t.Fatalf("deltas = %v, want single partial delta", deltas)
	}
	if !strings.Contains(err.Error(), "connection reset by peer") {
		t.Fatalf("error should preserve transient cause for logging: %v", err)
	}
}

func TestStreamChatRetriesUnexpectedEOFWithoutTerminator(t *testing.T) {
	var mutex sync.Mutex
	attempts := 0
	client := NewClient()
	client.retryBaseDelay = time.Millisecond
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		mutex.Lock()
		attempts++
		attempt := attempts
		mutex.Unlock()
		if attempt == 1 {
			return sseResponse(
				request,
				"data: {\"choices\":[{\"delta\":{}}]}\n\n",
			), nil
		}
		return sseResponse(
			request,
			"data: {\"choices\":[{\"delta\":{\"content\":\"Pulih\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n",
			"data: [DONE]\n\n",
		), nil
	})

	result, err := client.StreamChat(context.Background(), Config{
		BaseURL: "http://example.test/v1",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil)
	if err != nil {
		t.Fatalf("stream chat should retry incomplete EOF: %v", err)
	}
	mutex.Lock()
	gotAttempts := attempts
	mutex.Unlock()
	if gotAttempts != 2 {
		t.Fatalf("attempts = %d, want 2", gotAttempts)
	}
	if result.Content != "Pulih" {
		t.Fatalf("content = %q, want Pulih", result.Content)
	}
}

func TestStreamChatIdleTimeoutRetriesWithoutWaitingForever(t *testing.T) {
	var mutex sync.Mutex
	attempts := 0
	client := NewClient()
	client.streamIdleTimeout = 25 * time.Millisecond
	client.retryBaseDelay = time.Millisecond
	client.maxRetries = 1
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		mutex.Lock()
		attempts++
		attempt := attempts
		mutex.Unlock()
		if attempt == 1 {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &contextWaitBody{ctx: request.Context()},
				Request:    request,
			}, nil
		}
		return sseResponse(
			request,
			"data: {\"choices\":[{\"delta\":{\"content\":\"Cepat\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n",
			"data: [DONE]\n\n",
		), nil
	})

	started := time.Now()
	result, err := client.StreamChat(context.Background(), Config{
		BaseURL: "http://example.test/v1",
		Model:   "model-uji",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil)
	if err != nil {
		t.Fatalf("stream chat should recover after idle timeout: %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("idle timeout took too long: %s", time.Since(started))
	}
	if result.Content != "Cepat" {
		t.Fatalf("content = %q, want Cepat", result.Content)
	}
	mutex.Lock()
	gotAttempts := attempts
	mutex.Unlock()
	if gotAttempts != 2 {
		t.Fatalf("attempts = %d, want 2", gotAttempts)
	}
}

func TestStreamChatForwardsReasoningEffort(t *testing.T) {
	var received request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &received); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	if _, err := NewClient().StreamChat(context.Background(), Config{
		BaseURL:         server.URL + "/v1",
		Model:           "model-uji",
		ReasoningEffort: "none",
	}, []Message{{Role: "user", Content: "halo"}}, nil, nil); err != nil {
		t.Fatalf("stream chat: %v", err)
	}
	if received.ReasoningEffort != "none" {
		t.Fatalf("reasoning_effort = %q, want none", received.ReasoningEffort)
	}
}
