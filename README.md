# Kiara Agent

Kiara Agent adalah asisten AI pribadi lokal untuk Linux (Arch/CachyOS + Hyprland) yang terdiri dari tiga komponen utama:

- **`kiara-agentd`** — daemon Go yang menyimpan sesi, memori, konfigurasi, menjalankan tool, dan melayani IPC Unix socket `/tmp/kiara-agent.sock`.
- **`agent`** — CLI client untuk chat interaktif/one-shot dan mengelola konfigurasi lewat daemon.
- **`discord-bridge`** — bridge Bun/TypeScript untuk chat teks Discord, voice channel, musik, Minecraft (Mineflayer), heartbeat, dan Web Control UI lokal.
- **`agent-node`** — local node opsional di PC untuk mengeksekusi tool yang butuh akses lokal (desktop, file, shell, wallpaper) ketika core berjalan di VPS.

Konfigurasi utama disimpan di SQLite `~/.local/share/kiara-agent/agent.db` (mode WAL), bukan di file statis. Environment variable hanya dipakai untuk opsi operasional dan override tertentu.

## Quick Start

### Clone repositori

```bash
git clone git@github.com:KevinAdiwiguna/Kiara-Ai-Assistant.git
cd Kiara-Ai-Assistant
```

### Prasyarat

- Go >= 1.26 (sesuai `go.mod`).
- Bun >= 1.2 untuk `discord-bridge`.
- systemd user (opsional tetapi disarankan untuk layanan latar belakang).
- Paket pendukung voice/desktop sesuai kebutuhan: `ffmpeg`, `yt-dlp`, `whisper.cpp`, `edge-tts`, `pipewire`, `wl-clipboard`, dan `hyprland`/`caelestia` untuk tool desktop.

### 1. Siapkan environment

```bash
cp .env.example .env
# isi nilai yang diperlukan, jangan commit .env
```

`OWNER_DISCORD_ID`, `OWNER_NAME`, dan opsi voice/heartbeat dibaca dari environment. Token Discord, API key LLM/STT/TTS, dan konfigurasi lain bisa diisi lewat CLI atau Web UI.

### 2. Install dependency bridge

```bash
cd discord-bridge && bun install
cd ..
```

### 3. Build / install

```bash
make build
make install
install -m 755 scripts/kiara ~/.local/bin/kiara
```

Atau deploy sekaligus binary Go, source bridge, dan restart service dengan:

```bash
./scripts/kiara rebuild
```

### 4. Pasang service systemd user

```bash
mkdir -p ~/.config/systemd/user
cp deploy/kiara-agentd.service deploy/kiara-discord.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now kiara-agentd.service kiara-discord.service
```

Service bridge mengasumsikan working directory `~/.local/share/kiara-agent/discord-bridge` dan Bun di `~/.bun/bin/bun`. `kiara rebuild` menyalin source bridge, `package.json`, `bun.lock`, `tsconfig.json`, dan `soundboard/` ke lokasi tersebut.

### 5. Verifikasi

```bash
go test ./...
(cd discord-bridge && bun test)
kiara status
systemctl --user is-active kiara-agentd kiara-discord
agent "Balas hanya dengan kata: oke"
```

Web Control UI tersedia di [http://127.0.0.1:7985/config](http://127.0.0.1:7985/config) saat `kiara-discord` berjalan.

## Struktur Repository

```text
cmd/
  agent/                  CLI client (IPC)
  agentd/                 entrypoint daemon Go
  agent-node/             local node HTTP server untuk tool PC (dipanggil daemon via Tailscale)
internal/
  config/                 definisi key configs + masking
  daemon/                 orkestrasi chat, tool, heartbeat, auto-summary
    prompts/              prompt tertanam (skills.md, caelestia.md)
  db/                     koneksi SQLite, pragma, migrasi
  ipc/                    protokol, server, client Unix socket
  localnode/              handler HTTP + allowlist tool untuk agent-node
  minecraft/              client RCON untuk operator Minecraft
  llm/                    client LLM OpenAI-compatible
  mcp/                    integrasi MCP
  memory/                 sesi, pesan, memori, visual memory
  tools/                  implementasi tool
  voice/                  STT/TTS/batch voice daemon
  version/
discord-bridge/
  src/
    index.ts              entrypoint Bun
    bot/                  teks Discord, auth, gate, session, attachment
    voice/                pipeline voice, STT/TTS, playback, VAD
    music/                kontrol musik yt-dlp/ffmpeg
    config/               config UI, control server, static web
    daemon/               client IPC dan protokol bridge
    shared/               logger dan util
  tests/                  unit test Bun
docs/                     dokumentasi detail
deploy/                   unit systemd user + contoh MCP
scripts/                  kiara helper + helper image generation
soundboard/               aset klip suara aktif
experiments/              arsip eksperimen lokal (di-ignore git)
```

## Dokumentasi Detail

- [Arsitektur](docs/ARCHITECTURE.md) — diagram IPC, session/memori lintas sesi, pipeline voice, Web Control UI, dan local node untuk akses PC dari VPS.
- [Perintah](docs/COMMANDS.md) — command management `kiara`, CLI `agent`, slash/text command Discord, dan `agentd`.
- [Konfigurasi](docs/CONFIGURATION.md) — key tabel `configs`, environment variable `.env.example`, dan catatan provider TTS (ElevenLabs/Cartesia).
- [Katalog Fitur](docs/FEATURES.md) — peta lengkap fitur aktif, tools, hak akses, contoh skenario, dan catatan fitur deprecated/perlu setup.
