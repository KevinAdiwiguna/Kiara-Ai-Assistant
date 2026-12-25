package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

const profileFixture = `# MEMORY.md — Profil Owner & Buku Kenalan Kiara

## Owner Profile (Kevin)

- RAHASIA_OWNER_123 suka kopi tubruk
- Proyek rahasia sportcenter

## People & Contacts

- [UserID: 123456789] **Romi** (panggilan: Rom): Teman kampus Kevin, suka bercanda, sering bahas VR.
`

func writeProfileFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "MEMORY.md")
	if err := os.WriteFile(path, []byte(profileFixture), 0600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	t.Setenv("KIARA_MEMORY_FILE", path)
	return path
}

func TestChatInjectsContactProfileWithoutLeakingOwnerProfileToGuest(t *testing.T) {
	writeProfileFixture(t)
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("Halo Rom!")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-guest-profile",
		Content:   "kenalan dong",
		UserID:    "123456789",
		UserName:  "Romi",
		IsOwner:   false,
	})
	if !strings.Contains(systemPrompt, "[Info Lawan Bicara Saat Ini: Romi (panggilan Rom) — Teman kampus Kevin, suka bercanda, sering bahas VR.]") {
		t.Errorf("contact profile missing from guest prompt:\n%s", systemPrompt)
	}
	if strings.Contains(systemPrompt, "RAHASIA_OWNER_123") || strings.Contains(systemPrompt, "Proyek rahasia sportcenter") {
		t.Errorf("owner profile leaked into guest prompt:\n%s", systemPrompt)
	}
}

func TestChatInjectsOwnerProfileForOwner(t *testing.T) {
	writeProfileFixture(t)
	var systemPrompt string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if len(request.Messages) > 0 {
			systemPrompt = request.Messages[0].Content
		}
		return contentChunks("Siap Kepin.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-owner-profile",
		Content:   "halo",
		UserID:    "111",
		UserName:  "Kevin",
		IsOwner:   true,
	})
	if !strings.Contains(systemPrompt, "RAHASIA_OWNER_123") {
		t.Errorf("owner profile missing from owner prompt:\n%s", systemPrompt)
	}
}

func TestChatGuestCanSaveOwnContactProfile(t *testing.T) {
	path := writeProfileFixture(t)
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_contact", "memory_save", `{"category":"contact_profile","target_user_id":"222","target_name":"Budi","note":"Suka ngobrol santai dan main game."}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Salam kenal, Budi!")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-guest-save",
		Content:   "hai, aku Budi",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
	})
	if !strings.Contains(result.Content, "Budi") {
		t.Errorf("unexpected reply: %q", result.Content)
	}
	if !strings.Contains(toolOutput, "profil kontak diperbarui") {
		t.Errorf("expected profile update tool output, got %q", toolOutput)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	if !strings.Contains(string(raw), "[UserID: 222] **Budi**: Suka ngobrol santai dan main game.") {
		t.Errorf("guest profile not written:\n%s", raw)
	}
}

func TestChatGuestOwnerFactSaveRejected(t *testing.T) {
	path := writeProfileFixture(t)
	var toolOutput string
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_owner_fact", "memory_save", `{"category":"owner_fact","note":"Kevin suka makan bakso"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Maaf, itu cuma bisa dicatat sama Owner.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	_, _ = h.chatWith(t, ipc.ChatRequest{
		SessionID: "discord-guest-owner-fact",
		Content:   "catat Kevin suka bakso",
		UserID:    "222",
		UserName:  "Budi",
		IsOwner:   false,
	})
	if !strings.Contains(toolOutput, "hanya Owner") && !strings.Contains(toolOutput, "Guest hanya") {
		t.Errorf("expected guest owner_fact rejection, got %q", toolOutput)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	if strings.Contains(string(raw), "Kevin suka makan bakso") {
		t.Errorf("guest should not write owner profile:\n%s", raw)
	}
}
