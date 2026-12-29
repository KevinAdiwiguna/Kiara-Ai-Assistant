package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

type Registry struct {
	memories         *memory.Store
	profile          *memory.ProfileStore
	voiceCommand     VoiceCommandFunc
	musicCommand     MusicCommandFunc
	vision           VisionAnalyzeFunc
	backgroundStatus BackgroundStatusFunc
	visual           *memory.VisualStore
	mcp              MCPManager
	minecraftAdmin   MinecraftAdminFunc
	minecraftAction  MinecraftActionFunc
}

func NewRegistry(memories *memory.Store) *Registry {
	return &Registry{
		memories: memories,
		profile:  memory.NewProfileStore(memory.MemoryFilePath()),
	}
}

func (r *Registry) SetProfileStore(profile *memory.ProfileStore) {
	if profile != nil {
		r.profile = profile
	}
}

func (r *Registry) SetVoiceCommand(handler VoiceCommandFunc) {
	r.voiceCommand = handler
}

func (r *Registry) SetMusicCommand(handler MusicCommandFunc) {
	r.musicCommand = handler
}

func (r *Registry) Definitions() []llm.Tool {
	return definitions
}

func (r *Registry) DefinitionsFor(source string) []llm.Tool {
	tools := make([]llm.Tool, 0, len(definitions)+6)
	tools = append(tools, definitions...)
	tools = append(tools, r.minecraftDefinitions()...)
	tools = append(tools, r.mcpDefinitions()...)
	if source == "discord" {
		tools = append(tools, discordVoiceDefinition, musicControlDefinition)
	}
	return tools
}

type ExecuteOptions struct {
	Cwd            string
	Source         string
	SessionID      string
	UserID         string
	UserName       string
	IsOwner        bool
	DiscordContext DiscordContext
}

func (r *Registry) Execute(ctx context.Context, name, rawArguments, cwd string) (string, error) {
	return r.ExecuteIn(ctx, name, rawArguments, ExecuteOptions{Cwd: cwd, IsOwner: true})
}

func (r *Registry) ExecuteIn(ctx context.Context, name, rawArguments string, options ExecuteOptions) (string, error) {
	switch name {
	case "fs_manage":
		return r.fsManage(ctx, rawArguments, options.Cwd)
	case "shell_exec", "linux_exec":
		return r.shellExec(ctx, rawArguments, options.Cwd, options.IsOwner)
	case "desktop_ctl", "desktop_control":
		return r.desktopControl(ctx, rawArguments, options)
	case "caelestia_ctl", "caelestia_control":
		return r.caelestiaControl(ctx, rawArguments, options)
	case "memory_save":
		return r.memorySave(ctx, rawArguments, options)
	case "image_edit":
		return r.imageEdit(ctx, rawArguments, options)
	case "set_wallpaper":
		return r.setWallpaper(ctx, rawArguments, options)
	case "vision_look":
		return r.visionLook(ctx, rawArguments, options)
	case "lyrics_lookup":
		return r.lyricsLookup(ctx, rawArguments, options)
	case "background_status":
		return r.backgroundStatusTool(ctx, rawArguments, options)
	case "mcp_list_tools":
		return r.mcpListTools(ctx, rawArguments)
	case "mcp_call_tool":
		return r.mcpCallTool(ctx, rawArguments)
	case "discord_voice":
		return r.discordVoice(ctx, rawArguments, options)
	case "music_ctl":
		return r.musicCtl(ctx, rawArguments, options)
	case "minecraft_act":
		return r.minecraftActionTool(ctx, rawArguments, options)
	case "minecraft_ctl":
		return r.minecraftAdminTool(ctx, rawArguments, options)
	default:
		return "", fmt.Errorf("tool tidak dikenal: %q", name)
	}
}

func decodeArguments(raw string, target any) error {
	raw = trimSpace(raw)
	if raw == "" {
		raw = "{}"
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("argumen tool tidak valid: %w", err)
	}
	return nil
}

var definitions = []llm.Tool{
	{
		Type: "function",
		Function: llm.ToolFunction{
			Name: "fs_manage",
			Description: "Manage local files and directories with read, write, move, or list. " +
				"Access is restricted to the user home directory; sensitive paths (.ssh, .gnupg, .env) are blocked. " +
				"Paths may start with ~; relative paths resolve from the session working directory. Write creates parent directories.",
			Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {
					"action": {"type": "string", "enum": ["read", "write", "move", "list"], "description": "Operation to perform."},
					"path": {"type": "string", "description": "File or directory path. Defaults to session working directory for list."},
					"destination": {"type": "string", "description": "Destination path, required for move."},
					"content": {"type": "string", "description": "Text content for write. Creates or overwrites the file."}
				},
				"required": ["action"]
			}`),
		},
	},
	{
		Type: "function",
		Function: llm.ToolFunction{
			Name: "shell_exec",
			Description: "Run a non-interactive shell command with sh -c in the session working directory. " +
				"Timeout is at most 15 seconds and output over 10000 characters is truncated. " +
				"Destructive commands such as rm -rf /, mkfs, and dd are blocked. Never run interactive TUI programs. " +
				"Biarkan background false/kosong untuk perintah cepat agar hasilnya langsung tersedia di giliran ini dan bisa lanjut ke langkah berikutnya. " +
				"Set background true hanya untuk pekerjaan panjang/asinkron; jangan menjalankan perintah yang butuh password sudo interaktif (seperti yay) di background. " +
				"Untuk opencode run yang mengedit atau memperbaiki repo, selalu set background: true; jangan jalankan di foreground dan jangan membungkusnya dengan nohup ... & atau setsid manual. " +
				"Saat mencari teks/file di folder project besar, selalu gunakan rg (ripgrep) dengan batasan direktori spesifik, atau grep dengan --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=dist --exclude-dir=bin; jangan jalankan grep -rn polos ke ~/Documents/project, ~/Desktop, atau ~/Downloads. " +
				"sudo hanya boleh dipakai saat berbicara dengan Owner; selalu gunakan sudo -n untuk perintah non-interaktif, dan jika gagal karena butuh password/tidak masuk sudoers beri tahu Owner secara singkat tanpa mencoba berulang-ulang.",
			Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {
					"command": {"type": "string", "description": "Shell command to execute non-interactively."},
					"timeout_seconds": {"type": "integer", "minimum": 1, "maximum": 15, "description": "Optional timeout in seconds, maximum 15, default 15."},
					"background": {"type": "boolean", "description": "Set true hanya untuk tugas panjang/asinkron yang perlu berjalan sebagai job background; default false untuk perintah cepat."}
				},
				"required": ["command"]
			}`),
		},
	},
	desktopControlDefinition,
	caelestiaControlDefinition,
	{
		Type: "function",
		Function: llm.ToolFunction{
			Name: "memory_save",
			Description: "Simpan profil dan fakta ke MEMORY.md. Untuk Owner: category owner_fact menulis fakta pribadi ke bagian Owner Profile (Kevin), " +
				"category contact_profile menulis atau menggabungkan profil orang lain ke bagian People & Contacts berdasarkan target_user_id Discord. " +
				"Untuk Guest: hanya category contact_profile dan target_user_id wajib sama dengan user_id pengirim. " +
				"Action lama search/list tetap tersedia untuk Owner pada penyimpanan memori umum.",
			Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {
					"action": {"type": "string", "enum": ["save", "search", "list"], "description": "Operasi memori. Default save."},
					"category": {"type": "string", "enum": ["owner_fact", "contact_profile"], "description": "owner_fact untuk fakta pribadi Kevin (khusus Owner), contact_profile untuk buku kenalan orang lain."},
					"target_user_id": {"type": "string", "description": "Discord User ID orang yang dicatat pada category contact_profile."},
					"target_name": {"type": "string", "description": "Nama tampilan atau panggilan orang tersebut, contoh: Romi (panggilan: Rom)."},
					"note": {"type": "string", "description": "Fakta, perkenalan, hubungan dengan Kevin, atau observasi karakter dan gaya bicara."},
					"fact": {"type": "string", "description": "Fakta untuk penyimpanan memori umum lama."},
					"query": {"type": "string", "description": "Kata kunci pencarian untuk action search."},
					"limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Batas hasil search/list, default 20."}
				}
			}`),
		},
	},
	imageEditDefinition,
	setWallpaperDefinition,
	visionLookDefinition,
	lyricsLookupDefinition,
	backgroundStatusDefinition,
}
