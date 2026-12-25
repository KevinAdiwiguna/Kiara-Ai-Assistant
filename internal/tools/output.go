package tools

import (
	"bytes"
	"fmt"
	"strings"
)

const (
	maxToolOutputRunes    = 16000
	maxShellOutputRunes   = 10000
	maxCommandOutputBytes = 64 << 10
	maxFileReadBytes      = 128 << 10
	maxClipboardBytes     = 256 << 10
	maxDirectoryEntries   = 300
)

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
	total  int64
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.total += int64(len(data))
	if b.limit <= 0 {
		return len(data), nil
	}
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		return len(data), nil
	}
	if len(data) > remaining {
		data = data[:remaining]
	}
	b.buffer.Write(data)
	return len(data), nil
}

func (b *limitedBuffer) String() string {
	return b.buffer.String()
}

func (b *limitedBuffer) Truncated() bool {
	return b.total > int64(b.buffer.Len())
}

func truncateOutput(value string) string {
	return truncateRunes(value, maxToolOutputRunes)
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	marker := "\n… (output dipotong)"
	keep := limit - len([]rune(marker))
	if keep < 0 {
		keep = 0
	}
	return string(runes[:keep]) + marker
}

func formatSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	units := []string{"KB", "MB", "GB", "TB"}
	for _, suffix := range units {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f PB", value/unit)
}

func trimSpace(value string) string {
	return strings.TrimSpace(value)
}

func outputOrPlaceholder(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(tidak ada output)"
	}
	return value
}
