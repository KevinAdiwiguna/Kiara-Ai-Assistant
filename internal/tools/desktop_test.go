package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopControlValidation(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	cases := []string{
		`{}`,
		`{"action":"terbang"}`,
		`{"action":"open_url"}`,
		`{"action":"open_url","target":"tidak-ada.txt"}`,
		`{"action":"clip_write"}`,
		`{"action":"workspace","workspace":0}`,
		`{"action":"workspace","workspace":-3}`,
		`{"action":"window_focus"}`,
		`{"action":"window_resize","width":100,"height":0}`,
		`{"action":"window_resize","width":0,"height":100}`,
		`{"action":"window_fullscreen","mode":"aneh"}`,
		`{"action":"monitor_dpms"}`,
		`{"action":"rename_workspace","target":"1"}`,
		`{"action":"move_workspace","target":"1"}`,
	}
	for _, arguments := range cases {
		if _, err := registry.Execute(ctx, "desktop_ctl", arguments, cwd); err == nil {
			t.Errorf("expected error for %s", arguments)
		}
	}
}

func TestDesktopControlRequiresHyprlandSignature(t *testing.T) {
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	registry := NewRegistry(nil)

	cases := []string{
		`{"action":"launch","target":"kitty"}`,
		`{"action":"workspace","workspace":2}`,
		`{"action":"window_focus","target":"kitty"}`,
		`{"action":"list_windows"}`,
		`{"action":"move_workspace","target":"2","monitor":"eDP-1"}`,
	}
	for _, arguments := range cases {
		_, err := registry.Execute(context.Background(), "desktop_ctl", arguments, t.TempDir())
		if err == nil {
			t.Fatalf("expected error for %s", arguments)
		}
		if !strings.Contains(err.Error(), "HYPRLAND_INSTANCE_SIGNATURE") {
			t.Errorf("unexpected error for %s: %v", arguments, err)
		}
	}
}

func TestDesktopControlReportsMissingBinaries(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test-signature")
	registry := NewRegistry(nil)

	if _, err := registry.Execute(context.Background(), "desktop_ctl", `{"action":"clip_read"}`, t.TempDir()); err == nil {
		t.Fatal("expected missing wl-paste error")
	} else if !strings.Contains(err.Error(), "wl-paste") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := registry.Execute(context.Background(), "desktop_ctl", `{"action":"clip_write","text":"halo"}`, t.TempDir()); err == nil {
		t.Fatal("expected missing wl-copy error")
	} else if !strings.Contains(err.Error(), "wl-copy") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := registry.Execute(context.Background(), "desktop_ctl", `{"action":"launch","target":"kitty"}`, t.TempDir()); err == nil {
		t.Fatal("expected missing hyprctl error")
	} else if !strings.Contains(err.Error(), "hyprctl") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDesktopOpenResolvesLocalFile(t *testing.T) {
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	path := filepath.Join(cwd, "dokumen.txt")
	if err := os.WriteFile(path, []byte("isi"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	binDir := t.TempDir()
	fakeOpen := filepath.Join(binDir, "xdg-open")
	if err := os.WriteFile(fakeOpen, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake xdg-open: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	output, err := registry.Execute(context.Background(), "desktop_ctl", `{"action":"open_url","target":"dokumen.txt"}`, cwd)
	if err != nil {
		if strings.Contains(err.Error(), "xdg-open tidak ditemukan") {
			t.Skip("xdg-open is not installed in this environment")
		}
		t.Fatalf("open local file: %v", err)
	}
	if !strings.Contains(output, path) {
		t.Errorf("expected resolved path in output: %s", output)
	}
}

func TestIsDesktopURL(t *testing.T) {
	valid := []string{
		"https://example.com",
		"http://localhost:8080/halo",
		"mailto:kevin@example.com",
		"file:///home/kevin/catatan.txt",
	}
	for _, target := range valid {
		if !isDesktopURL(target) {
			t.Errorf("expected URL: %s", target)
		}
	}

	invalid := []string{
		"catatan.txt",
		"./relatif",
		"/home/kevin/berkas.txt",
		"javascript:alert(1)",
		"",
	}
	for _, target := range invalid {
		if isDesktopURL(target) {
			t.Errorf("expected non-URL: %s", target)
		}
	}
}

func TestDesktopControlRejectsGuest(t *testing.T) {
	registry := NewRegistry(nil)
	_, err := registry.ExecuteIn(context.Background(), "desktop_ctl", `{"action":"list_windows"}`, ExecuteOptions{Cwd: t.TempDir(), IsOwner: false})
	if err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only error, got %v", err)
	}
}

func TestLuaQuoteEscapesString(t *testing.T) {
	input := "brave --profile \"x\" \\ path\nline\tend"
	want := `"brave --profile \"x\" \\ path\nline\tend"`
	if got := luaQuote(input); got != want {
		t.Fatalf("luaQuote mismatch:\n got: %s\nwant: %s", got, want)
	}
	if got := luaQuote("\x01"); got != `"\001"` {
		t.Fatalf("control character quote mismatch: %s", got)
	}
}

func TestDesktopControlUsesHyprlandLuaDispatchAndQueries(t *testing.T) {
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "dispatch.log")
	script := `#!/bin/sh
case "$1" in
  clients)
    printf '%s' '[{"address":"0xaaa","class":"brave-browser","title":"Docs - Brave","workspace":{"name":"2"},"monitor":0,"pid":123,"floating":false,"fullscreen":0,"focusHistoryID":1,"size":[800,600],"at":[10,10]},{"address":"0xbbb","class":"kitty","title":"Terminal","workspace":{"name":"3"},"monitor":0,"pid":456,"floating":true,"fullscreen":0,"focusHistoryID":0,"size":[900,700],"at":[20,20]}]'
    ;;
  activewindow)
    printf '%s' '{"address":"0xbbb","class":"kitty","title":"Terminal","workspace":{"name":"3"},"monitor":0,"pid":456,"floating":true,"fullscreen":0,"focusHistoryID":0,"size":[900,700],"at":[20,20]}'
    ;;
  activeworkspace)
    printf '%s' '{"id":2,"name":"2"}'
    ;;
  workspaces)
    printf '%s' '[{"id":2,"name":"2","type":"normal","monitor":"eDP-1","windows":1,"hasfullscreen":false,"lastwindowtitle":"Docs","ispersistent":false,"tiledLayout":"dwindle"}]'
    ;;
  monitors)
    printf '%s' '[{"id":0,"name":"eDP-1","width":1920,"height":1080,"x":0,"y":0,"scale":1,"refreshRate":60,"focused":true,"dpmsStatus":true,"mirrorOf":"","activeWorkspace":{"id":2,"name":"2"},"specialWorkspace":{"id":0,"name":""}}]'
    ;;
  dispatch)
    printf '%s' "$2" > "$HYPR_LOG"
    printf 'ok\n'
    ;;
  *)
    printf 'unexpected args: %s\n' "$*" >&2
    exit 1
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "hyprctl"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake hyprctl: %v", err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
	t.Setenv("HYPR_LOG", logPath)
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	run := func(arguments, wantExpression, wantOutput string) {
		t.Helper()
		output, err := registry.Execute(context.Background(), "desktop_ctl", arguments, cwd)
		if err != nil {
			t.Fatalf("execute %s: %v", arguments, err)
		}
		if wantExpression != "" {
			raw, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read dispatch log: %v", err)
			}
			if got := string(raw); got != wantExpression {
				t.Fatalf("unexpected dispatch expression for %s:\n got: %s\nwant: %s", arguments, got, wantExpression)
			}
		}
		if wantOutput != "" && !strings.Contains(output, wantOutput) {
			t.Fatalf("output for %s missing %q: %s", arguments, wantOutput, output)
		}
	}

	run(`{"action":"workspace","target":"2"}`, `hl.dsp.focus({ workspace = "2" })`, "workspace Hyprland: 2")
	run(`{"action":"launch","target":"kitty -e \"sh\""}`, `hl.dsp.exec_cmd("kitty -e \"sh\"")`, "aplikasi dijalankan")
	run(`{"action":"window_focus","target":"kitty"}`, `hl.dsp.focus({ window = "address:0xbbb" })`, "kitty")
	run(`{"action":"window_focus","target":"left"}`, `hl.dsp.focus({ direction = "left" })`, "arah left")
	run(`{"action":"window_focus","target":"next"}`, `hl.dsp.window.cycle_next({ next = true })`, "berikutnya")
	run(`{"action":"window_focus","target":"last"}`, `hl.dsp.focus({ last = true })`, "sebelumnya")
	run(`{"action":"window_move","target":"3","window":"brave"}`, `hl.dsp.window.move({ workspace = "3", window = "address:0xaaa" })`, "workspace 3")
	run(`{"action":"window_move","target":"3","window":"brave","silent":true}`, `hl.dsp.window.move({ workspace = "3", window = "address:0xaaa", follow = false })`, "tanpa mengikuti fokus")
	run(`{"action":"window_move","target":"left"}`, `hl.dsp.window.move({ direction = "left" })`, "arah left")
	run(`{"action":"window_resize","width":1280,"height":720,"window":"term"}`, `hl.dsp.window.resize({ x = 1280, y = 720, relative = false, window = "address:0xbbb" })`, "1280x720")
	run(`{"action":"window_fullscreen","state":true}`, `hl.dsp.window.fullscreen({ action = "set" })`, "fullscreen diaktifkan")
	run(`{"action":"window_fullscreen","state":false,"mode":"maximized","window":"brave"}`, `hl.dsp.window.fullscreen({ action = "unset", mode = "maximized", window = "address:0xaaa" })`, "dinonaktifkan")
	run(`{"action":"window_close","window":"brave"}`, `hl.dsp.window.close({ window = "address:0xaaa" })`, "permintaan tutup")
	run(`{"action":"focus_monitor","target":"eDP-1"}`, `hl.dsp.focus({ monitor = "eDP-1" })`, "eDP-1")
	run(`{"action":"special_workspace","target":"special:todo"}`, `hl.dsp.workspace.toggle_special("todo")`, "todo")
	run(`{"action":"rename_workspace","target":"2","name":"web"}`, `hl.dsp.workspace.rename({ workspace = "2", name = "web" })`, "web")
	run(`{"action":"move_workspace","target":"2","monitor":"eDP-1"}`, `hl.dsp.workspace.move({ workspace = "2", monitor = "eDP-1" })`, "eDP-1")
	run(`{"action":"monitor_dpms","state":false,"monitor":"eDP-1"}`, `hl.dsp.dpms({ action = "disable", monitor = "eDP-1" })`, "dimatikan")

	run(`{"action":"list_windows"}`, "", "[AKTIF]")
	run(`{"action":"list_windows"}`, "", "brave-browser")
	run(`{"action":"list_workspaces"}`, "", "Workspace aktif: 2")
	run(`{"action":"active_window"}`, "", "Terminal")
	run(`{"action":"list_monitors"}`, "", "[FOKUS]")
}
