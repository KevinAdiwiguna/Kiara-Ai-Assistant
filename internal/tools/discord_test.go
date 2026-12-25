package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscordVoiceDefinitionOnlyForDiscordSessions(t *testing.T) {
	registry := NewRegistry(nil)

	base := registry.DefinitionsFor("cli")
	if len(base) != 10 {
		t.Fatalf("expected 10 base tools, got %d", len(base))
	}

	discord := registry.DefinitionsFor("discord")
	if len(discord) != 12 {
		t.Fatalf("expected 12 discord tools, got %d", len(discord))
	}

	var found bool
	for _, definition := range discord {
		if definition.Function.Name != "discord_voice" {
			continue
		}
		found = true
		var schema map[string]any
		if err := json.Unmarshal(definition.Function.Parameters, &schema); err != nil {
			t.Fatalf("invalid schema: %v", err)
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatal("schema properties missing")
		}
		action, ok := properties["action"].(map[string]any)
		if !ok {
			t.Fatal("action property missing")
		}
		values, ok := action["enum"].([]any)
		if !ok || len(values) != 2 || values[0] != "join" || values[1] != "leave" {
			t.Errorf("unexpected action enum: %v", action["enum"])
		}
	}
	if !found {
		t.Error("discord_voice definition missing for discord sessions")
	}
}

func TestDiscordVoiceJoinBroadcastsCommand(t *testing.T) {
	registry := NewRegistry(nil)
	var captured []VoiceCommand
	registry.SetVoiceCommand(func(_ context.Context, command VoiceCommand) error {
		captured = append(captured, command)
		return nil
	})

	output, err := registry.ExecuteIn(context.Background(), "discord_voice", `{"action":"join"}`, ExecuteOptions{
		Source: "discord",
		DiscordContext: DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	})
	if err != nil {
		t.Fatalf("execute join: %v", err)
	}
	if len(captured) != 1 {
		t.Fatalf("expected one voice command, got %d", len(captured))
	}
	expected := VoiceCommand{Action: "join", GuildID: "guild-1", TextChannelID: "text-1", VoiceChannelID: "voice-1"}
	if captured[0] != expected {
		t.Errorf("unexpected command: %+v", captured[0])
	}
	if !strings.Contains(output, "bergabung") {
		t.Errorf("unexpected output: %s", output)
	}
}

func TestDiscordVoiceJoinWithoutVoiceChannel(t *testing.T) {
	registry := NewRegistry(nil)
	called := false
	registry.SetVoiceCommand(func(_ context.Context, _ VoiceCommand) error {
		called = true
		return nil
	})

	output, err := registry.ExecuteIn(context.Background(), "discord_voice", `{"action":"join"}`, ExecuteOptions{
		Source: "discord",
		DiscordContext: DiscordContext{
			GuildID:   "guild-1",
			ChannelID: "text-1",
		},
	})
	if err != nil {
		t.Fatalf("execute join: %v", err)
	}
	if called {
		t.Error("voice command should not be sent without a user voice channel")
	}
	if !strings.Contains(output, "belum masuk") {
		t.Errorf("unexpected output: %s", output)
	}
}

func TestDiscordVoiceLeaveBroadcastsCommand(t *testing.T) {
	registry := NewRegistry(nil)
	var captured []VoiceCommand
	registry.SetVoiceCommand(func(_ context.Context, command VoiceCommand) error {
		captured = append(captured, command)
		return nil
	})

	if _, err := registry.ExecuteIn(context.Background(), "discord_voice", `{"action":"leave"}`, ExecuteOptions{
		Source: "discord",
		DiscordContext: DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	}); err != nil {
		t.Fatalf("execute leave: %v", err)
	}
	if len(captured) != 1 || captured[0].Action != "leave" {
		t.Errorf("unexpected commands: %+v", captured)
	}
}

func TestDiscordVoiceRejectsWrongSessionAndAction(t *testing.T) {
	registry := NewRegistry(nil)
	registry.SetVoiceCommand(func(_ context.Context, _ VoiceCommand) error {
		return nil
	})

	if _, err := registry.ExecuteIn(context.Background(), "discord_voice", `{"action":"join"}`, ExecuteOptions{
		Source:         "cli",
		DiscordContext: DiscordContext{UserVoiceChannelID: "voice-1"},
	}); err == nil {
		t.Error("expected error for a non-discord session")
	}

	if _, err := registry.ExecuteIn(context.Background(), "discord_voice", `{"action":"mute"}`, ExecuteOptions{
		Source:         "discord",
		DiscordContext: DiscordContext{UserVoiceChannelID: "voice-1"},
	}); err == nil {
		t.Error("expected error for an unknown action")
	}

	if _, err := registry.ExecuteIn(context.Background(), "discord_voice", `{}`, ExecuteOptions{
		Source: "discord",
	}); err == nil {
		t.Error("expected error for a missing action")
	}
}
