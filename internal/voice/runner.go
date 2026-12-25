package voice

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
)

const maxCommandOutputBytes = 256 << 10

type commandRunner interface {
	Run(ctx context.Context, binary string, arguments []string, stdin string) ([]byte, []byte, error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, binary string, arguments []string, stdin string) ([]byte, []byte, error) {
	command := exec.CommandContext(ctx, binary, arguments...)
	if stdin != "" {
		command.Stdin = strings.NewReader(stdin)
	}

	stdout := newCappedBuffer(maxCommandOutputBytes)
	stderr := newCappedBuffer(maxCommandOutputBytes)
	command.Stdout = stdout
	command.Stderr = stderr

	err := command.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type cappedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

func (b *cappedBuffer) Write(data []byte) (int, error) {
	if remaining := b.limit - b.buffer.Len(); remaining > 0 {
		if len(data) > remaining {
			b.buffer.Write(data[:remaining])
		} else {
			b.buffer.Write(data)
		}
	}
	return len(data), nil
}

func (b *cappedBuffer) Bytes() []byte {
	return b.buffer.Bytes()
}
