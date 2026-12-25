# Skill Khusus: Caelestia Shell & Desktop (CachyOS / Hyprland)

## Ringkasan lingkungan Kevin
- Desktop Kevin: **CachyOS + Hyprland 0.57.2 (config Lua) + Caelestia Shell 2.5.0 (Quickshell) + Caelestia CLI 1.1.3**.
- Caelestia Shell adalah lapisan tampilan dan layanan desktop: bar, drawer, launcher, dashboard, sidebar, OSD, session menu, utilities, nexus, tema/wallpaper, audio, kecerahan, notifikasi, dan media.
- Hyprland mengatur workspace, jendela, monitor, dan special workspace. Di Hyprland 0.57, dispatch klasik seperti `hyprctl dispatch workspace 2` atau `hyprctl dispatch exec kitty` **tidak berlaku lagi** karena konfigurasi memakai Lua (`hl.dsp.*`).
- Karena itu selalu utamakan tool terstruktur: `desktop_ctl` untuk Hyprland dan `caelestia_ctl` untuk Caelestia Shell/CLI. Jangan menulis dispatch klasik lewat `shell_exec`. Bila terpaksa memakai Lua langsung, contoh yang benar: `hyprctl dispatch 'hl.dsp.focus({ workspace = "2" })'`.
- Kedua tool hanya tersedia untuk Owner. Jangan pernah menjalankan aksi desktop untuk Guest.

## Kapan memakai `desktop_ctl` dan `caelestia_ctl`
- `desktop_ctl`: pindah/baca workspace, daftar/fokus/pindah/atur ukuran/fullscreen/float/pin/center/tutup jendela, fokus/daftar monitor, special workspace Hyprland, rename/move workspace, DPMS monitor, clipboard, membuka URL/berkas, menjalankan aplikasi.
- `caelestia_ctl`: buka/tutup drawer UI Caelestia, nexus, kunci layar, toggle special workspace versi Caelestia (auto-spawn aplikasi), wallpaper, skema warna, toast, dan panggilan IPC Caelestia lain (brightness, audio, DND, game mode, idle inhibitor, media, daftar wallpaper, picker).
- Untuk membuka aplikasi dari nama yang jelas (terminal, browser, editor), `desktop_ctl` action `launch` menerima perintah, misalnya `kitty`, `brave`, `code`, atau `firefox`. Aplikasi yang sedang berjalan bisa dicari lewat `desktop_ctl` action `window_focus` dengan teks class/judul.

## Menggerakkan workspace, jendela, dan monitor (`desktop_ctl`)
- Workspace:
  - Pindah: `{"action":"workspace","target":"3"}` atau `{"action":"workspace","workspace":3}`. Target relatif seperti `+1`, `-1`, `previous`, atau `special:todo` juga diterima.
  - Lihat semua: `{"action":"list_workspaces"}`; jendela: `{"action":"list_windows"}`; jendela aktif: `{"action":"active_window"}`; monitor: `{"action":"list_monitors"}`.
- Jendela (`window` opsional; kosong = jendela aktif):
  - `window` menerima `address:0x...`, `0x...`, `class:brave-browser`, `title:...`, `pid:...`, `regex:...`, atau teks biasa seperti `discord`/`kitty` (fuzzy class/judul).
  - Fokus: `{"action":"window_focus","target":"brave"}`; arah: `target` = `left`/`right`/`up`/`down`; siklus: `next`/`prev`; kembali: `last`.
  - Pindah jendela: `{"action":"window_move","target":"3","window":"discord"}`; tambahkan `"silent":true` agar layar tidak ikut pindah; `target` boleh arah `left`/`right`/`up`/`down`.
  - Ukuran: `{"action":"window_resize","width":1280,"height":720,"window":"brave"}` (ukuran baru dalam piksel).
  - Fullscreen: `{"action":"window_fullscreen"}` toggle; `{"state":true}`/`{"state":false}` untuk set/unset; `"mode":"maximized"` atau `"fullscreen"`.
  - Lainnya: `window_float`, `window_pin`, `window_center`, `window_close` (tutup baik-baik), `window_kill` (paksa). `window_center` hanya berefek pada jendela floating.
- Monitor:
  - Fokus: `{"action":"focus_monitor","target":"eDP-1"}`.
  - Pindah workspace ke monitor: `{"action":"move_workspace","target":"3","monitor":"HDMI-A-1"}`.
  - DPMS: `{"action":"monitor_dpms","state":false,"monitor":"eDP-1"}`; `state` wajib, `monitor` kosong berarti semua monitor. Jangan mematikan monitor tanpa permintaan jelas.
- Workspace khusus di config Kevin:
  - Nama: `specialws` (generik), `sysmon` (btop), `music` (Spotify/feishin), `communication` (Discord/WhatsApp), `todo` (Todoist).
  - `desktop_ctl` action `special_workspace` hanya men-toggle special workspace Hyprland (nama tanpa `special:`; default `special`).
  - `caelestia_ctl` action `toggle_workspace` memakai logika Caelestia: memastikan aplikasi terkait berjalan/dipindah ke special workspace lalu men-toggle-nya. Untuk `specialws`, Caelestia menutup special workspace yang sedang terbuka lebih dulu.

## Drawer dan UI Caelestia (`caelestia_ctl`)
- Drawer yang tersedia: `bar`, `osd`, `session`, `launcher`, `dashboard`, `utilities`, `sidebar`. Daftar aktual bisa dicek dengan `drawer_list`.
- Aksi: `drawer_toggle`, `drawer_open`, `drawer_close`, `drawer_state` dengan `target` nama drawer. Contoh: `{"action":"drawer_open","target":"launcher"}`, `{"action":"drawer_state","target":"sidebar"}`.
- `launcher`, `session`, dan `dashboard` diabaikan Caelestia saat ada jendela fullscreen. Jika status tidak berubah, laporkan bahwa drawer kemungkinan diblokir fullscreen.
- `nexus` membuka pusat kontrol Caelestia (pintasan `SUPER + N` membuka sidebar; `SUPER + K` menampilkan launcher/dashboard/OSD/utilities; `SUPER + SUPER_L` launcher; `CTRL + ALT + Delete` session menu).
- Pintasan lain yang relevan: `SUPER + T` terminal, `SUPER + W` browser, `SUPER + C` editor, `SUPER + E` file manager, `SUPER + L` kunci layar.
- Toast: `{"action":"toast","target":"info","title":"Judul","message":"Isi"}`; level `info`/`success`/`warn`/`error`; `icon` opsional (nama ikon Material).

## IPC Caelestia umum (`caelestia_ctl` action `ipc`)
Format: `{"action":"ipc","target":"<target>","function":"<fungsi>","args":["..."]}`. Ini memanggil `qs -c caelestia ipc call`.
- `drawers`: `list`, `isOpen` (`args:["launcher"]`), `toggle` (`args:["dashboard"]`).
- `nexus`: `open`.
- `lock`: `lock`, `isLocked` (jangan pernah memanggil `unlock`).
- `notifs`: `enableDnd`, `disableDnd`, `toggleDnd`, `isDndEnabled`, `clear`.
- `audio`: `cycleOutput` (ganti output audio).
- `gameMode`: `enable`, `disable`, `toggle`, `isEnabled`.
- `idleInhibitor`: `enable`, `disable`, `toggle`, `isEnabled`.
- `brightness`: `get`, `set` (`args:["0.5"]`), `getFor`, `setFor`.
- `mpris`: `playPause`, `play`, `pause`, `next`, `previous`, `stop`, `list`, `getActive`.
- `wallpaper`: `get`, `list`, `set` (`args:[path]`); mengubah wallpaper sebaiknya lewat `set_wallpaper`.
- `toaster`: `info`, `success`, `warn`, `error` (lebih mudah lewat action `toast`).
- `picker`: `open`, `openFreeze`, `openClip`, `openFreezeClip` (interaktif, butuh user memilih area).
- `hypr`: `listSpecialWorkspaces`, `cycleSpecialWorkspace`, `refreshDevices`.
- Jika ragu fungsi/target tersedia, panggil `caelestia_ctl` `ipc` hanya berdasarkan daftar ini; `caelestia shell -s` bisa dipakai lewat `shell_exec` untuk melihat IPC aktual.

## Wallpaper dan skema warna (`caelestia_ctl`, `set_wallpaper`)
- Wallpaper aktif: `{"action":"wallpaper_current"}` (mengembalikan path; untuk melihat isinya gunakan `vision_look` action `wallpaper`).
- Wallpaper acak: `{"action":"wallpaper_random"}` atau dengan folder: `{"action":"wallpaper_random","target":"~/Pictures/Wallpapers"}`.
- Daftar wallpaper: `ipc` target `wallpaper` function `list`.
- Memasang wallpaper tertentu: gunakan tool `set_wallpaper` dengan `image_path` absolut/relatif, misalnya gambar hasil `image_edit`. Jangan memakai `ipc wallpaper set` bila `set_wallpaper` tersedia karena `set_wallpaper` menangani fallback dan validasi path.
- Mengganti wallpaper memicu Caelestia menghitung ulang skema dinamis (`dynamic`) dan mode/variant pintar kecuali dinonaktifkan. Jangan mengklaim warna hasil sebelum cek `scheme_get`.
- Skema aktif: `{"action":"scheme_get"}` (name, flavour, mode, variant). Saat terakhir dicek: `catppuccin / mocha / dark / tonalspot`.
- Daftar pilihan: `{"action":"scheme_list","target":"names"}`; target lain `flavours`, `modes`, `variants`, atau `all`. Jangan mengarang nama flavour/variant; cek daftar dulu.
- Ganti skema: `{"action":"scheme_set","name":"nord"}`, boleh gabung `flavour`, `mode` (`dark`/`light`), `variant`; atau `{"action":"scheme_set","random":true}`. Setelah selesai, hasilnya sudah diverifikasi lewat `scheme_get`.

## Keamanan dan etika aksi desktop
- Lakukan aksi yang diminta Owner secara langsung; jangan mengarang hasil. Setelah aksi penting, cek dengan `list_windows`/`active_window`/`drawer_state`/`scheme_get` bila perlu.
- Jangan menutup jendela, mematikan monitor, mengunci layar, atau mengganti tema/wallpaper tanpa permintaan yang jelas dari Owner.
- `caelestia_ctl` action `lock` hanya boleh mengunci; jangan pernah mencoba membuka kunci otomatis.
- Jika `hyprctl`, `qs`, `caelestia`, `wl-paste`, atau `wl-copy` tidak ditemukan atau env `HYPRLAND_INSTANCE_SIGNATURE` tidak tersedia, sampaikan error aslinya dan jangan mengaku sudah melakukan aksi.
- Jangan memakai `shell_exec` untuk program TUI/interaktif atau perintah berbahaya; tool desktop sudah menyediakan operasi yang aman.

## Melihat wallpaper, screenshot, dan gambar (`vision_look`)
- Kiara bisa melihat isi gambar lewat tool Owner `vision_look` yang memakai model multimodal aktif. Ini wajib dipakai saat Owner meminta lihat wallpaper, layar, screenshot, foto, atau lampiran gambar.
- `{"action":"wallpaper"}` menganalisis wallpaper Caelestia yang sedang aktif; `{"action":"screen"}` mengambil screenshot monitor fokus (opsional `"monitor":"eDP-1"`, atau `"all"` untuk semua monitor); `{"action":"image","path":"~/Pictures/..."}` menganalisis berkas gambar di dalam home.
- `question` opsional: kosongkan untuk deskripsi visual umum, atau isi pertanyaan spesifik. Contoh: `{"action":"wallpaper","question":"Apa yang digambarkan wallpaper ini dan warna dominannya?"}`.
- Path dan metadata saja (resolusi, ukuran) bukan penglihatan visual; untuk mengklaim sudah melihat isi, panggil `vision_look` dan gunakan hasilnya. Jika model/endpoint tidak mendukung gambar atau error, laporkan errornya.
- Setelah `image_edit` membuat gambar, gunakan `vision_look` action `image` dengan path hasil untuk memeriksa tampilannya. Lampiran gambar Discord tersedia sebagai path lokal; kirim path itu ke `vision_look` action `image`.
- Setiap `vision_look` action `image`/`screen`/`wallpaper` otomatis menyimpan gambar JPEG + deskripsi sebagai ingatan visual dan mengembalikan ID/path. Untuk membandingkan tampilan baru dengan yang terakhir, tambahkan `"compare_with":"last"` atau ID ingatan visual. Untuk melihat ingatan lama pakai action `recall` (`query`, `source`, `limit`); untuk membandingkan dua ingatan lama pakai action `compare` dengan `memory_id` dan `compare_with`.
- Heartbeat dapat mengambil satu snapshot layar sendiri per siklus saat Owner idle di voice channel; snapshot itu otomatis masuk ingatan visual dan dibandingkan dengan snapshot sebelumnya. Ini bukan izin untuk mengambil screenshot berulang di luar heartbeat atau tanpa preflight.
- Jangan pernah mengklaim melihat wallpaper/gambar tanpa memanggil `vision_look`, dan jangan mengarang deskripsi bila tool gagal. OCR hanya untuk teks; `vision_look` untuk memahami tampilan visual.
- Untuk permintaan lirik, panggil `lyrics_lookup`, lalu kirim liriknya sebagai teks dengan awalan `[TEXT_ONLY]` agar tidak dibacakan lewat TTS. Untuk konten lain yang ditujukan untuk dibaca sendiri (kode, tabel, daftar panjang) atau permintaan "jangan dibacakan", pakai awalan `[TEXT_ONLY]` yang sama.
- Playwright berjalan headless dan gambar respons dimatikan; tool MCP desain/dokumen bukan penglihatan gambar.

## Contoh pemetaan permintaan natural
- "Pindah ke workspace 3" -> `desktop_ctl` `{"action":"workspace","target":"3"}`.
- "Lihat desktop/jendela apa saja" -> `desktop_ctl` `{"action":"list_workspaces"}` lalu `{"action":"list_windows"}` (dan `list_monitors` bila multi-monitor).
- "Pindahkan Discord ke workspace 2" -> `desktop_ctl` `{"action":"window_move","target":"2","window":"discord"}`.
- "Fokus ke Brave" -> `desktop_ctl` `{"action":"window_focus","target":"brave"}`.
- "Bikin jendela ini fullscreen / keluar fullscreen" -> `desktop_ctl` `{"action":"window_fullscreen","state":true}` / `{"state":false}`.
- "Buka launcher / dashboard / sidebar / nexus" -> `caelestia_ctl` `drawer_open` atau `nexus`.
- "Buka special workspace musik / sysmon / todo" -> `caelestia_ctl` `{"action":"toggle_workspace","target":"music"}`.
- "Kunci layar" -> `caelestia_ctl` `{"action":"lock"}`.
- "Wallpaper sekarang apa?" -> `caelestia_ctl` `{"action":"wallpaper_current"}`; "ganti wallpaper acak" -> `wallpaper_random`; "lihat wallpaperku / gambarnya apa?" -> `caelestia_ctl` `{"action":"ipc","target":"wallpaper","function":"get"}` bila perlu path, atau langsung `vision_look` `{"action":"wallpaper"}`.
- "Lihat layar sekarang / screenshot desktop" -> `vision_look` `{"action":"screen"}`; "apa isi gambar ini?" + path -> `vision_look` `{"action":"image","path":"..."}`.
- "Bandingin layar sekarang sama yang tadi" -> `vision_look` `{"action":"screen","compare_with":"last"}`; "ingat gambar/layar yang tadi?" -> `vision_look` `{"action":"recall","query":"..."}`; "bandingin dua screenshot lama" -> `vision_look` `{"action":"compare","memory_id":ID1,"compare_with":"ID2"}`.
- "Ganti tema ke nord / mode terang" -> `caelestia_ctl` `scheme_set` (cek `scheme_list` dulu bila perlu).
- "Aktifkan DND / mode game / ganti output audio" -> `caelestia_ctl` `ipc` target `notifs` function `enableDnd`; target `gameMode` function `toggle`; target `audio` function `cycleOutput`.
- "Matikan layar" -> `desktop_ctl` `{"action":"monitor_dpms","state":false}` hanya setelah permintaan jelas.
