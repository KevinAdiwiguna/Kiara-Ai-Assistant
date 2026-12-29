# Katalog Fitur Kiara Agent

Dokumen ini adalah peta fitur aktif berdasarkan audit langsung terhadap `cmd/`, `internal/`, `discord-bridge/src/`, `scripts/`, `deploy/`, dan `soundboard/`. Untuk detail sintaks command lihat [COMMANDS.md](COMMANDS.md), untuk seluruh key/env lihat [CONFIGURATION.md](CONFIGURATION.md), dan untuk alur internal lihat [ARCHITECTURE.md](ARCHITECTURE.md).

## Ringkasan Cepat (Cheat Sheet)

| Kategori | Fitur inti | Status |
| --- | --- | --- |
| Chat & Interaksi | Discord text mention/reply/DM Owner, antrean channel, attachment, typing/progress, reply reference | **aktif** |
| Chat & Interaksi | Discord voice: join/leave, auto-join, VAD, STT, streaming TTS, barge-in, mirror transkrip, filler | **aktif** (butuh voice env/opsional Deepgram; TTS sesuai config) |
| Chat & Interaksi | CLI `agent`: REPL/one-shot, session per CWD, slash commands, `/voice test` & `/voice transcribe` | **aktif** |
| Chat & Interaksi | Tag respons `[SILENT]`, `[TEXT_ONLY]`, `[SFX:...]` | **aktif** |
| Memori & Session | `sessions`, `messages`, `long_term_memories`, `session_summaries`, `visual_memories` | **aktif** |
| Memori & Session | `MEMORY.md` Owner Profile + People & Contacts | **aktif** (Owner; Guest hanya contact miliknya) |
| Memori & Session | Worker auto-summary async + ekstraksi fakta + deduplikasi | **aktif** |
| Tools | 10 tool inti + 2 tool khusus sesi Discord (`discord_voice`, `music_ctl`) + 2 tool MCP opsional + 2 tool Minecraft opsional (`minecraft_act`, `minecraft_ctl`) | **aktif** (MCP butuh `mcp.json`; Minecraft butuh env `MINECRAFT_ENABLED=true`) |
| Tools | `sudo`/`pkexec`/`su` lewat `shell_exec` | **khusus Owner** (butuh sudoers NOPASSWD untuk eksekusi sukses) |
| Audio & Musik | Soundboard reaksi, filler `soundboard/fillers/`, musik `music_ctl` | **aktif** (musik butuh `yt-dlp` + `ffmpeg`; filler butuh klip) |
| Proactive | Heartbeat check-in, auto-join voice, screenshot comparison, proactive TTS | **aktif** (butuh Owner di voice + API key) |
| Akses & Keamanan | Allowlist user/role, allowlist channel server, admin Owner, Web Control UI | **aktif** (env/config tertentu) |
| Web UI | `http://127.0.0.1:7985`: config live, `/api/config`, `/voice/*` | **aktif** |

Status khusus:
- **Khusus Owner**: tool/aksi yang ditolak untuk Guest atau non-Owner.
- **Memerlukan env/config**: fitur tetap ada di kode tetapi perilakunya bergantung nilai `.env`/`configs` atau file eksternal.
- **Butuh setup manual**: `sudoers`, MCP server, klip filler, atau login profil Brave untuk image generation.

## 1. Chat & Interaksi Multi-Kanal

| Fitur | Cara Pakai / Trigger | Hak Akses | Lokasi Konfigurasi / File | Catatan / Batasan |
| --- | --- | --- | --- | --- |
| Discord text mention/reply | `@Kiara ...` atau reply langsung ke pesan bot di channel server | Owner / user lolos `isAuthorizedForText` | `discord-bridge/src/bot/bot.ts`, `gatekeeper.ts` | Channel harus lolos `discord_allowed_channel_ids`; `@everyone`/`@here` diabaikan; antrean berurutan per channel (`enqueueChannelTask`) |
| Discord DM Owner | Kirim DM langsung ke bot | Owner saja | `bot.ts`, `access.ts` | DM non-owner diabaikan; DM selalu lolos `isChannelAllowed` |
| Pesan lokal tanpa LLM | Penolakan user tak berizin, pesan kosong, ack `!leave`/background cancel | Owner/penolakan publik | `bot.ts` | `UNAUTHORIZED_TEXT_REPLY=true` (default) membalas pesan penolakan lokal di server |
| Attachment Discord | Kirim lampiran bersama pesan mention/reply | Owner / user terotorisasi | `discord-bridge/src/bot/attachments.ts` | Diunduh ke `~/.local/share/kiara-agent/attachments/<session-id>/` (env `KIARA_ATTACHMENTS_DIR`); dibaca dengan `fs_manage read` |
| Typing, progress, reply reference | Otomatis saat request chat berjalan / me-reply pesan lain | Semua chat teks | `bot.ts`, `typing.ts`, `shared/util.ts` | Typing refresh 8 detik; progress muncul setelah ~2 detik dan diedit tiap ~4 detik; balasan dipecah per 1900 karakter |
| Tag `[SILENT]` | Model membalas `[SILENT]` (biasanya karena konteks ruangan/voice tidak ditujukan ke Kiara) | Semua kanal | `internal/daemon/chat.go`, `discord-bridge/src/shared/util.ts` | Tidak disimpan sebagai balasan, tidak dikirim ke Discord, tidak TTS |
| Tag `[TEXT_ONLY]` | Model mengawali balasan dengan `[TEXT_ONLY]` (mis. lirik/kode/tabel panjang) | Semua kanal | `daemon/textonly.go`, `voice.ts` | Teks dikirim ke channel tanpa TTS; marker dihapus dari riwayat; delta streaming disaring |
| Tag `[SFX:<nama>]` | Model menaruh tag di awal/isi respons suara atau teks saat bot terhubung voice | Owner & Guest voice / teks saat bot di voice yang sama | `internal/daemon/chat.go`, `voice/soundboard.ts` | Klip dari `soundboard/` diputar sebelum TTS; jika respons hanya tag SFX, tidak ada TTS; cooldown fast trigger per guild |
| Discord voice join/leave | `!join`, `!leave`, atau minta natural (“masuk room”, “keluar dari voice”) | Semua user di channel teks yang diizinkan (kode belum membatasi `!join`/`!leave` ke Owner/Allowed User) | `bot.ts`, `voice/voice.ts` | `!join` butuh user sudah di voice channel; `!leave` menghentikan TTS/musik dan membersihkan listener |
| Discord voice pipeline | Join voice; bicara setelah wake word (`kiara`/`kia`/`chiara`/`tiara`/`yara`/`kiarra`/`ciara`) atau di hot window | Owner & Guest (Guest session terpisah) | `voice/voice.ts`, `voice/vad.ts`, `voice/stt.ts`, `voice/tts.ts` | STT batch Groq/whisper lokal via daemon (default live: Groq); Deepgram streaming opsional jika `DEEPGRAM_API_KEY`+`VOICE_STREAMING_STT_ENABLED`; barge-in membatalkan request/TTS |
| VAD & segmentasi voice | Aktif otomatis saat menerima audio | Semua voice | `voice/vad.ts`, `voice/voice.ts` | Default hening `VOICE_ENDPOINT_SILENCE_MS=700`; maksimum utterance `VOICE_MAX_UTTERANCE_MS=15000`; log `voice segment cut reason=... speech_ms=... silence_wait_ms=... peak_rms=... noise_floor=...` |
| TTS ElevenLabs streaming vs REST | `tts_engine=elevenlabs`; model `eleven_flash_v2_5` streaming WebSocket, `eleven_v4`/`eleven_v4_turbo` REST daemon | Semua voice | `voice/tts.ts`, `internal/voice/tts.go` | `eleven_v4` REST non-streaming via `synthesize_speech`; fallback `edge-tts` juga tersedia lewat config |
| TTS Cartesia Sonic + rotasi key | `tts_engine=cartesia`; isi `tts_cartesia_api_key` (bisa beberapa akun), `tts_cartesia_voice_id`, model `sonic-3.6` | Semua voice | `internal/voice/cartesia.go`, `internal/config/config.go`, Web Config UI | REST `POST /tts/bytes` via daemon; key dirotasi otomatis dengan cooldown 429/401/402/403; output WAV PCM 44.1 kHz; Bahasa Indonesia didukung (`language=id`) |
| Barge-in / abort | User mulai bicara saat TTS/filler berjalan; atau ucapan Owner baru saat request lama menunggu | Owner (Owner turn cancel) / semua saat audio berjalan | `voice/voice.ts`, `voice/answer-queue.ts` | Menghentikan playback, mengosongkan antrean PCM, membatalkan request LLM/STT, menandai epoch baru |
| Mirror transkrip voice | Otomatis setiap giliran voice | Semua voice | `voice/voice.ts` | Header `🎤 nama: transkrip` dan balasan `🔊 ...` dikirim ke text channel terkait sesuai allowlist channel |
| Voice reason effort | `VOICE_LLM_REASONING_EFFORT` (default `none`) | Semua voice | `voice/voice.ts`, `daemon/chat.go` | Diteruskan sebagai `reasoning_effort`; kosong/off = default model |
| CLI `agent` | `agent`, `agent "<prompt>"`, `agent -session <id>`, `agent -socket <path>` | Pemakai lokal (trusted Owner) | `cmd/agent/` | Mode REPL & one-shot; sesi otomatis per CWD; tidak ada panggilan voice live, hanya `/voice test` dan `/voice transcribe` |
| CLI session commands | `/sessions`, `/new`, `/switch`, `/clear`, `/delete`/`/rm`, `/config`, `/discord`, `/persona`, `/voice test`, `/voice transcribe` | Pemakai lokal | `cmd/agent/commands.go`, `voice.go` | Detail sintaks di [COMMANDS.md](COMMANDS.md); CLI berbicara ke daemon lewat IPC Unix socket |
| Multi-user label & Guest guard | Request Discord membawa `user_id`, `user_name`, `is_owner` | Owner vs Guest | `internal/daemon/chat.go`, `discord-bridge/src/bot/bot.ts` | Owner mendapat semua tool; Guest difilter ke `discord_voice`, `memory_save` (contact sendiri), `music_ctl`; prompt Guest tanpa Owner Profile/long-term/session summaries |

## 2. Sistem Memori & Session

| Fitur | Cara Pakai / Trigger | Hak Akses | Lokasi Konfigurasi / File | Catatan / Batasan |
| --- | --- | --- | --- | --- |
| Session CLI per CWD | Jalankan `agent` tanpa `-session` | Lokal | `internal/memory/memory.go`, `cmd/agent/` | Cari session terbaru dengan `cwd`+source `cli` atau buat baru; ID internal 12 hex |
| Session Discord text | `text:<channelId>` atau session aktif hasil `/new`/`/session id` | Discord | `session-keys.ts`, `session-store.ts`, `bot.ts` | Mapping active session di `~/.local/share/kiara-agent/discord-bridge-state.json` (atomic temp+rename, env `KIARA_BRIDGE_STATE`) |
| Session Discord voice Owner | Otomatis memakai session channel teks yang tertaut | Owner | `bot.ts`, `voice/voice.ts` | Teks dan voice Owner berbagi riwayat; `/new`/`/session id` di channel tertaut ikut memperbarui session voice (`setSessionId`) |
| Session Guest voice | `voice-guest:<guildId>:<userId>` | Guest | `session-keys.ts`, `chat.go` | Terisolasi dari Owner; fallback legacy `voice:<guildId>` masih dikenali untuk session lama |
| Tabel SQLite | Otomatis dibuat/dimigrasi saat daemon start | Internal | `internal/db/db.go` | `configs`, `sessions`, `messages`, `long_term_memories`, `session_summaries`, `visual_memories`; DB `~/.local/share/kiara-agent/agent.db`, WAL/synchronous NORMAL/busy_timeout 5000/foreign_keys ON |
| `MEMORY.md` Owner Profile & Contacts | `memory_save` category `owner_fact` / `contact_profile`; juga dibaca ke prompt | Owner; Guest hanya `contact_profile` untuk dirinya sendiri | `~/.config/kiara-agent/MEMORY.md` (env `KIARA_MEMORY_FILE`), `internal/memory/profile.go` | Owner Profile diinjeksi ke prompt Owner (cap 6.000 karakter); kontak dicocokkan lewat `user_id`; edit oleh daemon memakai mutex + temp + rename atomik |
| `long_term_memories` | `memory_save` (save/search/list) atau otomatis dari auto-summary | Owner; Guest tidak dapat list/search | `internal/memory/memory.go`, `internal/tools/memory.go` | 40 memori terbaru diinjeksi untuk Owner; `AddMemoryIfUnique` dipakai worker auto-summary untuk cek duplikasi trim+case-insensitive |
| `session_summaries` + auto-summary worker | Otomatis setelah balasan (`finishChat`), async setelah IPC reply terkirim | Hanya sesi Owner; `voice-guest:*` dilewati | `internal/daemon/summary.go`, `internal/memory/memory.go` | Debounce 2 detik per sesi, maks 1 job aktif; trigger ≥6 pesan baru sejak `message_count` atau idle ~3 menit; LLM timeout 25 detik tanpa tool, input ringkasan lama + 16 pesan terakhir; output JSON summary (≤4 kalimat) + new_facts (≤2); fallback teks aman; ringkasan terbaru sesi lain (maks 3, total 1.200 char) masuk Owner prompt sebagai `[Konteks Sesi Lain Terbaru]` |
| `visual_memories` | Otomatis dari `vision_look` action `image`/`screen`/`wallpaper`; `recall`/`compare` untuk membaca/membandingkan | Owner | `internal/memory/visual.go`, `internal/tools/vision.go` | File JPEG di `~/.local/share/kiara-agent/visual-memory` (env `KIARA_VISUAL_MEMORY_DIR`), metadata di SQLite; retensi default 240 ingatan (env `KIARA_VISUAL_MEMORY_MAX`) |
| Isolasi konteks Owner vs Guest | Guest tidak menerima Owner Profile, `long_term_memories`, `session_summaries`, skills Owner | Guest | `internal/daemon/chat.go` | Guest session voice `voice-guest:*`; Guest hanya dapat profil kontaknya sendiri dan dibatasi tool-nya |
| Session switching/clear/delete | `/new`, `/session list`, `/session id`, `/switch`, `/clear`, `/delete`/`/rm`; slash Discord `/new`, `/session` | CLI lokal; Discord Owner atau user di `discord_allowed_user_ids` | `internal/daemon/service.go`, `cmd/agent/commands.go`, `bot.ts` | Delete menghapus pesan + session dalam transaksi; `/clear` menghapus riwayat pesan sesi aktif |

## 3. Tools & Kemampuan Agen

Semua tool dieksekusi di loop chat `agentd` (default maks 25 langkah, env `AGENT_MAX_STEPS`). Tool Owner tersedia di CLI dan Discord Owner; Guest hanya mendapat subset yang diizinkan. MCP tool hanya muncul jika MCP manager aktif.

| Tool | Fungsi Singkat | Ketersediaan | Hak Akses | Contoh Pemakaian |
| --- | --- | --- | --- | --- |
| `fs_manage` | `read`, `write`, `move`, `list`; ekstraksi teks PDF/DOCX/XLSX/PPTX/ODT; path relatif dari CWD/`~` | CLI, Discord text/voice (Owner) | Owner; Guest tidak punya tool ini | “Baca `laporan.pdf` lalu ringkas”, tool args `{"action":"read","path":"laporan.pdf"}` |
| `shell_exec` (alias internal `linux_exec`) | Jalankan shell non-interaktif `sh -c` di CWD sesi; timeout maks 15 detik; output dipotong 10.000 char; safety guard; process group dibersihkan setelah selesai | CLI, Discord text/voice (Owner) | Owner; mendukung `background:true` sesuai allowlist; `sudo`/`pkexec`/`su` hanya Owner dan dibungkus `sudo -n` | “Cek versi Go” → `{"command":"go version"}`; “Rebuild di background” → `{"command":"...","background":true}` |
| `desktop_ctl` (alias `desktop_control`) | Kontrol Hyprland/Wayland: `open_url`, `launch`, `workspace`, `list_workspaces`, `list_windows`, `active_window`, `list_monitors`, `window_*`, `focus_monitor`, `special_workspace`, `rename_workspace`, `move_workspace`, `monitor_dpms`, `clip_read`, `clip_write` | CLI, Discord text/voice (Owner) | Owner-only; butuh `HYPRLAND_INSTANCE_SIGNATURE` untuk aksi Hyprland | “Pindah ke workspace 2” → `{"action":"workspace","target":"2"}`; “Baca clipboard” → `{"action":"clip_read"}` |
| `caelestia_ctl` (alias `caelestia_control`) | Kontrol Caelestia Shell/Quickshell: `ipc`, `drawer_*`, `nexus`, `lock`, `toggle_workspace`, `wallpaper_current`/`wallpaper_random`, `scheme_*`, `toast` | CLI, Discord text/voice (Owner) | Owner-only; butuh binary `qs`/`caelestia` | “Buka dashboard Caelestia” → `{"action":"drawer_toggle","target":"dashboard"}`; “Ganti skema random” → `{"action":"scheme_set","random":true}` |
| `memory_save` | Simpan profil/fakta: `save` (`owner_fact`, `contact_profile`, atau `fact` umum), `search`, `list` | CLI, Discord text/voice (Owner); Guest hanya saved contact sendiri | Owner penuh; Guest hanya `category:"contact_profile"`, `target_user_id == user_id` sendiri, tidak boleh search/list | “Ingat aku suka kopi” → `{"category":"owner_fact","note":"Kevin suka kopi"}`; Guest `{"category":"contact_profile","target_user_id":"222","target_name":"Budi","note":"Suka main game"}` |
| `image_edit` | Generate/edit gambar lewat helper Brave lokal + Gemini Web (Playwright), simpan PNG ke `output_path` atau default `~/Pictures/Wallpapers/kiara-<timestamp>.png` | CLI, Discord text/voice (Owner) | Owner-only; butuh `scripts/gemini_image.py` + Brave/Gemini login + Python Playwright | “Buat wallpaper gunung neon 16:9” → `{"prompt":"gunung neon","aspect_ratio":"16:9"}` |
| `set_wallpaper` | Pasang wallpaper: `caelestia wallpaper -f`, fallback `swww img`, lalu `hyprctl hyprpaper` | CLI, Discord text/voice (Owner) | Owner-only | “Pasang wallpaper tadi” → `{"image_path":"~/Pictures/Wallpapers/kiara-....png"}` |
| `vision_look` | Analisis gambar/screenshot/wallpaper via model vision; auto-simpan ingatan visual; `image`, `screen`, `wallpaper`, `recall`, `compare`; `compare_with:"last"`/ID | CLI, Discord text/voice (Owner) | Owner-only; provider vision dari `vision_*` atau fallback LLM utama | “Lihat screenshot layar ini ada error apa?” → `{"action":"screen","question":"Ada error?"}`; “Ingat yang terakhir?” → `{"action":"recall","query":"error"}` |
| `lyrics_lookup` | Cari lirik dari LRCLIB via `query` atau `title`+`artist`; output teks (model diminta membungkus balasan dengan `[TEXT_ONLY]`) | CLI, Discord text/voice (Owner) | Owner-only | “Carikan lirik lagu X” → `{"title":"...","artist":"..."}`; tampilkan sebagai teks tanpa TTS |
| `background_status` | Lihat status tugas background terbaru sesi ini (`limit` 1–50, default 8) | CLI, Discord text/voice (Owner) | Owner-only; hanya sesi dengan `SessionID` | “Status rebuild background gimana?” → `{"limit":5}` |
| `discord_voice` | `join` / `leave` voice channel Discord | Hanya sesi Discord (text/voice) | Owner dan Guest; `join` butuh user sudah di voice | “Masuk room” → `{"action":"join"}`; “Keluar voice” → `{"action":"leave"}` |
| `music_ctl` | Kontrol musik Discord: `play` (judul/artis/URL YouTube), `pause`, `resume`, `skip`, `stop`, `queue`, `volume` 10–100 | Hanya sesi Discord (text/voice) | Owner dan Guest; butuh guild Discord; `play` butuh user di voice | “Putar lagu lofi di voice” → `{"action":"play","query":"lofi hip hop"}`; “Volume 50” → `{"action":"volume","level":50}` |
| `mcp_list_tools` | Daftar server + nama tool MCP ringkas, atau detail parameter dengan `server`/`query` | CLI, Discord text/voice (Owner) jika MCP aktif | Owner; Guest tidak menerima definisi MCP; butuh `r.mcp != nil` | `{"server":"figcraft","query":"echo"}` |
| `mcp_call_tool` | Panggil tool MCP dengan `server`, `tool`, `arguments` object JSON | CLI, Discord text/voice (Owner) jika MCP aktif | Owner; Guest tidak menerima definisi MCP; tool harus ada di server MCP terkoneksi | `{"server":"playwright","tool":"browser_navigate","arguments":{"url":"https://example.com"}}` |

### Aturan Tools & Background Job

- **Safety `fs_manage`/`shell_exec`**: path dibatasi di home, blokir path sensitif (`.ssh`, `.gnupg`, `.env`, dll); `shell_exec` memblokir `rm -rf` target sistem, `mkfs`, `dd` ke disk, partisi, shutdown/reboot, fork bomb, TUI interaktif (`vim`, `nvim`, `opencode` non-`run`), dan varian wrapper (`sudo`/`env`/`timeout`/`xargs`).
- **Process group**: `shell_exec` foreground menjalankan command dalam process group sendiri; sisa child process yang tidak sengaja tertinggal dibersihkan saat selesai/timeout/cancel. Child yang dijalankan sebagai job background dipertahankan pada penyelesaian normal; proses yang di-detach sengaja dengan process group baru (mis. `setsid`) tidak ikut dibunuh.
- **Background job (`background: true`)**:
  - Hanya tool dalam allowlist `AGENT_BACKGROUND_TOOLS` (default `shell_exec,linux_exec`; `none`/`off` menonaktifkan).
  - Job daemon berjalan async dengan antrean semaphore `AGENT_BACKGROUND_MAX_JOBS` (default 2), timeout `AGENT_BACKGROUND_TIMEOUT_MS` (default 600.000 ms). Job bersifat in-memory dan hilang saat daemon restart.
  - Status `queued → running → completed|failed|cancelled` disiarkan via IPC `background_task`; bridge mengirim follow-up otomatis ke text/voice dengan laporan `[Laporan otomatis tugas background: ...]` (output/error dipotong), lalu `background_ack`.
  - Saat reconnect, bridge memulihkan event terminal yang belum terkirim lewat `background_list` (`undelivered_only: true`).
  - Owner dapat membatalkan lewat teks/voice `stop`/`batal`/`cancel` (per origin) atau memeriksa `background_status`; keluar voice/putus koneksi membatalkan job origin voice.
  - Jangan menjalankan perintah yang butuh password `sudo` interaktif (mis. `yay`) di background; gunakan terminal Owner atau `sudo -n` dengan sudoers NOPASSWD.
- **Aturan `sudo` (`internal/tools/exec.go`)**:
  - `isOwner` diteruskan ke `shell_exec`: `true` hanya untuk source `cli` atau request Discord dengan `IsOwner == true`; Guest/non-Owner ditolak dengan pesan `Akses sudo hanya diizinkan untuk Owner.` sebelum eksekusi.
  - Pemanggilan `sudo`, `sudoedit`, `pkexec`, `su` terdeteksi lewat wrapper/shell chain (termasuk `sh -c`, `env`, `timeout`, dll).
  - Untuk Owner, `shell_exec` menyiapkan shim `sudo` sementara di PATH agar `sudo` (termasuk dari `yay` bila command memanggil `yay`) dijalankan sebagai `sudo -n` non-interaktif dan gagal cepat bila belum ada di sudoers. Password tidak pernah disimpan di kode, `.env`, atau prompt.
- **MCP**:
  - Config default `~/.config/kiara-agent/mcp.json` (override env `KIARA_MCP_CONFIG`); contoh di `deploy/mcp.json.example` disalin oleh `scripts/kiara rebuild` hanya jika file config belum ada, lalu path command perlu disesuaikan.
  - Contoh server: `figcraft`, `wordcraft`, `deckcraft`, `playwright`; `figcraft-app` contoh disabled. Jika MCP tidak dikonfigurasi, `mcp_definitions()` tidak menambahkan kedua tool MCP.
  - Tool MCP dijalankan sebagai child process daemon dan dihentikan saat `agentd` berhenti.

## 4. Audio, Soundboard, Filler & Musik

| Fitur | Cara Pakai / Trigger | Hak Akses | Lokasi Konfigurasi / File | Catatan / Batasan |
| --- | --- | --- | --- | --- |
| Soundboard reaksi (`soundboard/`) | Tag `[SFX:<nama>]` dari respons, atau fast trigger transkrip voice pendek di hot window (`bruh`, `bonk`, `sus`/`impostor`/`mencurigakan` → `among-us`, `rizz`/`gombal`, `boom`/`plot twist`, `hidup jokowi`) | Owner & Guest voice; text saat bot di voice | `soundboard/`, `discord-bridge/src/voice/soundboard.ts` | Format `.mp3`/`.wav`/`.ogg`; klip aktif: `vine-boom`, `bruh`, `bonk`, `slap`, `rizz`, `among-us`, `fah`, `hidup-jokowi`; fast trigger cooldown `SOUNDBOARD_COOLDOWN_MS` default 45.000 ms; `SOUNDBOARD_DIR` default `./soundboard` |
| Filler audio lokal (`soundboard/fillers/`) | Otomatis saat giliran voice Owner mengirim ke LLM setelah STT final dan audio TTS pertama belum mulai, tetapi dibatasi cooldown antar giliran | Owner voice | `soundboard/fillers/` (15 klip bawaan: `hmm`, `hmm-sebentar`, `hmm-cek-dulu`, `hmm-apa-ya`, `hmm-oke`, `oke`, `oke-siap`, `bentar`, `sebentar`, `oh-gitu-ya`, `oh-iya`, `gitu-ya`, `wah-oke`, `aku-pikir-dulu`, `nah-gitu`), `voice/soundboard.ts`, `voice/voice.ts` | `VOICE_FILLER_ENABLED=true`, `VOICE_FILLER_DELAY_MS=2500`, `VOICE_FILLER_MAX_PLAYS=1`, `VOICE_FILLER_GAP_MS=350`, `VOICE_FILLER_COOLDOWN_MS=60000`; cooldown mencegah filler muncul di setiap respons; pilih acak, hindari klip sama berturut-turut jika >1; batal saat TTS cepat/barge-in; folder kosong/tidak ada = no-op aman; log `voice filler clip=... waited_ms=...` |
| Progress filler suara | Timer saat progress tool lambat (bukan background) | Semua voice | `voice/voice.ts`, `voice/tts.ts` | `VOICE_PROGRESS_FILLER_DELAY_MS` default 1200 ms; memakai frasa netral via `synthesize_speech`; tidak dipicu progress tool background |
| Musik `music_ctl` | “Putar lagu X”, URL YouTube/YouTube Music, pause/resume/skip/stop/queue/volume via tool | Owner & Guest di sesi Discord | `internal/tools/music.go`, `discord-bridge/src/music/music.ts`, `voice/voice.ts` | `yt-dlp` `/usr/bin/yt-dlp` + `ffmpeg` `/usr/bin/ffmpeg`; cache lokal `KIARA_MUSIC_CACHE_DIR` default `~/.cache/kiara-agent/music`, LRU `KIARA_MUSIC_CACHE_MAX_TRACKS=100`/`KIARA_MUSIC_CACHE_MAX_MB=512`; timeout `KIARA_MUSIC_DOWNLOAD_TIMEOUT_MS=120000`; jika bot belum join, `play` auto-join voice user |
| Musik vs TTS | Saat Kiara berbicara, musik dijeda sementara lalu dilanjutkan dengan offset; barge-in hanya menghentikan TTS | — | `voice/voice.ts` | `stop`/`pause`/`skip` hanya mengubah musik lewat `music_ctl`; antrean/volume per guild (default volume 65%) |
| STT/TTS daemon (`internal/voice/` & config `stt_*`/`tts_*`) | Batch transcription `transcribe_audio` dan sintesis `synthesize_speech` lewat IPC; CLI `/voice test` & `/voice transcribe` | Owner/voice sesuai konfigurasi | `internal/voice/`, `cmd/agent/voice.go` | STT `local` (whisper.cpp) atau `groq` (rotasi API key, cooldown 429/401/403, fallback lokal); TTS `edge` (`edge-tts`), `elevenlabs` (streaming/REST), atau `cartesia` Sonic (REST + rotasi multi-key); hasil dibersihkan dari markdown/DSML |
| Live provider voice saat audit | `stt_engine=groq`, `tts_engine=cartesia`, voice Citra, `tts_cartesia_model=sonic-3.6`, language `id` | — | DB `configs`, `.env` bridge | Cartesia memakai REST daemon (`/tts/bytes`) dengan rotasi multi-key; ElevenLabs/Edge tetap tersedia dan provider dapat diubah live lewat config UI/`config_updated` |

## 5. Proactive / Heartbeat & Otomasi

| Fitur | Cara Pakai / Trigger | Hak Akses | Lokasi Konfigurasi / File | Catatan / Batasan |
| --- | --- | --- | --- | --- |
| Worker heartbeat | Otomatis berjalan di `agentd`; interval acak `HEARTBEAT_MIN_MINUTES`–`HEARTBEAT_MAX_MINUTES` (default 20–30 menit) | Owner (voice) | `internal/daemon/heartbeat.go`, `deploy/kiara-agentd.service` | `HEARTBEAT_ENABLED=true` default; siklus berikutnya dihitung ulang acak tiap selesai |
| Pre-flight gate heartbeat | Cek `GET http://127.0.0.1:7985/voice/status` | — | `internal/daemon/heartbeat.go` | Skip jika Owner tidak di voice, bot sedang bicara, interaksi terakhir <15 menit, atau `llm_api_key` kosong |
| Auto-join voice Owner | Bila Owner di voice tetapi bot belum di room dan `HEARTBEAT_AUTO_JOIN_ENABLED=true` (default true) | Owner | `heartbeat.go` → `POST /voice/auto-join` | Memilih text channel sesuai allowlist; jika gagal/tidak diizinkan siklus dilewati |
| Snapshot & perbandingan layar | `HEARTBEAT_SCREEN_ENABLED=true` (default) → `vision_look` action `screen` timeout 45 detik | Owner | `heartbeat.go`, `internal/tools/vision.go` | Membandingkan otomatis dengan ingatan layar terakhir (`compare_with`); kegagalan screenshot/vision tidak menggagalkan heartbeat |
| Proactive speech / check-in | LLM diminta nyeletuk natural 1–2 kalimat atau balas `[SILENT]`; dikirim via `POST /voice/proactive` | Owner | `heartbeat.go`, `control-server.ts`, `voice.ts` | Bridge memeriksa ulang Owner/bot di voice, memutar TTS, dan mencerminkan `🔊 ...` ke channel teks; pesan proaktif disimpan ke session sebagai assistant message |
| Auto-summary sesi (otomasi memori) | Lihat bagian Memori & Session | Sesi Owner | `internal/daemon/summary.go` | Berjalan async setelah `finishChat`, tidak memblokir respons chat/voice; log `daemon: auto-summary session=... status=... new_facts=... duration_ms=...` |
| Management script `scripts/kiara` | `kiara stop all`, `start all`, `rebuild`, `status`, `help` | Pemakai lokal | `scripts/kiara` | `rebuild` build Go, typecheck bridge, install binary, salin source bridge + soundboard + `deploy/mcp.json(.example)` bila config MCP belum ada, restart kedua service; `KIARA_REPO` untuk repo non-default |
| Systemd user units | `deploy/kiara-agentd.service`, `deploy/kiara-discord.service` | Pemakai lokal systemd user | `deploy/` | `kiara-agentd` menjalankan `~/.local/bin/agentd`; `kiara-discord` menjalankan Bun `src/index.ts` dengan `KIARA_SOCKET` |
| Helper image generation | Dipanggil oleh `image_edit` | Owner | `scripts/gemini_image.py`, `deploy/` | Brave headful + Playwright + profil login Gemini; salinan cookie Brave ke profil otomatis; env `KIARA_BROWSER_BIN`, `KIARA_GEMINI_PROFILE_DIR`, `KIARA_BRAVE_PROFILE` (helper) |

## 6. Kontrol Akses, Keamanan & Web UI

| Fitur | Cara Pakai / Trigger | Hak Akses | Lokasi Konfigurasi / File | Catatan / Batasan |
| --- | --- | --- | --- | --- |
| Owner Discord | `OWNER_DISCORD_ID`; fallback ID pertama `discord_allowed_user_ids`; nama dari `OWNER_NAME` (default `Kevin`) | Owner | `.env`, `discord-bridge/src/bot/access.ts`, `internal/config/config.go` | Owner selalu lolos `isAuthorizedForText`; dipakai untuk label Owner/Guest, admin command, slash `/access`/`/channel`, dan akses tool |
| Allowlist user text | `/access add/remove/list`, `!allow <@user|user_id>`, `!revoke`, `!allowed`; env `ALLOWED_TEXT_USER_IDS`, `ALLOWED_TEXT_ROLE_IDS`; file `allowed_users.json` | Admin command: Owner; pengguna yang ditambahkan lolos gate | `discord-bridge/src/bot/text-access.ts`, `access.ts`, `bot.ts`; `~/.local/share/kiara-agent/allowed_users.json` (override `KIARA_ALLOWED_USERS_FILE`) | `discord_allowed_user_ids` disimpan di DB lewat IPC; `allowed_users.json` ditulis bridge; `!allow` menulis keduanya; env role dicek lewat role member Discord; non-owner command admin diabaikan diam-diam |
| Allowlist channel server | Config `discord_allowed_channel_ids` di Web UI/CLI/`config_set`; slash Owner `/channel allow [channel]`, `/channel deny [channel]`, `/channel list` | Owner untuk admin; filter berlaku semua pengguna | `internal/config/config.go`, `discord-bridge/src/config/config.ts`, `bot.ts`, `voice/voice.ts` | Kosong = semua channel server mengikuti aturan mention/reply (legacy); non-kosong = hanya channel terdaftar. `/channel allow` mengganti channel lama dari guild yang sama (cek via `guild.channels.cache`/`fetch`) sehingga satu server hanya punya satu channel terkunci; channel guild lain tetap. Inbound filter sebelum `!join`/`!leave`/mention/daemon; outbound filter di follow-up background, auto-join, join/music voice, `sendTo`, `replyWithChat`; DM selalu lolos; admin text command (`!allow`/`!revoke`/`!allowed`) bypass filter channel, slash interaction tidak difilter |
| Gate chat Discord | DM hanya Owner; server mention/reply + `isAuthorizedForText`; `UNAUTHORIZED_TEXT_REPLY` (default true) | Owner / user berizin | `bot/gatekeeper.ts`, `bot/text-access.ts`, `bot/bot.ts` | User tak berizin di server dibalas lokal bila env true; `ALLOWED_TEXT_ROLE_IDS` hanya dicek lewat role member |
| Batas akses tool | `guestAllowedTools`: `discord_voice`, `memory_save`, `music_ctl`; owner-only dicek juga di layer tool | Owner vs Guest | `internal/daemon/chat.go`, `internal/tools/*` | Guest tidak menerima `fs_manage`, `shell_exec`, `desktop_ctl`, `caelestia_ctl`, `vision_look`, `lyrics_lookup`, `background_status`, `image_edit`, `set_wallpaper`, MCP |
| Gate `sudo` | `sudo`/`pkexec`/`su` di `shell_exec` hanya Owner; `sudo -n` non-interaktif | Owner saja | `internal/daemon/chat.go`, `internal/tools/exec.go` | Non-Owner rejected sebelum eksekusi; butuh sudoers NOPASSWD agar `sudo -n` sukses; password tidak pernah disimpan |
| Keamanan file & command | Path home-only, blokir path sensitif, safety guard shell, output terbatas, sandbox tool | Semua | `internal/tools/path.go`, `fs.go`, `exec.go`, `safety.go`, `output.go` | `shell_exec` timeout maks 15s; output dipotong 10.000 char; `fs_manage` memblokir `.ssh`, `.gnupg`, `.env` dan path sistem berbahaya; DSML dibersihkan dari output |
| State/secret permissions | DB `0600`, Unix socket `0600`, file `MEMORY.md`/`allowed_users.json`/state bridge ditulis aman | Internal | `internal/db/db.go`, `internal/ipc/server.go`, `internal/memory/profile.go`, `text-access.ts`, `session-store.ts` | `MEMORY.md` temp+rename + mutex; `session-store` temp+rename atomik; state bridge mapping active session; API key/token dimasking di UI/CLI |
| Minecraft AI player & operator | Kiara masuk sebagai player `Kiara` via Mineflayer, chat in-game memicu LLM + state Minecraft, aksi `follow_player`/`move_to`/`collect_block`/`craft_item`/`place_block`/`eat`/`attack_nearest`/`look_at`/`chat`/`stop`, admin RCON lewat `minecraft_ctl` | Owner | `discord-bridge/src/minecraft/minecraft.ts`, `internal/daemon/minecraft.go`, `internal/minecraft/rcon.go`, `internal/tools/minecraft.go` | Pumpkin Rust (0.1.0-dev+26.2, musl) di VPS, offline-mode, bind Tailscale `100.68.127.111:25565`, RCON `:25575`; client Java 26.1–26.2; env `MINECRAFT_*`; default semua pemain Owner (`*`); LLM memilih aksi, Mineflayer mengeksekusi gerakan; bot reconnect otomatis; Pumpkin early-dev (beberapa mekanik vanilla belum lengkap); tidak mendukung stop/restart server via tool |
| Local node (PC tools bridge) | Daemon di VPS meneruskan tool lokal ke `agent-node` di PC lewat Tailscale + Bearer token; `agent-node` memvalidasi Owner + allowlist tool | Owner | `cmd/agent-node/`, `internal/localnode/`, `internal/daemon/localnode.go`, `deploy/kiara-node.service` | Env: `KIARA_LOCAL_NODE_URL`, `KIARA_LOCAL_NODE_TOKEN`, `KIARA_LOCAL_NODE_TOOLS` (daemon) dan `KIARA_NODE_LISTEN`, `KIARA_NODE_TOKEN`, `KIARA_NODE_TOOLS` (PC); default route: `fs_manage`, `shell_exec`, `desktop_ctl`, `caelestia_ctl`, `set_wallpaper`, `image_edit`, `vision_look` (capture), `mcp_list_tools`, `mcp_call_tool`; fallback cwd ke home lokal; jika PC offline tool lokal gagal cepat |
| Web Control UI | `http://127.0.0.1:7985/config` (host/port dari `KIARA_BRIDGE_HTTP_HOST`/`KIARA_BRIDGE_HTTP_PORT`) | Lokal (bind `127.0.0.1`) | `discord-bridge/src/config/{control-server.ts,config-ui.ts,config-schema.ts,web/}` | Static asset dari `src/config/web/`; CSP `default-src 'self'`; GET `/api/config` snapshot + metadata (nilai sensitif tersamar), PUT `/api/config` update berurutan via `config_set`; panel observability menampilkan metrik latency voice; UI tidak pernah meminta nilai asli sensitif |
| Observability latency voice | Panel "Observability voice" di Web UI atau `GET /api/observability` | Lokal | `discord-bridge/src/voice/voice.ts` (`emitLatency`, `getVoiceObservability`), `config/control-server.ts`, `config/web/` | Ring buffer in-memory 200 sampel: `vadEnd`, `sttFinal`, `queueWait`, `llmFirstContent`, `toolTotal`, `ttsFirstAudio`, `totalE2e`; ringkasan avg/p50/p95/max + 50 sampel terbaru; ikut tercatat di log `voice latency`; hilang saat bridge restart |
| Endpoint voice control | `GET /voice/status`, `GET /api/observability`, `POST /voice/auto-join`, `POST /voice/proactive` | Lokal/dipakai heartbeat & bridge | `discord-bridge/src/config/control-server.ts`, `daemon/heartbeat.go` | `/voice/status` mengembalikan status Owner/bot/voice/session; `/api/observability` mengembalikan metrik latency voice; `/voice/proactive` memutar proactive speech bila Owner+bot di voice yang sama; `/voice/auto-join` memilih text channel yang lolos allowlist |
| Live config `config_updated` | Perubahan via CLI `/config set`, Web UI, atau `/access`/`/channel`/`!allow*` | Owner/admin/lokal | `internal/daemon/service.go`, `internal/ipc/server.go`, `discord-bridge/src/index.ts` | Daemon broadcast `config_updated` ke semua client; bridge menyinkronkan token, allowed users/channels, dan konfigurasi TTS tanpa restart proses |

### Ringkasan Command Admin Owner

- Text: `!allow`, `!revoke`, `!allowed` — diproses sebelum filter channel/mention; non-owner diabaikan.
- Slash: `/access add|remove|list` dan `/channel allow|deny|list` (Owner-only), `/new`, `/session list|id` (Owner atau user di `discord_allowed_user_ids`).
- Voice: `!join`, `!leave` — tanpa mention, mengikuti filter channel; detail lengkap dan tabel hak akses ada di [COMMANDS.md](COMMANDS.md).

## Contoh Skenario Sehari-hari

1. **Pindah sesi tanpa kehilangan ingatan**
   - Di CLI: `agent -session <id-atau-prefix>` atau `/switch <id>`, lalu lanjutkan obrolan. Riwayat 16 pesan terakhir sesi baru diikuti, sementara `long_term_memories`, `MEMORY.md`, dan ringkasan sesi lain tetap tersedia untuk Owner melalui prompt.
   - Di Discord: `/new` membuat session channel baru; `/session id <id>` kembali ke session lama; `/session list` melihat daftar session Discord.

2. **Menjalankan tugas berat di background**
   - Minta: “Jalankan rebuild/download ini di background, kabari kalau selesai.”
   - LLM memanggil `shell_exec` dengan `background:true` (tool harus ada di `AGENT_BACKGROUND_TOOLS`). Daemon mengembalikan `job_id` dan sinyal `background_task`; bridge mengirim follow-up otomatis saat `completed`/`failed`. Cek dengan “status tugas background” (`background_status`), batalkan dengan `stop`/`batal`/`cancel` di teks atau voice.
   - Untuk perintah yang butuh password sudo (`yay`), Owner perlu menjalankannya di terminal atau memasang sudoers NOPASSWD untuk command spesifik; jangan andalkan background untuk prompt password.

3. **Mengizinkan channel baru dari Discord**
   - Owner menjalankan `/channel allow` (untuk channel saat ini) atau `/channel allow channel:#channel-baru` di server tersebut. Daftar disimpan ke `discord_allowed_channel_ids` via IPC dan bridge langsung menerapkan allowlist inbound/outbound tanpa restart.
   - Jika server itu sudah punya channel lain di allowlist, channel lama diganti dan balasan menyebutkan channel yang digantikan; channel milik server lain tidak berubah. Cek daftar dengan `/channel list`; cabut dengan `/channel deny [channel]`.

4. **Menambah filler audio lokal**
   - Salin klip pendek `.mp3`/`.wav`/`.ogg` ke `soundboard/fillers/` (mis. `hmm.wav`, `oke.mp3`), lalu jalankan `./scripts/kiara rebuild` atau salin ke folder terpasang `~/.local/share/kiara-agent/discord-bridge/soundboard/fillers/` dan restart `kiara-discord`.
   - Saat giliran voice Owner menunggu LLM lebih dari `VOICE_FILLER_DELAY_MS` sebelum audio TTS pertama, klip acak diputar—tetapi hanya jika `VOICE_FILLER_COOLDOWN_MS` sudah lewat sejak filler terakhir. Default 1 klip per giliran; `VOICE_FILLER_MAX_PLAYS` >1 mengaktifkan chaining dengan jeda `VOICE_FILLER_GAP_MS`. `VOICE_FILLER_ENABLED=false` menonaktifkan. Folder kosong aman/no-op.

5. **Mengubah model voice/TTS tanpa restart**
   - Buka `http://127.0.0.1:7985/config` (atau `agent "/config set key value"`).
   - Isi `voice_llm_model` untuk model khusus voice (kosong = ikuti `llm_model`), ubah `tts_elevenlabs_model` (`eleven_flash_v2_5` untuk streaming WebSocket; `eleven_v4` memakai REST daemon), `tts_engine=cartesia` + beberapa key Cartesia, atau `tts_engine=edge`. Daemon broadcast `config_updated`; bridge menyinkronkan config dan mereset provider TTS bila perlu.
   - Catatan: pada workspace OpenCode Go yang dicek saat audit, `hy4-flash` dan `mimo-v2.6-flash` masih `permission_error` (model access disabled); `voice_llm_model` live dibiarkan kosong agar fallback ke model utama.

6. **Voice, lirik, dan `[TEXT_ONLY]`**
   - Owner masuk voice channel lalu `!join` (atau minta “masuk room”); bicara dengan wake word atau dalam hot window. Jawaban mengalir via klausa ke TTS; barge-in menghentikan playback dan request.
   - Minta “carikan lirik lagu X”: `lyrics_lookup` mengambil dari LRCLIB dan model menampilkan hasil sebagai `[TEXT_ONLY]` agar dikirim sebagai teks ke channel tanpa dibacakan TTS. Tag `[SFX:bruh]` memutar klip soundboard sebelum/selain TTS.

7. **Menyimpan kontak atau fakta Owner**
   - Owner: “Simpan bahwa proyek aktifku adalah X” → `memory_save` category `owner_fact` ke `MEMORY.md`, atau `fact` umum ke `long_term_memories`.
   - Guest: “Ingat namaku Budi dan aku suka main game” → `memory_save` hanya boleh `contact_profile` dengan `target_user_id` sama dengan user_id Guest; data Owner tetap tidak terlihat oleh Guest.
   - Setelah beberapa giliran, worker auto-summary membuat ringkasan sesi dan fakta baru (dengan deduplikasi) untuk konteks sesi lain milik Owner.

8. **Cek status voice dan konfigurasi lewat Web UI/HTTP**
   - `curl http://127.0.0.1:7985/voice/status` untuk status Owner/bot di voice; `curl http://127.0.0.1:7985/api/config` untuk snapshot config (sensitif tersamar); `curl http://127.0.0.1:7985/api/observability` untuk metrik latency voice.
   - Heartbeat memakai endpoint yang sama untuk memutuskan check-in; atur `HEARTBEAT_ENABLED`/interval lewat environment service daemon.

## Belum Aktif / Deprecated / Perlu Diingat

- **`voice_llm_model`**: didukung di kode dan Web UI, tetapi pada audit workspace OpenCode Go saat ini `hy4-flash` dan `mimo-v2.6-flash` ditolak (`permission_error: Model access is disabled`). Nilai live dibiarkan kosong agar fallback ke `llm_model`; isi setelah akses model diaktifkan di console OpenCode.
- **`USER.md`, `RULES.md`, `SOUL.md`**: file Markdown ini dapat ada di `~/.config/kiara-agent/`, tetapi runtime tidak membacanya sebagai prompt. Prompt aktif berasal dari `system_persona` di tabel `configs`, `MEMORY.md` (Owner Profile & Contacts), serta `internal/daemon/prompts/skills.md` + `prompts/caelestia.md` yang di-embed ke `agentd`. `SOUL.md` hanya disebut sebagai nama di teks prompt heartbeat, bukan dibaca sebagai file.
- **`VOICE_FILLER_CLIP`**: env lama tidak lagi dipakai kode saat ini; filler sekarang memakai folder `soundboard/fillers/` dengan `VOICE_FILLER_ENABLED`, `VOICE_FILLER_DELAY_MS`, `VOICE_FILLER_MAX_PLAYS`, dan `VOICE_FILLER_GAP_MS`.
- **`DISCORD_ALLOWED_USER_ID`**: key/env format lama; saat daemon start digabung ke `discord_allowed_user_ids`, lalu key DB lama dikosongkan. Gunakan daftar utama untuk pengelolaan baru.
- **TTS/STT provider**: `tts_elevenlabs_model=eleven_v4` memakai REST daemon non-streaming; streaming WebSocket hanya untuk model kompatibel seperti `eleven_flash_v2_5`. `tts_engine=cartesia` memakai REST daemon non-streaming dengan dukungan multi-key. Deepgram streaming butuh `DEEPGRAM_API_KEY` dan `VOICE_STREAMING_STT_ENABLED=true`; tanpa itu bridge memakai batch daemon (`stt_engine=groq`/`local`).
- **`buy/setup manual`**:
  - `sudo` Owner hanya sukses jika command terdaftar `NOPASSWD` di `/etc/sudoers.d/kiara-agent`; daemon tidak menyimpan password.
  - `soundboard/fillers/` sudah berisi 15 klip filler bawaan (suara Cartesia Citra); tambahkan klip `.mp3`/`.wav`/`.ogg` lain lalu jalankan `./scripts/kiara rebuild` bila ingin variasi baru.
  - MCP butuh file `~/.config/kiara-agent/mcp.json` yang valid dan server/binary-nya terpasang; `deploy/mcp.json.example` berisi path absolut contoh yang perlu disesuaikan.
  - `image_edit` butuh `scripts/gemini_image.py`, Playwright Python, Brave, dan profil Brave yang sudah login Gemini.
  - `desktop_ctl`/`caelestia_ctl`/`set_wallpaper`/`vision_look action screen` butuh sesi Hyprland/Caelestia (`HYPRLAND_INSTANCE_SIGNATURE`, `grim`, `caelestia`, `qs`, `swww`/`hyprpaper` sesuai aksi).
  - `music_ctl` butuh `/usr/bin/yt-dlp` dan `/usr/bin/ffmpeg` (saat ini hardcoded path di `discord-bridge/src/music/music.ts`).
- **Alias kompatibilitas internal**: `linux_exec`, `desktop_control`, `caelestia_control` diterima di `Registry.ExecuteIn` tetapi bukan nama tool utama yang didaftarkan ke LLM.
- **Method bridge jarang dipakai**: `VoiceController.speakChatResponse()` dan `refreshSoundboard()` ada di `voice.ts` tetapi tidak dipanggil dari alur bot/voice saat ini; `speakProactive` digunakan heartbeat, sedangkan `refresh()` soundboard dipanggil saat menangani segmen voice.
- **`discord-bridge` saat ini masih versi Bun/TypeScript**; rencana migrasi ke Go/disgo + DAVE E2EE belum diterapkan di repo ini.
- **State runtime vs repo**: `.env` bridge di working directory terpasang dan database `~/.local/share/kiara-agent/agent.db` adalah state nyata di mesin; file `experiments/` di root repo di-ignore git dan bukan bagian runtime.
- **Keamanan `MEMORY.md`**: edit manual file saat daemon berjalan dapat bertabrakan dengan penulisan `memory_save`/Guest profile; gunakan tool atau hentikan daemon bila mengedit manual.
