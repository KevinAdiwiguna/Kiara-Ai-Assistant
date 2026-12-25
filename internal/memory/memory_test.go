package memory_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func openStore(t *testing.T) (*memory.Store, *sql.DB) {
	t.Helper()
	ctx := context.Background()

	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return memory.NewStore(database), database
}

func TestOpenForCwdBindsAndReusesSession(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	first, err := store.OpenForCwd(ctx, "/tmp/proyek-satu", "")
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	if first.Cwd != "/tmp/proyek-satu" || first.Source != "cli" {
		t.Fatalf("unexpected session binding: %+v", first)
	}
	if first.Name != "proyek-satu" {
		t.Errorf("expected session name from cwd, got %q", first.Name)
	}
	if len(first.ID) != 12 {
		t.Errorf("expected 12 character session id, got %q", first.ID)
	}

	again, err := store.OpenForCwd(ctx, "/tmp/proyek-satu", "cli")
	if err != nil {
		t.Fatalf("reopen session: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("expected same session for same cwd, got %s and %s", first.ID, again.ID)
	}

	other, err := store.OpenForCwd(ctx, "/tmp/proyek-dua", "cli")
	if err != nil {
		t.Fatalf("open other session: %v", err)
	}
	if other.ID == first.ID {
		t.Fatal("different cwd should open a different session")
	}

	named, err := store.CreateSession(ctx, "riset", "/tmp/proyek-satu", "")
	if err != nil {
		t.Fatalf("create named session: %v", err)
	}
	if named.Name != "riset" || named.Source != "cli" {
		t.Fatalf("unexpected named session: %+v", named)
	}

	sessions, err := store.Sessions(ctx, 10)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("expected 3 sessions, got %d", len(sessions))
	}
}

func TestRecentMessagesUsesSlidingWindow(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	session, err := store.CreateSession(ctx, "window", "/tmp/window", "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for index := 1; index <= 20; index++ {
		role := "user"
		if index%2 == 0 {
			role = "assistant"
		}
		if _, err := store.AddMessage(ctx, session.ID, role, fmt.Sprintf("pesan-%02d", index)); err != nil {
			t.Fatalf("add message %d: %v", index, err)
		}
	}

	recent, err := store.RecentMessages(ctx, session.ID, 15)
	if err != nil {
		t.Fatalf("recent messages: %v", err)
	}
	if len(recent) != 15 {
		t.Fatalf("expected 15 messages in window, got %d", len(recent))
	}
	if recent[0].Content != "pesan-06" || recent[14].Content != "pesan-20" {
		t.Fatalf("unexpected window boundaries: %q .. %q", recent[0].Content, recent[14].Content)
	}
	for index := 1; index < len(recent); index++ {
		if recent[index].ID <= recent[index-1].ID {
			t.Fatal("recent messages should be ordered oldest to newest")
		}
	}

	empty, err := store.RecentMessages(ctx, session.ID, 0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty result for zero limit, got %v, %v", empty, err)
	}

	stored, err := store.Session(ctx, session.ID)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if stored.MessageCount != 20 {
		t.Errorf("expected 20 stored messages, got %d", stored.MessageCount)
	}
}

func TestResolveAndClearMessages(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	session, err := store.CreateSession(ctx, "resolve", "/tmp/resolve", "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := store.AddMessage(ctx, session.ID, "user", "halo"); err != nil {
		t.Fatalf("add message: %v", err)
	}
	if _, err := store.AddMessage(ctx, session.ID, "assistant", "hai"); err != nil {
		t.Fatalf("add message: %v", err)
	}

	exact, err := store.ResolveSession(ctx, session.ID)
	if err != nil || exact.ID != session.ID {
		t.Fatalf("resolve exact id: %+v, %v", exact, err)
	}
	byPrefix, err := store.ResolveSession(ctx, session.ID[:6])
	if err != nil || byPrefix.ID != session.ID {
		t.Fatalf("resolve prefix: %+v, %v", byPrefix, err)
	}
	if _, err := store.ResolveSession(ctx, "zzzz"); err == nil {
		t.Fatal("expected error for missing session")
	}
	if _, err := store.ResolveSession(ctx, ""); err == nil {
		t.Fatal("expected error for empty session reference")
	}

	removed, err := store.ClearMessages(ctx, session.ID)
	if err != nil {
		t.Fatalf("clear messages: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 removed messages, got %d", removed)
	}
	recent, err := store.RecentMessages(ctx, session.ID, 15)
	if err != nil || len(recent) != 0 {
		t.Fatalf("expected empty history after clear, got %d (%v)", len(recent), err)
	}
}

func TestLongTermMemories(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	if _, err := store.AddMemory(ctx, "   ", ""); err == nil {
		t.Fatal("expected error for empty fact")
	}

	first, err := store.AddMemory(ctx, "User menyukai kopi tubruk", "")
	if err != nil {
		t.Fatalf("add memory: %v", err)
	}
	if first.Category != "general" {
		t.Errorf("expected default category, got %q", first.Category)
	}
	if _, err := store.AddMemory(ctx, "User memakai Hyprland di CachyOS", "environment"); err != nil {
		t.Fatalf("add memory: %v", err)
	}
	if _, err := store.AddMemory(ctx, "User menyukai kopi tanpa gula", "preference"); err != nil {
		t.Fatalf("add memory: %v", err)
	}

	recent, err := store.Memories(ctx, 2)
	if err != nil {
		t.Fatalf("list memories: %v", err)
	}
	if len(recent) != 2 {
		t.Fatalf("expected 2 memories, got %d", len(recent))
	}
	if recent[0].Fact != "User menyukai kopi tanpa gula" {
		t.Errorf("expected newest memory first, got %q", recent[0].Fact)
	}

	found, err := store.SearchMemories(ctx, "kopi", 10)
	if err != nil {
		t.Fatalf("search memories: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 matching memories, got %d", len(found))
	}
	none, err := store.SearchMemories(ctx, "tidak-ada-yang-cocok", 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("expected no matches, got %d (%v)", len(none), err)
	}
}

func TestEnsureExternalSession(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	first, err := store.EnsureExternalSession(ctx, "discord-ch-1234567890", "discord")
	if err != nil {
		t.Fatalf("create external session: %v", err)
	}
	if first.ID != "discord-ch-1234567890" {
		t.Errorf("unexpected id: %s", first.ID)
	}
	if first.Source != "discord" {
		t.Errorf("unexpected source: %s", first.Source)
	}

	second, err := store.EnsureExternalSession(ctx, "discord-ch-1234567890", "discord")
	if err != nil {
		t.Fatalf("ensure existing session: %v", err)
	}
	if second.ID != first.ID || second.CreatedAt != first.CreatedAt {
		t.Errorf("existing session should be reused: %+v vs %+v", first, second)
	}

	for _, invalid := range []string{"", "ab", "Discord DM", "../etc", "-leading"} {
		if _, err := store.EnsureExternalSession(ctx, invalid, "discord"); err == nil {
			t.Errorf("expected error for invalid id %q", invalid)
		}
	}

	if !memory.IsExternalSessionID("discord-dm") {
		t.Error("discord-dm should be a valid external id")
	}
	if !memory.IsExternalSessionID("text:123456789012345679") {
		t.Error("text:<channel_id> should be a valid external id")
	}
	if !memory.IsExternalSessionID("voice:123456789012345678") {
		t.Error("voice:<guild_id> should be a valid external id")
	}
	if _, err := store.EnsureExternalSession(ctx, "text:123456789012345679", "discord"); err != nil {
		t.Fatalf("ensure text session: %v", err)
	}
	textSession, err := store.EnsureExternalSession(ctx, "text:123456789012345679", "discord")
	if err != nil || textSession.ID != "text:123456789012345679" {
		t.Fatalf("unexpected text session: %+v %v", textSession, err)
	}
	if memory.IsExternalSessionID("discord dm") {
		t.Error("ids with spaces should be rejected")
	}
	if memory.IsExternalSessionID(":leading-colon") {
		t.Error("leading colon should be rejected")
	}
}

func TestDeleteSessionRemovesHistory(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	session, err := store.CreateSession(ctx, "hapus", "/tmp/hapus", "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, content := range []string{"satu", "dua", "tiga"} {
		if _, err := store.AddMessage(ctx, session.ID, "user", content); err != nil {
			t.Fatalf("add message: %v", err)
		}
	}

	removed, err := store.DeleteSession(ctx, session.ID)
	if err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if removed != 3 {
		t.Errorf("expected 3 removed messages, got %d", removed)
	}

	if _, err := store.Session(ctx, session.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("session should be gone, got %v", err)
	}
	remaining, err := store.RecentMessages(ctx, session.ID, 10)
	if err != nil {
		t.Fatalf("load messages: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("expected no messages, got %d", len(remaining))
	}

	if _, err := store.DeleteSession(ctx, session.ID); err == nil {
		t.Error("deleting a missing session should fail")
	}
	if _, err := store.DeleteSession(ctx, "   "); err == nil {
		t.Error("deleting an empty id should fail")
	}
}

func TestSessionSummaryUpsertAndRecentOtherSessionSummaries(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	current, err := store.CreateSession(ctx, "current", "/tmp/current", "discord")
	if err != nil {
		t.Fatalf("create current session: %v", err)
	}
	first, err := store.CreateSession(ctx, "first", "/tmp/first", "cli")
	if err != nil {
		t.Fatalf("create first session: %v", err)
	}
	second, err := store.EnsureExternalSession(ctx, "text:222333", "discord")
	if err != nil {
		t.Fatalf("create second session: %v", err)
	}

	if err := store.UpsertSessionSummary(ctx, current.ID, "discord", "ringkasan current", 2); err != nil {
		t.Fatalf("upsert current summary: %v", err)
	}
	if err := store.UpsertSessionSummary(ctx, first.ID, "cli", "ringkasan pertama", 4); err != nil {
		t.Fatalf("upsert first summary: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := store.UpsertSessionSummary(ctx, second.ID, "discord", "ringkasan kedua", 6); err != nil {
		t.Fatalf("upsert second summary: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := store.UpsertSessionSummary(ctx, first.ID, "cli", "ringkasan pertama diperbarui", 8); err != nil {
		t.Fatalf("update first summary: %v", err)
	}

	stored, found, err := store.SessionSummary(ctx, first.ID)
	if err != nil {
		t.Fatalf("load first summary: %v", err)
	}
	if !found {
		t.Fatal("expected summary to exist")
	}
	if stored.Source != "cli" || stored.Summary != "ringkasan pertama diperbarui" || stored.MessageCount != 8 {
		t.Fatalf("unexpected updated summary: %+v", stored)
	}
	if stored.UpdatedAt == "" {
		t.Error("expected updated_at to be populated")
	}

	recent, err := store.RecentOtherSessionSummaries(ctx, current.ID, 3, 1000)
	if err != nil {
		t.Fatalf("recent other summaries: %v", err)
	}
	if len(recent) != 2 {
		t.Fatalf("expected 2 summaries excluding current, got %d", len(recent))
	}
	if recent[0].SessionID != first.ID || recent[1].SessionID != second.ID {
		t.Fatalf("summaries should be newest first and exclude current: %+v", recent)
	}
	for _, item := range recent {
		if item.SessionID == current.ID {
			t.Fatalf("excluded session leaked: %+v", item)
		}
	}

	limited, err := store.RecentOtherSessionSummaries(ctx, current.ID, 1, 1000)
	if err != nil {
		t.Fatalf("limited summaries: %v", err)
	}
	if len(limited) != 1 || limited[0].SessionID != first.ID {
		t.Fatalf("expected only newest summary, got %+v", limited)
	}

	truncated, err := store.RecentOtherSessionSummaries(ctx, current.ID, 3, 35)
	if err != nil {
		t.Fatalf("truncated summaries: %v", err)
	}
	totalRunes := 0
	for _, item := range truncated {
		totalRunes += len([]rune(item.Summary))
	}
	if totalRunes > 35 {
		t.Fatalf("total summary chars = %d, want <= 35: %+v", totalRunes, truncated)
	}
	if len(truncated) != 2 || truncated[0].Summary != "ringkasan pertama diperbarui" {
		t.Fatalf("unexpected truncated summaries: %+v", truncated)
	}
	if len([]rune(truncated[1].Summary)) != 7 {
		t.Fatalf("expected second summary truncated to 7 runes, got %q", truncated[1].Summary)
	}

	unicodeSession, err := store.CreateSession(ctx, "unicode", "/tmp/unicode", "cli")
	if err != nil {
		t.Fatalf("create unicode session: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := store.UpsertSessionSummary(ctx, unicodeSession.ID, "cli", "😀😀😀😀😀", 1); err != nil {
		t.Fatalf("upsert unicode summary: %v", err)
	}
	safe, err := store.RecentOtherSessionSummaries(ctx, current.ID, 3, 3)
	if err != nil {
		t.Fatalf("safe truncation: %v", err)
	}
	if len(safe) != 1 || len([]rune(safe[0].Summary)) != 3 || !utf8.ValidString(safe[0].Summary) {
		t.Fatalf("expected rune-safe truncation, got %+v", safe)
	}

	if _, found, err := store.SessionSummary(ctx, "tidak-ada"); err != nil || found {
		t.Fatalf("missing summary should not error or be found: found=%t err=%v", found, err)
	}
}

func TestAddMemoryIfUniqueDeduplicatesTrimmedCaseInsensitiveFacts(t *testing.T) {
	store, _ := openStore(t)
	ctx := context.Background()

	created, inserted, err := store.AddMemoryIfUnique(ctx, "  User menyukai Kopi Tubruk  ", "preference")
	if err != nil {
		t.Fatalf("add unique memory: %v", err)
	}
	if !inserted {
		t.Fatal("expected first fact to be inserted")
	}
	if created.Fact != "User menyukai Kopi Tubruk" || created.Category != "preference" {
		t.Fatalf("unexpected created memory: %+v", created)
	}

	duplicate, inserted, err := store.AddMemoryIfUnique(ctx, "user menyukai kopi tubruk", "general")
	if err != nil {
		t.Fatalf("add duplicate memory: %v", err)
	}
	if inserted {
		t.Fatal("expected case-insensitive duplicate to be skipped")
	}
	if duplicate.ID != created.ID {
		t.Fatalf("expected existing memory id %d, got %d", created.ID, duplicate.ID)
	}

	if _, err := store.AddMemory(ctx, "Proyek bernama Kiara", "project"); err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	if _, inserted, err := store.AddMemoryIfUnique(ctx, "  proyek BERNAMA kiara ", "general"); err != nil || inserted {
		t.Fatalf("expected pre-existing fact duplicate to be skipped, inserted=%t err=%v", inserted, err)
	}
	if _, _, err := store.AddMemoryIfUnique(ctx, "   ", ""); err == nil {
		t.Fatal("expected error for empty fact")
	}

	memories, err := store.Memories(ctx, 10)
	if err != nil {
		t.Fatalf("list memories: %v", err)
	}
	if len(memories) != 2 {
		t.Fatalf("expected 2 unique memories, got %d: %+v", len(memories), memories)
	}
}
