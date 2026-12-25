# Filler Audio Voice

Klip filler pendek di folder ini diputar saat giliran suara Owner menunggu LLM sebelum audio TTS pertama siap.

Klip bawaan (suara Cartesia Citra, 48 kHz mono, sudah dinormalisasi):

- `hmm.wav` — "Hmm..."
- `hmm-sebentar.wav` — "Hmm, sebentar ya."
- `hmm-cek-dulu.wav` — "Hmm, aku cek dulu ya."
- `hmm-apa-ya.wav` — "Hmm, apa ya..."
- `hmm-oke.wav` — "Hmm, oke."
- `oke.wav` — "Oke."
- `oke-siap.wav` — "Oke, siap."
- `bentar.wav` — "Bentar ya."
- `sebentar.wav` — "Sebentar..."
- `oh-gitu-ya.wav` — "Oh, gitu ya."
- `oh-iya.wav` — "Oh, iya."
- `gitu-ya.wav` — "Gitu ya."
- `wah-oke.wav` — "Wah, oke."
- `aku-pikir-dulu.wav` — "Aku pikir dulu ya."
- `nah-gitu.wav` — "Nah, gitu."

Aturan:

- Format didukung: `.mp3`, `.wav`, `.ogg`.
- Timer dikontrol `VOICE_FILLER_DELAY_MS` (default `2500` ms), `VOICE_FILLER_ENABLED` (default `true`), `VOICE_FILLER_MAX_PLAYS` (default `1`), `VOICE_FILLER_GAP_MS` (default `350` ms), dan `VOICE_FILLER_COOLDOWN_MS` (default `60000` ms antar giliran).
- Klip dipilih acak dan tidak mengulang klip yang sama dua kali berturut-turut bila tersedia lebih dari satu klip.
- Jika folder ini kosong atau tidak ada, fitur filler otomatis nonaktif tanpa mengganggu voice.
- Setelah menambah atau mengganti file, jalankan `./scripts/kiara rebuild` atau salin ke folder terpasang `~/.local/share/kiara-agent/discord-bridge/soundboard/fillers/` lalu restart `kiara-discord`.
