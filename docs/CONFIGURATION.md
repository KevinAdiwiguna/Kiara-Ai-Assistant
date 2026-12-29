# Konfigurasi Kiara Agent

Ada dua lapis konfigurasi:

1. **Tabel `configs` di SQLite** (`~/.local/share/kiara-agent/agent.db`) — sumber utama pengaturan runtime, dapat diubah lewat CLI (`/config set`), Web Control UI, atau sebagai Owner lewat command Discord tertentu. Perubahan disiarkan sebagai event IPC `config_updated`.
2. **Environment variable** — opsi operasional bridge/daemon dan override tertentu. Contoh lengkap ada di `.env.example`.

Nilai string dinormalisasi dengan membuang spasi serta kutip tunggal/ganda di awal/akhir. Key yang mengandung `key`, `token`, atau `secret` dimasking saat dibaca lewat CLI/UI; bridge membaca nilai asli lewat IPC `config_get` dengan `reveal: true`.

## 1. Key Tabel `configs`

| Key | Default | Fungsi / perilaku |
| --- | --- | --- |
| `llm_base_url` | `https://api.openai.com/v1` | Base URL endpoint OpenAI-compatible |
| `llm_api_key` | kosong | API key LLM (sensitif); chat mengembalikan instruksi konfigurasi bila kosong |
| `llm_model` | `gpt-4o-mini` | Nama model LLM |
| `llm_temperature` | `0.8` | Suhu sampling 0–2; nilai kosong/tidak valid kembali ke `0.8` |
| `voice_llm_model` | kosong | Opsional; model LLM khusus jalur voice Discord (`origin=voice`). Kosong = ikuti `llm_model` |
| `vision_base_url` | kosong | Base URL vision; kosong = ikuti `llm_base_url`. Bila berbeda host, `vision_api_key` wajib diisi |
| `vision_api_key` | kosong | API key provider vision (sensitif); tidak dikirim ke host berbeda dari LLM utama |
| `vision_model` | kosong | Model multimodal `vision_look`; kosong = ikuti `llm_model` |
| `system_persona` | persona bawaan Kiara | Instruksi persona utama yang dikirim ke LLM |
| `discord_token` | kosong | Token bot Discord (sensitif) |
| `discord_allowed_user_id` | kosong | Key lama; digabung otomatis ke `discord_allowed_user_ids` saat start lalu dikosongkan |
| `discord_allowed_user_ids` | kosong | Daftar Discord User ID (`!allow`/`/access`); ID pertama menjadi fallback owner bila `OWNER_DISCORD_ID` kosong |
| `discord_allowed_channel_ids` | kosong | Daftar ID channel teks server yang diizinkan (`/channel allow|deny|list`). Kosong = semua channel server mengikuti aturan mention/reply; non-kosong = allowlist inbound dan outbound. `/channel allow` mengganti channel lama dari guild yang sama sehingga satu server hanya punya satu channel terkunci |
| `stt_bin_path` | `whisper-cli` | Binary STT lokal whisper.cpp |
| `stt_model_path` | `~/.local/share/kiara-agent/models/ggml-base-q5_1.bin` | Path model GGML whisper.cpp |
| `stt_model` | `whisper-large-v3` | Model Groq untuk STT daemon (fallback ke `stt_api_model` bila kosong) |
| `stt_language` | `id` | Kode bahasa STT; kosong/`auto`/tidak valid dikunci ke `id` |
| `stt_initial_prompt` | `Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI.` | Prompt awal untuk `whisper-cli` lokal; jaga tetap pendek agar tidak membiaskan Whisper |
| `stt_prompt` | `Percakapan santai bahasa Indonesia antara Kevin dan Kiara. Kiara adalah asisten AI.` | Field `prompt` untuk Groq; hindari daftar istilah langka yang panjang |
| `stt_engine` | `local` | `local` (whisper.cpp) atau `groq` |
| `stt_api_key` | kosong | Satu atau beberapa API key Groq dipisah koma (sensitif), dirotasi dengan cooldown |
| `stt_api_url` | `https://api.groq.com/openai/v1/audio/transcriptions` | Endpoint transkripsi Groq |
| `stt_api_model` | `whisper-large-v3` | Model Groq fallback bila `stt_model` kosong |
| `tts_engine` | `edge` | `edge`, `elevenlabs`, atau `cartesia` |
| `tts_edge_voice` | `id-ID-GadisNeural` | Voice `edge-tts` |
| `tts_edge_rate` | `+8%` | Kecepatan `edge-tts` |
| `tts_edge_pitch` | `+4Hz` | Pitch `edge-tts` |
| `tts_elevenlabs_api_key` | kosong | API key ElevenLabs (sensitif) |
| `tts_elevenlabs_voice_id` | kosong | Voice ID ElevenLabs |
| `tts_elevenlabs_model` | `eleven_flash_v2_5` | Model ElevenLabs; pilihan UI mencakup `eleven_flash_v2_5`, `eleven_turbo_v2_5`, `eleven_multilingual_v2`, `eleven_v4`, `eleven_v4_turbo` |
| `tts_elevenlabs_stability` | `0.45` | Stability 0.0–1.0 |
| `tts_elevenlabs_similarity` | `0.80` | Similarity boost 0.0–1.0 |
| `tts_elevenlabs_speed` | `1.05` | Speed 0.7–1.2 |
| `tts_elevenlabs_style` | `0.0` | Style exaggeration 0.0–1.0 |
| `tts_elevenlabs_language` | kosong | Kode bahasa opsional; kosong tidak mengirim `language_code` agar timbre asli dipertahankan |
| `tts_cartesia_api_key` | kosong | Satu atau beberapa API key Cartesia (`sk_car_...`, sensitif). Pisahkan dengan koma, titik koma, spasi, atau baris baru; key dirotasi otomatis dengan cooldown saat kena 429/401/402/403 |
| `tts_cartesia_voice_id` | kosong | Voice ID Cartesia dari Voice Library (wajib untuk mesin `cartesia`) |
| `tts_cartesia_model` | `sonic-3.6` | Model Sonic Cartesia (`sonic-3.6`, `sonic-3.5`, `sonic-3`, `sonic-latest`) |
| `tts_cartesia_language` | `id` | Kode bahasa transkrip untuk Cartesia |
| `tts_cartesia_speed` | `1.0` | Kecepatan bicara Cartesia 0.6–1.5 |

Catatan perilaku:

- `discord_allowed_channel_ids` kosong mempertahankan perilaku lama. Owner mengelolanya lewat slash `/channel allow|deny|list`; `/channel allow` mengganti channel lama milik guild yang sama dan membiarkan channel guild lain. Admin text command Owner (`!allow`, `!revoke`, `!allowed`) tetap diproses sebelum filter channel agar Owner bisa mengelola user dari channel yang sedang diblokir.
- `tts_engine=elevenlabs` tersedia sebagai fallback REST daemon. Bridge memilih streaming WebSocket hanya untuk model yang kompatibel; `eleven_v4`/`eleven_v4_turbo` otomatis memakai REST daemon non-streaming dengan model yang sama.
- `tts_engine=cartesia` selalu memakai jalur daemon `synthesize_speech` (Cartesia `POST /tts/bytes`, `Sonic 3.6`, WAV PCM 44.1 kHz). Bila `tts_cartesia_api_key` berisi beberapa key, key dipakai bergiliran; key yang kena rate limit/kuota/tidak valid masuk cooldown dan request otomatis mencoba key berikutnya. Streaming WebSocket ElevenLabs dinonaktifkan saat `tts_engine` bukan `elevenlabs`.

## 2. Environment Variable `.env.example`

`.env` adalah file lokal (di-ignore git). Bridge Bun membaca `.env` dari working directory; daemon Go membaca environment proses (systemd/export/EnvironmentFile).

| Variable | Default / contoh | Fungsi |
| --- | --- | --- |
| `OWNER_DISCORD_ID` | kosong | Discord User ID Owner; bila kosong memakai ID pertama `discord_allowed_user_ids` |
| `OWNER_NAME` | `Kevin` | Nama tampilan Owner di prompt/chat |
| `ALLOWED_TEXT_USER_IDS` | kosong | Allowlist user tambahan untuk chat teks Discord |
| `ALLOWED_TEXT_ROLE_IDS` | kosong | Allowlist role Discord untuk chat teks |
| `UNAUTHORIZED_TEXT_REPLY` | `true` | Balas pemberitahuan lokal ke user tak berizin di server; `false`/`0`/`off` = diam |
| `DISCORD_ALLOWED_USER_ID` | kosong | **Lama**: digabung ke `discord_allowed_user_ids` saat daemon start dan fallback pembacaan bridge |
| `KIARA_SOCKET` | `/tmp/kiara-agent.sock` | Path Unix socket IPC |
| `KIARA_LOCAL_NODE_URL` | kosong | Opsional; URL `agent-node` di PC, mis. `http://100.117.33.52:7986`. Kosong = local node nonaktif (tool dieksekusi di VPS) |
| `KIARA_LOCAL_NODE_TOKEN` | kosong | Token Bearer untuk `agent-node`; wajib diisi bersama URL agar routing aktif |
| `KIARA_LOCAL_NODE_TOOLS` | `fs_manage,shell_exec,linux_exec,desktop_ctl,desktop_control,caelestia_ctl,caelestia_control,set_wallpaper,image_edit,vision_look,mcp_list_tools,mcp_call_tool` | Daftar tool yang diarahkan ke PC (`none`/`off` menonaktifkan routing) |
| `KIARA_NODE_LISTEN` | `127.0.0.1:7986` | Alamat listen `agent-node` di PC; untuk hybrid gunakan IP Tailscale PC |
| `KIARA_NODE_TOKEN` | kosong | Token Bearer `agent-node`; wajib sama dengan `KIARA_LOCAL_NODE_TOKEN` di daemon |
| `KIARA_NODE_TOOLS` | sama dengan default `KIARA_LOCAL_NODE_TOOLS` | Allowlist tool yang boleh dieksekusi `agent-node` (`none` menolak semua) |
| `MINECRAFT_ENABLED` | `false` | Aktifkan integrasi Minecraft (daemon + bridge) |
| `MINECRAFT_HOST` | `127.0.0.1` | Host Paper server untuk bot Mineflayer (live: `100.68.127.111`) |
| `MINECRAFT_PORT` | `25565` | Port Minecraft server |
| `MINECRAFT_USERNAME` | `Kiara` | Username bot offline-mode |
| `MINECRAFT_VERSION` | `26.1` | Versi protokol Minecraft yang dipakai bot (live: 26.1 untuk server Pumpkin 26.2) |
| `MINECRAFT_SESSION` | `minecraft:main` | Session ID untuk obrolan in-game |
| `MINECRAFT_HOT_WINDOW_MS` | `60000` | Jendela lanjutan obrolan per pemain setelah disebut |
| `MINECRAFT_OWNER_NAMES` | `*` | `*`/kosong = semua pemain dianggap Owner; atau daftar nama dipisah koma |
| `MINECRAFT_AUTONOMY_ENABLED` | `false` | Aktifkan mode otonom: saat tidak ada pemain lain online, Kiara memilih aksi Minecraft sendiri secara berkala |
| `MINECRAFT_AUTONOMY_INTERVAL_MS` | `20000` | Jeda antar giliran otonom saat server kosong (minimal 1000 ms) |
| `MINECRAFT_RCON_HOST` | `127.0.0.1` | Host RCON Paper (live: `100.68.127.111`) |
| `MINECRAFT_RCON_PORT` | `25575` | Port RCON Paper |
| `MINECRAFT_RCON_PASSWORD` | kosong | Password RCON (sensitif; simpan di env file mode 600) |
| `KIARA_STT_DEBUG_DIR` | kosong | Opsional; folder untuk menyimpan dump debug STT per capture (`-raw48k.wav`, `-filtered16k.wav`, `.txt` berisi transkrip/error). Kosong = nonaktif. Berisi suara Owner/Guest, jadi aktifkan hanya saat diagnosis |
| `KIARA_STT_DEBUG_MAX_AGE_DAYS` | `7` | Retensi dump debug STT: grup capture yang lebih tua dari N hari dihapus otomatis saat capture baru disimpan |
| `KIARA_STT_DEBUG_MAX_MB` | `250` | Batas total ukuran folder dump debug STT (MB); grup capture terlama dihapus lebih dulu jika melebihi batas |
| `VOICE_HOT_WINDOW_MS` | `25000` | Jendela hot window voice setelah bot bicara |
| `VOICE_CONTINUATION_WINDOW_MS` | `60000` | Jendela lanjutan untuk pembicara yang sama |
| `STT_MODEL` | `whisper-large-v3` | Override model Groq di daemon (`internal/voice/groq.go`); menimpa `stt_model` dari DB bila diisi |
| `VOICE_STREAMING_STT_ENABLED` | `true` | Aktif/nonaktifkan streaming STT Deepgram; false = fallback batch daemon |
| `DEEPGRAM_API_KEY` | kosong | API key Deepgram untuk streaming STT |
| `DEEPGRAM_MODEL` | `nova-2` | Model Deepgram |
| `DEEPGRAM_LANGUAGE` | `id` | Bahasa Deepgram; normalisasi kode bahasa |
| `DEEPGRAM_ENDPOINTING_MS` | `700` (fallback ke `VOICE_ENDPOINT_SILENCE_MS`) | Endpointing Deepgram |
| `VOICE_ENDPOINT_SILENCE_MS` | `700` | Durasi hening endpointing VAD/voice (legacy `SILENCE_TIMEOUT_MS` tetap didukung; nilai lebih panjang mengurangi potongan kalimat pendek/hallucination STT) |
| `VOICE_MAX_UTTERANCE_MS` | `15000` | Batas maksimum durasi satu segmen ucapan sebelum dipotong paksa |
| `VOICE_STREAMING_TTS_ENABLED` | `true` | Aktif/nonaktifkan streaming TTS ElevenLabs; false = fallback REST daemon |
| `ELEVENLABS_API_KEY` | kosong | API key ElevenLabs streaming; bila diisi menang atas nilai DB |
| `ELEVENLABS_VOICE_ID` | kosong | Voice ID ElevenLabs streaming; menang atas DB |
| `ELEVENLABS_OUTPUT_FORMAT` | `pcm_48000` | Format output streaming; format `pcm_<rate>` di-resample ke 48 kHz stereo |
| `ELEVENLABS_PREWARM` | `true` | Prewarm koneksi WebSocket TTS |
| `VOICE_TTS_MIN_CLAUSE_CHARS` | `4` | Panjang minimum klausa sebelum dikirim ke TTS |
| `VOICE_TTS_MAX_CLAUSE_CHARS` | `180` | Panjang maksimum klausa |
| `VOICE_FILLER_ENABLED` | `true` | Aktif/nonaktifkan filler lokal dari `soundboard/fillers/` untuk giliran voice Owner |
| `VOICE_FILLER_DELAY_MS` | `2500` | Delay sebelum filler lokal diputar bila audio TTS pertama belum mulai |
| `VOICE_FILLER_MAX_PLAYS` | `1` | Maksimum klip filler per giliran (1 = tanpa chaining; dibatasi 1–5) |
| `VOICE_FILLER_GAP_MS` | `350` | Jeda antar klip saat filler chaining sebelum klip berikutnya dipilih |
| `VOICE_FILLER_COOLDOWN_MS` | `60000` | Jeda minimum antar giliran yang boleh memutar filler (0 = nonaktif); mencegah filler di setiap respons |
| `KIARA_MEMORY_FILE` | `~/.config/kiara-agent/MEMORY.md` | Path file `MEMORY.md` profil Owner/kontak |
| `HEARTBEAT_ENABLED` | `true` | Aktif/nonaktifkan worker heartbeat |
| `HEARTBEAT_MIN_MINUTES` | `20` | Interval minimum heartbeat |
| `HEARTBEAT_MAX_MINUTES` | `30` | Interval maksimum heartbeat |
| `KIARA_BRIDGE_URL` | `http://127.0.0.1:7985` | URL control server bridge untuk heartbeat |
| `KIARA_BRIDGE_HTTP_PORT` | `7985` | Port control server/Web UI bridge |
| `KIARA_MUSIC_CACHE_DIR` | `~/.cache/kiara-agent/music` | Direktori cache musik lokal |
| `KIARA_MUSIC_CACHE_MAX_TRACKS` | `100` | Batas jumlah track cache musik |
| `KIARA_MUSIC_CACHE_MAX_MB` | `512` | Batas ukuran cache musik (MB) |
| `KIARA_MUSIC_DOWNLOAD_TIMEOUT_MS` | `120000` | Timeout unduhan yt-dlp |
| `VOICE_PROGRESS_FILLER_DELAY_MS` | `1200` | Delay filler suara saat tool lambat (0 = nonaktif) |
| `VOICE_LLM_REASONING_EFFORT` | `none` | Effort reasoning LLM jalur voice (`none`/`low`/`medium`/`high`, kosong/off = default model) |
| `SOUNDBOARD_DIR` | `./soundboard` | Direktori klip soundboard |
| `SOUNDBOARD_COOLDOWN_MS` | `45000` | Cooldown fast soundboard per guild |
| `AGENT_MAX_STEPS` | `25` | Batas langkah tool calling per giliran chat |
| `AGENT_BACKGROUND_TOOLS` | `shell_exec,linux_exec` | Allowlist tool yang boleh berjalan background (`none`/`off` = nonaktif) |
| `AGENT_BACKGROUND_MAX_JOBS` | `2` | Maksimal job background berjalan bersamaan |
| `AGENT_BACKGROUND_TIMEOUT_MS` | `600000` | Timeout per job background |
| `KIARA_BROWSER_BIN` | `/usr/bin/brave` | Binary browser untuk helper image generation |
| `KIARA_GEMINI_PROFILE_DIR` | `~/.local/share/kiara-agent/gemini-browser-profile` | Profil browser Gemini helper |

### Env tambahan yang dikenali kode (di luar `.env.example`)

- `ELEVENLABS_MODEL` / `TTS_ELEVENLABS_MODEL` (opsional, biasa dikomentari): override env untuk model TTS streaming; jika kosong memakai `tts_elevenlabs_model` dari DB.
- `DEEPGRAM_BASE_URL`, `DEEPGRAM_FINAL_TIMEOUT_MS`: endpoint dan timeout final Deepgram.
- `ELEVENLABS_RECONNECT_MS`, `ELEVENLABS_CONNECT_TIMEOUT_MS`, `ELEVENLABS_FINAL_TIMEOUT_MS`, `ELEVENLABS_WS_BASE_URL`: tuning koneksi WebSocket ElevenLabs.
- `KIARA_BRIDGE_HTTP_HOST` (default `127.0.0.1`), `KIARA_ALLOWED_USERS_FILE`, `KIARA_VISUAL_MEMORY_DIR`, `KIARA_VISUAL_MEMORY_MAX`, `KIARA_MCP_CONFIG`, `HEARTBEAT_SCREEN_ENABLED`, `HEARTBEAT_AUTO_JOIN_ENABLED`.
- `KIARA_REPO`: lokasi repo bila menjalankan `scripts/kiara` di luar lokasi default.
- `XDG_DATA_HOME`: mengubah lokasi default database/visual memory.

## 3. Catatan Model ElevenLabs: Streaming vs REST

- **`eleven_flash_v2_5` (default)**: mendukung WebSocket `stream-input` sehingga dipakai jalur streaming bridge (`ElevenLabsTTSProvider`), audio PCM langsung masuk antrean playback tanpa file sementara.
- **`eleven_v4` / `eleven_v4_turbo`**: tidak kompatibel dengan WebSocket stream-input bridge. Bridge mendeteksi model tidak kompatibel lalu memakai **REST daemon non-streaming** (`synthesize_speech`) dengan model yang sama; tidak ada fallback paksa ke model lain. Log mencatat `TTS streaming nonaktif: <model> memakai REST daemon`.
- Model streaming yang didukung daftar kode antara lain `eleven_flash_v2_5`, `eleven_turbo_v2_5`, `eleven_multilingual_v2`, `eleven_flash_v2`, `eleven_turbo_v2`, dan `eleven_monolingual_v1`. Jika env `ELEVENLABS_API_KEY`/`ELEVENLABS_VOICE_ID` tidak diisi, bridge membaca key serta pengaturan dari DB saat `tts_engine=elevenlabs`. Untuk `eleven_multilingual_v2`, `language_code` tidak dikirim agar timbre asli dipertahankan.
