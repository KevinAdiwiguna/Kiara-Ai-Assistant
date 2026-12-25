# Perintah Kiara Agent

Dokumen ini mengelompokkan seluruh command yang tersedia di CLI, Discord, dan helper manajemen layanan.

## 1. Management Service (`kiara`)

Install helper terlebih dahulu:

```bash
install -m 755 scripts/kiara ~/.local/bin/kiara
```

Jika repo tidak di lokasi default `~/Documents/project/agents`, set `KIARA_REPO=/path/ke/repo`.

| Perintah | Fungsi |
| --- | --- |
| `kiara stop all` | Hentikan `kiara-discord` lalu `kiara-agentd` |
| `kiara start all` | Jalankan `kiara-agentd` lalu `kiara-discord` |
| `kiara rebuild` | Build binary Go, salin binary/bridge/soundboard, restart kedua service |
| `kiara status` | Tampilkan status kedua service |
| `kiara help` | Tampilkan bantuan singkat |

Verifikasi dan log:

```bash
systemctl --user status kiara-agentd kiara-discord
systemctl --user is-active kiara-agentd kiara-discord
journalctl --user -u kiara-agentd -n 50 --no-pager
journalctl --user -u kiara-discord -n 50 --no-pager
```

## 2. CLI `agent`

```bash
agent
agent "ringkas isi direktori ini"
agent -session 7821 "lanjutkan pekerjaan tadi"
agent -socket /tmp/kiara-agent.sock "halo"
agent '/config get llm_model'
```

Flag: `-socket <path>` (default `/tmp/kiara-agent.sock`) dan `-session <id-atau-prefix>`. Tanpa `-session`, CLI membuka sesi terbaru dengan `cwd` yang sama atau membuat sesi baru.

| Command | Fungsi |
| --- | --- |
| `/config get [key]` | Tampilkan seluruh atau satu nilai konfigurasi (nilai sensitif disamarkan) |
| `/config set <key> <value>` | Ubah konfigurasi; kutip di awal/akhir dibersihkan otomatis |
| `/config keys` | Daftar key konfigurasi yang didukung |
| `/discord allow <user_id>` | Tambah Discord User ID 17–20 digit ke `discord_allowed_user_ids` |
| `/discord disallow <user_id>` | Hapus Discord User ID dari daftar izin |
| `/discord list` | Tampilkan daftar Discord User ID yang diizinkan |
| `/persona show` | Tampilkan persona aktif |
| `/persona set <teks>` | Ubah `system_persona` |
| `/voice test "<teks>"` | Sintesis suara lalu putar ke speaker lokal |
| `/voice transcribe <berkas.wav>` | Transkripsi WAV 16 kHz mono via STT daemon |
| `/sessions` | Daftar sesi beserta working directory |
| `/new [nama]` | Buat sesi baru pada `cwd` saat ini |
| `/switch <id>` | Pindah sesi (ID penuh atau prefix unik minimal 4 karakter) |
| `/clear` | Hapus riwayat pesan sesi aktif |
| `/delete <id>` / `/rm <id>` | Hapus sesi beserta seluruh riwayatnya |
| `/help` / `/?` | Tampilkan bantuan |
| `/exit` / `/quit` | Keluar dari CLI |

## 3. Slash Command Discord

Semua slash command membalas secara ephemeral. Filter allowlist channel teks (`discord_allowed_channel_ids`) tidak diterapkan pada interaction ini.

| Command | Fungsi | Hak akses | Bypass filter channel |
| --- | --- | --- | --- |
| `/access add <user_id>` | Tambah user ke `discord_allowed_user_ids` | Owner | Ya (interaction) |
| `/access remove <user_id>` | Hapus user dari `discord_allowed_user_ids` | Owner | Ya (interaction) |
| `/access list` | Tampilkan daftar user yang diizinkan | Owner | Ya (interaction) |
| `/channel allow [channel]` | Izinkan channel di server ini; tanpa opsi memakai channel saat ini. Jika server ini sudah punya channel lain di allowlist, channel lama diganti sehingga tiap server hanya punya satu channel terkunci; channel server lain tidak berubah | Owner | Ya (interaction) |
| `/channel deny [channel]` | Hapus channel dari `discord_allowed_channel_ids`; tanpa opsi memakai channel saat ini | Owner | Ya (interaction) |
| `/channel list` | Tampilkan allowlist channel server (kosong = semua channel diizinkan) | Owner | Ya (interaction) |
| `/mood [status] [alasan]` | Tanpa argumen: tampilkan mood aktif, alasan, dan waktu terakhir diubah. Dengan `status` (`netral`, `santai`, `usil`, `serius`, `fokus`, `bete_ringan`) serta `alasan` opsional: ubah mood manual | Owner | Ya (interaction) |
| `/character view` | Tampilkan ringkasan `mood`, `closeness`, `learned_style`, dan `running_jokes` | Owner | Ya (interaction) |
| `/character reset` | Reset `character_state` Owner ke default (`mood: netral`, `closeness: 50`, daftar kosong) | Owner | Ya (interaction) |
| `/new` | Buat session Discord baru dan aktifkan di channel/interaction ini | Owner atau user di `discord_allowed_user_ids` | Ya (interaction) |
| `/session list` | Tampilkan daftar session Discord | Owner atau user di `discord_allowed_user_ids` | Ya (interaction) |
| `/session id <id>` | Pindah ke session berdasarkan ID/prefix unik | Owner atau user di `discord_allowed_user_ids` | Ya (interaction) |

Catatan: pemakai non-owner yang tidak ada di `discord_allowed_user_ids` mendapat balasan ephemeral bahwa ia tidak punya izin. Perubahan `/access` dan `/channel` langsung disinkronkan ke bridge tanpa restart. `/channel allow|deny` hanya dapat dipakai di dalam server. `/mood` dan `/character` khusus Owner; perubahan karakter disimpan ke tabel `character_state` di `agent.db`.

## 4. Text Command Discord

### Admin/Owner

Command berikut dicek di `processTextMessage()` sebelum filter channel, `!join`/`!leave`, pengecekan mention/reply, dan pemanggilan daemon. Non-owner tidak mendapat balasan (pesan diabaikan).

| Command | Fungsi | Hak akses | Bypass filter channel |
| --- | --- | --- | --- |
| `!allow <@user\|user_id>` | Tambah user ke daftar izin daemon + `allowed_users.json` | Owner | Ya |
| `!revoke <@user\|user_id>` | Cabut user dari daftar izin | Owner | Ya |
| `!allowed` | Tampilkan daftar user/role yang diizinkan | Owner | Ya |

Allowlist channel server (`discord_allowed_channel_ids`) dikelola lewat slash command `/channel allow|deny|list`, bukan text command.

### Chat biasa

| Aksi | Syarat | Bypass filter channel |
| --- | --- | --- |
| Mention bot `@Kiara ...` | Channel diizinkan (atau allowlist kosong), bukan `@everyone`/`@here`, user lolos `isAuthorizedForText` | Tidak |
| Reply langsung ke pesan bot | Channel diizinkan, user lolos `isAuthorizedForText` | Tidak |
| DM ke bot | Pengirim Owner; DM selalu diizinkan oleh `isChannelAllowed` | Ya (DM) |

`isAuthorizedForText` meloloskan Owner, user di `ALLOWED_TEXT_USER_IDS`, user di `discord_allowed_user_ids`, user di file `allowed_users.json`, atau role di `ALLOWED_TEXT_ROLE_IDS`. Guest hanya bisa mengobrol lewat voice sesuai gatekeeper voice; tool Guest dibatasi.

## 5. Voice Command Discord

| Command | Fungsi | Hak akses | Bypass filter channel |
| --- | --- | --- | --- |
| `!join` | Bot masuk ke voice channel user yang memanggil (butuh user sudah di voice) | Semua user di channel yang diizinkan (kode saat ini tidak mengecek Owner/Allowed User khusus untuk `!join`) | Tidak |
| `!leave` | Bot keluar dari voice channel, menghentikan playback, membersihkan listener | Semua user di channel yang diizinkan (tanpa guard Owner/Allowed User khusus) | Tidak |

Catatan: `!join`/`!leave` diproses setelah filter channel dan tanpa wajib mention/reply. Pada mode allowlist channel non-kosong, command dari channel di luar allowlist diabaikan.

## 6. Daemon `agentd`

```bash
bin/agentd
bin/agentd -socket /tmp/kiara-agent.sock -db ~/.local/share/kiara-agent/agent.db
bin/agentd -version
```

Saat memakai systemd gunakan `kiara start/stop/rebuild` atau `systemctl --user ... kiara-agentd kiara-discord`.

## 7. Build & Test

| Perintah | Fungsi |
| --- | --- |
| `make build` | Build `bin/agentd` dan `bin/agent` |
| `make test` | `go test ./...` |
| `make vet` | `go vet ./...` |
| `make fmt` | `gofmt -w .` |
| `make bridge-typecheck` | `bun x tsc --noEmit` di `discord-bridge` |
| `cd discord-bridge && bun test` | Unit test bridge Bun |
| `./scripts/kiara rebuild` | Build Go, typecheck bridge, deploy, restart service |
