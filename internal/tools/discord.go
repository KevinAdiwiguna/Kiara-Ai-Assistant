package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type DiscordContext struct {
	GuildID            string
	ChannelID          string
	UserVoiceChannelID string
}

type VoiceCommand struct {
	Action         string
	GuildID        string
	TextChannelID  string
	VoiceChannelID string
}

type VoiceCommandFunc func(ctx context.Context, command VoiceCommand) error

type voiceArguments struct {
	Action string `json:"action"`
}

func (r *Registry) discordVoice(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if options.Source != "discord" {
		return "", errors.New("tool discord_voice hanya tersedia untuk sesi Discord")
	}

	var arguments voiceArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	switch action {
	case "join":
		if strings.TrimSpace(options.DiscordContext.UserVoiceChannelID) == "" {
			return "User belum masuk ke voice channel mana pun. Minta user bergabung ke voice channel terlebih dahulu.", nil
		}
	case "leave":
	default:
		return "", fmt.Errorf("action discord_voice tidak dikenal: %q", arguments.Action)
	}

	if r.voiceCommand == nil {
		return "", errors.New("kontrol voice Discord tidak tersedia")
	}

	command := VoiceCommand{
		Action:         action,
		GuildID:        strings.TrimSpace(options.DiscordContext.GuildID),
		TextChannelID:  strings.TrimSpace(options.DiscordContext.ChannelID),
		VoiceChannelID: strings.TrimSpace(options.DiscordContext.UserVoiceChannelID),
	}
	if err := r.voiceCommand(ctx, command); err != nil {
		return "", fmt.Errorf("kirim perintah voice: %w", err)
	}

	if action == "join" {
		return "Perintah bergabung sudah diteruskan ke Discord bridge. Beri tahu user bahwa Kiara segera masuk ke voice channel.", nil
	}
	return "Perintah keluar sudah diteruskan ke Discord bridge.", nil
}

var discordVoiceDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "discord_voice",
		Description: "Join or leave the Discord voice channel tied to this conversation. " +
			"Use action join when the user asks Kiara to join, enter, or start a call in voice, " +
			"for example \"masuk room\", \"ayo call\", \"gabung voice\", or \"join voice\". " +
			"Use action leave when the user asks to leave or end the voice call, " +
			"for example \"keluar dari voice\", \"keluar room\", or \"matikan call\". " +
			"Join only works when the user is already inside a voice channel.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"action": {"type": "string", "enum": ["join", "leave"], "description": "Voice action to perform."}
			},
			"required": ["action"]
		}`),
	},
}
