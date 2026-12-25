package daemon

import (
	"context"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
)

func TestSessionDeleteRemovesSessionAndHistory(t *testing.T) {
	fake := &fakeLLM{respond: func(fakeRequest, int) []string {
		return contentChunks("ok")
	}}
	server := fake.start(t)
	defer server.Close()

	h := newHarness(t, server.URL, "test-key")
	sessionID := h.session(t, t.TempDir())
	h.chat(t, sessionID, "halo")

	ctx := context.Background()
	message, err := h.client.Call(ctx, ipc.TypeSessionDelete, ipc.SessionRef{SessionID: sessionID[:6]}, nil)
	if err != nil {
		t.Fatalf("delete session: %v", err)
	}
	var payload ipc.SessionDeleteResult
	if err := message.Decode(&payload); err != nil {
		t.Fatalf("decode delete result: %v", err)
	}
	if payload.SessionID != sessionID {
		t.Errorf("deleted session = %q, want %q", payload.SessionID, sessionID)
	}
	if payload.Removed != 2 {
		t.Errorf("expected 2 removed messages, got %d", payload.Removed)
	}

	if _, err := h.service.mem.Session(ctx, sessionID); err == nil {
		t.Error("deleted session should no longer exist")
	}

	listMessage, err := h.client.Call(ctx, ipc.TypeSessionsList, nil, nil)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	var list ipc.SessionsPayload
	if err := listMessage.Decode(&list); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	for _, session := range list.Sessions {
		if session.ID == sessionID {
			t.Errorf("deleted session still listed: %s", session.ID)
		}
	}

	if _, err := h.client.Call(ctx, ipc.TypeSessionSwitch, ipc.SessionRef{SessionID: sessionID}, nil); err == nil {
		t.Error("switching to a deleted session should fail")
	}
}

func TestSessionDeleteUnknownReturnsError(t *testing.T) {
	h := newHarness(t, "", "")

	_, err := h.client.Call(context.Background(), ipc.TypeSessionDelete, ipc.SessionRef{SessionID: "tidak-ada-sesi"}, nil)
	if err == nil {
		t.Fatal("expected error for unknown session")
	}
}
