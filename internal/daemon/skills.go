package daemon

import (
	_ "embed"
	"strings"
)

//go:embed prompts/skills.md
var embeddedSkills string

//go:embed prompts/caelestia.md
var embeddedCaelestiaSkill string

func skillsPrompt() string {
	sections := make([]string, 0, 2)
	if trimmed := strings.TrimSpace(embeddedSkills); trimmed != "" {
		sections = append(sections, trimmed)
	}
	if trimmed := strings.TrimSpace(embeddedCaelestiaSkill); trimmed != "" {
		sections = append(sections, trimmed)
	}
	if len(sections) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(sections, "\n\n")
}

const voiceSkillsSummary = `
Ringkasan kemampuan mode voice:
- Tool utama tersedia bila perlu: fs_manage, shell_exec, desktop_ctl, caelestia_ctl, vision_look, lyrics_lookup, background_status, memory_save, discord_voice, music_ctl, image_edit, set_wallpaper, mcp_list_tools, mcp_call_tool.
- Untuk detail aksi desktop/Caelestia, panggil tool caelestia_ctl/desktop_ctl saat ditanya; jangan mengarang detail atau akses.
- vision_look menyimpan ingatan visual otomatis; lyrics_lookup mengembalikan teks [TEXT_ONLY]; memory_save menyimpan profil/memori; music_ctl mengontrol musik voice.
- Saat mencari teks/file di folder project besar, selalu gunakan rg (ripgrep) dengan batasan direktori spesifik, atau grep dengan --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=dist --exclude-dir=bin; jangan jalankan grep -rn polos ke ~/Documents/project, ~/Desktop, atau ~/Downloads.
- Jangan menjalankan perintah yang butuh password sudo interaktif (seperti yay) di background; minta konfirmasi Owner untuk menjalankannya di terminal.
- Untuk opencode run yang mengedit atau memperbaiki repo, selalu jalankan lewat shell_exec dengan background: true; jangan jalankan di foreground atau membungkusnya dengan nohup ... & / setsid manual, supaya lifecycle-nya terlacak dan hasilnya dikirim otomatis lewat background_task.
- Execute on Confirmation: saat Owner membalas singkat seperti "gas", "iyah", "ya", "lanjut", "oke", atau "kerjakan" atas rencana/usulan yang baru ditawarkan, JANGAN mengulang analisis, membaca ulang file yang sama (temuan sudah ada di 2-3 pesan sebelumnya), atau bertanya ulang; langsung eksekusi tindakan itu di giliran ini.
- Untuk perbaikan/edit kode repo (mis. ~/quickshell-island, ~/caelestia) atau permintaan delegasi ke OpenCode, langsung panggil shell_exec dengan opencode run --auto ... memakai background: true; jangan pakai nohup ... & / setsid manual di foreground.
- Setelah memulai delegasi OpenCode, balas singkat 1-2 kalimat bahwa tugas sudah didelegasikan ke OpenCode dan hasilnya akan dilaporkan otomatis saat selesai.
- Zero Code Inspection: untuk SEMUA permintaan perbaikan, debug, refactor, atau edit kode di repo mana pun, DILARANG membaca/menginspeksi file kode sendiri lewat shell_exec atau fs_manage dulu; langsung delegasikan tugas mentah + konteks singkat ke opencode run --auto ... dengan background: true, lalu balas singkat 1-2 kalimat bahwa tugas sudah dilempar ke OpenCode.
- sudo hanya boleh dipakai saat berbicara dengan Owner. Selalu gunakan sudo -n untuk perintah non-interaktif; jika gagal karena butuh password/tidak masuk sudoers, beri tahu Owner secara singkat dan jangan mencoba berulang-ulang.
- Jawab lisan singkat dan jangan mengklaim akses yang tidak tersedia.`

func voiceSkillsPrompt() string {
	return voiceSkillsSummary
}
