package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	caelestiaCommandTimeout = 30 * time.Second
	maxIPCArgumentBytes     = 1000
	maxIPCArguments         = 20
)

type caelestiaArguments struct {
	Action   string   `json:"action"`
	Target   string   `json:"target"`
	Function string   `json:"function"`
	Args     []string `json:"args"`
	Name     string   `json:"name"`
	Flavour  string   `json:"flavour"`
	Mode     string   `json:"mode"`
	Variant  string   `json:"variant"`
	Random   bool     `json:"random"`
	Title    string   `json:"title"`
	Message  string   `json:"message"`
	Icon     string   `json:"icon"`
}

var (
	caelestiaIdentifierPattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	caelestiaSchemeValuePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	caelestiaWorkspacePattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

var caelestiaControlDefinition = llmToolDefinition(
	"caelestia_ctl",
	"Control Caelestia Shell 2.5 (Quickshell) on Hyprland, Owner-only. Actions: ipc (call any "+
		"`qs -c caelestia ipc call <target> <function> [args...]`), drawer_toggle, drawer_open, drawer_close, "+
		"drawer_list, drawer_state, nexus (open control center), lock (lock screen; never unlock), "+
		"toggle_workspace (caelestia toggle: specialws/sysmon/music/communication/todo), wallpaper_current, "+
		"wallpaper_random (optional target directory), scheme_get, scheme_set (name/flavour/mode/variant or random), "+
		"scheme_list (target: names/flavours/modes/variants/all), toast (target level: info/success/warn/error). "+
		"Drawers: bar, osd, session, launcher, dashboard, utilities, sidebar. Use ipc for brightness, audio, "+
		"notifs, gameMode, idleInhibitor, mpris, wallpaper list/set, toaster, and picker.",
	`{
		"type": "object",
		"properties": {
			"action": {"type": "string", "enum": ["ipc", "drawer_toggle", "drawer_open", "drawer_close", "drawer_list", "drawer_state", "nexus", "lock", "toggle_workspace", "wallpaper_current", "wallpaper_random", "scheme_get", "scheme_set", "scheme_list", "toast"], "description": "Caelestia operation."},
			"target": {"type": "string", "description": "IPC target for ipc; drawer name for drawer_*; workspace name for toggle_workspace; optional wallpaper directory for wallpaper_random; scheme list category for scheme_list; toast level for toast; fallback scheme name for scheme_set."},
			"function": {"type": "string", "description": "IPC function name for action ipc, for example toggle, set, get, list, isOpen, enableDnd, toggle, playPause."},
			"args": {"type": "array", "items": {"type": "string"}, "description": "Arguments for the Caelestia IPC function."},
			"name": {"type": "string", "description": "Scheme name for scheme_set."},
			"flavour": {"type": "string", "description": "Scheme flavour for scheme_set, for example mocha."},
			"mode": {"type": "string", "description": "Scheme mode for scheme_set: dark or light."},
			"variant": {"type": "string", "description": "Scheme variant for scheme_set, for example tonalspot, vibrant, expressive, monochrome."},
			"random": {"type": "boolean", "description": "For scheme_set: switch to a random scheme."},
			"title": {"type": "string", "description": "Toast title."},
			"message": {"type": "string", "description": "Toast message."},
			"icon": {"type": "string", "description": "Optional Material icon name for toast."}
		},
		"required": ["action"]
	}`,
)

func (r *Registry) caelestiaControl(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool caelestia_ctl hanya tersedia untuk Owner")
	}
	var arguments caelestiaArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	switch strings.ToLower(strings.TrimSpace(arguments.Action)) {
	case "ipc", "shell_call", "call":
		return caelestiaIPCAction(ctx, arguments)
	case "drawer_toggle", "drawer":
		return caelestiaDrawerAction(ctx, arguments.Target, "toggle")
	case "drawer_open":
		return caelestiaDrawerAction(ctx, arguments.Target, "open")
	case "drawer_close":
		return caelestiaDrawerAction(ctx, arguments.Target, "close")
	case "drawer_list", "list_drawers":
		return caelestiaDrawerList(ctx)
	case "drawer_state", "drawer_is_open":
		return caelestiaDrawerState(ctx, arguments.Target)
	case "nexus", "open_nexus":
		if _, err := caelestiaIPCCall(ctx, "nexus", "open", nil); err != nil {
			return "", err
		}
		return "Nexus Caelestia dibuka.", nil
	case "lock", "lock_screen":
		return caelestiaLock(ctx)
	case "toggle_workspace", "special_workspace":
		return caelestiaToggleWorkspace(ctx, arguments.Target)
	case "wallpaper_current", "get_wallpaper":
		return caelestiaWallpaperCurrent(ctx)
	case "wallpaper_random", "random_wallpaper":
		return caelestiaWallpaperRandom(ctx, options.Cwd, arguments.Target)
	case "scheme_get", "get_scheme":
		return caelestiaSchemeGet(ctx)
	case "scheme_set", "set_scheme":
		return caelestiaSchemeSet(ctx, arguments)
	case "scheme_list", "list_schemes":
		return caelestiaSchemeList(ctx, arguments.Target)
	case "toast", "notify":
		return caelestiaToast(ctx, arguments)
	case "":
		return "", errors.New("action caelestia_ctl wajib diisi: ipc, drawer_toggle, drawer_open, drawer_close, drawer_list, drawer_state, nexus, lock, toggle_workspace, wallpaper_current, wallpaper_random, scheme_get, scheme_set, scheme_list, atau toast")
	default:
		return "", fmt.Errorf("action caelestia_ctl tidak dikenal: %q", arguments.Action)
	}
}

func runCaelestiaCommand(ctx context.Context, binary string, arguments ...string) (string, error) {
	if err := requireBinary(binary); err != nil {
		return "", err
	}
	commandCtx, cancel := context.WithTimeout(ctx, caelestiaCommandTimeout)
	defer cancel()

	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, binary, arguments...)
	command.Stdout = stdout
	command.Stderr = stderr

	err := command.Run()
	output := joinOutput(stdout.String(), stderr.String())
	if commandCtx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("%s melewati batas waktu %s", binary, caelestiaCommandTimeout)
	}
	if commandCtx.Err() != nil {
		return "", commandCtx.Err()
	}
	if err != nil {
		if output == "" {
			output = err.Error()
		}
		return "", fmt.Errorf("%s gagal: %s", binary, output)
	}
	return output, nil
}

func caelestiaIPCCall(ctx context.Context, target, function string, arguments []string) (string, error) {
	target = strings.TrimSpace(target)
	function = strings.TrimSpace(function)
	if target == "" || function == "" {
		return "", errors.New("target dan function wajib diisi untuk IPC Caelestia")
	}
	if !caelestiaIdentifierPattern.MatchString(target) {
		return "", fmt.Errorf("target IPC Caelestia tidak valid: %q", target)
	}
	if !caelestiaIdentifierPattern.MatchString(function) {
		return "", fmt.Errorf("function IPC Caelestia tidak valid: %q", function)
	}
	if len(arguments) > maxIPCArguments {
		return "", fmt.Errorf("terlalu banyak argumen IPC Caelestia (maksimal %d)", maxIPCArguments)
	}
	for _, argument := range arguments {
		if strings.ContainsRune(argument, '\x00') {
			return "", errors.New("argumen IPC Caelestia mengandung karakter NUL")
		}
		if len(argument) > maxIPCArgumentBytes {
			return "", fmt.Errorf("argumen IPC Caelestia terlalu panjang (maksimal %d byte)", maxIPCArgumentBytes)
		}
	}
	commandArguments := []string{"-c", "caelestia", "ipc", "call", target, function}
	commandArguments = append(commandArguments, arguments...)
	output, err := runCaelestiaCommand(ctx, "qs", commandArguments...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

func caelestiaDrawerNames(ctx context.Context) ([]string, error) {
	output, err := caelestiaIPCCall(ctx, "drawers", "list", nil)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			names = append(names, trimmed)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("Caelestia tidak mengembalikan daftar drawer")
	}
	return names, nil
}

func cleanCaelestiaDrawer(ctx context.Context, raw string) (string, error) {
	drawer := strings.ToLower(strings.TrimSpace(raw))
	if drawer == "" {
		return "", errors.New("target drawer wajib diisi (bar, osd, session, launcher, dashboard, utilities, sidebar)")
	}
	names, err := caelestiaDrawerNames(ctx)
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if name == drawer {
			return drawer, nil
		}
	}
	return "", fmt.Errorf("drawer Caelestia tidak dikenal: %q (tersedia: %s)", drawer, strings.Join(names, ", "))
}

func caelestiaDrawerOpenState(ctx context.Context, drawer string) (bool, error) {
	output, err := caelestiaIPCCall(ctx, "drawers", "isOpen", []string{drawer})
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(output)) {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	case "unknown":
		return false, fmt.Errorf("drawer Caelestia tidak dikenal: %q", drawer)
	default:
		return false, fmt.Errorf("status drawer Caelestia tidak dikenali: %q", output)
	}
}

func caelestiaDrawerStatus(open bool) string {
	if open {
		return "terbuka"
	}
	return "tertutup"
}

func caelestiaDrawerList(ctx context.Context) (string, error) {
	names, err := caelestiaDrawerNames(ctx)
	if err != nil {
		return "", err
	}
	return "Drawer Caelestia: " + strings.Join(names, ", "), nil
}

func caelestiaDrawerState(ctx context.Context, rawDrawer string) (string, error) {
	drawer, err := cleanCaelestiaDrawer(ctx, rawDrawer)
	if err != nil {
		return "", err
	}
	open, err := caelestiaDrawerOpenState(ctx, drawer)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("drawer %s: %s", drawer, caelestiaDrawerStatus(open)), nil
}

func caelestiaDrawerAction(ctx context.Context, rawDrawer, mode string) (string, error) {
	drawer, err := cleanCaelestiaDrawer(ctx, rawDrawer)
	if err != nil {
		return "", err
	}
	before, err := caelestiaDrawerOpenState(ctx, drawer)
	if err != nil {
		return "", err
	}
	if mode == "open" && before {
		return fmt.Sprintf("drawer %s sudah terbuka", drawer), nil
	}
	if mode == "close" && !before {
		return fmt.Sprintf("drawer %s sudah tertutup", drawer), nil
	}
	if _, err := caelestiaIPCCall(ctx, "drawers", "toggle", []string{drawer}); err != nil {
		return "", err
	}
	after, err := caelestiaDrawerOpenState(ctx, drawer)
	if err != nil {
		return "", err
	}
	if after == before {
		return fmt.Sprintf("drawer %s tidak berubah (tetap %s); kemungkinan diblokir karena ada jendela fullscreen", drawer, caelestiaDrawerStatus(after)), nil
	}
	if mode == "toggle" {
		return fmt.Sprintf("drawer %s %s", drawer, caelestiaDrawerStatus(after)), nil
	}
	if mode == "open" && !after {
		return fmt.Sprintf("drawer %s gagal dibuka; kemungkinan diblokir karena ada jendela fullscreen", drawer), nil
	}
	if mode == "close" && after {
		return fmt.Sprintf("drawer %s gagal ditutup", drawer), nil
	}
	return fmt.Sprintf("drawer %s %s", drawer, caelestiaDrawerStatus(after)), nil
}

func caelestiaIPCAction(ctx context.Context, arguments caelestiaArguments) (string, error) {
	output, err := caelestiaIPCCall(ctx, arguments.Target, arguments.Function, arguments.Args)
	if err != nil {
		return "", err
	}
	if output == "" {
		return fmt.Sprintf("IPC Caelestia %s.%s dijalankan", strings.TrimSpace(arguments.Target), strings.TrimSpace(arguments.Function)), nil
	}
	return output, nil
}

func caelestiaLock(ctx context.Context) (string, error) {
	output, err := caelestiaIPCCall(ctx, "lock", "isLocked", nil)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(strings.TrimSpace(output), "true") || strings.TrimSpace(output) == "1" {
		return "Layar sudah terkunci.", nil
	}
	if _, err := caelestiaIPCCall(ctx, "lock", "lock", nil); err != nil {
		return "", err
	}
	return "Layar dikunci melalui Caelestia. Hanya Kevin yang dapat membukanya dengan kata sandi.", nil
}

func caelestiaToggleWorkspace(ctx context.Context, rawTarget string) (string, error) {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		target = "specialws"
	}
	if !caelestiaWorkspacePattern.MatchString(target) {
		return "", fmt.Errorf("nama special workspace tidak valid: %q", target)
	}
	if _, err := runCaelestiaCommand(ctx, "caelestia", "toggle", target); err != nil {
		return "", err
	}
	return "Special workspace ditoggle melalui Caelestia: " + target + " (aplikasi terkait dipastikan berjalan).", nil
}

func caelestiaWallpaperCurrent(ctx context.Context) (string, error) {
	output, err := runCaelestiaCommand(ctx, "caelestia", "wallpaper")
	if err != nil {
		return "", err
	}
	current := strings.TrimSpace(output)
	if current == "" || strings.Contains(strings.ToLower(current), "no wallpaper set") {
		return "Belum ada wallpaper yang terpasang.", nil
	}
	return "Wallpaper aktif: " + current, nil
}

func caelestiaWallpaperRandom(ctx context.Context, cwd, rawTarget string) (string, error) {
	commandArguments := []string{"wallpaper", "-r"}
	if target := strings.TrimSpace(rawTarget); target != "" {
		resolved, err := resolveUserPath(cwd, target)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("direktori wallpaper tidak ditemukan: %w", err)
		}
		if !info.IsDir() {
			return "", errors.New("target wallpaper_random harus berupa direktori")
		}
		commandArguments = append(commandArguments, resolved)
	}
	output, err := runCaelestiaCommand(ctx, "caelestia", commandArguments...)
	if err != nil {
		return "", err
	}
	current, currentErr := caelestiaWallpaperCurrent(ctx)
	if currentErr != nil {
		if detail := strings.TrimSpace(output); detail != "" {
			return "Wallpaper diganti acak.\n" + detail, nil
		}
		return "Wallpaper diganti acak.", nil
	}
	return "Wallpaper diganti acak. " + current, nil
}

func caelestiaSchemeSummary(ctx context.Context) (string, error) {
	output, err := runCaelestiaCommand(ctx, "caelestia", "scheme", "get", "-n", "-f", "-m", "-v")
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) >= 4 {
		return fmt.Sprintf("name=%s, flavour=%s, mode=%s, variant=%s", lines[0], lines[1], lines[2], lines[3]), nil
	}
	return strings.Join(lines, ", "), nil
}

func caelestiaSchemeGet(ctx context.Context) (string, error) {
	summary, err := caelestiaSchemeSummary(ctx)
	if err != nil {
		return "", err
	}
	if summary == "" {
		return "Skema Caelestia tidak mengembalikan data.", nil
	}
	return "Skema Caelestia aktif: " + summary, nil
}

func caelestiaSchemeList(ctx context.Context, rawTarget string) (string, error) {
	target := strings.ToLower(strings.TrimSpace(rawTarget))
	if target == "" {
		target = "names"
	}
	if target == "all" {
		parts := make([]string, 0, 4)
		for _, item := range []string{"names", "flavours", "modes", "variants"} {
			part, err := caelestiaSchemeList(ctx, item)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, "\n"), nil
	}
	flags := map[string]string{
		"names":    "-n",
		"flavours": "-f",
		"modes":    "-m",
		"variants": "-v",
	}
	flag, ok := flags[target]
	if !ok {
		return "", fmt.Errorf("kategori scheme_list tidak dikenal: %q (gunakan names, flavours, modes, variants, atau all)", rawTarget)
	}
	output, err := runCaelestiaCommand(ctx, "caelestia", "scheme", "list", flag)
	if err != nil {
		return "", err
	}
	values := make([]string, 0)
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			values = append(values, trimmed)
		}
	}
	if len(values) == 0 {
		return "", fmt.Errorf("caelestia scheme list %s tidak mengembalikan data", target)
	}
	return target + ": " + strings.Join(values, ", "), nil
}

func caelestiaSchemeSet(ctx context.Context, arguments caelestiaArguments) (string, error) {
	name := strings.TrimSpace(arguments.Name)
	flavour := strings.TrimSpace(arguments.Flavour)
	mode := strings.ToLower(strings.TrimSpace(arguments.Mode))
	variant := strings.ToLower(strings.TrimSpace(arguments.Variant))
	target := strings.TrimSpace(arguments.Target)
	random := arguments.Random || strings.EqualFold(target, "random")
	if random {
		if _, err := runCaelestiaCommand(ctx, "caelestia", "scheme", "set", "--random"); err != nil {
			return "", err
		}
	} else {
		if name == "" && target != "" {
			name = target
		}
		if name == "" && flavour == "" && mode == "" && variant == "" {
			return "", errors.New("isi name, flavour, mode, atau variant (atau random=true) untuk scheme_set")
		}
		for field, value := range map[string]string{"name": name, "flavour": flavour, "variant": variant} {
			if value == "" {
				continue
			}
			if !caelestiaSchemeValuePattern.MatchString(value) {
				return "", fmt.Errorf("%s scheme tidak valid: %q", field, value)
			}
		}
		if mode != "" && mode != "dark" && mode != "light" {
			return "", fmt.Errorf("mode scheme tidak valid: %q (gunakan dark atau light)", arguments.Mode)
		}
		commandArguments := []string{"scheme", "set"}
		if name != "" {
			commandArguments = append(commandArguments, "--name", name)
		}
		if flavour != "" {
			commandArguments = append(commandArguments, "--flavour", flavour)
		}
		if mode != "" {
			commandArguments = append(commandArguments, "--mode", mode)
		}
		if variant != "" {
			commandArguments = append(commandArguments, "--variant", variant)
		}
		if _, err := runCaelestiaCommand(ctx, "caelestia", commandArguments...); err != nil {
			return "", err
		}
	}
	summary, err := caelestiaSchemeSummary(ctx)
	if err != nil || summary == "" {
		return "Skema Caelestia diperbarui.", nil
	}
	return "Skema Caelestia diperbarui. " + summary, nil
}

func caelestiaToast(ctx context.Context, arguments caelestiaArguments) (string, error) {
	level := strings.ToLower(strings.TrimSpace(arguments.Target))
	if level == "" {
		level = "info"
	}
	levelFunction := map[string]string{
		"info":    "info",
		"success": "success",
		"warn":    "warn",
		"warning": "warn",
		"error":   "error",
	}[level]
	if levelFunction == "" {
		return "", fmt.Errorf("level toast tidak dikenal: %q (gunakan info, success, warn, atau error)", arguments.Target)
	}
	title := strings.TrimSpace(arguments.Title)
	message := strings.TrimSpace(arguments.Message)
	if title == "" || message == "" {
		return "", errors.New("title dan message wajib diisi untuk toast")
	}
	if len(title) > maxIPCArgumentBytes || len(message) > maxIPCArgumentBytes {
		return "", errors.New("title atau message toast terlalu panjang")
	}
	icon := strings.TrimSpace(arguments.Icon)
	if icon == "" {
		icon = map[string]string{
			"info":    "info",
			"success": "check_circle",
			"warn":    "warning",
			"error":   "error",
		}[levelFunction]
	}
	if len(icon) > maxIPCArgumentBytes {
		return "", errors.New("icon toast terlalu panjang")
	}
	if _, err := caelestiaIPCCall(ctx, "toaster", levelFunction, []string{title, message, icon}); err != nil {
		return "", err
	}
	return fmt.Sprintf("Toast %s ditampilkan: %s — %s", levelFunction, title, message), nil
}
