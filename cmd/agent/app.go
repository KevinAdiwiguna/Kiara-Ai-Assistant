package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

type App struct {
	client        *ipc.Client
	in            *bufio.Reader
	out           io.Writer
	errOut        io.Writer
	session       memory.Session
	clientID      string
	serverVersion string
	color         bool
	mu            sync.Mutex
}

func (a *App) write(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	io.WriteString(a.out, text)
}

func (a *App) printf(format string, arguments ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fmt.Fprintf(a.out, format, arguments...)
}

func (a *App) banner(ctx context.Context) {
	model := "?"
	keyConfigured := false
	message, err := a.call(ctx, ipc.TypeConfigGet, ipc.ConfigGetRequest{
		Keys: []string{config.KeyLLMModel, config.KeyLLMAPIKey},
	})
	if err == nil {
		var list ipc.ConfigList
		if message.Decode(&list) == nil {
			for _, entry := range list.Entries {
				switch entry.Key {
				case config.KeyLLMModel:
					model = entry.Value
				case config.KeyLLMAPIKey:
					keyConfigured = entry.Value != ""
				}
			}
		}
	}

	var builder strings.Builder
	builder.WriteString("\n")
	fmt.Fprintf(&builder, "  %s %s\n", a.bold(a.cyan("Kiara Agent")), a.dim(a.serverVersion))
	fmt.Fprintf(&builder, "  %s %s %s\n", a.dim("sesi "), a.bold(a.sessionLabel(a.session)), a.dim("· "+a.session.ID))
	fmt.Fprintf(&builder, "  %s %s\n", a.dim("cwd  "), abbreviateHome(a.session.Cwd))
	fmt.Fprintf(&builder, "  %s %s\n", a.dim("model"), model)
	if !keyConfigured {
		fmt.Fprintf(&builder, "  %s\n", a.yellow("! llm_api_key belum diatur · gunakan /config set llm_api_key <key>"))
	}
	fmt.Fprintf(&builder, "  %s\n\n", a.dim("ketik /help untuk daftar perintah"))
	a.write(builder.String())
}

func (a *App) prompt() {
	label := a.session.Name
	if label == "" {
		label = "agent"
	}
	a.write(a.dim("[") + a.cyan(truncateText(label, 20)) + a.dim(" · "+shortID(a.session.ID)) + a.dim("] ") + a.bold("❯") + " ")
}
