package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	userAgent                = "kiara-agent/0.1"
	maxErrorBodyBytes        = 8 << 10
	streamReadBuffer         = 64 << 10
	defaultHTTPTimeout       = 2 * time.Minute
	defaultStreamIdleTimeout = 90 * time.Second
	defaultMaxRetries        = 2
	defaultRetryBaseDelay    = time.Second
	defaultSessionID         = "ses_kiara_default"
	openCodeClient           = "cli"
	defaultTemperature       = 0.8
)

var errStreamIdleTimeout = errors.New("llm stream idle timeout")

func resolveTemperature(value float64) *float64 {
	temperature := value
	if temperature <= 0 || temperature > 2 {
		temperature = defaultTemperature
	}
	return &temperature
}

type Client struct {
	http              *http.Client
	streamIdleTimeout time.Duration
	maxRetries        int
	retryBaseDelay    time.Duration
}

func NewClient() *Client {
	return &Client{
		http: &http.Client{
			Timeout: defaultHTTPTimeout,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          8,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		},
		streamIdleTimeout: defaultStreamIdleTimeout,
		maxRetries:        defaultMaxRetries,
		retryBaseDelay:    defaultRetryBaseDelay,
	}
}

func (c *Client) retryDelay(retryIndex int) time.Duration {
	if c.retryBaseDelay <= 0 {
		return 0
	}
	if retryIndex < 0 {
		retryIndex = 0
	}
	return c.retryBaseDelay * time.Duration(1<<retryIndex)
}

func waitRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) newAttemptContext(ctx context.Context) (context.Context, context.CancelCauseFunc, *time.Timer) {
	attemptCtx, cancel := context.WithCancelCause(ctx)
	if c.streamIdleTimeout <= 0 {
		return attemptCtx, cancel, nil
	}
	idleTimer := time.AfterFunc(c.streamIdleTimeout, func() {
		cancel(errStreamIdleTimeout)
	})
	return attemptCtx, cancel, idleTimer
}

func resetIdleTimer(timer *time.Timer, timeout time.Duration) {
	if timer != nil && timeout > 0 {
		timer.Reset(timeout)
	}
}

func (c *Client) mapAttemptError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(context.Cause(ctx), errStreamIdleTimeout) {
		return fmt.Errorf("%w after %s", errStreamIdleTimeout, c.streamIdleTimeout)
	}
	return err
}

type activityReader struct {
	reader     io.Reader
	onActivity func()
}

func (r *activityReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	if count > 0 && r.onActivity != nil {
		r.onActivity()
	}
	return count, err
}

func (c *Client) newChatRequest(ctx context.Context, endpoint string, payload []byte, cfg Config, accept string) (*http.Request, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build llm request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", accept)
	httpRequest.Header.Set("User-Agent", userAgent)
	httpRequest.Header.Set("x-opencode-session", requestSessionID(cfg.SessionID))
	httpRequest.Header.Set("x-opencode-client", openCodeClient)
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+key)
	}
	return httpRequest, nil
}

// IsTransientError reports whether err is a temporary network/timeout/stream
// failure that may be retried before any user-visible content was emitted.
func IsTransientError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, errStreamIdleTimeout) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "llm request failed with status") {
		return false
	}
	for _, marker := range []string{
		"connection reset by peer",
		"broken pipe",
		"unexpected eof",
		"connection aborted",
		"timeout",
		"timed out",
		"i/o timeout",
		"connection refused",
		"server closed idle connection",
		"unexpected end of json input",
		"idle timeout",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (c *Client) StreamChat(ctx context.Context, cfg Config, messages []Message, tools []Tool, onDelta func(string)) (Result, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return Result{}, errors.New("llm_base_url is not configured")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return Result{}, errors.New("llm_model is not configured")
	}

	endpoint, err := chatEndpoint(cfg.BaseURL)
	if err != nil {
		return Result{}, err
	}

	payload := request{
		Model:           cfg.Model,
		Messages:        messages,
		Stream:          true,
		Tools:           tools,
		Temperature:     resolveTemperature(cfg.Temperature),
		ReasoningEffort: strings.TrimSpace(cfg.ReasoningEffort),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Result{}, fmt.Errorf("encode llm request: %w", err)
	}

	maxRetries := c.maxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			if err := waitRetry(ctx, c.retryDelay(attempt-1)); err != nil {
				return Result{}, err
			}
		}
		result, deltaSent, err := c.streamChatAttempt(ctx, endpoint, body, cfg, onDelta)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if deltaSent || ctx.Err() != nil || !IsTransientError(err) {
			return Result{}, err
		}
	}
	return Result{}, lastErr
}

func (c *Client) streamChatAttempt(ctx context.Context, endpoint string, body []byte, cfg Config, onDelta func(string)) (Result, bool, error) {
	attemptCtx, cancel, idleTimer := c.newAttemptContext(ctx)
	defer cancel(nil)
	if idleTimer != nil {
		defer idleTimer.Stop()
	}

	httpRequest, err := c.newChatRequest(attemptCtx, endpoint, body, cfg, "text/event-stream")
	if err != nil {
		return Result{}, false, err
	}
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return Result{}, false, fmt.Errorf("call llm: %w", c.mapAttemptError(attemptCtx, err))
	}
	defer response.Body.Close()
	resetIdleTimer(idleTimer, c.streamIdleTimeout)

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Result{}, false, apiStatusError(response)
	}

	contentType := strings.ToLower(response.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "text/event-stream") {
		result, err := decodeCompletion(response.Body)
		if err != nil {
			return Result{}, false, c.mapAttemptError(attemptCtx, err)
		}
		return result, false, nil
	}

	deltaSent := false
	wrappedDelta := onDelta
	if onDelta != nil {
		wrappedDelta = func(delta string) {
			if delta != "" {
				deltaSent = true
			}
			onDelta(delta)
		}
	}
	var streamBody io.Reader = response.Body
	if idleTimer != nil {
		streamBody = &activityReader{
			reader: response.Body,
			onActivity: func() {
				resetIdleTimer(idleTimer, c.streamIdleTimeout)
			},
		}
	}
	result, err := readEventStream(attemptCtx, streamBody, wrappedDelta)
	if err != nil {
		return result, deltaSent, c.mapAttemptError(attemptCtx, err)
	}
	return result, deltaSent, nil
}

func (c *Client) Complete(ctx context.Context, cfg Config, messages []Message, maxTokens int) (Result, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return Result{}, errors.New("llm_base_url is not configured")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return Result{}, errors.New("llm_model is not configured")
	}
	endpoint, err := chatEndpoint(cfg.BaseURL)
	if err != nil {
		return Result{}, err
	}
	if maxTokens <= 0 {
		maxTokens = 1024
	}

	payload := request{
		Model:           cfg.Model,
		Messages:        messages,
		Stream:          false,
		Temperature:     resolveTemperature(cfg.Temperature),
		MaxTokens:       maxTokens,
		ReasoningEffort: strings.TrimSpace(cfg.ReasoningEffort),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Result{}, fmt.Errorf("encode llm request: %w", err)
	}

	maxRetries := c.maxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			if err := waitRetry(ctx, c.retryDelay(attempt-1)); err != nil {
				return Result{}, err
			}
		}
		result, err := c.completeAttempt(ctx, endpoint, body, cfg)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if ctx.Err() != nil || !IsTransientError(err) {
			return Result{}, err
		}
	}
	return Result{}, lastErr
}

func (c *Client) completeAttempt(ctx context.Context, endpoint string, body []byte, cfg Config) (Result, error) {
	attemptCtx, cancel, idleTimer := c.newAttemptContext(ctx)
	defer cancel(nil)
	if idleTimer != nil {
		defer idleTimer.Stop()
	}

	httpRequest, err := c.newChatRequest(attemptCtx, endpoint, body, cfg, "application/json")
	if err != nil {
		return Result{}, err
	}
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return Result{}, fmt.Errorf("call llm: %w", c.mapAttemptError(attemptCtx, err))
	}
	defer response.Body.Close()
	resetIdleTimer(idleTimer, c.streamIdleTimeout)

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Result{}, apiStatusError(response)
	}
	result, err := decodeCompletion(response.Body)
	if err != nil {
		return Result{}, c.mapAttemptError(attemptCtx, err)
	}
	return result, nil
}

func requestSessionID(sessionID string) string {
	trimmed := strings.TrimSpace(sessionID)
	if trimmed == "" {
		return defaultSessionID
	}
	return trimmed
}

func chatEndpoint(baseURL string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid llm_base_url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("invalid llm_base_url: unsupported scheme %q", parsed.Scheme)
	}
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed, nil
	}
	return trimmed + "/chat/completions", nil
}

func readEventStream(ctx context.Context, body io.Reader, onDelta func(string)) (Result, error) {
	reader := bufio.NewReaderSize(body, streamReadBuffer)
	result := Result{}
	var content strings.Builder
	calls := make(map[int]*ToolCall)
	sawDone := false

	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		line, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			if result.FinishReason != "" {
				break
			}
			return result, fmt.Errorf("read llm stream: %w", readErr)
		}

		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if data == "[DONE]" {
				sawDone = true
				break
			}
			if data != "" {
				var chunk chunkResponse
				if err := json.Unmarshal([]byte(data), &chunk); err != nil {
					if errors.Is(readErr, io.EOF) {
						return result, fmt.Errorf("read llm stream: %w", io.ErrUnexpectedEOF)
					}
					return result, fmt.Errorf("decode llm stream chunk: %w", err)
				}
				if chunk.Error != nil {
					return result, fmt.Errorf("llm stream error: %s", errorMessage(chunk.Error))
				}
				if len(chunk.Choices) > 0 {
					choice := chunk.Choices[0]
					if choice.Delta.Content != "" {
						content.WriteString(choice.Delta.Content)
						if onDelta != nil {
							onDelta(choice.Delta.Content)
						}
					}
					for _, delta := range choice.Delta.ToolCalls {
						accumulateToolCall(calls, delta)
					}
					if choice.FinishReason != "" {
						result.FinishReason = choice.FinishReason
					}
				}
			}
		}

		if errors.Is(readErr, io.EOF) {
			if !sawDone && result.FinishReason == "" {
				return result, fmt.Errorf("read llm stream: %w (stream selesai tanpa [DONE] atau finish_reason)", io.ErrUnexpectedEOF)
			}
			break
		}
	}

	if !sawDone && result.FinishReason == "" {
		return result, fmt.Errorf("read llm stream: %w (stream selesai tanpa [DONE] atau finish_reason)", io.ErrUnexpectedEOF)
	}

	result.Content = content.String()
	result.ToolCalls = flattenToolCalls(calls)
	return result, nil
}

func decodeCompletion(body io.Reader) (Result, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return Result{}, fmt.Errorf("read llm response: %w", err)
	}

	var completion completionResponse
	if err := json.Unmarshal(raw, &completion); err != nil {
		return Result{}, fmt.Errorf("decode llm response: %w", err)
	}
	if completion.Error != nil {
		return Result{}, fmt.Errorf("llm error: %s", errorMessage(completion.Error))
	}
	if len(completion.Choices) == 0 {
		return Result{}, errors.New("llm returned an empty response")
	}

	choice := completion.Choices[0]
	for index := range choice.Message.ToolCalls {
		if choice.Message.ToolCalls[index].Type == "" {
			choice.Message.ToolCalls[index].Type = "function"
		}
	}
	return Result{
		Content:      choice.Message.Content,
		ToolCalls:    choice.Message.ToolCalls,
		FinishReason: choice.FinishReason,
	}, nil
}

func accumulateToolCall(calls map[int]*ToolCall, delta toolCallDelta) {
	call, ok := calls[delta.Index]
	if !ok {
		call = &ToolCall{Type: "function"}
		calls[delta.Index] = call
	}
	if delta.ID != "" {
		call.ID = delta.ID
	}
	if delta.Type != "" {
		call.Type = delta.Type
	}
	if delta.Function.Name != "" {
		call.Function.Name += delta.Function.Name
	}
	call.Function.Arguments += delta.Function.Arguments
}

func flattenToolCalls(calls map[int]*ToolCall) []ToolCall {
	if len(calls) == 0 {
		return nil
	}
	highest := -1
	for index := range calls {
		if index > highest {
			highest = index
		}
	}
	ordered := make([]ToolCall, 0, len(calls))
	for index := 0; index <= highest; index++ {
		call, ok := calls[index]
		if !ok {
			continue
		}
		if call.ID == "" {
			call.ID = fmt.Sprintf("call_%d", index)
		}
		if call.Function.Arguments == "" {
			call.Function.Arguments = "{}"
		}
		ordered = append(ordered, *call)
	}
	return ordered
}

func apiStatusError(response *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	message := strings.TrimSpace(string(raw))
	var payload struct {
		Error *apiError `json:"error"`
	}
	if err := json.Unmarshal(raw, &payload); err == nil && payload.Error != nil {
		message = errorMessage(payload.Error)
	}
	if message == "" {
		message = http.StatusText(response.StatusCode)
	}
	return fmt.Errorf("llm request failed with status %d: %s", response.StatusCode, message)
}

func errorMessage(err *apiError) string {
	if err == nil {
		return "unknown error"
	}
	message := strings.TrimSpace(err.Message)
	if message == "" {
		message = "unknown error"
	}
	if err.Type != "" {
		return err.Type + ": " + message
	}
	return message
}
