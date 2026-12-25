package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type MusicCommand struct {
	Action         string
	GuildID        string
	TextChannelID  string
	VoiceChannelID string
	UserID         string
	UserName       string
	Query          string
	Level          int
}

type MusicResult struct {
	OK      bool
	Message string
	Playing string
	Paused  bool
	Volume  int
	Queue   []string
}

type MusicCommandFunc func(ctx context.Context, command MusicCommand) (MusicResult, error)

type musicArguments struct {
	Action string `json:"action"`
	Query  string `json:"query"`
	Level  int    `json:"level"`
}

func (r *Registry) musicCtl(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if options.Source != "discord" {
		return "", errors.New("tool music_ctl hanya tersedia untuk sesi Discord")
	}

	var arguments musicArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	switch action {
	case "play":
		if strings.TrimSpace(arguments.Query) == "" {
			return "", errors.New("query wajib diisi untuk action play")
		}
		if strings.TrimSpace(options.DiscordContext.UserVoiceChannelID) == "" {
			return "User belum masuk ke voice channel mana pun. Minta user bergabung ke voice channel terlebih dahulu agar Kiara bisa memutar musik.", nil
		}
	case "pause", "resume", "skip", "stop", "queue":
	case "volume":
		if arguments.Level < 10 || arguments.Level > 100 {
			return "", errors.New("level volume harus berada di antara 10 dan 100")
		}
	default:
		return "", fmt.Errorf("action music_ctl tidak dikenal: %q (pakai play, pause, resume, skip, stop, queue, atau volume)", arguments.Action)
	}

	guildID := strings.TrimSpace(options.DiscordContext.GuildID)
	if guildID == "" {
		return "", errors.New("music_ctl hanya tersedia di server Discord, bukan DM")
	}
	if r.musicCommand == nil {
		return "", errors.New("kontrol musik Discord tidak tersedia")
	}

	command := MusicCommand{
		Action:         action,
		GuildID:        guildID,
		TextChannelID:  strings.TrimSpace(options.DiscordContext.ChannelID),
		VoiceChannelID: strings.TrimSpace(options.DiscordContext.UserVoiceChannelID),
		UserID:         strings.TrimSpace(options.UserID),
		UserName:       strings.TrimSpace(options.UserName),
		Query:          strings.TrimSpace(arguments.Query),
		Level:          arguments.Level,
	}
	result, err := r.musicCommand(ctx, command)
	if err != nil {
		return "", fmt.Errorf("kontrol musik: %w", err)
	}
	if !result.OK {
		message := strings.TrimSpace(result.Message)
		if message == "" {
			message = "perintah musik gagal dijalankan"
		}
		return "", errors.New(message)
	}
	message := strings.TrimSpace(result.Message)
	if message == "" {
		return "Perintah musik berhasil dijalankan.", nil
	}
	return message, nil
}

var musicControlDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "music_ctl",
		Description: "Control music playback in the Discord voice channel. Use play with query (song title, artist, or YouTube/YouTube Music URL), " +
			"pause, resume, skip, stop, queue, or volume with level 10-100. Available for Owner and Guest so anyone in the voice channel can request songs. " +
			"If the bot is not joined yet, play automatically joins the requester's voice channel.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"action": {"type": "string", "enum": ["play", "pause", "resume", "skip", "stop", "queue", "volume"], "description": "Music action to perform."},
				"query": {"type": "string", "description": "Song title, artist, or YouTube/YouTube Music URL. Required for action play."},
				"level": {"type": "integer", "minimum": 10, "maximum": 100, "description": "Volume level 10-100 for action volume."}
			},
			"required": ["action"]
		}`),
	},
}
