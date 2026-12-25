package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestMemorySaveOwnerFactsAndContacts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "MEMORY.md")
	profile := memory.NewProfileStore(path)
	registry := NewRegistry(nil)
	registry.SetProfileStore(profile)

	owner := ExecuteOptions{IsOwner: true, UserID: "111", UserName: "Kevin"}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"owner_fact","note":"Kevin suka kopi tubruk"}`, owner); err != nil {
		t.Fatalf("save owner fact: %v", err)
	}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"owner_fact","note":"Kevin suka kopi tubruk"}`, owner); err != nil {
		t.Fatalf("duplicate owner fact: %v", err)
	}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"contact_profile","target_user_id":"123456789","target_name":"Romi (panggilan: Rom)","note":"Teman kampus Kevin, suka bercanda."}`, owner); err != nil {
		t.Fatalf("save contact: %v", err)
	}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"contact_profile","target_user_id":"123456789","target_name":"Romi","note":"sering bahas VR dan machine learning."}`, owner); err != nil {
		t.Fatalf("update contact: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	content := string(raw)
	if !strings.Contains(content, "## Owner Profile (Kevin)") || !strings.Contains(content, "## People & Contacts") {
		t.Fatalf("MEMORY.md sections missing:\n%s", content)
	}
	if strings.Count(content, "Kevin suka kopi tubruk") != 1 {
		t.Errorf("owner fact should not duplicate:\n%s", content)
	}
	expectedLine := "- [UserID: 123456789] **Romi** (panggilan: Rom): Teman kampus Kevin, suka bercanda; sering bahas VR dan machine learning."
	if strings.Count(content, "[UserID: 123456789]") != 1 {
		t.Errorf("contact should not duplicate:\n%s", content)
	}
	if !strings.Contains(content, expectedLine) {
		t.Errorf("contact line not merged as expected:\n%s", content)
	}
}

func TestMemorySaveGuestRestrictions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "MEMORY.md")
	profile := memory.NewProfileStore(path)
	registry := NewRegistry(nil)
	registry.SetProfileStore(profile)

	guest := ExecuteOptions{IsOwner: false, UserID: "222", UserName: "Budi"}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"contact_profile","target_user_id":"222","target_name":"Budi","note":"Suka main game dan ngobrol santai."}`, guest); err != nil {
		t.Fatalf("guest save own contact: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	if !strings.Contains(string(raw), "- [UserID: 222] **Budi**: Suka main game dan ngobrol santai.") {
		t.Errorf("guest contact not saved:\n%s", raw)
	}

	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"owner_fact","note":"Kevin suka rahasia"}`, guest); err == nil {
		t.Error("guest owner_fact should be rejected")
	}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"category":"contact_profile","target_user_id":"333","target_name":"Orang Lain","note":"Catatan"}`, guest); err == nil {
		t.Error("guest contact for another user should be rejected")
	}
	if _, err := registry.ExecuteIn(ctx, "memory_save", `{"action":"list"}`, guest); err == nil {
		t.Error("guest list should be rejected")
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	if strings.Contains(string(raw), "Kevin suka rahasia") || strings.Contains(string(raw), "Orang Lain") {
		t.Errorf("rejected guest writes leaked into MEMORY.md:\n%s", raw)
	}
}
