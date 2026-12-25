package tools

import (
	"context"
	"strings"
	"testing"
)

type fakeMCPManager struct {
	closed     bool
	lastServer string
	lastTool   string
	lastArgs   string
	listResult string
	callResult string
}

func (f *fakeMCPManager) ListTools(_ context.Context, server, query string) (string, error) {
	f.lastServer = server + "|" + query
	return f.listResult, nil
}

func (f *fakeMCPManager) CallTool(_ context.Context, server, tool, arguments string) (string, error) {
	f.lastServer = server
	f.lastTool = tool
	f.lastArgs = arguments
	return f.callResult, nil
}

func (f *fakeMCPManager) Close() {
	f.closed = true
}

func TestRegistryMCPDefinitionsAndExecution(t *testing.T) {
	registry := NewRegistry(nil)
	if registry.HasMCP() {
		t.Fatal("registry without MCP should report false")
	}
	if _, err := registry.Execute(context.Background(), "mcp_list_tools", `{}`, t.TempDir()); err == nil {
		t.Fatal("expected error without MCP manager")
	}

	manager := &fakeMCPManager{listResult: "figcraft (1 tools): echo", callResult: "ok"}
	registry.SetMCP(manager)
	if !registry.HasMCP() {
		t.Fatal("registry should report MCP enabled")
	}
	definitions := registry.DefinitionsFor("cli")
	names := make(map[string]bool)
	for _, definition := range definitions {
		names[definition.Function.Name] = true
	}
	if !names["mcp_list_tools"] || !names["mcp_call_tool"] {
		t.Errorf("definitions missing MCP tools: %v", names)
	}
	if names["discord_voice"] {
		t.Error("discord_voice should not be exposed to cli")
	}

	output, err := registry.Execute(context.Background(), "mcp_list_tools", `{"server":"figcraft","query":"echo"}`, t.TempDir())
	if err != nil {
		t.Fatalf("mcp_list_tools: %v", err)
	}
	if output != "figcraft (1 tools): echo" || manager.lastServer != "figcraft|echo" {
		t.Errorf("unexpected list result %q server=%q", output, manager.lastServer)
	}

	output, err = registry.Execute(context.Background(), "mcp_call_tool", `{"server":"figcraft","tool":"echo","arguments":{"text":"halo"}}`, t.TempDir())
	if err != nil {
		t.Fatalf("mcp_call_tool: %v", err)
	}
	if output != "ok" || manager.lastServer != "figcraft" || manager.lastTool != "echo" || !strings.Contains(manager.lastArgs, `"text":"halo"`) {
		t.Errorf("unexpected call result %q server=%q tool=%q args=%q", output, manager.lastServer, manager.lastTool, manager.lastArgs)
	}

	registry.Close()
	if !manager.closed {
		t.Error("Close should close MCP manager")
	}
}

func TestRegistryDiscordDefinitionsIncludeMCPAndVoice(t *testing.T) {
	registry := NewRegistry(nil)
	registry.SetMCP(&fakeMCPManager{})
	definitions := registry.DefinitionsFor("discord")
	names := make(map[string]bool)
	for _, definition := range definitions {
		names[definition.Function.Name] = true
	}
	for _, expected := range []string{"fs_manage", "shell_exec", "desktop_ctl", "memory_save", "mcp_list_tools", "mcp_call_tool", "discord_voice"} {
		if !names[expected] {
			t.Errorf("missing definition %s", expected)
		}
	}
}
