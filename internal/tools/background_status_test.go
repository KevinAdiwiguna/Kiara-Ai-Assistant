package tools

import (
	"context"
	"strings"
	"testing"
)

func TestBackgroundStatusToolOwnerOnlyAndForwardsSession(t *testing.T) {
	registry := NewRegistry(nil)
	if _, err := registry.ExecuteIn(context.Background(), "background_status", `{}`, ExecuteOptions{IsOwner: true, SessionID: "s"}); err == nil {
		t.Fatal("expected unconfigured handler error")
	}

	var received BackgroundStatusRequest
	registry.SetBackgroundStatus(func(_ context.Context, request BackgroundStatusRequest) (string, error) {
		received = request
		return "Status tugas background terbaru:\n- bg-1 [running] tool=shell_exec", nil
	})
	output, err := registry.ExecuteIn(context.Background(), "background_status", `{"limit":3}`, ExecuteOptions{IsOwner: true, SessionID: "text:123"})
	if err != nil {
		t.Fatalf("background_status: %v", err)
	}
	if received.SessionID != "text:123" || received.Limit != 3 {
		t.Fatalf("unexpected request: %+v", received)
	}
	if !strings.Contains(output, "bg-1") {
		t.Fatalf("unexpected output: %s", output)
	}
	if _, err := registry.ExecuteIn(context.Background(), "background_status", `{}`, ExecuteOptions{IsOwner: false, SessionID: "text:123"}); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only error, got %v", err)
	}
}
