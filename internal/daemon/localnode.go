package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const (
	defaultLocalNodeTools      = "fs_manage,shell_exec,linux_exec,desktop_ctl,desktop_control,caelestia_ctl,caelestia_control,set_wallpaper,image_edit"
	maxLocalNodeResponseBytes  = 2 << 20
	localNodeConnectTimeout    = 3 * time.Second
	localNodeKeepAlive         = 30 * time.Second
	localNodeIdleConnTimeout   = 60 * time.Second
	localNodeTLSHandshakeLimit = 10 * time.Second
)

type localNodeClient struct {
	baseURL string
	token   string
	tools   map[string]bool
	http    *http.Client
}

type localNodeExecuteRequest struct {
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

type localNodeExecuteResponse struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
	Error  string `json:"error"`
}

func parseLocalNodeTools(raw string) map[string]bool {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "none" || cleaned == "off" || cleaned == "-" || cleaned == "false" {
		return map[string]bool{}
	}
	if cleaned == "" {
		cleaned = defaultLocalNodeTools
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

func newLocalNodeClientFromEnv() *localNodeClient {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("KIARA_LOCAL_NODE_URL")), "/")
	token := strings.TrimSpace(os.Getenv("KIARA_LOCAL_NODE_TOKEN"))
	if baseURL == "" || token == "" {
		return nil
	}
	rawTools := os.Getenv("KIARA_LOCAL_NODE_TOOLS")
	toolsSet := parseLocalNodeTools(rawTools)
	if len(toolsSet) == 0 {
		return nil
	}
	dialer := &net.Dialer{Timeout: localNodeConnectTimeout, KeepAlive: localNodeKeepAlive}
	return &localNodeClient{
		baseURL: baseURL,
		token:   token,
		tools:   toolsSet,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:                 nil,
				DialContext:           dialer.DialContext,
				ForceAttemptHTTP2:     false,
				MaxIdleConns:          4,
				IdleConnTimeout:       localNodeIdleConnTimeout,
				TLSHandshakeTimeout:   localNodeTLSHandshakeLimit,
				ExpectContinueTimeout: time.Second,
			},
		},
	}
}

func (c *localNodeClient) ShouldRoute(toolName string) bool {
	if c == nil {
		return false
	}
	return c.tools[strings.ToLower(strings.TrimSpace(toolName))]
}

func (c *localNodeClient) Execute(ctx context.Context, toolName, rawArguments string, options tools.ExecuteOptions, background bool) (string, error) {
	if c == nil {
		return "", errors.New("local node tidak dikonfigurasi")
	}
	requestPayload := localNodeExecuteRequest{
		Tool:       toolName,
		Arguments:  rawArguments,
		Cwd:        options.Cwd,
		Source:     options.Source,
		SessionID:  options.SessionID,
		UserID:     options.UserID,
		UserName:   options.UserName,
		IsOwner:    options.IsOwner,
		Background: background,
	}
	body, err := json.Marshal(requestPayload)
	if err != nil {
		return "", fmt.Errorf("susun permintaan local node: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/execute", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("buat permintaan local node: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)

	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		return "", fmt.Errorf("device lokal tidak dapat dihubungi (%s): %w", c.baseURL, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxLocalNodeResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("baca respons local node: %w", err)
	}
	if len(raw) > maxLocalNodeResponseBytes {
		return "", errors.New("respons local node terlalu besar")
	}
	if response.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(raw))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		if detail == "" {
			return "", fmt.Errorf("local node menolak permintaan (status %d)", response.StatusCode)
		}
		return "", fmt.Errorf("local node menolak permintaan (status %d): %s", response.StatusCode, detail)
	}
	var decoded localNodeExecuteResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", fmt.Errorf("respons local node bukan JSON yang valid: %w", err)
	}
	if !decoded.OK {
		message := strings.TrimSpace(decoded.Error)
		if message == "" {
			message = "local node mengembalikan error tanpa detail"
		}
		return "", errors.New(message)
	}
	return decoded.Output, nil
}

func (s *Service) executeRegistryTool(ctx context.Context, toolName, rawArguments string, options tools.ExecuteOptions, background bool) (string, error) {
	if s.localNode != nil && s.localNode.ShouldRoute(toolName) {
		log.Printf("daemon: meneruskan tool %s ke local node", toolName)
		return s.localNode.Execute(ctx, toolName, rawArguments, options, background)
	}
	return s.registry.ExecuteIn(ctx, toolName, rawArguments, options)
}
