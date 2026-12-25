package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type MCPManager interface {
	ListTools(ctx context.Context, server, query string) (string, error)
	CallTool(ctx context.Context, server, tool, arguments string) (string, error)
	Close()
}

func (r *Registry) SetMCP(manager MCPManager) {
	r.mcp = manager
}

func (r *Registry) HasMCP() bool {
	return r.mcp != nil
}

func (r *Registry) Close() {
	if r.mcp != nil {
		r.mcp.Close()
	}
}

type mcpListArguments struct {
	Server string `json:"server"`
	Query  string `json:"query"`
}

type mcpCallArguments struct {
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func (r *Registry) mcpListTools(ctx context.Context, rawArguments string) (string, error) {
	if r.mcp == nil {
		return "", errors.New("MCP belum dikonfigurasi")
	}
	var arguments mcpListArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	return r.mcp.ListTools(ctx, strings.TrimSpace(arguments.Server), strings.TrimSpace(arguments.Query))
}

func (r *Registry) mcpCallTool(ctx context.Context, rawArguments string) (string, error) {
	if r.mcp == nil {
		return "", errors.New("MCP belum dikonfigurasi")
	}
	var arguments mcpCallArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	argumentsText := "{}"
	if len(arguments.Arguments) > 0 {
		argumentsText = string(arguments.Arguments)
	}
	return r.mcp.CallTool(ctx, strings.TrimSpace(arguments.Server), strings.TrimSpace(arguments.Tool), argumentsText)
}

func (r *Registry) mcpDefinitions() []llm.Tool {
	if r.mcp == nil {
		return nil
	}
	return []llm.Tool{mcpListDefinition, mcpCallDefinition}
}

var mcpListDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name:        "mcp_list_tools",
		Description: "List tools exposed by connected MCP servers. Without arguments returns each server and its tool names compactly; pass server and/or query to get matching tool names, compact parameter summaries, and descriptions.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"server": {"type": "string", "description": "Optional MCP server name such as figcraft, wordcraft, or deckcraft."},
				"query": {"type": "string", "description": "Optional keyword filter for tool names and descriptions."}
			}
		}`),
	},
}

var mcpCallDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name:        "mcp_call_tool",
		Description: "Call a tool on a connected MCP server. Discover server and tool names first with mcp_list_tools. Arguments must be a JSON object matching the tool parameters.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"server": {"type": "string", "description": "MCP server name."},
				"tool": {"type": "string", "description": "MCP tool name."},
				"arguments": {"type": "object", "description": "Tool arguments as a JSON object."}
			},
			"required": ["server", "tool"]
		}`),
	},
}
