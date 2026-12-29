package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestBuildMinecraftAdminCommand(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "status", input: `{"action":"status"}`, want: "list"},
		{name: "whitelist add", input: `{"action":"whitelist_add","player":"Kevin_1"}`, want: "whitelist add Kevin_1"},
		{name: "invalid player", input: `{"action":"op","player":"Kevin; stop"}`, wantErr: true},
		{name: "kick", input: `{"action":"kick","player":"Budi","reason":"afk\nterlalu lama"}`, want: "kick Budi afk terlalu lama"},
		{name: "tp coords", input: `{"action":"tp","player":"Kevin","x":10,"y":64,"z":-20}`, want: "tp Kevin 10 64 -20"},
		{name: "tp player", input: `{"action":"tp","player":"Kevin","target":"Budi"}`, want: "tp Kevin Budi"},
		{name: "give", input: `{"action":"give","player":"Kevin","item":"diamond","count":3}`, want: "give Kevin diamond 3"},
		{name: "bad item", input: `{"action":"give","player":"Kevin","item":"diamond;stop"}`, wantErr: true},
		{name: "time", input: `{"action":"time_set","value":"night"}`, want: "time set night"},
		{name: "weather", input: `{"action":"weather","value":"rain"}`, want: "weather rain"},
		{name: "bad weather", input: `{"action":"weather","value":"bad"}`, wantErr: true},
		{name: "broadcast", input: `{"action":"broadcast","message":"Halo dunia"}`, want: `tellraw @a {"text":"Halo dunia"}`},
		{name: "save", input: `{"action":"save"}`, want: "save-all"},
		{name: "unknown", input: `{"action":"stop"}`, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			command, err := buildMinecraftAdminCommand(testCase.input)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("expected error, got command %q", command)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if command != testCase.want {
				t.Fatalf("command = %q, want %q", command, testCase.want)
			}
		})
	}
}

func TestChatMinecraftActDispatchesToBridge(t *testing.T) {
	t.Setenv("MINECRAFT_ENABLED", "true")
	var toolOutput string
	var broadcasted ipc.MinecraftActionCommand
	fake := &fakeLLM{respond: func(request fakeRequest, _ int) []string {
		if toolCallCount(request.Messages) == 0 {
			return toolCallChunks("call_mc", "minecraft_act", `{"action":"follow_player","player":"Kevin"}`)
		}
		for _, message := range request.Messages {
			if message.Role == "tool" {
				toolOutput = message.Content
			}
		}
		return contentChunks("Oke, aku ikuti Kevin.")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	h.service.SetBroadcast(func(typ string, payload any) {
		if typ != ipc.TypeMinecraftAction {
			return
		}
		command, ok := payload.(ipc.MinecraftActionCommand)
		if !ok {
			t.Errorf("unexpected minecraft payload type: %T", payload)
			return
		}
		broadcasted = command
		h.service.resolveMinecraftActionResult(ipc.MinecraftActionResult{
			RequestID: command.RequestID,
			OK:        true,
			Output:    "Mulai mengikuti Kevin.",
		})
	})

	result, _ := h.chatWith(t, ipc.ChatRequest{
		SessionID:       "minecraft:main",
		Content:         "Kiara ikuti aku",
		UserID:          "minecraft:Kevin",
		UserName:        "Kevin",
		IsOwner:         true,
		IsDirectMention: true,
		Origin:          "minecraft",
	})
	if !strings.Contains(result.Content, "ikuti Kevin") {
		t.Fatalf("unexpected content: %q", result.Content)
	}
	if !strings.Contains(toolOutput, "Mulai mengikuti Kevin.") {
		t.Fatalf("bridge action result not returned to LLM: %q", toolOutput)
	}
	if broadcasted.RequestID == "" || !strings.Contains(broadcasted.Arguments, "follow_player") {
		t.Fatalf("unexpected broadcast: %+v", broadcasted)
	}
	session, err := h.service.mem.Session(context.Background(), "minecraft:main")
	if err != nil {
		t.Fatalf("load minecraft session: %v", err)
	}
	if session.Source != "minecraft" {
		t.Fatalf("session source = %q, want minecraft", session.Source)
	}
}
