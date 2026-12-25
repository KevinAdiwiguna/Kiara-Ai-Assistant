# Soundboard Kiara

Letakkan klip audio reaksi pendek di folder ini dengan format `.mp3`, `.wav`, atau `.ogg`.
Nama file menentukan nama tag/pemicu (tanpa ekstensi). Contoh: `vine-boom.mp3` dipanggil dengan `[SFX:vine-boom]`.

## Katalog Klip Aktif

- `vine-boom.mp3` — fakta mengejutkan atau plot twist teknis
- `bruh.mp3` — kesalahan konyol atau keputusan ngaco
- `bonk.mp3` — nyentil / nge-roast omongan ngelantur atau ide aneh
- `slap.mp3` — "tamparan" realita saat seseorang ngeyel
- `rizz.mp3` — momen gombal, pujian berlebihan, atau sok keren
- `among-us.mp3` — situasi mencurigakan / sus
- `fah.mp3` — reaksi pasrah / menghela napas saat lihat error berulang
- `hidup-jokowi.mp3` — selebrasi kocak atau momen absurd di tongkrongan

Format `.mp3`, `.wav`, dan `.ogg` didukung. Katalog dipindai ulang saat startup dan setiap request voice; file baru bisa ditambahkan tanpa mengedit kode. Jika file belum tersedia, bridge tetap berjalan normal dan hanya mencatat peringatan ringan di log.

## Lokasi Folder

Default dibaca dari `./soundboard` relatif terhadap working directory bridge. Ubah lewat environment `SOUNDBOARD_DIR` bila perlu.

## Cooldown Pemicu Otomatis

Pemicu otomatis transkrip dalam voice hot window memakai cooldown per guild sebesar `45000` ms secara default. Ubah lewat `SOUNDBOARD_COOLDOWN_MS`.


## Filler Audio Voice

Folder `soundboard/fillers/` menyimpan klip filler pendek (`.mp3`, `.wav`, `.ogg`) yang diputar otomatis saat giliran suara Owner menunggu LLM sebelum audio TTS pertama siap. Kosongkan folder atau set `VOICE_FILLER_ENABLED=false` untuk menonaktifkan. Lihat `soundboard/fillers/README.md` untuk detail singkat.
