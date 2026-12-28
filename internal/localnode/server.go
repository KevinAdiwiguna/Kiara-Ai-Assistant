package localnode

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const (
	DefaultTools           = "fs_manage,shell_exec,linux_exec,desktop_ctl,desktop_control,caelestia_ctl,caelestia_control,set_wallpaper,image_edit,vision_look,mcp_list_tools,mcp_call_tool"
	maxRequestBodyBytes    = 8 << 20
	maxErrorBodyRunes      = 4000
	defaultLocalNodeSource = "local-node"
)

type Config struct {
	Token        string
	AllowedTools map[string]bool
	Registry     *tools.Registry
	Logger       *log.Logger
	Home         string
}

type Server struct {
	token        string
	allowedTools map[string]bool
	registry     *tools.Registry
	logger       *log.Logger
	home         string
}

type ExecuteRequest struct {
	Tool       string `json:"tool"`
	Arguments  string `json:"arguments"`
	Cwd        string `json:"cwd"`
	Source     string `json:"source"`
	SessionID  string `json:"session_id"`
	UserID     string `json:"user_id"`
	UserName   string `json:"user_name"`
	IsOwner    bool   `json:"is_owner"`
	Background bool   `json:"background"`
}

type ExecuteResponse struct {
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type HealthResponse struct {
	OK    bool     `json:"ok"`
	Tools []string `json:"tools"`
	Home  string   `json:"home,omitempty"`
}

type VisionSourceResponse struct {
	OK     bool               `json:"ok"`
	Source tools.VisionSource `json:"source,omitempty"`
	Error  string             `json:"error,omitempty"`
}

func ParseTools(raw string) map[string]bool {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "none" || cleaned == "off" || cleaned == "-" || cleaned == "false" {
		return map[string]bool{}
	}
	if cleaned == "" {
		cleaned = DefaultTools
	}
	result := make(map[string]bool)
	for _, item := range strings.FieldsFunc(cleaned, func(char rune) bool {
		return char == ',' || char == ' ' || char == '\t' || char == ';' || char == '\n'
	}) {
		name := strings.TrimSpace(item)
		if name != "" {
			result[name] = true
		}
	}
	return result
}

func New(config Config) (*Server, error) {
	token := strings.TrimSpace(config.Token)
	if token == "" {
		return nil, errors.New("KIARA_NODE_TOKEN wajib diisi")
	}
	registry := config.Registry
	if registry == nil {
		registry = tools.NewRegistry(nil)
	}
	logger := config.Logger
	if logger == nil {
		logger = log.Default()
	}
	allowed := config.AllowedTools
	if allowed == nil {
		allowed = ParseTools(DefaultTools)
	}
	home := strings.TrimSpace(config.Home)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return &Server{
		token:        token,
		allowedTools: allowed,
		registry:     registry,
		logger:       logger,
		home:         home,
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /execute", s.handleExecute)
	mux.HandleFunc("POST /vision/source", s.handleVisionSource)
	return mux
}

func (s *Server) authorized(request *http.Request) bool {
	header := request.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	provided := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func writeJSON(writer http.ResponseWriter, status int, payload any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(payload)
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if limit <= 0 || len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func (s *Server) resolveCwd(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return s.home
	}
	if info, err := os.Stat(raw); err == nil && info.IsDir() {
		return raw
	}
	// Session dari daemon di VPS bisa membawa cwd home user VPS (/home/kiara
	// atau /root). Petakan ke home lokal agar path relatif tetap masuk akal.
	for _, prefix := range []string{"/home/kiara", "/root"} {
		if raw == prefix {
			return s.home
		}
		if strings.HasPrefix(raw, prefix+"/") {
			candidate := filepath.Join(s.home, strings.TrimPrefix(raw, prefix+"/"))
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				return candidate
			}
		}
	}
	return s.home
}

func (s *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	if !s.authorized(request) {
		writeJSON(writer, http.StatusUnauthorized, map[string]any{"ok": false, "error": "token tidak valid"})
		return
	}
	names := make([]string, 0, len(s.allowedTools))
	for name := range s.allowedTools {
		names = append(names, name)
	}
	sort.Strings(names)
	writeJSON(writer, http.StatusOK, HealthResponse{OK: true, Tools: names, Home: s.home})
}

func (s *Server) handleExecute(writer http.ResponseWriter, request *http.Request) {
	if !s.authorized(request) {
		writeJSON(writer, http.StatusUnauthorized, ExecuteResponse{OK: false, Error: "token tidak valid"})
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBodyBytes)
	var payload ExecuteRequest
	decoder := json.NewDecoder(request.Body)
	if err := decoder.Decode(&payload); err != nil {
		writeJSON(writer, http.StatusBadRequest, ExecuteResponse{OK: false, Error: "payload JSON tidak valid"})
		return
	}
	toolName := strings.ToLower(strings.TrimSpace(payload.Tool))
	if toolName == "" {
		writeJSON(writer, http.StatusBadRequest, ExecuteResponse{OK: false, Error: "tool wajib diisi"})
		return
	}
	if !payload.IsOwner {
		writeJSON(writer, http.StatusForbidden, ExecuteResponse{OK: false, Error: "tool lokal hanya tersedia untuk Owner"})
		return
	}
	if !s.allowedTools[toolName] {
		writeJSON(writer, http.StatusForbidden, ExecuteResponse{OK: false, Error: "tool tidak diizinkan di local node: " + toolName})
		return
	}
	cwd := s.resolveCwd(payload.Cwd)
	source := strings.TrimSpace(payload.Source)
	if source == "" {
		source = defaultLocalNodeSource
	}
	ctx := request.Context()
	if payload.Background {
		ctx = tools.WithBackgroundExecution(ctx)
	}
	options := tools.ExecuteOptions{
		Cwd:       cwd,
		Source:    source,
		SessionID: payload.SessionID,
		UserID:    payload.UserID,
		UserName:  payload.UserName,
		IsOwner:   payload.IsOwner,
	}
	s.logger.Printf("execute tool=%s source=%s session=%s background=%v", toolName, source, payload.SessionID, payload.Background)
	output, err := s.registry.ExecuteIn(ctx, toolName, payload.Arguments, options)
	if err != nil {
		writeJSON(writer, http.StatusOK, ExecuteResponse{OK: false, Error: truncateRunes(err.Error(), maxErrorBodyRunes)})
		return
	}
	writeJSON(writer, http.StatusOK, ExecuteResponse{OK: true, Output: output})
}

func (s *Server) handleVisionSource(writer http.ResponseWriter, request *http.Request) {
	if !s.authorized(request) {
		writeJSON(writer, http.StatusUnauthorized, VisionSourceResponse{OK: false, Error: "token tidak valid"})
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBodyBytes)
	var payload ExecuteRequest
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		writeJSON(writer, http.StatusBadRequest, VisionSourceResponse{OK: false, Error: "payload JSON tidak valid"})
		return
	}
	if !payload.IsOwner {
		writeJSON(writer, http.StatusForbidden, VisionSourceResponse{OK: false, Error: "tool lokal hanya tersedia untuk Owner"})
		return
	}
	if !s.allowedTools["vision_look"] {
		writeJSON(writer, http.StatusForbidden, VisionSourceResponse{OK: false, Error: "vision_look tidak diizinkan di local node"})
		return
	}
	cwd := s.resolveCwd(payload.Cwd)
	source := strings.TrimSpace(payload.Source)
	if source == "" {
		source = defaultLocalNodeSource
	}
	s.logger.Printf("prepare vision source source=%s session=%s", source, payload.SessionID)
	result, err := tools.PrepareVisionSource(request.Context(), payload.Arguments, tools.ExecuteOptions{
		Cwd:       cwd,
		Source:    source,
		SessionID: payload.SessionID,
		UserID:    payload.UserID,
		UserName:  payload.UserName,
		IsOwner:   payload.IsOwner,
	})
	if err != nil {
		writeJSON(writer, http.StatusOK, VisionSourceResponse{OK: false, Error: truncateRunes(err.Error(), maxErrorBodyRunes)})
		return
	}
	writeJSON(writer, http.StatusOK, VisionSourceResponse{OK: true, Source: result})
}

// ExecuteLocal is a small helper for tests or embedding; it mirrors the HTTP
// handler's owner and allowlist checks without going through a socket.
func (s *Server) ExecuteLocal(ctx context.Context, payload ExecuteRequest) (string, error) {
	toolName := strings.ToLower(strings.TrimSpace(payload.Tool))
	if toolName == "" {
		return "", errors.New("tool wajib diisi")
	}
	if !payload.IsOwner {
		return "", errors.New("tool lokal hanya tersedia untuk Owner")
	}
	if !s.allowedTools[toolName] {
		return "", errors.New("tool tidak diizinkan di local node: " + toolName)
	}
	cwd := s.resolveCwd(payload.Cwd)
	if payload.Background {
		ctx = tools.WithBackgroundExecution(ctx)
	}
	source := strings.TrimSpace(payload.Source)
	if source == "" {
		source = defaultLocalNodeSource
	}
	return s.registry.ExecuteIn(ctx, toolName, payload.Arguments, tools.ExecuteOptions{
		Cwd:       cwd,
		Source:    source,
		SessionID: payload.SessionID,
		UserID:    payload.UserID,
		UserName:  payload.UserName,
		IsOwner:   payload.IsOwner,
	})
}
