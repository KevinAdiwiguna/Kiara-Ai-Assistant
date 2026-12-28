package localnode

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const testNodeToken = "node-test-token"

func newTestNode(t *testing.T) *Server {
	t.Helper()
	registry := tools.NewRegistry(nil)
	server, err := New(Config{
		Token:        testNodeToken,
		AllowedTools: ParseTools("shell_exec,fs_manage,desktop_ctl"),
		Registry:     registry,
		Logger:       log.New(io.Discard, "", 0),
		Home:         t.TempDir(),
	})
	if err != nil {
		t.Fatalf("new local node: %v", err)
	}
	return server
}

func postExecute(t *testing.T, endpoint string, token string, payload ExecuteRequest) (*http.Response, ExecuteResponse) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, endpoint+"/execute", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer response.Body.Close()
	var decoded ExecuteResponse
	_ = json.NewDecoder(response.Body).Decode(&decoded)
	return response, decoded
}

func TestHealthAndAuth(t *testing.T) {
	server := newTestNode(t)
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()

	response, err := http.Get(httpServer.URL + "/health")
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("health without token status = %d, want 401", response.StatusCode)
	}

	request, _ := http.NewRequest(http.MethodGet, httpServer.URL+"/health", nil)
	request.Header.Set("Authorization", "Bearer "+testNodeToken)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorized health request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", response.StatusCode)
	}
	var health HealthResponse
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if !health.OK || len(health.Tools) != 3 {
		t.Fatalf("unexpected health payload: %+v", health)
	}
}

func TestExecuteShellAndValidation(t *testing.T) {
	server := newTestNode(t)
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()

	response, decoded := postExecute(t, httpServer.URL, "", ExecuteRequest{
		Tool:      "shell_exec",
		Arguments: `{"command":"printf halo"}`,
		IsOwner:   true,
	})
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want 401", response.StatusCode)
	}

	response, _ = postExecute(t, httpServer.URL, testNodeToken, ExecuteRequest{
		Tool:      "shell_exec",
		Arguments: `{"command":"printf halo"}`,
		IsOwner:   false,
	})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner status = %d, want 403", response.StatusCode)
	}

	response, _ = postExecute(t, httpServer.URL, testNodeToken, ExecuteRequest{
		Tool:      "memory_save",
		Arguments: `{}`,
		IsOwner:   true,
	})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed tool status = %d, want 403", response.StatusCode)
	}

	response, decoded = postExecute(t, httpServer.URL, testNodeToken, ExecuteRequest{
		Tool:      "shell_exec",
		Arguments: `{"command":"printf halo"}`,
		Cwd:       t.TempDir(),
		IsOwner:   true,
		SessionID: "sesi-1",
	})
	if response.StatusCode != http.StatusOK || !decoded.OK {
		t.Fatalf("shell_exec failed: status=%d payload=%+v", response.StatusCode, decoded)
	}
	if !strings.Contains(decoded.Output, "halo") || !strings.Contains(decoded.Output, "exit_code: 0") {
		t.Fatalf("unexpected shell output: %q", decoded.Output)
	}

	response, decoded = postExecute(t, httpServer.URL, testNodeToken, ExecuteRequest{
		Tool:      "shell_exec",
		Arguments: `{"command":"pwd"}`,
		Cwd:       "/home/kiara/tidak-ada-di-lokal",
		IsOwner:   true,
	})
	if response.StatusCode != http.StatusOK || !decoded.OK || !strings.Contains(decoded.Output, server.home) {
		t.Fatalf("missing cwd should fall back to local home: status=%d payload=%+v", response.StatusCode, decoded)
	}

	response, decoded = postExecute(t, httpServer.URL, testNodeToken, ExecuteRequest{
		Tool:      "shell_exec",
		Arguments: `{"command":"rm -rf /"}`,
		IsOwner:   true,
	})
	if response.StatusCode != http.StatusOK || decoded.OK || strings.TrimSpace(decoded.Error) == "" {
		t.Fatalf("blocked command should return tool error: status=%d payload=%+v", response.StatusCode, decoded)
	}
}

func TestExecuteLocalOwnerAndAllowlist(t *testing.T) {
	server := newTestNode(t)
	if _, err := server.ExecuteLocal(context.Background(), ExecuteRequest{Tool: "shell_exec", Arguments: `{"command":"true"}`, IsOwner: false}); err == nil {
		t.Fatal("expected non-owner rejection")
	}
	if _, err := server.ExecuteLocal(context.Background(), ExecuteRequest{Tool: "memory_save", Arguments: `{}`, IsOwner: true}); err == nil {
		t.Fatal("expected allowlist rejection")
	}
}

func TestVisionSourceEndpoint(t *testing.T) {
	if _, ffmpegErr := exec.LookPath("ffmpeg"); ffmpegErr != nil {
		if _, magickErr := exec.LookPath("magick"); magickErr != nil {
			t.Skip("ffmpeg/magick tidak tersedia untuk konversi gambar")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home dir: %v", err)
	}
	registry := tools.NewRegistry(nil)
	server, err := New(Config{
		Token:        testNodeToken,
		AllowedTools: ParseTools("vision_look"),
		Registry:     registry,
		Logger:       log.New(io.Discard, "", 0),
		Home:         home,
	})
	if err != nil {
		t.Fatalf("new local node: %v", err)
	}
	fixtureDir, err := os.MkdirTemp(home, ".kiara-localnode-vision-*")
	if err != nil {
		t.Fatalf("temp fixture dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(fixtureDir) })
	fixture := filepath.Join(fixtureDir, "fixture.png")
	file, err := os.Create(fixture)
	if err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	picture := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			picture.SetRGBA(x, y, color.RGBA{R: 20, G: 140, B: 220, A: 255})
		}
	}
	if err := png.Encode(file, picture); err != nil {
		_ = file.Close()
		t.Fatalf("encode fixture: %v", err)
	}
	_ = file.Close()

	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	postVision := func(token string, owner bool) (*http.Response, VisionSourceResponse) {
		body, _ := json.Marshal(ExecuteRequest{
			Tool:      "vision_look",
			Arguments: `{"action":"image","path":"` + fixture + `"}`,
			Cwd:       home,
			IsOwner:   owner,
		})
		request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/vision/source", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("vision request: %v", err)
		}
		defer response.Body.Close()
		var decoded VisionSourceResponse
		_ = json.NewDecoder(response.Body).Decode(&decoded)
		return response, decoded
	}

	response, _ := postVision("", true)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized vision status = %d, want 401", response.StatusCode)
	}
	response, _ = postVision(testNodeToken, false)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner vision status = %d, want 403", response.StatusCode)
	}
	response, decoded := postVision(testNodeToken, true)
	if response.StatusCode != http.StatusOK || !decoded.OK {
		t.Fatalf("vision source failed: status=%d payload=%+v", response.StatusCode, decoded)
	}
	if decoded.Source.SourceKind != "image" || !strings.HasPrefix(decoded.Source.ImageDataURL, "data:image/jpeg;base64,") {
		t.Fatalf("unexpected vision source: %+v", decoded.Source)
	}
}

func TestParseTools(t *testing.T) {
	if len(ParseTools("none")) != 0 {
		t.Fatal("none should disable all tools")
	}
	defaults := ParseTools("")
	if !defaults["shell_exec"] || !defaults["desktop_ctl"] || !defaults["vision_look"] || !defaults["mcp_call_tool"] {
		t.Fatalf("default tools missing expected entries: %+v", defaults)
	}
	custom := ParseTools("shell_exec, fs_manage")
	if len(custom) != 2 || !custom["shell_exec"] || !custom["fs_manage"] {
		t.Fatalf("unexpected custom tools: %+v", custom)
	}
}
