package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMusicCtlDefinitionOnlyForDiscord(t *testing.T) {
	registry := NewRegistry(nil)
	for _, definition := range registry.DefinitionsFor("cli") {
		if definition.Function.Name == "music_ctl" {
			t.Fatal("music_ctl should not be exposed to cli sessions")
		}
	}
	var found bool
	for _, definition := range registry.DefinitionsFor("discord") {
		if definition.Function.Name != "music_ctl" {
			continue
		}
		found = true
		var schema map[string]any
		if err := json.Unmarshal(definition.Function.Parameters, &schema); err != nil {
			t.Fatalf("invalid music_ctl schema: %v", err)
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatal("music_ctl schema properties missing")
		}
		for _, key := range []string{"action", "query", "level"} {
			if _, ok := properties[key]; !ok {
				t.Errorf("music_ctl missing property %s", key)
			}
		}
		action, _ := properties["action"].(map[string]any)
		values, _ := action["enum"].([]any)
		if len(values) != 7 {
			t.Errorf("unexpected music_ctl action enum: %v", action["enum"])
		}
	}
	if !found {
		t.Fatal("music_ctl definition missing for discord sessions")
	}
}

func TestMusicCtlDispatchesCommandsAndValidates(t *testing.T) {
	registry := NewRegistry(nil)
	var captured []MusicCommand
	registry.SetMusicCommand(func(_ context.Context, command MusicCommand) (MusicResult, error) {
		captured = append(captured, command)
		return MusicResult{OK: true, Message: "Memutar: Lagu Uji", Playing: "Lagu Uji", Volume: 65}, nil
	})
	options := ExecuteOptions{
		Source:   "discord",
		UserID:   "222",
		UserName: "Budi",
		DiscordContext: DiscordContext{
			GuildID:            "guild-1",
			ChannelID:          "text-1",
			UserVoiceChannelID: "voice-1",
		},
	}
	output, err := registry.ExecuteIn(context.Background(), "music_ctl", `{"action":"play","query":"lagu uji"}`, options)
	if err != nil {
		t.Fatalf("play: %v", err)
	}
	if !strings.Contains(output, "Lagu Uji") {
		t.Errorf("unexpected output: %s", output)
	}
	if len(captured) != 1 || captured[0].Action != "play" || captured[0].Query != "lagu uji" || captured[0].VoiceChannelID != "voice-1" {
		t.Errorf("unexpected command: %+v", captured)
	}
	if _, err := registry.ExecuteIn(context.Background(), "music_ctl", `{"action":"play"}`, options); err == nil {
		t.Error("expected error for play without query")
	}
	if _, err := registry.ExecuteIn(context.Background(), "music_ctl", `{"action":"volume","level":9}`, options); err == nil {
		t.Error("expected error for volume below 10")
	}
	if _, err := registry.ExecuteIn(context.Background(), "music_ctl", `{"action":"volume","level":50}`, options); err != nil {
		t.Fatalf("volume: %v", err)
	}
	if captured[len(captured)-1].Action != "volume" || captured[len(captured)-1].Level != 50 {
		t.Errorf("unexpected volume command: %+v", captured[len(captured)-1])
	}
	noVoice := options
	noVoice.DiscordContext.UserVoiceChannelID = ""
	output, err = registry.ExecuteIn(context.Background(), "music_ctl", `{"action":"play","query":"x"}`, noVoice)
	if err != nil || !strings.Contains(output, "belum masuk") {
		t.Errorf("expected friendly no-voice message, output=%q err=%v", output, err)
	}
}
