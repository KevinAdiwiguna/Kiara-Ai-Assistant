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
	"sync"
	"syscall"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/localnode"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/mcp"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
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
	nodeCtx, cancelNode := context.WithCancel(context.Background())
	registry := tools.NewRegistry(nil)
	var mcpManager *mcp.Manager
	if manager, err := mcp.Load(mcp.ConfigPath(), logger); err != nil {
		logger.Printf("mcp: gagal memuat config lokal: %v", err)
	} else if manager != nil {
		manager.Start(nodeCtx)
		registry.SetMCP(manager)
		mcpManager = manager
		logger.Printf("mcp: server lokal dimuat dari %s", mcp.ConfigPath())
	}
	var stopOnce sync.Once
	stopResources := func() {
		stopOnce.Do(func() {
			cancelNode()
			if mcpManager != nil {
				mcpManager.Close()
			}
		})
	}
	defer stopResources()
	server, err := localnode.New(localnode.Config{
		Token:        token,
		AllowedTools: allowedTools,
		Registry:     registry,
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
		stopResources()
	}()

	if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("local node berhenti: %v", err)
	}
}
