package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

func TestLocalNodeClientConfigurationAndRouting(t *testing.T) {
	t.Setenv("KIARA_LOCAL_NODE_URL", "")
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "")
	if client := newLocalNodeClientFromEnv(); client != nil {
		t.Fatal("client should be disabled without URL and token")
	}

	t.Setenv("KIARA_LOCAL_NODE_URL", "http://100.117.33.52:7986/")
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "rahasia-node")
	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "")
	client := newLocalNodeClientFromEnv()
	if client == nil {
		t.Fatal("client should be enabled")
	}
	if client.baseURL != "http://100.117.33.52:7986" {
		t.Fatalf("unexpected baseURL: %q", client.baseURL)
	}
	for _, name := range []string{"shell_exec", "linux_exec", "fs_manage", "desktop_ctl", "caelestia_control", "set_wallpaper", "image_edit", "vision_look", "mcp_list_tools", "mcp_call_tool"} {
		if !client.ShouldRoute(name) {
			t.Fatalf("expected %s to route to local node", name)
		}
	}
	for _, name := range []string{"memory_save", "lyrics_lookup", "music_ctl"} {
		if client.ShouldRoute(name) {
			t.Fatalf("did not expect %s to route to local node", name)
		}
	}

	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "shell_exec")
	override := newLocalNodeClientFromEnv()
	if override == nil || !override.ShouldRoute("shell_exec") || override.ShouldRoute("desktop_ctl") {
		t.Fatalf("unexpected override routing: %+v", override)
	}

	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "none")
	if disabled := newLocalNodeClientFromEnv(); disabled != nil {
		t.Fatal("client should be disabled when tool list is none")
	}
}

func TestLocalNodeClientExecuteAndRouting(t *testing.T) {
	var received localNodeExecuteRequest
	var authHeader = ""
	var method = ""
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		method = request.Method
		authHeader = request.Header.Get("Authorization")
		_ = json.NewDecoder(request.Body).Decode(&received)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"output":"hasil-lokal"}`))
	}))
	defer server.Close()

	t.Setenv("KIARA_LOCAL_NODE_URL", server.URL)
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "token-uji")
	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "")
	client := newLocalNodeClientFromEnv()
	if client == nil {
		t.Fatal("client should be enabled")
	}
	output, err := client.Execute(context.Background(), "shell_exec", `{"command":"pwd"}`, tools.ExecuteOptions{
		Cwd:       "/tmp/proyek",
		Source:    "discord",
		SessionID: "sesi-1",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
	}, true)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if output != "hasil-lokal" {
		t.Fatalf("output = %q", output)
	}
	if method != http.MethodPost || authHeader != "Bearer token-uji" {
		t.Fatalf("unexpected request method=%s auth=%q", method, authHeader)
	}
	if received.Tool != "shell_exec" || received.Arguments != `{"command":"pwd"}` ||
		received.Cwd != "/tmp/proyek" || received.Source != "discord" ||
		received.SessionID != "sesi-1" || received.UserID != "111" ||
		received.UserName != "Kevin" || !received.IsOwner || !received.Background {
		t.Fatalf("unexpected forwarded payload: %+v", received)
	}

	service := &Service{registry: tools.NewRegistry(nil), localNode: client}
	output, err = service.executeRegistryTool(context.Background(), "shell_exec", `{"command":"pwd"}`, tools.ExecuteOptions{IsOwner: true}, false)
	if err != nil || output != "hasil-lokal" {
		t.Fatalf("service routing failed: output=%q err=%v", output, err)
	}
}

func TestLocalNodeClientErrorMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.Header.Get("Authorization"), "tool-error") {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"ok":false,"error":"gagal di PC"}`))
			return
		}
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"ok":false,"error":"forbidden"}`))
	}))
	defer server.Close()

	t.Setenv("KIARA_LOCAL_NODE_URL", server.URL)
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "tool-error")
	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "shell_exec")
	client := newLocalNodeClientFromEnv()
	if _, err := client.Execute(context.Background(), "shell_exec", `{}`, tools.ExecuteOptions{IsOwner: true}, false); err == nil || !strings.Contains(err.Error(), "gagal di PC") {
		t.Fatalf("expected tool error, got %v", err)
	}

	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "ditolak")
	client = newLocalNodeClientFromEnv()
	if _, err := client.Execute(context.Background(), "shell_exec", `{}`, tools.ExecuteOptions{IsOwner: true}, false); err == nil || !strings.Contains(err.Error(), "menolak permintaan") {
		t.Fatalf("expected status error, got %v", err)
	}
}

func TestLocalNodeVisionCaptureAndAnalysis(t *testing.T) {
	sourceCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/vision/source" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		sourceCalls++
		var received localNodeExecuteRequest
		_ = json.NewDecoder(request.Body).Decode(&received)
		if !received.IsOwner || received.Tool != "vision_look" {
			t.Errorf("unexpected vision payload: %+v", received)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"source":{"image_data_url":"data:image/jpeg;base64,AA==","source_kind":"screen","source_label":"screenshot monitor eDP-1"}}`))
	}))
	defer server.Close()

	t.Setenv("KIARA_LOCAL_NODE_URL", server.URL)
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "token-vision")
	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "")
	client := newLocalNodeClientFromEnv()
	if client == nil {
		t.Fatal("client should be enabled")
	}
	registry := tools.NewRegistry(nil)
	var captured tools.VisionRequest
	registry.SetVisionAnalyzer(func(_ context.Context, request tools.VisionRequest) (string, error) {
		captured = request
		return "layar menampilkan terminal.", nil
	})
	service := &Service{registry: registry, localNode: client}
	output, err := service.executeRegistryTool(context.Background(), "vision_look", `{"action":"screen","question":"apa yang terlihat?"}`, tools.ExecuteOptions{
		Source:    "discord",
		SessionID: "sesi-vision",
		IsOwner:   true,
	}, false)
	if err != nil {
		t.Fatalf("vision via local node: %v", err)
	}
	if sourceCalls != 1 {
		t.Fatalf("sourceCalls = %d, want 1", sourceCalls)
	}
	if !strings.Contains(output, "layar menampilkan terminal.") || !strings.Contains(output, "screenshot monitor eDP-1") {
		t.Fatalf("unexpected vision output: %q", output)
	}
	if captured.Question != "apa yang terlihat?" || !strings.Contains(captured.Source, "screenshot") || captured.ImageDataURL != "data:image/jpeg;base64,AA==" {
		t.Fatalf("unexpected analyzer request: %+v", captured)
	}

	sourceCalls = 0
	if _, err := service.executeRegistryTool(context.Background(), "vision_look", `{"action":"recall"}`, tools.ExecuteOptions{IsOwner: true}, false); err == nil {
		t.Fatal("expected recall error without visual memory store")
	}
	if sourceCalls != 0 {
		t.Fatalf("recall should stay on VPS without calling local node, sourceCalls=%d", sourceCalls)
	}
}

func TestLocalNodeMCPProxy(t *testing.T) {
	var calls []localNodeExecuteRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var received localNodeExecuteRequest
		_ = json.NewDecoder(request.Body).Decode(&received)
		calls = append(calls, received)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"ok":true,"output":"hasil mcp"}`))
	}))
	defer server.Close()

	t.Setenv("KIARA_LOCAL_NODE_URL", server.URL)
	t.Setenv("KIARA_LOCAL_NODE_TOKEN", "token-mcp")
	t.Setenv("KIARA_LOCAL_NODE_TOOLS", "")
	client := newLocalNodeClientFromEnv()
	manager := &localNodeMCPManager{client: client}
	registry := tools.NewRegistry(nil)
	registry.SetMCP(manager)
	if !registry.HasMCP() {
		t.Fatal("registry should report MCP available through local node")
	}
	output, err := manager.ListTools(context.Background(), "figcraft", "echo")
	if err != nil || output != "hasil mcp" {
		t.Fatalf("ListTools output=%q err=%v", output, err)
	}
	output, err = manager.CallTool(context.Background(), "figcraft", "echo", `{"text":"halo"}`)
	if err != nil || output != "hasil mcp" {
		t.Fatalf("CallTool output=%q err=%v", output, err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if calls[0].Tool != "mcp_list_tools" || !calls[0].IsOwner || !strings.Contains(calls[0].Arguments, `"figcraft"`) {
		t.Fatalf("unexpected list call: %+v", calls[0])
	}
	if calls[1].Tool != "mcp_call_tool" || !strings.Contains(calls[1].Arguments, `"halo"`) {
		t.Fatalf("unexpected call payload: %+v", calls[1])
	}
}
