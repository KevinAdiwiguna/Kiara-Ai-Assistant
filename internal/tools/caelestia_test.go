package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaelestiaControlValidation(t *testing.T) {
	registry := NewRegistry(nil)
	cwd := t.TempDir()
	cases := []string{
		`{}`,
		`{"action":"terbang"}`,
		`{"action":"ipc"}`,
		`{"action":"ipc","target":"drawers","function":"toggle;bad"}`,
		`{"action":"ipc","target":"bad target","function":"list"}`,
		`{"action":"drawer_open"}`,
		`{"action":"scheme_set"}`,
		`{"action":"scheme_set","mode":"ungu"}`,
		`{"action":"scheme_set","name":"bad name"}`,
		`{"action":"scheme_list","target":"warna"}`,
		`{"action":"toast","title":"Hai"}`,
		`{"action":"toast","target":"unknown","title":"Hai","message":"Isi"}`,
		`{"action":"toggle_workspace","target":"bad;name"}`,
		`{"action":"wallpaper_random","target":"tidak-ada-direktori"}`,
	}
	for _, arguments := range cases {
		if _, err := registry.Execute(context.Background(), "caelestia_ctl", arguments, cwd); err == nil {
			t.Errorf("expected error for %s", arguments)
		}
	}
}

func TestCaelestiaControlRejectsGuest(t *testing.T) {
	registry := NewRegistry(nil)
	_, err := registry.ExecuteIn(context.Background(), "caelestia_ctl", `{"action":"lock"}`, ExecuteOptions{Cwd: t.TempDir(), IsOwner: false})
	if err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only error, got %v", err)
	}
}

func TestCaelestiaControlReportsMissingBinaries(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	if _, err := registry.Execute(context.Background(), "caelestia_ctl", `{"action":"ipc","target":"drawers","function":"list"}`, cwd); err == nil {
		t.Fatal("expected missing qs error")
	} else if !strings.Contains(err.Error(), "qs") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := registry.Execute(context.Background(), "caelestia_ctl", `{"action":"wallpaper_current"}`, cwd); err == nil {
		t.Fatal("expected missing caelestia error")
	} else if !strings.Contains(err.Error(), "caelestia") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := registry.Execute(context.Background(), "caelestia_ctl", `{"action":"toggle_workspace","target":"music"}`, cwd); err == nil {
		t.Fatal("expected missing caelestia error")
	} else if !strings.Contains(err.Error(), "caelestia") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestCaelestiaDrawersIPCAndToastWithFakeQs(t *testing.T) {
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "qs.log")
	statePath := filepath.Join(t.TempDir(), "drawer-state")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$QS_LOG"
if [ "$1" = "-c" ] && [ "$2" = "caelestia" ] && [ "$3" = "ipc" ] && [ "$4" = "call" ]; then
  target="$5"
  func="$6"
  if [ "$target" = "drawers" ]; then
    case "$func" in
      list)
        printf 'bar\nlauncher\nsidebar\n'
        ;;
      isOpen)
        if [ -f "$DRAWER_STATE" ]; then
          IFS= read -r value < "$DRAWER_STATE"
          printf '%s' "$value"
        else
          printf '0'
        fi
        ;;
      toggle)
        current=0
        if [ -f "$DRAWER_STATE" ]; then
          IFS= read -r current < "$DRAWER_STATE"
        fi
        if [ "$current" = "1" ]; then
          printf '0' > "$DRAWER_STATE"
        else
          printf '1' > "$DRAWER_STATE"
        fi
        printf 'ok'
        ;;
    esac
    exit 0
  fi
  if [ "$target" = "lock" ] && [ "$func" = "isLocked" ]; then
    printf 'false'
    exit 0
  fi
  printf 'ok'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(filepath.Join(binDir, "qs"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake qs: %v", err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("QS_LOG", logPath)
	t.Setenv("DRAWER_STATE", statePath)
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	run := func(arguments string) string {
		t.Helper()
		output, err := registry.Execute(context.Background(), "caelestia_ctl", arguments, cwd)
		if err != nil {
			t.Fatalf("execute %s: %v", arguments, err)
		}
		return output
	}

	if output := run(`{"action":"drawer_list"}`); !strings.Contains(output, "launcher") || !strings.Contains(output, "sidebar") {
		t.Fatalf("unexpected drawer list: %s", output)
	}
	if output := run(`{"action":"drawer_open","target":"launcher"}`); !strings.Contains(output, "terbuka") {
		t.Fatalf("unexpected drawer open: %s", output)
	}
	if output := run(`{"action":"drawer_open","target":"launcher"}`); !strings.Contains(output, "sudah terbuka") {
		t.Fatalf("unexpected idempotent drawer open: %s", output)
	}
	if output := run(`{"action":"drawer_state","target":"launcher"}`); !strings.Contains(output, "terbuka") {
		t.Fatalf("unexpected drawer state: %s", output)
	}
	if output := run(`{"action":"drawer_close","target":"launcher"}`); !strings.Contains(output, "tertutup") {
		t.Fatalf("unexpected drawer close: %s", output)
	}
	if output := run(`{"action":"drawer_toggle","target":"launcher"}`); !strings.Contains(output, "terbuka") {
		t.Fatalf("unexpected drawer toggle: %s", output)
	}
	if _, err := registry.Execute(context.Background(), "caelestia_ctl", `{"action":"drawer_state","target":"osd"}`, cwd); err == nil || !strings.Contains(err.Error(), "tidak dikenal") {
		t.Fatalf("expected unknown drawer error, got %v", err)
	}
	if output := run(`{"action":"nexus"}`); !strings.Contains(output, "Nexus") {
		t.Fatalf("unexpected nexus output: %s", output)
	}
	if output := run(`{"action":"lock"}`); !strings.Contains(output, "dikunci") {
		t.Fatalf("unexpected lock output: %s", output)
	}
	if output := run(`{"action":"ipc","target":"notifs","function":"enableDnd"}`); output != "ok" {
		t.Fatalf("unexpected ipc output: %s", output)
	}
	if output := run(`{"action":"toast","target":"success","title":"Hai","message":"Selesai"}`); !strings.Contains(output, "Toast success") {
		t.Fatalf("unexpected toast output: %s", output)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read qs log: %v", err)
	}
	logged := string(raw)
	for _, expected := range []string{
		"-c caelestia ipc call drawers list",
		"-c caelestia ipc call drawers toggle launcher",
		"-c caelestia ipc call nexus open",
		"-c caelestia ipc call lock lock",
		"-c caelestia ipc call notifs enableDnd",
		"-c caelestia ipc call toaster success Hai Selesai check_circle",
	} {
		if !strings.Contains(logged, expected) {
			t.Errorf("qs log missing %q:\n%s", expected, logged)
		}
	}
}

func TestCaelestiaSchemeWallpaperAndWorkspaceWithFakeCLI(t *testing.T) {
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "caelestia.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$CAELESTIA_LOG"
case "$1 $2" in
  "wallpaper ")
    printf '/home/kevin/Pictures/Wallpapers/kiara-final.jpg\n'
    ;;
  "wallpaper -r")
    ;;
  "scheme get")
    printf 'catppuccin\nmocha\ndark\ntonalspot\n'
    ;;
  "scheme list")
    printf 'catppuccin\nnord\n'
    ;;
  "scheme set")
    ;;
  "toggle "*)
    ;;
  *)
    printf 'unexpected args: %s\n' "$*" >&2
    exit 1
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "caelestia"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake caelestia: %v", err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("CAELESTIA_LOG", logPath)
	registry := NewRegistry(nil)
	cwd := t.TempDir()
	wallpaperDir := t.TempDir()

	run := func(arguments, wantOutput string) {
		t.Helper()
		output, err := registry.Execute(context.Background(), "caelestia_ctl", arguments, cwd)
		if err != nil {
			t.Fatalf("execute %s: %v", arguments, err)
		}
		if wantOutput != "" && !strings.Contains(output, wantOutput) {
			t.Fatalf("output for %s missing %q: %s", arguments, wantOutput, output)
		}
	}

	run(`{"action":"wallpaper_current"}`, "kiara-final.jpg")
	run(`{"action":"wallpaper_random","target":"`+wallpaperDir+`"}`, "Wallpaper diganti acak")
	run(`{"action":"scheme_get"}`, "catppuccin")
	run(`{"action":"scheme_list","target":"names"}`, "catppuccin, nord")
	run(`{"action":"scheme_list","target":"all"}`, "variants:")
	run(`{"action":"scheme_set","name":"nord","mode":"light"}`, "Skema Caelestia diperbarui")
	run(`{"action":"scheme_set","random":true}`, "Skema Caelestia diperbarui")
	run(`{"action":"toggle_workspace","target":"music"}`, "music")

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read caelestia log: %v", err)
	}
	logged := string(raw)
	for _, expected := range []string{
		"wallpaper\n",
		"wallpaper -r " + wallpaperDir,
		"scheme get -n -f -m -v",
		"scheme list -n",
		"scheme set --name nord --mode light",
		"scheme set --random",
		"toggle music",
	} {
		if !strings.Contains(logged, expected) {
			t.Errorf("caelestia log missing %q:\n%s", expected, logged)
		}
	}
}
