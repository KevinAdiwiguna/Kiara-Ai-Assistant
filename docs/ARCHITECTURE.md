# Arsitektur Kiara Agent

Dokumen ini menjelaskan alur runtime utama setelah struktur folder dirapikan.

## 1. Alur Komunikasi

```text
Discord Server / DM
  ├─ text  ──> discord-bridge/src/bot/bot.ts
  └─ voice ──> discord-bridge/src/voice/voice.ts
                    │
CLI `agent` ────────┤  (Unix socket IPC, JSON per baris, env KIARA_SOCKET)
                    ▼
          /tmp/kiara-agent.sock   (permission 0600)
                    │
                    ▼
          kiara-agentd (Go, satu proses)
            ├── internal/daemon  : chat, tool loop, heartbeat, auto-summary
            ├── internal/llm     : streaming OpenAI-compatible
            ├── internal/voice   : STT/TTS batch
            ├── internal/tools   : filesystem, shell, desktop, music, MCP, dll.
            ├── internal/config  : key tabel configs + broadcast config_updated
            └── internal/memory  : sesi, pesan, memori, ringkasan, visual
                    │
        ┌───────────┴────────────┐
        ▼                        ▼
~/.local/share/kiara-agent/   ~/.config/kiara-agent/MEMORY.md
  agent.db (SQLite WAL)         (Owner Profile & People/Contacts)
```

Proses bridge Bun dan CLI tidak membuka `agent.db` langsung. Keduanya berbicara ke daemon lewat IPC. Bridge juga menjalankan control server HTTP lokal di `127.0.0.1:7985` untuk Web Control UI, status voice, proactive speech, dan auto-join.

## 2. Session dan Memori Lintas Sesi

### Tabel utama

Database live berada di `~/.local/share/kiara-agent/agent.db` (atau `$XDG_DATA_HOME/kiara-agent/agent.db`) dengan `journal_mode=WAL`, `synchronous=NORMAL`, `busy_timeout=5000`, dan `foreign_keys=ON`.

- `configs` — key/value konfigurasi beserta `updated_at`.
- `sessions` — identitas sesi, `cwd`, `source` (`cli`/`discord`), timestamp.
- `messages` — riwayat pesan per `session_id` (`user`/`assistant`).
- `long_term_memories` — fakta jangka panjang global lintas sesi.
- `session_summaries` — ringkasan per sesi (`session_id` PK, `source`, `summary`, `message_count`, `updated_at`).
- `visual_memories` — metadata ingatan visual hasil `vision_look`; file JPEG disimpan terpisah di direktori visual memory.

### Kunci session

- **CLI**: sesi internal dengan ID 12 karakter hex; tanpa `-session`, CLI membuka sesi terbaru dengan `cwd` yang sama atau membuat baru.
- **Discord text**: `text:<channelId>` atau session aktif hasil `/new`/`/session id` yang disimpan di `~/.local/share/kiara-agent/discord-bridge-state.json`.
- **Discord voice Owner**: memakai session channel teks yang tertaut, sehingga percakapan teks dan voice berbagi riwayat.
- **Discord voice Guest**: selalu terpisah dengan `voice-guest:<guildId>:<userId>`.

### Injeksi memori ke system prompt

- **Owner** mendapat `long_term_memories` terbaru, Owner Profile dari `MEMORY.md` (dibatasi panjangnya), dan maksimal 3 ringkasan sesi lain terbaru (`RecentOtherSessionSummaries`, total maksimal 1200 karakter) dalam blok `[Konteks Sesi Lain Terbaru]`.
- **Guest** tidak mendapat `long_term_memories`, Owner Profile, maupun `session_summaries`. Guest hanya menerima profil kontaknya sendiri bila ada dan dibatasi tool-nya.
- Blok `MEMORY.md` hanya dibaca kode lewat `ProfileStore`; `MEMORY.md` ditulis dengan mutex + file temp + rename atomik saat `memory_save` dipakai.

### Worker auto-summary async

- Dijadwalkan dari `finishChat()` **setelah** balasan IPC terkirim, sehingga tidak menambah latency balasan chat/voice.
- Berjalan di goroutine dengan debounce per `session_id`, maksimal satu job aktif per sesi.
- Sesi `voice-guest:*` dilewati.
- Pemicu: jumlah pesan baru `>= 6` sejak `message_count` terakhir di `session_summaries`, atau idle timer sekitar 3 menit setelah pesan baru.
- Eksekusi LLM background memakai timeout 25 detik, tanpa tool, input ringkasan lama + 16 pesan terakhir sesi.
- Output JSON berisi `summary` (maksimal 4 kalimat pendek Bahasa Indonesia) dan `new_facts` (0–2 fakta). Jika JSON gagal di-parse, digunakan fallback aman berupa teks ringkasan tanpa fakta baru.
- Ringkasan di-upsert ke `session_summaries`. Fakta baru disimpan ke `long_term_memories` lewat `AddMemoryIfUnique` yang mengecek duplikasi `trim + case-insensitive` sebelum insert.
- Log ringkas mencatat `session`, `status`, `new_facts`, `duration_ms`, dan error bila ada.

## 3. Pipeline Voice

```text
Discord voice audio
  └─> VAD / endpointing (discord-bridge/src/voice/vad.ts)
        └─> STT:
              ├─ Deepgram streaming WebSocket (jika DEEPGRAM_API_KEY + streaming aktif)
              └─ fallback batch ke daemon: transcribe_audio (Groq/whisper-cli)
        └─> gatekeeper transkrip (wake word / hot window / continuation / barge-in)
        └─> IPC chat ke kiara-agentd (origin=voice, reasoning_effort opsional)
              └─> LLM streaming (chat_delta), bisa dibatalkan saat barge-in
        └─> TTS:
              ├─ ElevenLabs WebSocket stream-input untuk model kompatibel
              │  (mis. eleven_flash_v2_5) -> PCM langsung ke AudioPlayer
              └─ fallback REST daemon `synthesize_speech` (edge-tts/REST ElevenLabs/Cartesia Sonic);
                 model seperti eleven_v4/eleven_v4_turbo memakai REST daemon non-streaming
                 dengan model yang sama
```

Poin penting:

- Barge-in menghentikan playback, mengosongkan antrean audio, membatalkan request LLM/STT aktif, dan menandai epoch baru agar sisa audio turn lama tidak bocor.
- Jalur voice dapat memakai model khusus `voice_llm_model` (fallback ke `llm_model`), dan mengirim `reasoning_effort` dari `VOICE_LLM_REASONING_EFFORT` (default `none`).
- Prompt mode voice Owner memakai ringkasan skill pendek tanpa menyertakan isi penuh `prompts/skills.md` dan `prompts/caelestia.md`; chat teks dan CLI tetap memakai prompt lengkap. `OwnerProfile`, `long_term_memories`, dan ringkasan sesi lain tetap disertakan untuk Owner, sedangkan Guest tetap terisolasi.
- Filler lokal opsional diputar dari `soundboard/fillers/` (`.mp3`/`.wav`/`.ogg`) jika LLM belum menghasilkan audio TTS setelah `VOICE_FILLER_DELAY_MS` (default 2500 ms), dibatasi `VOICE_FILLER_MAX_PLAYS` (default 1), dan diberi jeda antar giliran `VOICE_FILLER_COOLDOWN_MS` (default 60 dtk) agar tidak terdengar di setiap respons; klip dapat di-chain hingga `VOICE_FILLER_MAX_PLAYS` dengan jeda `VOICE_FILLER_GAP_MS`, dan folder yang tidak ada/kosong berarti fitur nonaktif tanpa error.
- Prompt builder menaruh blok statis (persona, aturan tool/skills, gaya) lebih dulu, lalu konteks dinamis per turn (waktu, memori, character state, ringkasan, transcript). Urutan ini menjaga prefix tetap identik agar provider LLM dapat melakukan prefix/KV caching.
- `emitLatency()` mencatat sampel latency ke ring buffer in-memory (maksimal 200) berisi `vadEndMs`, `sttFinalMs`, `queueWaitMs`, `llmFirstContentMs`, `toolTotalMs`, `ttsFirstAudioMs`, dan `totalE2eMs`; ringkasan avg/p50/p95/max diekspos lewat `GET /api/observability`.
- Dump debug STT (`KIARA_STT_DEBUG_DIR`) dibersihkan otomatis berdasarkan umur (`KIARA_STT_DEBUG_MAX_AGE_DAYS`) dan total ukuran (`KIARA_STT_DEBUG_MAX_MB`) saat capture baru disimpan.
- Balasan `[TEXT_ONLY]` dikirim sebagai teks ke channel tanpa dibacakan TTS; `[SILENT]` tidak mengirim apa pun.
- Transkrip dan jawaban voice dicerminkan sebagai teks ke text channel yang tertaut (`🎤`/`🔊`), mengikuti allowlist `discord_allowed_channel_ids`.
- Saat streaming TTS tidak tersedia atau model tidak kompatibel stream-input, bridge memakai fallback REST daemon.

## 4. Web Control UI

Control server bridge bind ke `127.0.0.1:7985` secara default (`KIARA_BRIDGE_HTTP_HOST`, `KIARA_BRIDGE_HTTP_PORT`) dan menyajikan aset statis dari `discord-bridge/src/config/web/`:

- `GET /` atau `GET /config` — halaman Web Control UI.
- `GET /api/config` — snapshot konfigurasi dari daemon (`config_get`); nilai sensitif tetap tersamar.
- `PUT /api/config` — update konfigurasi berurutan lewat `config_set` ke daemon; respons berisi hasil per key.
- `GET /assets/app.js`, `GET /assets/styles.css`, `GET /favicon.svg` — aset UI.
- `GET /api/observability` — ringkasan metrik latency voice (avg/p50/p95/max) + maksimal 50 sampel terbaru dari ring buffer bridge.
- `GET /voice/status` — status voice Owner/bot untuk heartbeat.
- `POST /voice/auto-join` — auto-join bot ke voice channel Owner.
- `POST /voice/proactive` — memutar teks proactive hasil heartbeat ke voice channel aktif.

Perubahan konfigurasi dari Web UI atau CLI disimpan di SQLite lalu dibroadcast daemon sebagai event `config_updated`; bridge menindaklanjuti key tertentu (token, daftar user/channel, konfigurasi TTS) tanpa restart proses.

## 5. Deployment Hybrid: VPS + Local Node

Core Kiara (`kiara-agentd` + `kiara-discord`) dapat berjalan di VPS agar selalu aktif dan bisa diakses banyak device lewat Tailscale. Kemampuan yang hanya ada di PC (Hyprland, Caelestia, file lokal, shell lokal) dijalankan oleh `agent-node` di PC:

```text
Discord / HP / Laptop / Browser (Tailscale)
                    │
                    ▼
              VPS (Tailscale 100.68.x.x)
        kiara-agentd + kiara-discord
                    │ HTTP + Bearer token (tailnet)
                    ▼
              PC lokal (Tailscale 100.117.x.x)
                  agent-node :7986
        fs_manage / shell_exec / desktop_ctl /
        caelestia_ctl / set_wallpaper / image_edit
```

- Di daemon VPS: `KIARA_LOCAL_NODE_URL`, `KIARA_LOCAL_NODE_TOKEN`, opsional `KIARA_LOCAL_NODE_TOOLS`. Jika URL/token kosong, semua tool tetap dieksekusi lokal di VPS seperti mode all-in-one.
- Di PC: `KIARA_NODE_LISTEN` (disarankan IP Tailscale PC, mis. `100.117.33.52:7986`), `KIARA_NODE_TOKEN`, opsional `KIARA_NODE_TOOLS`.
- Tool yang diarahkan default: `fs_manage`, `shell_exec`/`linux_exec`, `desktop_ctl`/`desktop_control`, `caelestia_ctl`/`caelestia_control`, `set_wallpaper`, `image_edit`, `vision_look` (capture gambar/screenshot/wallpaper lokal), dan `mcp_list_tools`/`mcp_call_tool` (server MCP di PC). Tool lain (`memory_save`, `lyrics_lookup`, `music_ctl`, dll.) tetap di VPS.
- `vision_look` dipecah dua tahap: `agent-node` mengambil screenshot/wallpaper/membaca gambar dan mengirim JPEG siap pakai lewat `POST /vision/source`; daemon VPS lalu memanggil model vision dan menyimpan ingatan visual. Action `recall`/`compare` tetap langsung di VPS. Heartbeat `screen_peek` juga memakai jalur local node ini.
- MCP lokal: `agent-node` memuat `~/.config/kiara-agent/mcp.json` di PC dan menjalankan server MCP; daemon VPS mengekspos tool `mcp_list_tools`/`mcp_call_tool` lalu meneruskan panggilan lewat `/execute`.
- `fs_manage`/`shell_exec`/`desktop_ctl` lokal hanya menerima request Owner; Guest ditolak sebelum routing. `agent-node` juga memvalidasi token dan allowlist tool.
- Jika PC offline, tool lokal gagal cepat dengan error jelas dan tidak jatuh ke eksekusi VPS.
- `cwd` sesi yang tidak ada di PC (mis. `/home/kiara`) dipetakan/fallback ke home lokal agar path relatif tetap bekerja.
- Contoh unit user ada di `deploy/kiara-node.service` dan env di `~/.config/kiara-agent/node.env`.

## 6. Integrasi Minecraft (Hybrid: Pumpkin Rust + Mineflayer + RCON)

Minecraft Java dijalankan di VPS sebagai **Pumpkin** (server Minecraft berbasis Rust, 0.1.0-dev+26.2-26.45 musl, Java Edition protocol 776) dengan offline-mode dan bind ke IP Tailscale; Kiara masuk sebagai player bernama `Kiara`.

```text
Pumpkin Rust server (100.68.127.111:25565, Java 26.2 / client 26.1–26.2)
   │ RCON 100.68.127.111:25575       │ player bot (Mineflayer 26.1)
   ▼                                 ▼
kiara-agentd                        kiara-discord (Bun)
 ├─ minecraft_ctl (admin/RCON)       └─ src/minecraft/minecraft.ts
 └─ minecraft_act (IPC action)  ◀──IPC──┘ (mineflayer + pathfinder + collectblock)
```

Catatan versi live: Pumpkin 0.3.1 terbaru membutuhkan glibc 2.43 sedangkan Ubuntu 24.04 VPS memakai glibc 2.39; rilis musl terbaru dengan RCON lama dan kompatibilitas Mineflayer 26.1 adalah 0.1.0-dev+26.2. Paper 1.21.11 sebelumnya tetap tersimpan di `/home/minecraft/server` sebagai backup (service sudah diganti ke Pumpkin).

- **Otak LLM**: chat in-game dari pemain dilakukan lewat session `minecraft:main` (source `minecraft`). Pesan yang menyebut `Kiara` atau berada dalam hot window diteruskan ke daemon bersama `[State Minecraft]` (posisi, health, hunger, inventory, pemain/entity terdekat, waktu, hujan). LLM memilih aksi lewat tool `minecraft_act`.
- **Aksi bot (`minecraft_act`)**: `follow_player`, `move_to`, `collect_block`, `craft_item`, `place_block`, `equip_item`, `eat`, `attack_nearest`, `look_at`, `chat`, `status`, `stop`. Dieksekusi `kiara-minecraft` via plugin Mineflayer; daemon menunggu hasil lewat IPC `minecraft_action`/`minecraft_action_result` dan mengembalikannya ke LLM. Aksi baru otomatis menghentikan follow/collect lama agar bot tidak terus menempel pada pemain.
- **Mode otonom saat server kosong**: jika `MINECRAFT_AUTONOMY_ENABLED=true` dan tidak ada pemain manusia online, bridge menjalankan giliran LLM berkala (`MINECRAFT_AUTONOMY_INTERVAL_MS`) pada session `minecraft:main` dengan konteks mode otonom. LLM memilih satu langkah bermain mandiri (`minecraft_act`) dan menuliskan `Rencana: ... | Progres: ...`; riwayat sesi menjadi memori berkelanjutan. Saat pemain masuk, loop otonom pause otomatis.
- **Operator (`minecraft_ctl`)**: RCON ke Pumpkin untuk `status/list_players`, whitelist, kick/ban/pardon, op/deop, tp, give, time_set, weather, broadcast, save. Hanya Owner; input pemain/item/koordinat divalidasi; tidak ada perintah stop/restart.
- **Identitas & akses**: default `MINECRAFT_OWNER_NAMES=*` menganggap semua pemain sebagai Owner karena server private di Tailscale; isi daftar nama untuk membatasi. Guest Discord tetap tidak mendapat tool Minecraft.
- **Konfigurasi**: env bridge (`MINECRAFT_ENABLED`, `MINECRAFT_HOST`, `MINECRAFT_PORT`, `MINECRAFT_USERNAME`, `MINECRAFT_VERSION`, `MINECRAFT_SESSION`, `MINECRAFT_HOT_WINDOW_MS`, `MINECRAFT_OWNER_NAMES`) dan env daemon (`MINECRAFT_ENABLED`, `MINECRAFT_RCON_HOST`, `MINECRAFT_RCON_PORT`, `MINECRAFT_RCON_PASSWORD`). Password RCON tidak pernah ditampilkan di log/UI.
- **Memori VPS**: Pumpkin (Rust) jauh lebih ringan—idle sekitar ~200 MB RSS; systemd `MemoryHigh=512M/MemoryMax=1G`. Bot Mineflayer ringan (~50–100 MB). Paper sebelumnya memakai ~1.4 GB cgroup.
- **Versi**: Server live Pumpkin 0.1.0-dev+26.2 (Java 26.2/compat 26.1), bot Mineflayer 26.1. Pumpkin adalah proyek early-development: beberapa mekanik vanilla/mob/entity AI masih WIP, dunia bisa berubah antar versi—gunakan untuk server uji/backup rutin. Jika ingin Pumpkin 0.3.1+26.4 terbaru perlu VPS dengan glibc ≥2.43 atau build musl/container baru.
