package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultRPCInitTimeout = 20 * time.Second
	defaultRPCCallTimeout = 60 * time.Second
	defaultListTimeout    = 20 * time.Second
	maxLineBytes          = 4 << 20
	maxResultRunes        = 10000
	maxDescriptionRunes   = 240
	clientName            = "kiara-agent"
	clientVersion         = "0.1.0"
	protocolVersion       = "2024-11-05"
)

type Config struct {
	Servers map[string]ServerConfig `json:"servers"`
}

type ServerConfig struct {
	Enabled          *bool             `json:"enabled,omitempty"`
	Command          []string          `json:"command"`
	Environment      map[string]string `json:"environment,omitempty"`
	WorkingDirectory string            `json:"working_directory,omitempty"`
}

type ToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type CallResult struct {
	Content []ContentPart `json:"content"`
	IsError bool          `json:"isError"`
}

type ContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcResult struct {
	result json.RawMessage
	err    error
}

type Manager struct {
	servers map[string]*Server
	logger  *log.Logger
	ctx     context.Context
	cancel  context.CancelFunc
}

type Server struct {
	name    string
	config  ServerConfig
	manager *Manager
	ctx     context.Context

	startMu sync.Mutex
	writeMu sync.Mutex

	mu          sync.Mutex
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	pending     map[int64]chan rpcResult
	nextID      int64
	initialized bool
	tools       []ToolInfo
	lastError   string
}

func ConfigPath() string {
	if configured := strings.TrimSpace(os.Getenv("KIARA_MCP_CONFIG")); configured != "" {
		expanded, err := expandHome(configured)
		if err == nil {
			return expanded
		}
		return configured
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".kiara-mcp.json"
	}
	return filepath.Join(home, ".config", "kiara-agent", "mcp.json")
}

func expandHome(path string) (string, error) {
	if path == "~" {
		return os.UserHomeDir()
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}

func Load(path string, logger *log.Logger) (*Manager, error) {
	if logger == nil {
		logger = log.Default()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("baca config MCP %s: %w", path, err)
	}
	var config Config
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("parse config MCP %s: %w", path, err)
	}
	if len(config.Servers) == 0 {
		return nil, nil
	}
	manager := &Manager{
		servers: make(map[string]*Server),
		logger:  logger,
	}
	for name, serverConfig := range config.Servers {
		trimmedName := strings.TrimSpace(name)
		if trimmedName == "" || !enabled(serverConfig) {
			continue
		}
		if len(serverConfig.Command) == 0 || strings.TrimSpace(serverConfig.Command[0]) == "" {
			logger.Printf("server MCP %q dilewati: command kosong", trimmedName)
			continue
		}
		manager.servers[trimmedName] = &Server{
			name:    trimmedName,
			config:  serverConfig,
			manager: manager,
			pending: make(map[int64]chan rpcResult),
		}
	}
	if len(manager.servers) == 0 {
		return nil, nil
	}
	return manager, nil
}

func enabled(config ServerConfig) bool {
	return config.Enabled == nil || *config.Enabled
}

func (m *Manager) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	for _, server := range m.servers {
		server.ctx = m.ctx
		go func(item *Server) {
			initCtx, cancel := context.WithTimeout(m.ctx, defaultRPCInitTimeout)
			defer cancel()
			if err := item.ensureStarted(initCtx); err != nil && m.ctx.Err() == nil {
				m.logger.Printf("server MCP %s gagal disiapkan: %v", item.name, err)
			}
		}(server)
	}
}

func (m *Manager) Close() {
	if m.cancel != nil {
		m.cancel()
	}
	for _, server := range m.servers {
		server.close()
	}
}

func (m *Manager) serverNames() []string {
	names := make([]string, 0, len(m.servers))
	for name := range m.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (m *Manager) ListTools(ctx context.Context, serverFilter, query string) (string, error) {
	serverFilter = strings.TrimSpace(serverFilter)
	query = strings.TrimSpace(query)
	var selected []string
	if serverFilter != "" {
		if _, ok := m.servers[serverFilter]; !ok {
			return "", fmt.Errorf("server MCP %q tidak ditemukan atau nonaktif", serverFilter)
		}
		selected = []string{serverFilter}
	} else {
		selected = m.serverNames()
	}

	var builder strings.Builder
	for _, name := range selected {
		server := m.servers[name]
		callCtx, cancel := context.WithTimeout(ctx, defaultListTimeout)
		tools, err := server.listTools(callCtx)
		cancel()
		if err != nil {
			fmt.Fprintf(&builder, "%s: tidak tersedia (%v)\n", name, err)
			continue
		}
		filtered := filterTools(tools, query)
		compact := serverFilter == "" && query == ""
		if compact {
			names := make([]string, 0, len(filtered))
			for _, tool := range filtered {
				names = append(names, tool.Name)
			}
			fmt.Fprintf(&builder, "%s (%d tools): %s\n", name, len(tools), strings.Join(names, ", "))
			continue
		}
		fmt.Fprintf(&builder, "## %s (%d tools)\n", name, len(tools))
		if len(filtered) == 0 {
			builder.WriteString("(tidak ada tool yang cocok)\n")
			continue
		}
		for _, tool := range filtered {
			builder.WriteString(formatToolLine(tool))
			builder.WriteString("\n")
		}
	}
	return limitRunes(strings.TrimSpace(builder.String()), maxResultRunes), nil
}

func (m *Manager) CallTool(ctx context.Context, serverName, toolName, rawArguments string) (string, error) {
	serverName = strings.TrimSpace(serverName)
	toolName = strings.TrimSpace(toolName)
	if serverName == "" {
		return "", errors.New("server wajib diisi")
	}
	if toolName == "" {
		return "", errors.New("tool wajib diisi")
	}
	server, ok := m.servers[serverName]
	if !ok {
		return "", fmt.Errorf("server MCP %q tidak ditemukan atau nonaktif", serverName)
	}
	arguments, err := decodeToolArguments(rawArguments)
	if err != nil {
		return "", err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultRPCCallTimeout)
	defer cancel()
	result, err := server.callTool(callCtx, toolName, arguments)
	if err != nil {
		return "", err
	}
	return formatCallResult(result), nil
}

func decodeToolArguments(raw string) (map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		return nil, fmt.Errorf("arguments harus berupa JSON valid: %w", err)
	}
	if text, ok := value.(string); ok {
		trimmedText := strings.TrimSpace(text)
		if trimmedText == "" {
			return map[string]any{}, nil
		}
		if err := json.Unmarshal([]byte(trimmedText), &value); err != nil {
			return nil, fmt.Errorf("arguments string harus berisi JSON objek: %w", err)
		}
	}
	if value == nil {
		return map[string]any{}, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("arguments harus berupa objek JSON")
	}
	return object, nil
}

func filterTools(tools []ToolInfo, query string) []ToolInfo {
	if query == "" {
		return tools
	}
	lowerQuery := strings.ToLower(query)
	filtered := make([]ToolInfo, 0, len(tools))
	for _, tool := range tools {
		haystack := strings.ToLower(tool.Name + " " + tool.Description)
		if strings.Contains(haystack, lowerQuery) {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

func formatToolLine(tool ToolInfo) string {
	line := "- " + tool.Name
	if schema := summarizeSchema(tool.InputSchema); schema != "" {
		line += "(" + schema + ")"
	}
	if description := oneLine(tool.Description); description != "" {
		line += ": " + limitRunes(description, maxDescriptionRunes)
	}
	return line
}

func summarizeSchema(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var schema struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil || len(schema.Properties) == 0 {
		return ""
	}
	required := make(map[string]bool, len(schema.Required))
	for _, name := range schema.Required {
		required[name] = true
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for index, name := range names {
		if index >= 12 {
			parts = append(parts, fmt.Sprintf("+%d lainnya", len(names)-index))
			break
		}
		kind := "any"
		if value, ok := schema.Properties[name]["type"].(string); ok && value != "" {
			kind = value
		}
		suffix := ""
		if required[name] {
			suffix = "*"
		}
		parts = append(parts, name+suffix+":"+kind)
	}
	return strings.Join(parts, ", ")
}

func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func formatCallResult(result CallResult) string {
	var builder strings.Builder
	for _, part := range result.Content {
		switch part.Type {
		case "text", "":
			if part.Text != "" {
				if builder.Len() > 0 {
					builder.WriteString("\n")
				}
				builder.WriteString(part.Text)
			}
		default:
			if builder.Len() > 0 {
				builder.WriteString("\n")
			}
			fmt.Fprintf(&builder, "[%s content]", part.Type)
		}
	}
	output := strings.TrimSpace(builder.String())
	if output == "" {
		output = "(tidak ada output)"
	}
	if result.IsError {
		output = "tool error: " + output
	}
	return limitRunes(output, maxResultRunes)
}

func limitRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	marker := "\n… (output dipotong)"
	keep := limit - len([]rune(marker))
	if keep < 0 {
		keep = 0
	}
	return string(runes[:keep]) + marker
}

func (s *Server) ensureStarted(ctx context.Context) error {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	if s.initialized && s.cmd != nil {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	s.stopProcess()
	if err := s.spawn(); err != nil {
		s.setLastError(err)
		return err
	}
	if err := s.initialize(ctx); err != nil {
		s.stopProcess()
		s.setLastError(err)
		return err
	}
	s.mu.Lock()
	s.initialized = true
	s.lastError = ""
	s.mu.Unlock()
	return nil
}

func (s *Server) spawn() error {
	command := exec.CommandContext(s.ctx, s.config.Command[0], s.config.Command[1:]...)
	command.Env = append(os.Environ(), envPairs(s.config.Environment)...)
	command.Dir = s.config.WorkingDirectory
	if command.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			command.Dir = home
		}
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}

	stdin, err := command.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin MCP %s: %w", s.name, err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout MCP %s: %w", s.name, err)
	}
	stderr := &limitedBuffer{}
	command.Stderr = stderr

	if err := command.Start(); err != nil {
		return fmt.Errorf("jalankan server MCP %s: %w", s.name, err)
	}

	s.mu.Lock()
	s.cmd = command
	s.stdin = stdin
	s.pending = make(map[int64]chan rpcResult)
	s.nextID = 0
	s.initialized = false
	s.tools = nil
	s.mu.Unlock()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		s.readLoop(stdout)
	}()
	go s.waitLoop(command, stderr, readDone)
	return nil
}

type limitedBuffer struct {
	buffer bytes.Buffer
	total  int64
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.total += int64(len(data))
	if b.buffer.Len() >= 4096 {
		return len(data), nil
	}
	remaining := 4096 - b.buffer.Len()
	if len(data) > remaining {
		data = data[:remaining]
	}
	b.buffer.Write(data)
	return len(data), nil
}

func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buffer.String())
}

func envPairs(values map[string]string) []string {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+values[key])
	}
	return pairs
}

func (s *Server) initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    clientName,
			"version": clientVersion,
		},
	}
	if _, err := s.request(ctx, "initialize", params, defaultRPCInitTimeout); err != nil {
		return fmt.Errorf("initialize MCP %s: %w", s.name, err)
	}
	if err := s.notify("notifications/initialized", map[string]any{}); err != nil {
		return fmt.Errorf("notifikasi initialized MCP %s: %w", s.name, err)
	}
	return nil
}

func (s *Server) listTools(ctx context.Context) ([]ToolInfo, error) {
	if err := s.ensureStarted(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	cached := append([]ToolInfo(nil), s.tools...)
	s.mu.Unlock()
	if len(cached) > 0 {
		return cached, nil
	}

	result, err := s.request(ctx, "tools/list", map[string]any{}, defaultListTimeout)
	if err != nil {
		return nil, fmt.Errorf("tools/list MCP %s: %w", s.name, err)
	}
	var payload struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("decode tools/list MCP %s: %w", s.name, err)
	}
	s.mu.Lock()
	s.tools = payload.Tools
	s.mu.Unlock()
	return payload.Tools, nil
}

func (s *Server) callTool(ctx context.Context, name string, arguments map[string]any) (CallResult, error) {
	if err := s.ensureStarted(ctx); err != nil {
		return CallResult{}, err
	}
	result, err := s.request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	}, defaultRPCCallTimeout)
	if err != nil {
		return CallResult{}, fmt.Errorf("panggil tool MCP %s/%s: %w", s.name, name, err)
	}
	var payload CallResult
	if err := json.Unmarshal(result, &payload); err != nil {
		return CallResult{}, fmt.Errorf("decode tools/call MCP %s: %w", s.name, err)
	}
	return payload, nil
}

func (s *Server) request(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	s.mu.Lock()
	if s.cmd == nil || s.stdin == nil {
		s.mu.Unlock()
		return nil, errors.New("proses MCP tidak berjalan")
	}
	s.nextID++
	id := s.nextID
	responseChannel := make(chan rpcResult, 1)
	s.pending[id] = responseChannel
	s.mu.Unlock()

	message := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	if err := s.writeMessage(message); err != nil {
		s.removePending(id)
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case response := <-responseChannel:
		if response.err != nil {
			return nil, response.err
		}
		return response.result, nil
	case <-timer.C:
		s.removePending(id)
		return nil, fmt.Errorf("request MCP %s timeout setelah %s", method, timeout)
	case <-ctx.Done():
		s.removePending(id)
		return nil, ctx.Err()
	}
}

func (s *Server) notify(method string, params any) error {
	return s.writeMessage(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (s *Server) writeMessage(message any) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode pesan MCP %s: %w", s.name, err)
	}
	raw = append(raw, '\n')

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	stdin := s.stdin
	s.mu.Unlock()
	if stdin == nil {
		return errors.New("stdin MCP tidak tersedia")
	}
	if _, err := stdin.Write(raw); err != nil {
		return fmt.Errorf("tulis pesan MCP %s: %w", s.name, err)
	}
	return nil
}

func (s *Server) readLoop(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var response rpcResponse
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			continue
		}
		if response.Method != "" {
			hasID := len(response.ID) > 0 && string(response.ID) != "null"
			if hasID {
				reply := map[string]any{
					"jsonrpc": "2.0",
					"id":      response.ID,
					"error":   map[string]any{"code": -32601, "message": "method tidak didukung client"},
				}
				_ = s.writeMessage(reply)
			}
			continue
		}
		var id int64
		if len(response.ID) == 0 || json.Unmarshal(response.ID, &id) != nil || id == 0 {
			continue
		}
		s.mu.Lock()
		channel := s.pending[id]
		delete(s.pending, id)
		s.mu.Unlock()
		if channel == nil {
			continue
		}
		if response.Error != nil {
			message := strings.TrimSpace(response.Error.Message)
			if message == "" {
				message = fmt.Sprintf("kode %d", response.Error.Code)
			}
			channel <- rpcResult{err: errors.New(message)}
			continue
		}
		channel <- rpcResult{result: response.Result}
	}
	s.failPending(errors.New("koneksi server MCP ditutup"))
}

func (s *Server) waitLoop(command *exec.Cmd, stderr *limitedBuffer, readDone <-chan struct{}) {
	<-readDone
	err := command.Wait()
	s.mu.Lock()
	if s.cmd != command {
		s.mu.Unlock()
		return
	}
	s.cmd = nil
	s.stdin = nil
	s.initialized = false
	s.tools = nil
	s.lastError = ""
	if err != nil {
		message := stderr.String()
		if message == "" {
			message = err.Error()
		}
		s.lastError = message
	}
	s.mu.Unlock()
	s.failPending(errors.New("proses server MCP berhenti"))
}

func (s *Server) failPending(err error) {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[int64]chan rpcResult)
	s.mu.Unlock()
	for _, channel := range pending {
		select {
		case channel <- rpcResult{err: err}:
		default:
		}
	}
}

func (s *Server) removePending(id int64) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

func (s *Server) setLastError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.lastError = err.Error()
	s.mu.Unlock()
}

func (s *Server) stopProcess() {
	s.mu.Lock()
	command := s.cmd
	stdin := s.stdin
	s.cmd = nil
	s.stdin = nil
	s.initialized = false
	s.tools = nil
	s.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	if command != nil && command.Process != nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	}
}

func (s *Server) close() {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.stopProcess()
	s.failPending(errors.New("server MCP ditutup"))
}
