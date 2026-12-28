package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/localnode"
)

const (
	defaultListenAddress = "127.0.0.1:7986"
	shutdownTimeout      = 10 * time.Second
)

func main() {
	logger := log.New(os.Stderr, "node: ", log.LstdFlags)
	listenAddress := strings.TrimSpace(os.Getenv("KIARA_NODE_LISTEN"))
	if listenAddress == "" {
		listenAddress = defaultListenAddress
	}
	token := strings.TrimSpace(os.Getenv("KIARA_NODE_TOKEN"))
	if token == "" {
		logger.Fatal("KIARA_NODE_TOKEN wajib diisi")
	}
	toolsRaw := os.Getenv("KIARA_NODE_TOOLS")
	allowedTools := localnode.ParseTools(toolsRaw)
	server, err := localnode.New(localnode.Config{
		Token:        token,
		AllowedTools: allowedTools,
		Logger:       logger,
	})
	if err != nil {
		logger.Fatalf("gagal menyiapkan local node: %v", err)
	}

	httpServer := &http.Server{
		Addr:              listenAddress,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		logger.Fatalf("gagal listen di %s: %v", listenAddress, err)
	}
	logger.Printf("local node aktif di http://%s (%d tool diizinkan)", listenAddress, len(allowedTools))

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-shutdown
		logger.Printf("menerima sinyal berhenti; menutup local node")
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}()

	if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("local node berhenti: %v", err)
	}
}
