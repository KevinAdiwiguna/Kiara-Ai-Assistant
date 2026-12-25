package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/daemon"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/db"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/version"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentd:", err)
		os.Exit(1)
	}
}

func run() error {
	socket := flag.String("socket", ipc.DefaultSocket, "unix socket path")
	databasePath := flag.String("db", "", "sqlite database path")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Version)
		return nil
	}
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}

	path := *databasePath
	if path == "" {
		resolved, err := db.DefaultPath()
		if err != nil {
			return err
		}
		path = resolved
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(ctx, path)
	if err != nil {
		return err
	}
	defer database.Close()

	service, err := daemon.NewService(ctx, database, *socket, version.Version)
	if err != nil {
		return err
	}
	defer service.Close()

	server := ipc.NewServer(*socket, service.Handle)
	service.SetBroadcast(server.Broadcast)

	if err := ipc.EnsureSocketAvailable(*socket); err != nil {
		return err
	}

	logger := log.New(os.Stderr, "agentd: ", log.LstdFlags|log.Lmsgprefix)
	logger.Printf("kiara-agent %s", version.Version)
	logger.Printf("database %s", path)
	logger.Printf("socket   %s", *socket)
	if err := service.EnableMCP(ctx); err != nil {
		logger.Printf("mcp diabaikan: %v", err)
	}
	if !service.APIKeyConfigured(ctx) {
		logger.Printf("llm_api_key belum diatur; chat akan mengembalikan instruksi konfigurasi")
	}
	daemon.StartHeartbeatWorker(ctx, service, "")

	if err := server.Serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	logger.Printf("berhenti")
	return nil
}
