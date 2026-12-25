package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestDefinitionsAreValid(t *testing.T) {
	registry := NewRegistry(nil)
	definitions := registry.Definitions()

	expected := []string{"fs_manage", "shell_exec", "desktop_ctl", "caelestia_ctl", "vision_look", "lyrics_lookup", "background_status", "memory_save", "image_edit", "set_wallpaper"}
	if len(definitions) != len(expected) {
		t.Fatalf("expected %d tools, got %d", len(expected), len(definitions))
	}

	seen := make(map[string]bool)
	for _, definition := range definitions {
		if definition.Type != "function" {
			t.Errorf("tool %s has unexpected type %q", definition.Function.Name, definition.Type)
		}
		if strings.TrimSpace(definition.Function.Description) == "" {
			t.Errorf("tool %s has empty description", definition.Function.Name)
		}
		var schema map[string]any
		if err := json.Unmarshal(definition.Function.Parameters, &schema); err != nil {
			t.Errorf("tool %s has invalid schema: %v", definition.Function.Name, err)
		}
		if schema["type"] != "object" {
			t.Errorf("tool %s schema should be an object", definition.Function.Name)
		}
		seen[definition.Function.Name] = true
	}

	for _, name := range expected {
		if !seen[name] {
			t.Errorf("missing tool definition %s", name)
		}
	}
}

func TestShellExecDescriptionRequiresOpenCodeBackground(t *testing.T) {
	registry := NewRegistry(nil)
	for _, definition := range registry.Definitions() {
		if definition.Function.Name != "shell_exec" {
			continue
		}
		description := definition.Function.Description
		for _, expected := range []string{"opencode run", "background: true", "nohup", "setsid"} {
			if !strings.Contains(description, expected) {
				t.Errorf("shell_exec description missing %q", expected)
			}
		}
		return
	}
	t.Fatal("shell_exec definition not found")
}

func TestRegistryRejectsUnknownTool(t *testing.T) {
	registry := NewRegistry(nil)
	_, err := registry.Execute(context.Background(), "shell_root", `{}`, t.TempDir())
	if err == nil {
		t.Fatal("expected unknown tool error")
	}
	if !strings.Contains(err.Error(), "tidak dikenal") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRegistryHandlesMissingArguments(t *testing.T) {
	registry := NewRegistry(nil)
	for _, name := range []string{"fs_manage", "shell_exec", "desktop_ctl", "caelestia_ctl", "vision_look", "lyrics_lookup", "background_status", "memory_save", "image_edit", "set_wallpaper"} {
		if _, err := registry.Execute(context.Background(), name, "", t.TempDir()); err == nil {
			t.Errorf("expected error for %s without arguments", name)
		}
	}
}

func TestMemorySavePersistsFact(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	store := memory.NewStore(database)
	registry := NewRegistry(store)

	output, err := registry.Execute(ctx, "memory_save", `{"fact":"pengguna memakai CachyOS","category":"environment"}`, t.TempDir())
	if err != nil {
		t.Fatalf("memory save: %v", err)
	}
	if !strings.Contains(output, "CachyOS") {
		t.Errorf("unexpected output: %s", output)
	}

	memories, err := store.Memories(ctx, 10)
	if err != nil {
		t.Fatalf("load memories: %v", err)
	}
	if len(memories) != 1 {
		t.Fatalf("expected one memory, got %d", len(memories))
	}
	if memories[0].Fact != "pengguna memakai CachyOS" || memories[0].Category != "environment" {
		t.Errorf("unexpected memory: %+v", memories[0])
	}

	if _, err := registry.Execute(ctx, "memory_save", `{"fact":"   "}`, t.TempDir()); err == nil {
		t.Error("expected error for empty fact")
	}

	withoutStore := NewRegistry(nil)
	if _, err := withoutStore.Execute(ctx, "memory_save", `{"fact":"apa saja"}`, t.TempDir()); err == nil {
		t.Error("expected error without memory store")
	}
}

func TestMemorySearchAndList(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	store := memory.NewStore(database)
	registry := NewRegistry(store)

	if _, err := registry.Execute(ctx, "memory_save", `{"action":"save","fact":"suka kopi tubruk","category":"preference"}`, t.TempDir()); err != nil {
		t.Fatalf("save first: %v", err)
	}
	if _, err := registry.Execute(ctx, "memory_save", `{"action":"save","fact":"memakai Hyprland","category":"environment"}`, t.TempDir()); err != nil {
		t.Fatalf("save second: %v", err)
	}

	output, err := registry.Execute(ctx, "memory_save", `{"action":"list"}`, t.TempDir())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(output, "kopi tubruk") || !strings.Contains(output, "Hyprland") {
		t.Errorf("list output missing facts: %s", output)
	}

	output, err = registry.Execute(ctx, "memory_save", `{"action":"search","query":"kopi"}`, t.TempDir())
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !strings.Contains(output, "kopi tubruk") || strings.Contains(output, "Hyprland") {
		t.Errorf("search output unexpected: %s", output)
	}
}
