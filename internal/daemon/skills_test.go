package daemon

import (
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestSkillsPromptListsRealCapabilitiesAndLimits(t *testing.T) {
	prompt := skillsPrompt()
	for _, expected := range []string{
		"fs_manage",
		"shell_exec",
		"desktop_ctl",
		"caelestia_ctl",
		"Skill Khusus: Caelestia",
		"hl.dsp",
		"memory_save",
		"image_edit",
		"set_wallpaper",
		"vision_look",
		"lyrics_lookup",
		"background_status",
		"model multimodal",
		"screenshot",
		"Wajib dipakai",
		"compare_with",
		"recall",
		"ingatan visual",
		"snapshot layar",
		"otomatis masuk ke voice channel Owner",
		"discord_voice",
		"music_ctl",
		"mcp_list_tools",
		"mcp_call_tool",
		"Owner-only",
	} {
		if !strings.Contains(prompt, expected) {
			t.Errorf("skills prompt missing %q", expected)
		}
	}
	if strings.Contains(strings.ToLower(prompt), "tidak memiliki akses langsung ke mcp wordcraft") {
		t.Error("skills prompt should not contain the stale WordCraft limitation")
	}
}

func TestBuildSystemPromptInjectsSkillsForOwnerOnly(t *testing.T) {
	ownerPrompt := buildSystemPrompt("persona", memory.Session{Name: "uji", ID: "text:1"}, nil, false)
	if !strings.Contains(ownerPrompt, "# Daftar Kemampuan Kiara (Skills)") {
		t.Errorf("owner system prompt missing skills section")
	}
	if !strings.Contains(ownerPrompt, "image_edit") || !strings.Contains(ownerPrompt, "mcp_call_tool") || !strings.Contains(ownerPrompt, "caelestia_ctl") || !strings.Contains(ownerPrompt, "vision_look") {
		t.Errorf("owner system prompt missing capability details")
	}
	if strings.Contains(ownerPrompt, "tidak memiliki akses langsung ke MCP wordcraft") {
		t.Errorf("owner system prompt still contains stale WordCraft limitation")
	}

	guestPrompt := buildSystemPrompt("persona", memory.Session{Name: "uji", ID: "text:2"}, nil, true)
	if strings.Contains(guestPrompt, "# Daftar Kemampuan Kiara (Skills)") {
		t.Errorf("guest system prompt should not include owner skills section")
	}
	if !strings.Contains(guestPrompt, "tidak tersedia untuk Guest") {
		t.Errorf("guest system prompt should retain guest restriction")
	}
}
