package voice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectWAVValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.wav")
	writeWAV(t, path, 16000, 1, 16, 16000)

	info, err := inspectWAV(path)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if info.SampleRate != 16000 || info.Channels != 1 || info.BitsPerSample != 16 {
		t.Errorf("unexpected format: %+v", info)
	}
	if info.durationMS() != 1000 {
		t.Errorf("expected 1000 ms, got %d", info.durationMS())
	}
	if err := info.requireSpeechInput(); err != nil {
		t.Errorf("16 kHz mono should be accepted: %v", err)
	}
}

func TestInspectWAVRejectsWrongFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.wav")
	writeWAV(t, path, 44100, 2, 16, 4410)

	info, err := inspectWAV(path)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	err = info.requireSpeechInput()
	if err == nil {
		t.Fatal("expected error for 44.1 kHz stereo")
	}
	for _, expected := range []string{"16 kHz", "mono", "ffmpeg"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("error should mention %q: %v", expected, err)
		}
	}
}

func TestInspectWAVRejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()

	notWAV := filepath.Join(dir, "catatan.txt")
	if err := os.WriteFile(notWAV, []byte("halo dunia, bukan audio"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := inspectWAV(notWAV); err == nil {
		t.Error("expected error for non-RIFF file")
	}

	short := filepath.Join(dir, "pendek.wav")
	if err := os.WriteFile(short, []byte("RIFF"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := inspectWAV(short); err == nil {
		t.Error("expected error for truncated header")
	}

	truncated := filepath.Join(dir, "terpotong.wav")
	content := buildWAV(16000, 1, 16, 100)
	if err := os.WriteFile(truncated, content[:len(content)-50], 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := inspectWAV(truncated); err == nil {
		t.Error("expected error for truncated data chunk")
	}

	if _, err := inspectWAV(dir); err == nil {
		t.Error("expected error for directory")
	}
}

func TestInspectWAVSkipsUnknownChunks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.wav")
	base := buildWAV(16000, 1, 16, 320)
	withChunk := make([]byte, 0, len(base)+16)
	withChunk = append(withChunk, base[:12]...)
	withChunk = append(withChunk, []byte("LIST")...)
	withChunk = append(withChunk, 4, 0, 0, 0)
	withChunk = append(withChunk, []byte("INFO")...)
	withChunk = append(withChunk, base[12:]...)

	if err := os.WriteFile(path, withChunk, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	info, err := inspectWAV(path)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if info.durationMS() != 20 {
		t.Errorf("expected 20 ms, got %d", info.durationMS())
	}
}
