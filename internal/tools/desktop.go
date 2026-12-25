package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	desktopCommandTimeout   = 10 * time.Second
	maxDesktopArgumentBytes = 2000
)

type desktopArguments struct {
	Action    string  `json:"action"`
	Target    string  `json:"target"`
	Workspace int     `json:"workspace"`
	Text      *string `json:"text"`
	Window    string  `json:"window"`
	Silent    bool    `json:"silent"`
	State     *bool   `json:"state"`
	Mode      string  `json:"mode"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Name      string  `json:"name"`
	Monitor   string  `json:"monitor"`
}

type hyprClient struct {
	Address        string `json:"address"`
	Class          string `json:"class"`
	Title          string `json:"title"`
	InitialClass   string `json:"initialClass"`
	InitialTitle   string `json:"initialTitle"`
	Monitor        int    `json:"monitor"`
	Pid            int    `json:"pid"`
	Floating       bool   `json:"floating"`
	Fullscreen     int    `json:"fullscreen"`
	Pinned         bool   `json:"pinned"`
	FocusHistoryID int    `json:"focusHistoryID"`
	At             []int  `json:"at"`
	Size           []int  `json:"size"`
	Workspace      struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"workspace"`
}

type hyprWorkspace struct {
	ID              int    `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	Monitor         string `json:"monitor"`
	Windows         int    `json:"windows"`
	HasFullscreen   bool   `json:"hasfullscreen"`
	LastWindowTitle string `json:"lastwindowtitle"`
	IsPersistent    bool   `json:"ispersistent"`
	TiledLayout     string `json:"tiledLayout"`
}

type hyprMonitor struct {
	ID              int     `json:"id"`
	Name            string  `json:"name"`
	Description     string  `json:"description"`
	Width           int     `json:"width"`
	Height          int     `json:"height"`
	X               int     `json:"x"`
	Y               int     `json:"y"`
	Scale           float64 `json:"scale"`
	RefreshRate     float64 `json:"refreshRate"`
	Focused         bool    `json:"focused"`
	DPMSStatus      bool    `json:"dpmsStatus"`
	MirrorOf        string  `json:"mirrorOf"`
	ActiveWorkspace struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"activeWorkspace"`
	SpecialWorkspace struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"specialWorkspace"`
}

var desktopControlDefinition = llmToolDefinition(
	"desktop_ctl",
	"Control the Hyprland/Wayland desktop non-interactively (Owner-only). Actions: open_url (xdg-open), "+
		"launch (run an application), workspace (switch workspace), list_workspaces, list_windows, active_window, "+
		"list_monitors, window_focus, window_move, window_resize, window_fullscreen, window_float, window_pin, "+
		"window_center, window_close, window_kill, focus_monitor, special_workspace, rename_workspace, "+
		"move_workspace, monitor_dpms, clip_read (wl-paste), clip_write (wl-copy). Hyprland actions require "+
		"HYPRLAND_INSTANCE_SIGNATURE. Window selectors may be address:0x..., 0x..., class:..., title:..., pid:..., "+
		"or a fuzzy class/title text; omit window to act on the active window.",
	`{
		"type": "object",
		"properties": {
			"action": {"type": "string", "enum": ["open_url", "workspace", "launch", "list_workspaces", "list_windows", "active_window", "list_monitors", "window_focus", "window_move", "window_resize", "window_fullscreen", "window_float", "window_pin", "window_center", "window_close", "window_kill", "focus_monitor", "special_workspace", "rename_workspace", "move_workspace", "monitor_dpms", "clip_read", "clip_write"], "description": "Desktop operation."},
			"target": {"type": "string", "description": "URL or file path for open_url; command for launch; workspace for workspace/window_move/move_workspace; window selector or left/right/up/down/next/prev/last for window_focus (also class/title text); monitor name for focus_monitor; special workspace name for special_workspace; old workspace for rename_workspace; drawer or directory path for specific actions."},
			"workspace": {"type": "integer", "minimum": 1, "description": "Optional workspace number alternative to target for workspace, window_move, or move_workspace."},
			"text": {"type": "string", "description": "Text to place on clipboard for clip_write."},
			"window": {"type": "string", "description": "Optional window selector for window_move, window_resize, window_fullscreen, window_float, window_pin, window_center, window_close, window_kill. Defaults to the active window."},
			"silent": {"type": "boolean", "description": "For window_move: move the window without following/switching focus to the destination workspace."},
			"state": {"type": "boolean", "description": "Explicit on/off state for window_fullscreen and monitor_dpms; omit to toggle fullscreen."},
			"mode": {"type": "string", "enum": ["fullscreen", "maximized"], "description": "Optional fullscreen mode for window_fullscreen."},
			"width": {"type": "integer", "minimum": 1, "description": "New width in pixels for window_resize."},
			"height": {"type": "integer", "minimum": 1, "description": "New height in pixels for window_resize."},
			"name": {"type": "string", "description": "New workspace name for rename_workspace."},
			"monitor": {"type": "string", "description": "Target monitor name for move_workspace."}
		},
		"required": ["action"]
	}`,
)

func (r *Registry) desktopControl(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool desktop_ctl hanya tersedia untuk Owner")
	}
	cwd := options.Cwd
	var arguments desktopArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	switch strings.ToLower(strings.TrimSpace(arguments.Action)) {
	case "open_url", "open":
		return openDesktopTarget(ctx, cwd, arguments.Target)
	case "launch", "launch_app":
		return launchDesktopApp(ctx, arguments.Target)
	case "workspace", "focus_workspace":
		target, err := workspaceTarget(arguments)
		if err != nil {
			return "", err
		}
		return switchWorkspaceTarget(ctx, target)
	case "list_workspaces", "workspaces", "workspace_list":
		return listWorkspaces(ctx)
	case "list_windows", "windows", "window_list":
		return listWindows(ctx)
	case "active_window":
		return activeWindowInfo(ctx)
	case "list_monitors", "monitors", "monitor_list":
		return listMonitors(ctx)
	case "window_focus", "focus_window":
		return focusWindowAction(ctx, arguments)
	case "window_move", "move_window":
		return moveWindowAction(ctx, arguments)
	case "window_resize", "resize_window":
		return resizeWindowAction(ctx, arguments)
	case "window_fullscreen":
		return fullscreenWindowAction(ctx, arguments)
	case "window_float", "toggle_floating":
		return windowAction(ctx, arguments.Window, "float", "toggle floating dikirim untuk")
	case "window_pin":
		return windowAction(ctx, arguments.Window, "pin", "toggle pin dikirim untuk")
	case "window_center":
		return windowAction(ctx, arguments.Window, "center", "permintaan pusatkan dikirim untuk")
	case "window_close":
		return windowAction(ctx, arguments.Window, "close", "permintaan tutup dikirim untuk")
	case "window_kill":
		return windowAction(ctx, arguments.Window, "kill", "SIGKILL dikirim ke")
	case "focus_monitor", "monitor_focus":
		return focusMonitorAction(ctx, arguments.Target)
	case "special_workspace", "toggle_special_workspace":
		return toggleSpecialWorkspaceAction(ctx, arguments.Target)
	case "rename_workspace", "workspace_rename":
		return renameWorkspaceAction(ctx, arguments)
	case "move_workspace", "workspace_move":
		return moveWorkspaceAction(ctx, arguments)
	case "monitor_dpms":
		return monitorDPMSAction(ctx, arguments)
	case "clip_read", "clipboard_read":
		return readClipboard(ctx)
	case "clip_write", "clipboard_write":
		if arguments.Text == nil {
			return "", errors.New("text wajib diisi untuk clip_write")
		}
		return writeClipboard(ctx, *arguments.Text)
	case "":
		return "", errors.New("action desktop_ctl wajib diisi: open_url, workspace, launch, list_workspaces, list_windows, window_focus, window_move, window_resize, window_fullscreen, window_float, window_pin, window_center, window_close, window_kill, focus_monitor, special_workspace, rename_workspace, move_workspace, monitor_dpms, clip_read, atau clip_write")
	default:
		return "", fmt.Errorf("action desktop_ctl tidak dikenal: %q", arguments.Action)
	}
}

func cleanDesktopValue(field, value string) (string, error) {
	cleaned := strings.TrimSpace(value)
	if cleaned == "" {
		return "", fmt.Errorf("%s wajib diisi", field)
	}
	if len(cleaned) > maxDesktopArgumentBytes {
		return "", fmt.Errorf("%s terlalu panjang (maksimal %d byte)", field, maxDesktopArgumentBytes)
	}
	for index := 0; index < len(cleaned); index++ {
		character := cleaned[index]
		if character < 0x20 || character == 0x7f {
			return "", fmt.Errorf("%s mengandung karakter kontrol", field)
		}
	}
	return cleaned, nil
}

func luaQuote(value string) string {
	var builder strings.Builder
	builder.WriteByte('"')
	for index := 0; index < len(value); index++ {
		character := value[index]
		switch character {
		case '\\':
			builder.WriteString(`\\`)
		case '"':
			builder.WriteString(`\"`)
		case '\n':
			builder.WriteString(`\n`)
		case '\r':
			builder.WriteString(`\r`)
		case '\t':
			builder.WriteString(`\t`)
		default:
			if character < 0x20 || character == 0x7f {
				fmt.Fprintf(&builder, "\\%03d", character)
			} else {
				builder.WriteByte(character)
			}
		}
	}
	builder.WriteByte('"')
	return builder.String()
}

func dispatchLua(ctx context.Context, expression, success string) (string, error) {
	output, err := runHyprctl(ctx, "dispatch", expression)
	if err != nil {
		return "", err
	}
	detail := strings.TrimSpace(output)
	if detail != "" && !strings.EqualFold(detail, "ok") {
		return success + "\n" + detail, nil
	}
	return success, nil
}

func openDesktopTarget(ctx context.Context, cwd, rawTarget string) (string, error) {
	target := strings.TrimSpace(rawTarget)
	if strings.TrimSpace(rawTarget) == "" {
		return "", errors.New("target wajib diisi untuk open_url")
	}
	if err := requireBinary("xdg-open"); err != nil {
		return "", err
	}

	resolved := target
	if !isDesktopURL(target) {
		path, err := resolveUserPath(cwd, target)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("berkas tidak ditemukan: %w", err)
		}
		resolved = path
	}

	commandCtx, cancel := context.WithTimeout(ctx, desktopCommandTimeout)
	defer cancel()

	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, "xdg-open", resolved)
	command.Stdout = stdout
	command.Stderr = stderr

	if err := command.Run(); err != nil {
		if commandCtx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("xdg-open melewati batas waktu %s", desktopCommandTimeout)
		}
		if commandCtx.Err() != nil {
			return "", commandCtx.Err()
		}
		message := joinOutput(stdout.String(), stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("xdg-open gagal: %s", message)
	}
	return "dibuka: " + resolved, nil
}

func launchDesktopApp(ctx context.Context, rawTarget string) (string, error) {
	target, err := cleanDesktopValue("target", rawTarget)
	if err != nil {
		return "", errors.New("target wajib diisi untuk launch")
	}
	expression := "hl.dsp.exec_cmd(" + luaQuote(target) + ")"
	return dispatchLua(ctx, expression, "aplikasi dijalankan: "+target)
}

func switchWorkspaceTarget(ctx context.Context, target string) (string, error) {
	target, err := cleanDesktopValue("target workspace", target)
	if err != nil {
		return "", err
	}
	expression := "hl.dsp.focus({ workspace = " + luaQuote(target) + " })"
	return dispatchLua(ctx, expression, "workspace Hyprland: "+target)
}

func workspaceTarget(arguments desktopArguments) (string, error) {
	if target := strings.TrimSpace(arguments.Target); target != "" {
		return cleanDesktopValue("target workspace", target)
	}
	if arguments.Workspace > 0 {
		return strconv.Itoa(arguments.Workspace), nil
	}
	return "", errors.New("target atau workspace positif wajib diisi untuk workspace")
}

func runHyprctlJSON(ctx context.Context, target any, arguments ...string) error {
	output, err := runHyprctl(ctx, arguments...)
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return errors.New("hyprctl mengembalikan output kosong")
	}
	if err := json.Unmarshal([]byte(trimmed), target); err != nil {
		return fmt.Errorf("gagal membaca JSON hyprctl: %w", err)
	}
	return nil
}

func shortenText(value string, limit int) string {
	cleaned := strings.Join(strings.Fields(value), " ")
	runes := []rune(cleaned)
	if limit <= 0 || len(runes) <= limit {
		return cleaned
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func intPair(values []int) string {
	if len(values) < 2 {
		return "?"
	}
	return fmt.Sprintf("%d,%d", values[0], values[1])
}

func formatHyprClient(client hyprClient, active bool) string {
	marker := ""
	if active {
		marker = " [AKTIF]"
	}
	workspace := client.Workspace.Name
	if workspace == "" {
		workspace = "?"
	}
	title := shortenText(client.Title, 80)
	if title == "" {
		title = "(tanpa judul)"
	}
	class := client.Class
	if class == "" {
		class = "?"
	}
	return fmt.Sprintf(
		"- %s%s | ws=%s | monitor=%d | class=%s | floating=%t | fullscreen=%d | pinned=%t | size=%s | pos=%s | pid=%d | title=%s",
		client.Address,
		marker,
		workspace,
		client.Monitor,
		class,
		client.Floating,
		client.Fullscreen,
		client.Pinned,
		intPair(client.Size),
		intPair(client.At),
		client.Pid,
		title,
	)
}

func listWorkspaces(ctx context.Context) (string, error) {
	var workspaces []hyprWorkspace
	if err := runHyprctlJSON(ctx, &workspaces, "workspaces", "-j"); err != nil {
		return "", err
	}
	var active struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	activeName := ""
	if err := runHyprctlJSON(ctx, &active, "activeworkspace", "-j"); err == nil {
		activeName = active.Name
	}
	sort.SliceStable(workspaces, func(first, second int) bool {
		if workspaces[first].ID != workspaces[second].ID {
			if workspaces[first].ID == 0 {
				return false
			}
			if workspaces[second].ID == 0 {
				return true
			}
			return workspaces[first].ID < workspaces[second].ID
		}
		return workspaces[first].Name < workspaces[second].Name
	})
	var builder strings.Builder
	if activeName != "" {
		fmt.Fprintf(&builder, "Workspace aktif: %s (id %d)\n", activeName, active.ID)
	}
	fmt.Fprintf(&builder, "Daftar workspace (%d):\n", len(workspaces))
	for _, workspace := range workspaces {
		id := "-"
		if workspace.ID > 0 {
			id = strconv.Itoa(workspace.ID)
		}
		marker := ""
		if workspace.Name == activeName {
			marker = " [AKTIF]"
		}
		fmt.Fprintf(
			&builder,
			"- %s%s | id=%s | tipe=%s | monitor=%s | jendela=%d | fullscreen=%t | persistent=%t | layout=%s",
			workspace.Name,
			marker,
			id,
			workspace.Type,
			workspace.Monitor,
			workspace.Windows,
			workspace.HasFullscreen,
			workspace.IsPersistent,
			workspace.TiledLayout,
		)
		if title := shortenText(workspace.LastWindowTitle, 60); title != "" {
			fmt.Fprintf(&builder, " | judul terakhir=%s", title)
		}
		builder.WriteByte('\n')
	}
	return strings.TrimRight(builder.String(), "\n"), nil
}

func listWindows(ctx context.Context) (string, error) {
	var clients []hyprClient
	if err := runHyprctlJSON(ctx, &clients, "clients", "-j"); err != nil {
		return "", err
	}
	activeAddress := ""
	var active hyprClient
	if err := runHyprctlJSON(ctx, &active, "activewindow", "-j"); err == nil {
		activeAddress = active.Address
	}
	sort.SliceStable(clients, func(first, second int) bool {
		firstWorkspace := clients[first].Workspace.Name
		secondWorkspace := clients[second].Workspace.Name
		if firstWorkspace != secondWorkspace {
			return firstWorkspace < secondWorkspace
		}
		return clients[first].FocusHistoryID < clients[second].FocusHistoryID
	})
	var builder strings.Builder
	fmt.Fprintf(&builder, "Jendela Hyprland (%d):\n", len(clients))
	for _, client := range clients {
		builder.WriteString(formatHyprClient(client, addressesEqual(client.Address, activeAddress)))
		builder.WriteByte('\n')
	}
	if len(clients) == 0 {
		builder.WriteString("(tidak ada jendela)\n")
	}
	return strings.TrimRight(builder.String(), "\n"), nil
}

func activeWindowInfo(ctx context.Context) (string, error) {
	var client hyprClient
	if err := runHyprctlJSON(ctx, &client, "activewindow", "-j"); err != nil {
		return "", err
	}
	if strings.TrimSpace(client.Address) == "" {
		return "Tidak ada jendela aktif.", nil
	}
	return "Jendela aktif:\n" + formatHyprClient(client, true), nil
}

func listMonitors(ctx context.Context) (string, error) {
	var monitors []hyprMonitor
	if err := runHyprctlJSON(ctx, &monitors, "monitors", "-j"); err != nil {
		return "", err
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "Monitor Hyprland (%d):\n", len(monitors))
	for _, monitor := range monitors {
		focus := ""
		if monitor.Focused {
			focus = " [FOKUS]"
		}
		special := monitor.SpecialWorkspace.Name
		if special == "" {
			special = "-"
		}
		mirror := monitor.MirrorOf
		if mirror == "" {
			mirror = "-"
		}
		fmt.Fprintf(
			&builder,
			"- %s%s | id=%d | %dx%d@%.1fHz | pos=%d,%d | scale=%.2f | mirror=%s | dpms=%t | workspace=%s | special=%s\n",
			monitor.Name,
			focus,
			monitor.ID,
			monitor.Width,
			monitor.Height,
			monitor.RefreshRate,
			monitor.X,
			monitor.Y,
			monitor.Scale,
			mirror,
			monitor.DPMSStatus,
			monitor.ActiveWorkspace.Name,
			special,
		)
	}
	if len(monitors) == 0 {
		builder.WriteString("(tidak ada monitor terdeteksi)\n")
	}
	return strings.TrimRight(builder.String(), "\n"), nil
}

func addressesEqual(first, second string) bool {
	first = strings.TrimSpace(first)
	second = strings.TrimSpace(second)
	return first != "" && second != "" && strings.EqualFold(first, second)
}

func loadHyprClients(ctx context.Context) ([]hyprClient, error) {
	var clients []hyprClient
	if err := runHyprctlJSON(ctx, &clients, "clients", "-j"); err != nil {
		return nil, err
	}
	return clients, nil
}

func activeHyprClient(ctx context.Context) (hyprClient, error) {
	var client hyprClient
	if err := runHyprctlJSON(ctx, &client, "activewindow", "-j"); err != nil {
		return hyprClient{}, err
	}
	return client, nil
}

func clientLabel(client hyprClient) string {
	class := strings.TrimSpace(client.Class)
	if class == "" {
		class = "?"
	}
	title := shortenText(client.Title, 60)
	if title == "" {
		return class
	}
	return class + " — " + title
}

func clientAddressSelector(client hyprClient) string {
	address := strings.TrimSpace(client.Address)
	if strings.HasPrefix(strings.ToLower(address), "address:") {
		return address
	}
	return "address:" + address
}

func findClientByAddress(clients []hyprClient, address string) (hyprClient, bool) {
	for _, client := range clients {
		if strings.EqualFold(client.Address, address) {
			return client, true
		}
	}
	return hyprClient{}, false
}

func resolveWindowSelector(ctx context.Context, rawSelector string) (hyprClient, error) {
	selector, err := cleanDesktopValue("window", rawSelector)
	if err != nil {
		return hyprClient{}, err
	}
	lowered := strings.ToLower(selector)
	clients, err := loadHyprClients(ctx)
	if err != nil {
		return hyprClient{}, err
	}
	if client, found := findClientByAddress(clients, selector); found {
		return client, nil
	}
	if strings.HasPrefix(lowered, "address:") {
		address := strings.TrimSpace(selector[len("address:"):])
		if client, found := findClientByAddress(clients, address); found {
			return client, nil
		}
		return hyprClient{}, fmt.Errorf("jendela dengan alamat %s tidak ditemukan", address)
	}
	if strings.HasPrefix(lowered, "0x") {
		return hyprClient{}, fmt.Errorf("jendela dengan alamat %s tidak ditemukan", selector)
	}
	if lowered == "active" || lowered == "activewindow" || lowered == "aktif" {
		active, err := activeHyprClient(ctx)
		if err != nil {
			return hyprClient{}, err
		}
		if strings.TrimSpace(active.Address) == "" {
			return hyprClient{}, errors.New("tidak ada jendela aktif")
		}
		return active, nil
	}
	if strings.HasPrefix(lowered, "pid:") {
		pidText := strings.TrimSpace(selector[len("pid:"):])
		for _, client := range clients {
			if strconv.Itoa(client.Pid) == pidText {
				return client, nil
			}
		}
		return hyprClient{}, fmt.Errorf("jendela dengan pid %s tidak ditemukan", pidText)
	}
	if strings.HasPrefix(lowered, "regex:") {
		pattern := strings.TrimSpace(selector[len("regex:"):])
		compiled, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			return hyprClient{}, fmt.Errorf("regex jendela tidak valid: %w", err)
		}
		for _, client := range clients {
			if compiled.MatchString(client.Class) || compiled.MatchString(client.Title) || compiled.MatchString(client.InitialClass) || compiled.MatchString(client.InitialTitle) {
				return client, nil
			}
		}
		return hyprClient{}, fmt.Errorf("jendela yang cocok dengan regex %q tidak ditemukan", pattern)
	}

	fieldPrefix := ""
	query := selector
	for _, candidate := range []string{"class:", "title:", "initialclass:", "initialtitle:"} {
		if strings.HasPrefix(lowered, candidate) {
			fieldPrefix = candidate
			query = strings.TrimSpace(selector[len(candidate):])
			break
		}
	}
	if query == "" {
		return hyprClient{}, errors.New("window selector kosong")
	}
	type candidateMatch struct {
		client hyprClient
		rank   int
		order  int
	}
	normalizedQuery := strings.ToLower(query)
	matches := make([]candidateMatch, 0)
	for index, client := range clients {
		class := strings.ToLower(client.Class)
		title := strings.ToLower(client.Title)
		initialClass := strings.ToLower(client.InitialClass)
		initialTitle := strings.ToLower(client.InitialTitle)
		rank := 999
		switch fieldPrefix {
		case "class:":
			if class == normalizedQuery {
				rank = 0
			} else if strings.Contains(class, normalizedQuery) {
				rank = 1
			}
		case "title:":
			if title == normalizedQuery {
				rank = 0
			} else if strings.Contains(title, normalizedQuery) {
				rank = 1
			}
		case "initialclass:":
			if initialClass == normalizedQuery {
				rank = 0
			} else if strings.Contains(initialClass, normalizedQuery) {
				rank = 1
			}
		case "initialtitle:":
			if initialTitle == normalizedQuery {
				rank = 0
			} else if strings.Contains(initialTitle, normalizedQuery) {
				rank = 1
			}
		default:
			switch {
			case class == normalizedQuery:
				rank = 0
			case title == normalizedQuery:
				rank = 1
			case initialClass == normalizedQuery:
				rank = 2
			case initialTitle == normalizedQuery:
				rank = 3
			case strings.Contains(class, normalizedQuery):
				rank = 4
			case strings.Contains(title, normalizedQuery):
				rank = 5
			case strings.Contains(initialClass, normalizedQuery):
				rank = 6
			case strings.Contains(initialTitle, normalizedQuery):
				rank = 7
			}
		}
		if rank < 999 {
			matches = append(matches, candidateMatch{client: client, rank: rank, order: index})
		}
	}
	if len(matches) == 0 {
		return hyprClient{}, fmt.Errorf("jendela tidak ditemukan untuk selector %q", selector)
	}
	sort.SliceStable(matches, func(first, second int) bool {
		if matches[first].rank != matches[second].rank {
			return matches[first].rank < matches[second].rank
		}
		if matches[first].client.FocusHistoryID != matches[second].client.FocusHistoryID {
			return matches[first].client.FocusHistoryID < matches[second].client.FocusHistoryID
		}
		return matches[first].order < matches[second].order
	})
	return matches[0].client, nil
}

func optionalWindowField(ctx context.Context, rawSelector string) (string, string, error) {
	selector := strings.TrimSpace(rawSelector)
	if selector == "" {
		return "", "jendela aktif", nil
	}
	client, err := resolveWindowSelector(ctx, selector)
	if err != nil {
		return "", "", err
	}
	return ", window = " + luaQuote(clientAddressSelector(client)), "jendela " + clientLabel(client), nil
}

func focusWindowAction(ctx context.Context, arguments desktopArguments) (string, error) {
	rawSelector := strings.TrimSpace(arguments.Target)
	if rawSelector == "" {
		return "", errors.New("target wajib diisi untuk window_focus (selector jendela, left/right/up/down, next, prev, atau last)")
	}
	selector, err := cleanDesktopValue("target", rawSelector)
	if err != nil {
		return "", err
	}
	lowered := strings.ToLower(selector)
	switch lowered {
	case "left", "right", "up", "down":
		expression := "hl.dsp.focus({ direction = " + luaQuote(lowered) + " })"
		return dispatchLua(ctx, expression, "fokus dipindahkan ke arah "+lowered)
	case "next":
		return dispatchLua(ctx, "hl.dsp.window.cycle_next({ next = true })", "fokus dipindahkan ke jendela berikutnya")
	case "prev", "prev_window":
		return dispatchLua(ctx, "hl.dsp.window.cycle_next({ next = false })", "fokus dipindahkan ke jendela sebelumnya")
	case "last", "previous", "last_window":
		return dispatchLua(ctx, "hl.dsp.focus({ last = true })", "fokus kembali ke jendela sebelumnya")
	default:
		client, err := resolveWindowSelector(ctx, selector)
		if err != nil {
			return "", err
		}
		expression := "hl.dsp.focus({ window = " + luaQuote(clientAddressSelector(client)) + " })"
		return dispatchLua(ctx, expression, "fokus dipindahkan ke jendela: "+clientLabel(client))
	}
}

func moveWindowAction(ctx context.Context, arguments desktopArguments) (string, error) {
	target := strings.TrimSpace(arguments.Target)
	if target == "" && arguments.Workspace > 0 {
		target = strconv.Itoa(arguments.Workspace)
	}
	if target == "" {
		return "", errors.New("target workspace atau arah (left/right/up/down) wajib diisi untuk window_move")
	}
	target, err := cleanDesktopValue("target workspace", target)
	if err != nil {
		return "", err
	}
	windowField := ""
	windowLabel := "jendela aktif"
	if selector := strings.TrimSpace(arguments.Window); selector != "" {
		client, err := resolveWindowSelector(ctx, selector)
		if err != nil {
			return "", err
		}
		windowField = ", window = " + luaQuote(clientAddressSelector(client))
		windowLabel = "jendela " + clientLabel(client)
	}
	lowered := strings.ToLower(target)
	if lowered == "left" || lowered == "right" || lowered == "up" || lowered == "down" {
		expression := "hl.dsp.window.move({ direction = " + luaQuote(lowered) + windowField + " })"
		return dispatchLua(ctx, expression, windowLabel+" dipindahkan ke arah "+lowered)
	}
	expression := "hl.dsp.window.move({ workspace = " + luaQuote(target) + windowField
	if arguments.Silent {
		expression += ", follow = false"
	}
	expression += " })"
	message := windowLabel + " dipindahkan ke workspace " + target
	if arguments.Silent {
		message += " tanpa mengikuti fokus"
	}
	return dispatchLua(ctx, expression, message)
}

func resizeWindowAction(ctx context.Context, arguments desktopArguments) (string, error) {
	if arguments.Width <= 0 || arguments.Height <= 0 {
		return "", errors.New("width dan height positif wajib diisi untuk window_resize")
	}
	if arguments.Width > 100000 || arguments.Height > 100000 {
		return "", errors.New("width atau height terlalu besar untuk window_resize")
	}
	windowField, windowLabel, err := optionalWindowField(ctx, arguments.Window)
	if err != nil {
		return "", err
	}
	expression := fmt.Sprintf("hl.dsp.window.resize({ x = %d, y = %d, relative = false%s })", arguments.Width, arguments.Height, windowField)
	return dispatchLua(ctx, expression, fmt.Sprintf("ukuran %s diubah ke %dx%d", windowLabel, arguments.Width, arguments.Height))
}

func fullscreenWindowAction(ctx context.Context, arguments desktopArguments) (string, error) {
	action := "toggle"
	if arguments.State != nil {
		if *arguments.State {
			action = "set"
		} else {
			action = "unset"
		}
	}
	mode := strings.ToLower(strings.TrimSpace(arguments.Mode))
	if mode != "" && mode != "fullscreen" && mode != "maximized" {
		return "", fmt.Errorf("mode window_fullscreen tidak dikenal: %q (gunakan fullscreen atau maximized)", arguments.Mode)
	}
	windowField, windowLabel, err := optionalWindowField(ctx, arguments.Window)
	if err != nil {
		return "", err
	}
	fields := []string{"action = " + luaQuote(action)}
	if mode != "" {
		fields = append(fields, "mode = "+luaQuote(mode))
	}
	expression := "hl.dsp.window.fullscreen({ " + strings.Join(fields, ", ") + windowField + " })"
	status := "toggle fullscreen"
	switch action {
	case "set":
		status = "fullscreen diaktifkan"
	case "unset":
		status = "fullscreen dinonaktifkan"
	}
	if mode != "" {
		status += " (mode " + mode + ")"
	}
	return dispatchLua(ctx, expression, windowLabel+": "+status)
}

func windowAction(ctx context.Context, rawSelector, method, messagePrefix string) (string, error) {
	windowField, windowLabel, err := optionalWindowField(ctx, rawSelector)
	if err != nil {
		return "", err
	}
	fields := ""
	if windowField != "" {
		fields = strings.TrimPrefix(windowField, ", ")
	}
	expression := "hl.dsp.window." + method + "({ " + fields + " })"
	return dispatchLua(ctx, expression, messagePrefix+" "+windowLabel)
}

func focusMonitorAction(ctx context.Context, rawTarget string) (string, error) {
	target, err := cleanDesktopValue("target", rawTarget)
	if err != nil {
		return "", err
	}
	expression := "hl.dsp.focus({ monitor = " + luaQuote(target) + " })"
	return dispatchLua(ctx, expression, "fokus dipindahkan ke monitor: "+target)
}

func toggleSpecialWorkspaceAction(ctx context.Context, rawTarget string) (string, error) {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		target = "special"
	}
	target, err := cleanDesktopValue("target", target)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(strings.ToLower(target), "special:") {
		target = target[len("special:"):]
	}
	if strings.TrimSpace(target) == "" {
		target = "special"
	}
	expression := "hl.dsp.workspace.toggle_special(" + luaQuote(target) + ")"
	return dispatchLua(ctx, expression, "special workspace ditoggle: "+target)
}

func renameWorkspaceAction(ctx context.Context, arguments desktopArguments) (string, error) {
	target, err := workspaceTarget(arguments)
	if err != nil {
		return "", errors.New("target workspace wajib diisi untuk rename_workspace")
	}
	name, err := cleanDesktopValue("name", arguments.Name)
	if err != nil {
		return "", errors.New("name wajib diisi untuk rename_workspace")
	}
	expression := "hl.dsp.workspace.rename({ workspace = " + luaQuote(target) + ", name = " + luaQuote(name) + " })"
	return dispatchLua(ctx, expression, "workspace "+target+" diganti nama menjadi "+name)
}

func moveWorkspaceAction(ctx context.Context, arguments desktopArguments) (string, error) {
	target, err := workspaceTarget(arguments)
	if err != nil {
		return "", errors.New("target workspace wajib diisi untuk move_workspace")
	}
	monitor, err := cleanDesktopValue("monitor", arguments.Monitor)
	if err != nil {
		return "", errors.New("monitor wajib diisi untuk move_workspace")
	}
	expression := "hl.dsp.workspace.move({ workspace = " + luaQuote(target) + ", monitor = " + luaQuote(monitor) + " })"
	return dispatchLua(ctx, expression, "workspace "+target+" dipindahkan ke monitor "+monitor)
}

func monitorDPMSAction(ctx context.Context, arguments desktopArguments) (string, error) {
	if arguments.State == nil {
		return "", errors.New("state true/false wajib diisi untuk monitor_dpms")
	}
	action := "disable"
	status := "dimatikan"
	if *arguments.State {
		action = "enable"
		status = "dinyalakan"
	}
	monitor := strings.TrimSpace(arguments.Monitor)
	if monitor == "" {
		monitor = strings.TrimSpace(arguments.Target)
	}
	fields := []string{"action = " + luaQuote(action)}
	targetLabel := "semua monitor"
	if monitor != "" {
		cleaned, err := cleanDesktopValue("monitor", monitor)
		if err != nil {
			return "", err
		}
		fields = append(fields, "monitor = "+luaQuote(cleaned))
		targetLabel = "monitor " + cleaned
	}
	expression := "hl.dsp.dpms({ " + strings.Join(fields, ", ") + " })"
	return dispatchLua(ctx, expression, "DPMS "+targetLabel+" "+status)
}

func readClipboard(ctx context.Context) (string, error) {
	if err := requireBinary("wl-paste"); err != nil {
		return "", err
	}

	commandCtx, cancel := context.WithTimeout(ctx, desktopCommandTimeout)
	defer cancel()

	stdout := newLimitedBuffer(maxClipboardBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, "wl-paste", "--no-newline")
	command.Stdout = stdout
	command.Stderr = stderr

	if err := command.Run(); err != nil {
		if commandCtx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("wl-paste melewati batas waktu %s", desktopCommandTimeout)
		}
		if commandCtx.Err() != nil {
			return "", commandCtx.Err()
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("gagal membaca clipboard: %s", message)
	}

	text := stdout.String()
	if stdout.Truncated() {
		text += "\n… (clipboard dipotong)"
	}
	if text == "" {
		return "(clipboard kosong)", nil
	}
	return text, nil
}

func writeClipboard(ctx context.Context, text string) (string, error) {
	if err := requireBinary("wl-copy"); err != nil {
		return "", err
	}

	commandCtx, cancel := context.WithTimeout(ctx, desktopCommandTimeout)
	defer cancel()

	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, "wl-copy")
	command.Stdin = strings.NewReader(text)
	command.Stdout = stdout
	command.Stderr = stderr

	if err := command.Run(); err != nil {
		if commandCtx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("wl-copy melewati batas waktu %s", desktopCommandTimeout)
		}
		if commandCtx.Err() != nil {
			return "", commandCtx.Err()
		}
		message := joinOutput(stdout.String(), stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("gagal menulis clipboard: %s", message)
	}
	return fmt.Sprintf("clipboard diperbarui (%s)", formatSize(int64(len(text)))), nil
}

func runHyprctl(ctx context.Context, arguments ...string) (string, error) {
	if err := requireHyprland(); err != nil {
		return "", err
	}
	if err := requireBinary("hyprctl"); err != nil {
		return "", err
	}

	commandCtx, cancel := context.WithTimeout(ctx, desktopCommandTimeout)
	defer cancel()

	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, "hyprctl", arguments...)
	command.Stdout = stdout
	command.Stderr = stderr

	err := command.Run()
	output := joinOutput(stdout.String(), stderr.String())
	if commandCtx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("hyprctl melewati batas waktu %s", desktopCommandTimeout)
	}
	if commandCtx.Err() != nil {
		return "", commandCtx.Err()
	}
	if err != nil {
		if output == "" {
			output = err.Error()
		}
		return "", fmt.Errorf("hyprctl gagal: %s", output)
	}
	return output, nil
}

func requireHyprland() error {
	if strings.TrimSpace(os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")) == "" {
		return errors.New("HYPRLAND_INSTANCE_SIGNATURE tidak tersedia; jalankan agentd dari sesi Hyprland dan ekspor variabel ini")
	}
	return nil
}

func requireBinary(name string) error {
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("%s tidak ditemukan di PATH; instal paket yang menyediakannya", name)
	}
	return nil
}

func isDesktopURL(target string) bool {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme == "" {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "mailto", "ftp", "file", "tel":
		return true
	default:
		return false
	}
}

func joinOutput(stdout, stderr string) string {
	parts := make([]string, 0, 2)
	if value := strings.TrimSpace(stdout); value != "" {
		parts = append(parts, value)
	}
	if value := strings.TrimSpace(stderr); value != "" {
		parts = append(parts, value)
	}
	return strings.Join(parts, "\n")
}
