package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agent:", err)
		os.Exit(1)
	}
}

func run() error {
	socket := flag.String("socket", ipc.DefaultSocket, "unix socket path")
	sessionRef := flag.String("session", "", "session id or unique prefix")
	flag.Parse()

	client, err := ipc.Dial(*socket)
	if err != nil {
		return fmt.Errorf("%w (jalankan daemon terlebih dahulu: agentd)", err)
	}
	defer client.Close()

	app := &App{
		client: client,
		in:     bufio.NewReader(os.Stdin),
		out:    os.Stdout,
		errOut: os.Stderr,
		color:  isTerminal(os.Stdout),
	}

	ctx := context.Background()
	hello, err := app.call(ctx, ipc.TypeHello, nil)
	if err != nil {
		return err
	}
	var greeting ipc.HelloResult
	if err := hello.Decode(&greeting); err != nil {
		return err
	}
	app.clientID = greeting.ClientID
	app.serverVersion = greeting.Version
	client.SetEventHandler(app.handleEvent)

	if *sessionRef != "" {
		session, err := app.switchSession(ctx, *sessionRef)
		if err != nil {
			return err
		}
		app.session = session
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("resolve working directory: %w", err)
		}
		session, err := app.openSession(ctx, cwd)
		if err != nil {
			return err
		}
		app.session = session
	}

	if flag.NArg() > 0 {
		prompt := strings.TrimSpace(strings.Join(flag.Args(), " "))
		if prompt == "" {
			return errors.New("prompt is empty")
		}
		if strings.HasPrefix(prompt, "/") {
			_, err := app.handleSlash(ctx, prompt)
			return err
		}
		return app.chat(ctx, prompt)
	}
	return app.repl(ctx)
}

func (a *App) openSession(ctx context.Context, cwd string) (memory.Session, error) {
	message, err := a.call(ctx, ipc.TypeSessionOpen, ipc.SessionOpenRequest{Cwd: cwd, Source: "cli"})
	if err != nil {
		return memory.Session{}, err
	}
	var payload ipc.SessionPayload
	if err := message.Decode(&payload); err != nil {
		return memory.Session{}, err
	}
	return payload.Session, nil
}

func (a *App) switchSession(ctx context.Context, reference string) (memory.Session, error) {
	message, err := a.call(ctx, ipc.TypeSessionSwitch, ipc.SessionRef{SessionID: reference})
	if err != nil {
		return memory.Session{}, err
	}
	var payload ipc.SessionPayload
	if err := message.Decode(&payload); err != nil {
		return memory.Session{}, err
	}
	return payload.Session, nil
}

func (a *App) repl(ctx context.Context) error {
	a.banner(ctx)
	for {
		a.prompt()
		line, readErr := a.in.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}

		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			if strings.HasPrefix(trimmed, "/") {
				exit, err := a.handleSlash(ctx, trimmed)
				if err != nil {
					a.printError(err)
				} else if exit {
					a.write(a.dim("bye\n"))
					return nil
				}
			} else if err := a.chat(ctx, trimmed); err != nil {
				a.printError(err)
			}
		}

		if errors.Is(readErr, io.EOF) {
			a.write("\n")
			return nil
		}
	}
}

func (a *App) chat(ctx context.Context, content string) error {
	if a.session.ID == "" {
		return errors.New("belum ada sesi aktif")
	}

	printed := false
	message, err := a.client.Call(ctx, ipc.TypeChat, ipc.ChatRequest{
		SessionID:       a.session.ID,
		Content:         content,
		IsDirectMention: true,
	}, func(event ipc.Message) {
		switch event.Type {
		case ipc.TypeChatDelta:
			var delta ipc.ChatDelta
			if err := event.Decode(&delta); err != nil {
				return
			}
			printed = true
			a.write(delta.Content)
		case ipc.TypeChatTool:
			var tool ipc.ChatTool
			if err := event.Decode(&tool); err != nil {
				return
			}
			printed = true
			a.printf("\n%s\n", a.dim("  ⚙ "+tool.Name+toolPreview(tool.Arguments)))
		}
	})
	if err != nil {
		return err
	}

	var result ipc.ChatResult
	if err := message.Decode(&result); err != nil {
		return err
	}
	if !printed && result.Content != "" {
		a.write(result.Content)
	}
	a.write("\n")
	return nil
}

func (a *App) call(ctx context.Context, typ string, payload any) (ipc.Message, error) {
	return a.client.Call(ctx, typ, payload, nil)
}

func (a *App) handleEvent(event ipc.Message) {
	if event.Type != ipc.TypeConfigUpdate {
		return
	}
	var update ipc.ConfigUpdated
	if err := event.Decode(&update); err != nil {
		return
	}
	if update.Origin != "" && update.Origin == a.clientID {
		return
	}
	a.printf("\n%s\n", a.dim("· config diperbarui: "+update.Key))
}

func (a *App) printError(err error) {
	a.printf("%s\n", a.red("error: "+err.Error()))
}
