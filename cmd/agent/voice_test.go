package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnquote(t *testing.T) {
	cases := map[string]string{
		`"halo, tes suara"`: "halo, tes suara",
		`'halo'`:            "halo",
		`  " teks "  `:      "teks",
		`halo tanpa kutip`:  "halo tanpa kutip",
		`"tidak ditutup`:    `"tidak ditutup`,
		`""`:                "",
	}
	for input, expected := range cases {
		if result := unquote(input); result != expected {
			t.Errorf("unquote(%q) = %q, want %q", input, result, expected)
		}
	}
}

func TestResolveCLIPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	resolved, err := resolveCLIPath("~/Musik/ucapan.wav")
	if err != nil {
		t.Fatalf("resolve home path: %v", err)
	}
	if resolved != filepath.Join(home, "Musik", "ucapan.wav") {
		t.Errorf("unexpected home resolution: %s", resolved)
	}

	relative, err := resolveCLIPath("berkas.wav")
	if err != nil {
		t.Fatalf("resolve relative path: %v", err)
	}
	if !filepath.IsAbs(relative) {
		t.Errorf("relative path should become absolute: %s", relative)
	}

	if _, err := resolveCLIPath("   "); err == nil {
		t.Error("expected error for empty path")
	}
}

func TestHandleVoiceHelpAndUnknown(t *testing.T) {
	out := &bytes.Buffer{}
	app := &App{out: out, errOut: out}

	if err := app.handleVoice(context.Background(), ""); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(out.String(), "/voice test") {
		t.Errorf("help should mention /voice test: %q", out.String())
	}

	err := app.handleVoice(context.Background(), "terbang")
	if err == nil {
		t.Fatal("expected unknown subcommand error")
	}
	if !strings.Contains(err.Error(), "tidak dikenal") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestHandleVoiceRequiresArguments(t *testing.T) {
	app := &App{out: &bytes.Buffer{}, errOut: &bytes.Buffer{}}

	if err := app.handleVoice(context.Background(), "test"); err == nil {
		t.Error("expected error for missing test text")
	} else if !strings.Contains(err.Error(), "pakai") {
		t.Errorf("unexpected error: %v", err)
	}

	if err := app.handleVoice(context.Background(), "transcribe"); err == nil {
		t.Error("expected error for missing transcribe path")
	} else if !strings.Contains(err.Error(), "pakai") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestResolveCLIPathKeepsAbsolute(t *testing.T) {
	absolute := filepath.Join(os.TempDir(), "kiara-voice-test.wav")
	resolved, err := resolveCLIPath(absolute)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved != absolute {
		t.Errorf("absolute path changed: %s", resolved)
	}
}
