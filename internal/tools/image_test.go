package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageEditOwnerOnlyAndUsesHelper(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "fake_helper.py")
	script := `#!/usr/bin/env python3
import argparse, json, pathlib
p=argparse.ArgumentParser()
p.add_argument("--prompt", default="")
p.add_argument("--input-image", default="")
p.add_argument("--aspect-ratio", default="16:9")
p.add_argument("--output", required=True)
p.add_argument("--timeout", default="180")
a=p.parse_args()
out=pathlib.Path(a.output)
out.parent.mkdir(parents=True, exist_ok=True)
out.write_bytes(b"\x89PNG\r\n\x1a\nfake")
print(json.dumps({"ok":True,"output_path":str(out.resolve()),"width":1920,"height":1080,"mime":"image/png"}))
`
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	t.Setenv("KIARA_GEMINI_IMAGE_HELPER", helper)
	registry := NewRegistry(nil)
	input := filepath.Join(dir, "ref.jpeg")
	if err := os.WriteFile(input, []byte("fake-image"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	output := filepath.Join(dir, "out", "wallpaper.png")
	arguments := `{"input_image":"` + input + `","prompt":"wallpaper anime HD","aspect_ratio":"16:9","output_path":"` + output + `"}`
	text, err := registry.ExecuteIn(context.Background(), "image_edit", arguments, ExecuteOptions{
		Cwd:     dir,
		IsOwner: true,
	})
	if err != nil {
		t.Fatalf("image_edit: %v", err)
	}
	if !strings.Contains(text, output) || !strings.Contains(text, "1920x1080") {
		t.Errorf("unexpected image_edit output: %s", text)
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		t.Errorf("output image missing: %v", err)
	}
	if _, err := registry.ExecuteIn(context.Background(), "image_edit", arguments, ExecuteOptions{Cwd: dir, IsOwner: false}); err == nil {
		t.Error("image_edit should reject non-owner")
	}
	if _, err := registry.ExecuteIn(context.Background(), "image_edit", `{"prompt":"   "}`, ExecuteOptions{Cwd: dir, IsOwner: true}); err == nil {
		t.Error("image_edit should reject empty prompt")
	}
	if _, err := registry.ExecuteIn(context.Background(), "image_edit", `{"prompt":"x","input_image":"tidak-ada.jpeg"}`, ExecuteOptions{Cwd: dir, IsOwner: true}); err == nil {
		t.Error("image_edit should reject missing input image")
	}
}

func TestSetWallpaperCaelestiaAndFallback(t *testing.T) {
	image := filepath.Join(t.TempDir(), "wall.jpg")
	if err := os.WriteFile(image, []byte("fake"), 0o644); err != nil {
		t.Fatalf("write image: %v", err)
	}
	binDir := t.TempDir()
	argsLog := filepath.Join(t.TempDir(), "args.log")
	writeExecutable(t, filepath.Join(binDir, "caelestia"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$WALLPAPER_LOG\"\nexit 0\n")
	writeExecutable(t, filepath.Join(binDir, "swww"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$WALLPAPER_LOG\"\nexit 0\n")
	t.Setenv("PATH", binDir)
	t.Setenv("WALLPAPER_LOG", argsLog)
	registry := NewRegistry(nil)
	text, err := registry.ExecuteIn(context.Background(), "set_wallpaper", `{"image_path":"`+image+`"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("set_wallpaper: %v", err)
	}
	if !strings.Contains(text, "Caelestia") || !strings.Contains(text, "wall.jpg") {
		t.Errorf("unexpected set_wallpaper output: %s", text)
	}
	raw, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(raw), "wallpaper\n-f\n"+image) {
		t.Errorf("caelestia args unexpected: %q", raw)
	}

	writeExecutable(t, filepath.Join(binDir, "caelestia"), "#!/bin/sh\nexit 1\n")
	text, err = registry.ExecuteIn(context.Background(), "set_wallpaper", `{"image_path":"`+image+`"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("set_wallpaper fallback: %v", err)
	}
	if !strings.Contains(text, "swww") {
		t.Errorf("expected swww fallback, got: %s", text)
	}
	raw, _ = os.ReadFile(argsLog)
	if !strings.Contains(string(raw), "img\n"+image+"\n--transition-type\nwipe\n--transition-fps\n60") {
		t.Errorf("swww args unexpected: %q", raw)
	}
	if _, err := registry.ExecuteIn(context.Background(), "set_wallpaper", `{"image_path":"`+image+`"}`, ExecuteOptions{IsOwner: false}); err == nil {
		t.Error("set_wallpaper should reject non-owner")
	}
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write executable %s: %v", path, err)
	}
}
