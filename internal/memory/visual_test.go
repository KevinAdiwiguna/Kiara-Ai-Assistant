package memory

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
)

func openVisualTestStore(t *testing.T, maxEntries int) (*VisualStore, string) {
	t.Helper()
	if maxEntries > 0 {
		t.Setenv(VisualMemoryMaxEnv, strconv.Itoa(maxEntries))
	}
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	dir := filepath.Join(t.TempDir(), "visual-memory")
	return NewVisualStore(database, dir), dir
}

func testVisualDataURL(payload string) string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte(payload))
}

func TestVisualStoreSavesLoadsSearchesAndPrunes(t *testing.T) {
	ctx := context.Background()
	store, dir := openVisualTestStore(t, 2)

	first, err := store.Save(ctx, VisualObservation{
		Source:       "screen",
		SourceLabel:  "screenshot monitor eDP-1",
		SessionID:    "discord-room",
		Question:     "Ada error?",
		Description:  "Layar menampilkan terminal dengan error merah.",
		ImageDataURL: testVisualDataURL("first-jpeg"),
	})
	if err != nil {
		t.Fatalf("save first: %v", err)
	}
	if first.ID != 1 || !strings.HasPrefix(first.ImagePath, dir) || first.ImageBytes != int64(len("first-jpeg")) {
		t.Fatalf("unexpected first memory: %+v", first)
	}
	data, err := os.ReadFile(first.ImagePath)
	if err != nil || string(data) != "first-jpeg" {
		t.Fatalf("stored image mismatch data=%q err=%v", string(data), err)
	}
	dataURL, size, err := EncodeVisualDataURL(first.ImagePath)
	if err != nil || size != int64(len("first-jpeg")) || dataURL != testVisualDataURL("first-jpeg") {
		t.Fatalf("encode visual data url mismatch size=%d err=%v", size, err)
	}

	second, err := store.Save(ctx, VisualObservation{
		Source:       "wallpaper",
		SourceLabel:  "wallpaper aktif biru.jpg",
		Description:  "Wallpaper bergaya anime biru.",
		ImageDataURL: testVisualDataURL("second-jpeg"),
	})
	if err != nil {
		t.Fatalf("save second: %v", err)
	}
	third, err := store.Save(ctx, VisualObservation{
		Source:       "screen",
		SourceLabel:  "screenshot monitor eDP-1",
		Description:  "Error yang sama masih menumpuk di terminal.",
		ImageDataURL: testVisualDataURL("third-jpeg"),
	})
	if err != nil {
		t.Fatalf("save third: %v", err)
	}

	if _, err := store.Get(ctx, first.ID); err == nil {
		t.Fatal("oldest memory should be pruned")
	}
	if _, err := os.Stat(first.ImagePath); !os.IsNotExist(err) {
		t.Fatalf("oldest image file should be removed, stat err=%v", err)
	}
	if _, err := store.Get(ctx, second.ID); err != nil {
		t.Fatalf("second memory should remain: %v", err)
	}
	if _, err := store.Get(ctx, third.ID); err != nil {
		t.Fatalf("third memory should remain: %v", err)
	}

	recent, err := store.Recent(ctx, "screen", 10)
	if err != nil || len(recent) != 1 || recent[0].ID != third.ID {
		t.Fatalf("unexpected recent screen memories: %+v err=%v", recent, err)
	}
	latest, found, err := store.LatestBySource(ctx, "screen")
	if err != nil || !found || latest.ID != third.ID {
		t.Fatalf("unexpected latest screen memory: %+v found=%v err=%v", latest, found, err)
	}
	foundRecords, err := store.Search(ctx, "error", "screen", 10)
	if err != nil || len(foundRecords) != 1 || foundRecords[0].ID != third.ID {
		t.Fatalf("unexpected search results: %+v err=%v", foundRecords, err)
	}
	if _, err := store.Save(ctx, VisualObservation{Description: "tanpa gambar"}); err == nil {
		t.Fatal("expected error for missing image")
	}
	if _, err := store.Save(ctx, VisualObservation{Description: " ", ImageDataURL: testVisualDataURL("x")}); err == nil {
		t.Fatal("expected error for empty description")
	}
}

func TestVisualStoreRejectsInvalidDataURLAndSupportsEmptySource(t *testing.T) {
	ctx := context.Background()
	store, _ := openVisualTestStore(t, 0)
	for _, raw := range []string{"", "plain", "data:text/plain;base64,YQ==", "data:image/jpeg;base64,!!!"} {
		if _, err := store.Save(ctx, VisualObservation{Description: "uji", ImageDataURL: raw}); err == nil {
			t.Errorf("expected invalid data URL error for %q", raw)
		}
	}
	if _, err := store.Save(ctx, VisualObservation{Source: "screen", Description: "semua", ImageDataURL: testVisualDataURL("ok")}); err != nil {
		t.Fatalf("save: %v", err)
	}
	records, err := store.Recent(ctx, "", 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("recent all sources = %+v err=%v", records, err)
	}
	if _, found, err := store.LatestBySource(ctx, "image"); err != nil || found {
		t.Fatalf("unexpected latest image found=%v err=%v", found, err)
	}
	if _, err := store.Get(ctx, 999); err == nil {
		t.Fatal("expected not found error")
	}
}
