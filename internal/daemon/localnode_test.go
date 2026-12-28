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
	for _, name := range []string{"shell_exec", "linux_exec", "fs_manage", "desktop_ctl", "caelestia_control", "set_wallpaper", "image_edit"} {
		if !client.ShouldRoute(name) {
			t.Fatalf("expected %s to route to local node", name)
		}
	}
	for _, name := range []string{"memory_save", "lyrics_lookup", "music_ctl", "vision_look"} {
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
