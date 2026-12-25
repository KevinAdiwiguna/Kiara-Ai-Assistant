package daemon

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestFriendlyLLMStreamErrorHidesRawNetworkDetails(t *testing.T) {
	raw := fmt.Errorf("read llm stream: read tcp 10.5.0.55:48738->104.18.11.66:443: read: connection reset by peer")
	got := friendlyLLMStreamError(raw)
	if got == nil {
		t.Fatal("expected friendly error")
	}
	message := got.Error()
	for _, forbidden := range []string{"10.5.0.55", "104.18.11.66", "48738", "connection reset", "tcp"} {
		if strings.Contains(strings.ToLower(message), strings.ToLower(forbidden)) {
			t.Errorf("friendly error leaks raw detail %q: %q", forbidden, message)
		}
	}
	if message != "Koneksi ke model terputus sementara. Silakan coba lagi." {
		t.Errorf("unexpected friendly error: %q", message)
	}
}

func TestToolProgressMessageIncludesSanitizedShellSummary(t *testing.T) {
	longCommand := `opencode run --auto -m model "` + strings.Repeat("perbaiki repo quickshell ", 10) + `"`
	rawLong, err := json.Marshal(map[string]string{"command": longCommand})
	if err != nil {
		t.Fatalf("encode long command: %v", err)
	}
	message := toolProgressMessage("shell_exec", string(rawLong))
	const prefix = "Menjalankan perintah terminal: "
	if !strings.HasPrefix(message, prefix) {
		t.Fatalf("progress message should include shell summary prefix: %q", message)
	}
	if !strings.Contains(message, "opencode run --auto") {
		t.Errorf("progress message should include command summary: %q", message)
	}
	summary := strings.TrimPrefix(message, prefix)
	if len([]rune(summary)) > maxShellProgressRunes {
		t.Errorf("shell summary length = %d runes, want <= %d", len([]rune(summary)), maxShellProgressRunes)
	}

	secretCommand := `OPENAI_API_KEY=supersecret SECRET_TOKEN='spasi rahasia' curl -H "Authorization: Bearer rahasia123" -H "X-Api-Key: othersecret" https://user:pass@example.com/path?token=abc123 --password=codepass`
	rawSecret, err := json.Marshal(map[string]string{"command": secretCommand})
	if err != nil {
		t.Fatalf("encode secret command: %v", err)
	}
	for _, toolName := range []string{"shell_exec", "linux_exec"} {
		redacted := toolProgressMessage(toolName, string(rawSecret))
		for _, secret := range []string{"supersecret", "spasi rahasia", "rahasia123", "othersecret", "user:pass", "abc123", "codepass"} {
			if strings.Contains(redacted, secret) {
				t.Errorf("%s progress leaked secret %q: %q", toolName, secret, redacted)
			}
		}
	}

	if fallback := toolProgressMessage("shell_exec", `{}`); fallback != "Menjalankan perintah terminal..." {
		t.Errorf("unexpected empty-command fallback: %q", fallback)
	}
}

func TestPromptsIncludeExecuteOnConfirmationRule(t *testing.T) {
	prompts := map[string]string{
		"voiceSkillsPrompt": voiceSkillsPrompt(),
		"skillsPrompt":      skillsPrompt(),
	}
	for name, prompt := range prompts {
		for _, expected := range []string{
			"Execute on Confirmation",
			"gas",
			"iyah",
			"lanjut",
			"oke",
			"kerjakan",
			"mengulang analisis",
			"pesan sebelumnya",
			"bertanya ulang",
			"opencode run --auto",
			"background: true",
		} {
			if !strings.Contains(prompt, expected) {
				t.Errorf("%s missing Execute on Confirmation detail %q", name, expected)
			}
		}
	}
}

func TestPromptsRequireZeroCodeInspectionForRepoEdits(t *testing.T) {
	prompts := map[string]string{
		"voiceSkillsPrompt": voiceSkillsPrompt(),
		"skillsPrompt":      skillsPrompt(),
	}
	for name, prompt := range prompts {
		for _, expected := range []string{
			"Zero Code Inspection",
			"DILARANG",
			"shell_exec",
			"fs_manage",
			"opencode run --auto",
			"background: true",
			"dilempar ke OpenCode",
		} {
			if !strings.Contains(prompt, expected) {
				t.Errorf("%s missing Zero Code Inspection detail %q", name, expected)
			}
		}
	}
}

func TestPromptsRequireOpenCodeRunInBackground(t *testing.T) {
	prompts := map[string]string{
		"voiceSkillsPrompt": voiceSkillsPrompt(),
		"skillsPrompt":      skillsPrompt(),
	}
	for name, prompt := range prompts {
		if !strings.Contains(prompt, "opencode run") {
			t.Errorf("%s missing opencode run guidance", name)
		}
		if !strings.Contains(prompt, "background: true") && !strings.Contains(prompt, `"background": true`) {
			t.Errorf("%s missing background: true guidance for opencode run", name)
		}
		if !strings.Contains(prompt, "nohup") || !strings.Contains(prompt, "setsid") {
			t.Errorf("%s should forbid manual nohup/setsid wrapping for opencode run", name)
		}
	}
}
