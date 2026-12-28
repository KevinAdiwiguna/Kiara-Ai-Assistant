BIN_DIR := bin
GO ?= go

.PHONY: build test vet fmt install clean bridge bridge-typecheck

build:
	mkdir -p $(BIN_DIR)
	$(GO) build -trimpath -ldflags "-s -w" -o $(BIN_DIR)/agentd ./cmd/agentd
	$(GO) build -trimpath -ldflags "-s -w" -o $(BIN_DIR)/agent ./cmd/agent
	$(GO) build -trimpath -ldflags "-s -w" -o $(BIN_DIR)/agent-node ./cmd/agent-node

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w .

bridge:
	cd discord-bridge && bun install

bridge-typecheck:
	cd discord-bridge && bun x tsc --noEmit

install: build
	install -Dm755 $(BIN_DIR)/agentd $(HOME)/.local/bin/agentd
	install -Dm755 $(BIN_DIR)/agent $(HOME)/.local/bin/agent
	install -Dm755 $(BIN_DIR)/agent-node $(HOME)/.local/bin/agent-node

clean:
	rm -rf $(BIN_DIR)
