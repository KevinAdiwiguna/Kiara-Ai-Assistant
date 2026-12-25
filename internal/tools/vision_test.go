package tools

import (
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func writeVisionFixture(t *testing.T, width, height int) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home dir: %v", err)
	}
	dir, err := os.MkdirTemp(home, ".kiara-vision-test-*")
	if err != nil {
		t.Fatalf("temp fixture dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "fixture.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	defer file.Close()
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			picture.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return path
}

func TestVisionLookValidationAndGuest(t *testing.T) {
	registry := NewRegistry(nil)
	cwd := t.TempDir()

	if _, err := registry.ExecuteIn(context.Background(), "vision_look", `{"action":"wallpaper"}`, ExecuteOptions{Cwd: cwd, IsOwner: false}); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only error, got %v", err)
	}
	cases := []string{
		`{"action":"terbang"}`,
		`{"action":"image"}`,
		`{"action":"image","path":"tidak-ada.png"}`,
		`{"action":"image","path":"/etc/passwd"}`,
	}
	for _, arguments := range cases {
		if _, err := registry.Execute(context.Background(), "vision_look", arguments, cwd); err == nil {
			t.Errorf("expected error for %s", arguments)
		}
	}

	fixture := writeVisionFixture(t, 64, 64)
	if _, err := registry.Execute(context.Background(), "vision_look", `{"action":"image","path":"`+fixture+`"}`, cwd); err == nil || !strings.Contains(err.Error(), "belum dikonfigurasi") {
		t.Fatalf("expected analyzer missing error, got %v", err)
	}
}

func TestVisionLookImageResizesAndForwardsQuestion(t *testing.T) {
	fixture := writeVisionFixture(t, 2000, 1000)
	registry := NewRegistry(nil)
	var captured VisionRequest
	registry.SetVisionAnalyzer(func(_ context.Context, request VisionRequest) (string, error) {
		captured = request
		return "Karakter uji dengan latar biru.", nil
	})

	output, err := registry.Execute(context.Background(), "vision_look", `{"action":"image","path":"`+fixture+`","question":"Apa warna dominannya?"}`, t.TempDir())
	if err != nil {
		t.Fatalf("vision_look: %v", err)
	}
	if !strings.Contains(output, "Karakter uji dengan latar biru.") || !strings.Contains(output, "gambar fixture.png") {
		t.Fatalf("unexpected output: %s", output)
	}
	if captured.Question != "Apa warna dominannya?" || !strings.Contains(captured.Source, "gambar fixture.png") {
		t.Fatalf("unexpected request metadata: %+v", captured)
	}
	if !strings.HasPrefix(captured.ImageDataURL, "data:image/jpeg;base64,") {
		t.Fatalf("expected jpeg data URL, got prefix %.60s", captured.ImageDataURL)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(captured.ImageDataURL, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatalf("decode data url: %v", err)
	}
	config, err := jpeg.DecodeConfig(strings.NewReader(string(decoded)))
	if err != nil {
		t.Fatalf("decode resized jpeg: %v", err)
	}
	if config.Width > 1024 || config.Height > 1024 {
		t.Fatalf("resized image too large: %dx%d", config.Width, config.Height)
	}
	if config.Width != 1024 || config.Height != 512 {
		t.Fatalf("unexpected resized dimensions: %dx%d", config.Width, config.Height)
	}

	registry.SetVisionAnalyzer(func(_ context.Context, _ VisionRequest) (string, error) {
		return "", os.ErrDeadlineExceeded
	})
	if _, err := registry.Execute(context.Background(), "vision_look", `{"action":"image","path":"`+fixture+`"}`, t.TempDir()); err == nil || !strings.Contains(err.Error(), "vision_look gagal") {
		t.Fatalf("expected analyzer error, got %v", err)
	}
}

func TestVisionLookWallpaperAndScreen(t *testing.T) {
	fixture := writeVisionFixture(t, 320, 180)
	binDir := t.TempDir()
	originalPath := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+originalPath)
	t.Setenv("VISION_FIXTURE", fixture)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")

	caelestiaScript := "#!/bin/sh\nprintf '%s\\n' \"$VISION_FIXTURE\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "caelestia"), []byte(caelestiaScript), 0o755); err != nil {
		t.Fatalf("write fake caelestia: %v", err)
	}
	hyprctlScript := "#!/bin/sh\nif [ \"$1\" = \"monitors\" ]; then printf '%s' '[{\"name\":\"eDP-1\",\"focused\":true}]'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "hyprctl"), []byte(hyprctlScript), 0o755); err != nil {
		t.Fatalf("write fake hyprctl: %v", err)
	}
	grimScript := "#!/bin/sh\nfor last in \"$@\"; do :; done\ncat \"$VISION_FIXTURE\" > \"$last\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "grim"), []byte(grimScript), 0o755); err != nil {
		t.Fatalf("write fake grim: %v", err)
	}

	registry := NewRegistry(nil)
	var sources []string
	registry.SetVisionAnalyzer(func(_ context.Context, request VisionRequest) (string, error) {
		sources = append(sources, request.Source)
		return "Deskripsi dari " + request.Source, nil
	})

	if output, err := registry.Execute(context.Background(), "vision_look", `{"action":"wallpaper"}`, t.TempDir()); err != nil {
		t.Fatalf("wallpaper vision: %v", err)
	} else if !strings.Contains(output, "wallpaper aktif fixture.png") {
		t.Fatalf("unexpected wallpaper output: %s", output)
	}
	if output, err := registry.Execute(context.Background(), "vision_look", `{"action":"screen"}`, t.TempDir()); err != nil {
		t.Fatalf("screen vision: %v", err)
	} else if !strings.Contains(output, "screenshot monitor eDP-1") {
		t.Fatalf("unexpected screen output: %s", output)
	}
	if output, err := registry.Execute(context.Background(), "vision_look", `{"action":"screen","monitor":"all"}`, t.TempDir()); err != nil {
		t.Fatalf("all monitors vision: %v", err)
	} else if !strings.Contains(output, "screenshot semua monitor") {
		t.Fatalf("unexpected all monitors output: %s", output)
	}
	if len(sources) != 3 || !strings.Contains(sources[0], "fixture.png") || !strings.Contains(sources[1], "eDP-1") {
		t.Fatalf("unexpected sources: %v", sources)
	}
}

func newVisionTestRegistry(t *testing.T) (*Registry, *memory.VisualStore) {
	t.Helper()
	ctx := context.Background()
	database, err := db.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	store := memory.NewVisualStore(database, filepath.Join(t.TempDir(), "visual-memory"))
	registry := NewRegistry(nil)
	registry.SetVisualMemory(store)
	return registry, store
}

func TestVisionLookAutoSavesAndRecallsVisualMemory(t *testing.T) {
	fixture := writeVisionFixture(t, 64, 64)
	registry, store := newVisionTestRegistry(t)
	registry.SetVisionAnalyzer(func(_ context.Context, request VisionRequest) (string, error) {
		return "Layar menampilkan dialog error merah.", nil
	})

	output, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"image","path":"`+fixture+`","question":"Ada error?"}`,
		ExecuteOptions{Cwd: t.TempDir(), IsOwner: true, SessionID: "sesi-uji"})
	if err != nil {
		t.Fatalf("vision_look: %v", err)
	}
	if !strings.Contains(output, "Ingatan visual: #1") || !strings.Contains(output, "gambar tersimpan:") {
		t.Fatalf("output missing visual memory info: %s", output)
	}
	records, err := store.Recent(context.Background(), "image", 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("visual memory records = %+v err=%v", records, err)
	}
	record := records[0]
	if record.SessionID != "sesi-uji" || record.Description != "Layar menampilkan dialog error merah." || record.Question != "Ada error?" {
		t.Fatalf("unexpected visual memory record: %+v", record)
	}
	if info, statErr := os.Stat(record.ImagePath); statErr != nil || info.Size() == 0 {
		t.Fatalf("stored visual image missing: %v", statErr)
	}

	recall, err := registry.ExecuteIn(context.Background(), "vision_look", `{"action":"recall","query":"dialog"}`, ExecuteOptions{Cwd: t.TempDir(), IsOwner: true})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, expected := range []string{"Ingatan visual tersimpan (1)", "#1", "dialog error merah", record.ImagePath} {
		if !strings.Contains(recall, expected) {
			t.Errorf("recall output missing %q: %s", expected, recall)
		}
	}
	emptyRecall, err := registry.ExecuteIn(context.Background(), "vision_look", `{"action":"recall","source":"screen"}`, ExecuteOptions{Cwd: t.TempDir(), IsOwner: true})
	if err != nil || !strings.Contains(emptyRecall, "Belum ada ingatan visual") {
		t.Fatalf("unexpected empty recall: %q err=%v", emptyRecall, err)
	}
}

func TestVisionLookComparesWithLastAndStoredMemory(t *testing.T) {
	firstFixture := writeVisionFixture(t, 64, 64)
	secondFixture := writeVisionFixture(t, 96, 48)
	registry, store := newVisionTestRegistry(t)
	var captured []VisionRequest
	call := 0
	registry.SetVisionAnalyzer(func(_ context.Context, request VisionRequest) (string, error) {
		captured = append(captured, request)
		call++
		return "Analisis ke-" + string(rune('0'+call)), nil
	})

	if _, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"image","path":"`+firstFixture+`"}`,
		ExecuteOptions{Cwd: t.TempDir(), IsOwner: true}); err != nil {
		t.Fatalf("first look: %v", err)
	}
	output, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"image","path":"`+secondFixture+`","compare_with":"last","question":"Apa yang berubah?"}`,
		ExecuteOptions{Cwd: t.TempDir(), IsOwner: true})
	if err != nil {
		t.Fatalf("second look compare: %v", err)
	}
	if !strings.Contains(output, "vs ingatan visual #1") || !strings.Contains(output, "Ingatan visual: #2") {
		t.Fatalf("unexpected compare output: %s", output)
	}
	if len(captured) != 2 {
		t.Fatalf("expected two analyzer calls, got %d", len(captured))
	}
	if captured[1].ReferenceImageDataURL == "" {
		t.Fatal("second look should include reference image")
	}
	if !strings.HasPrefix(captured[1].ReferenceImageDataURL, "data:image/jpeg;base64,") {
		t.Fatalf("unexpected reference data url prefix: %.60s", captured[1].ReferenceImageDataURL)
	}
	if !strings.Contains(captured[1].ReferenceSource, "ingatan visual #1") {
		t.Fatalf("reference source missing id: %s", captured[1].ReferenceSource)
	}
	records, err := store.Recent(context.Background(), "image", 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("expected two stored visual memories, got %+v err=%v", records, err)
	}

	compareOutput, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"compare","memory_id":1,"compare_with":"2","question":"Bandingkan"}`,
		ExecuteOptions{Cwd: t.TempDir(), IsOwner: true})
	if err != nil {
		t.Fatalf("compare stored memories: %v", err)
	}
	if !strings.Contains(compareOutput, "bandingkan ingatan visual #1") || !strings.Contains(compareOutput, "dengan #2") {
		t.Fatalf("unexpected stored compare output: %s", compareOutput)
	}
	if len(captured) != 3 || captured[2].ReferenceImageDataURL == "" {
		t.Fatalf("stored compare did not send reference image: %+v", captured)
	}
	records, err = store.Recent(context.Background(), "image", 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("compare action should not create a new memory: %+v err=%v", records, err)
	}
}

func TestVisionLookCompareErrorsAreClear(t *testing.T) {
	fixture := writeVisionFixture(t, 32, 32)
	registry, _ := newVisionTestRegistry(t)
	registry.SetVisionAnalyzer(func(_ context.Context, _ VisionRequest) (string, error) {
		return "deskripsi", nil
	})
	if _, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"image","path":"`+fixture+`","compare_with":"last"}`,
		ExecuteOptions{Cwd: t.TempDir(), IsOwner: true}); err == nil || !strings.Contains(err.Error(), "belum ada ingatan visual") {
		t.Fatalf("expected missing previous memory error, got %v", err)
	}
	if _, err := registry.ExecuteIn(context.Background(), "vision_look",
		`{"action":"recall"}`, ExecuteOptions{Cwd: t.TempDir(), IsOwner: false}); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only recall error, got %v", err)
	}
}
