package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			continue
		}
		if len(message.ID) == 0 || string(message.ID) == "null" {
			continue
		}
		response := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(message.ID)}
		switch message.Method {
		case "initialize":
			response["result"] = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "helper", "version": "0.1"},
			}
		case "tools/list":
			response["result"] = map[string]any{
				"tools": []any{
					map[string]any{
						"name":        "echo",
						"description": "Echo text back",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"text": map[string]any{"type": "string"},
							},
							"required": []string{"text"},
						},
					},
					map[string]any{
						"name":        "fail",
						"description": "Always returns an error",
						"inputSchema": map[string]any{"type": "object"},
					},
				},
			}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(message.Params, &params)
			if params.Name == "fail" {
				response["result"] = map[string]any{
					"isError": true,
					"content": []any{map[string]any{"type": "text", "text": "boom"}},
				}
			} else {
				text, _ := params.Arguments["text"].(string)
				response["result"] = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "echo:" + text}},
				}
			}
		default:
			response["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		encoded, _ := json.Marshal(response)
		fmt.Fprintln(os.Stdout, string(encoded))
	}
	os.Exit(0)
}

func writeMCPConfig(t *testing.T, enabled bool) string {
	t.Helper()
	config := Config{Servers: map[string]ServerConfig{
		"helper": {
			Enabled: &enabled,
			Command: []string{os.Args[0], "-test.run=TestMCPHelperProcess"},
			Environment: map[string]string{
				"GO_WANT_MCP_HELPER": "1",
			},
		},
	}}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("encode config: %v", err)
	}
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestManagerListAndCallTools(t *testing.T) {
	manager, err := Load(writeMCPConfig(t, true), log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if manager == nil {
		t.Fatal("expected manager")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	manager.Start(ctx)
	defer manager.Close()

	compact, err := manager.ListTools(ctx, "", "")
	if err != nil {
		t.Fatalf("list compact: %v", err)
	}
	if !strings.Contains(compact, "helper (2 tools)") || !strings.Contains(compact, "echo") || !strings.Contains(compact, "fail") {
		t.Errorf("unexpected compact list: %q", compact)
	}

	detailed, err := manager.ListTools(ctx, "helper", "echo")
	if err != nil {
		t.Fatalf("list detailed: %v", err)
	}
	if !strings.Contains(detailed, "echo(text*:string)") || !strings.Contains(detailed, "Echo text back") {
		t.Errorf("unexpected detailed list: %q", detailed)
	}
	if strings.Contains(detailed, "fail") {
		t.Errorf("query filter should exclude fail: %q", detailed)
	}

	output, err := manager.CallTool(ctx, "helper", "echo", `{"text":"halo"}`)
	if err != nil {
		t.Fatalf("call echo: %v", err)
	}
	if output != "echo:halo" {
		t.Errorf("call echo = %q", output)
	}

	output, err = manager.CallTool(ctx, "helper", "echo", `"{\"text\":\"dari string\"}"`)
	if err != nil {
		t.Fatalf("call echo string args: %v", err)
	}
	if output != "echo:dari string" {
		t.Errorf("call echo string args = %q", output)
	}

	output, err = manager.CallTool(ctx, "helper", "fail", `{}`)
	if err != nil {
		t.Fatalf("call fail: %v", err)
	}
	if output != "tool error: boom" {
		t.Errorf("call fail = %q", output)
	}

	if _, err := manager.CallTool(ctx, "missing", "echo", `{}`); err == nil {
		t.Error("expected missing server error")
	}
	if _, err := manager.CallTool(ctx, "helper", "echo", `[1,2]`); err == nil {
		t.Error("expected non-object arguments error")
	}
}

func TestManagerSkipsDisabledServers(t *testing.T) {
	manager, err := Load(writeMCPConfig(t, false), log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if manager != nil {
		t.Fatal("disabled-only config should produce no manager")
	}
}

func TestManagerMissingConfig(t *testing.T) {
	manager, err := Load(filepath.Join(t.TempDir(), "missing.json"), log.New(io.Discard, "", 0))
	if err != nil || manager != nil {
		t.Fatalf("missing config should be silent, manager=%v err=%v", manager, err)
	}
}
