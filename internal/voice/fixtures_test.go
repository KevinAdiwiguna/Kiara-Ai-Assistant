package voice

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildWAV(sampleRate, channels, bitsPerSample, frames int) []byte {
	bytesPerSample := bitsPerSample / 8
	dataBytes := frames * channels * bytesPerSample
	buffer := make([]byte, 0, 44+dataBytes)

	buffer = append(buffer, []byte("RIFF")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(36+dataBytes))
	buffer = append(buffer, []byte("WAVE")...)
	buffer = append(buffer, []byte("fmt ")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, 16)
	buffer = binary.LittleEndian.AppendUint16(buffer, 1)
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(channels))
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(sampleRate))
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(sampleRate*channels*bytesPerSample))
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(channels*bytesPerSample))
	buffer = binary.LittleEndian.AppendUint16(buffer, uint16(bitsPerSample))
	buffer = append(buffer, []byte("data")...)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(dataBytes))
	buffer = append(buffer, make([]byte, dataBytes)...)
	return buffer
}

func writeWAV(t *testing.T, path string, sampleRate, channels, bitsPerSample, frames int) {
	t.Helper()
	if err := os.WriteFile(path, buildWAV(sampleRate, channels, bitsPerSample, frames), 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
}

func writeFixture(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}
