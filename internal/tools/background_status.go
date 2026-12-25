package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type BackgroundStatusRequest struct {
	SessionID string
	Limit     int
}

type BackgroundStatusFunc func(ctx context.Context, request BackgroundStatusRequest) (string, error)

type backgroundStatusArguments struct {
	Limit int `json:"limit"`
}

var backgroundStatusDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "background_status",
		Description: "Lihat status tugas background terbaru untuk sesi ini, termasuk yang masih queued/running atau sudah selesai/gagal. " +
			"Gunakan saat user menanyakan progres atau hasil tugas background, bukan untuk menebak status.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Jumlah tugas terbaru yang ditampilkan, default 8."}
			}
		}`),
	},
}

func (r *Registry) SetBackgroundStatus(handler BackgroundStatusFunc) {
	r.backgroundStatus = handler
}

func (r *Registry) backgroundStatusTool(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool background_status hanya tersedia untuk Owner")
	}
	var arguments backgroundStatusArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	if r.backgroundStatus == nil {
		return "", errors.New("status background belum dikonfigurasi di agentd")
	}
	limit := arguments.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 50 {
		limit = 50
	}
	sessionID := strings.TrimSpace(options.SessionID)
	if sessionID == "" {
		return "", errors.New("session_id wajib tersedia untuk background_status")
	}
	return r.backgroundStatus(ctx, BackgroundStatusRequest{SessionID: sessionID, Limit: limit})
}
