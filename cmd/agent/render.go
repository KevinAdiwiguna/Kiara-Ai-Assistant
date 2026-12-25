package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func (a *App) printConfig(entries []config.Entry) {
	if len(entries) == 0 {
		a.printf("%s\n", a.dim("belum ada konfigurasi"))
		return
	}

	width := 0
	for _, entry := range entries {
		if len(entry.Key) > width {
			width = len(entry.Key)
		}
	}
	if width > 26 {
		width = 26
	}

	var builder strings.Builder
	builder.WriteString(a.dim("KONFIGURASI"))
	builder.WriteString("\n")
	masked := false
	for _, entry := range entries {
		value := entry.Value
		switch {
		case value == "":
			value = a.dim("(belum diatur)")
		case entry.Sensitive:
			value = value + " " + a.dim("(disamarkan)")
			masked = true
		}
		fmt.Fprintf(&builder, "  %-*s  %s\n", width, entry.Key, value)
	}
	if masked {
		builder.WriteString(a.dim("  nilai sensitif tidak pernah ditampilkan penuh"))
		builder.WriteString("\n")
	}
	a.write(builder.String())
}

func (a *App) printPersona(text string) {
	var builder strings.Builder
	builder.WriteString(a.dim("PERSONA"))
	builder.WriteString("\n")
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		fmt.Fprintf(&builder, "  %s\n", line)
	}
	a.write(builder.String())
}

func (a *App) printSessions(sessions []memory.Session) {
	if len(sessions) == 0 {
		a.printf("%s\n", a.dim("belum ada sesi"))
		return
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "  %-12s  %-22s  %6s  %-13s  %s\n", "ID", "NAMA", "PESAN", "DIPERBARUI", "CWD")
	for _, session := range sessions {
		marker := " "
		if session.ID == a.session.ID {
			marker = a.green("*")
		}
		fmt.Fprintf(&builder, "%s %-12s  %-22s  %6d  %-13s  %s\n",
			marker,
			session.ID,
			truncateText(session.Name, 22),
			session.MessageCount,
			humanTime(session.UpdatedAt),
			abbreviateHome(session.Cwd),
		)
	}
	builder.WriteString(a.dim(fmt.Sprintf("  * sesi aktif · berpindah dengan /switch <id>")))
	builder.WriteString("\n")
	a.write(builder.String())
}

func abbreviateHome(path string) string {
	if path == "" {
		return "-"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

func humanTime(value string) string {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	elapsed := time.Since(parsed)
	switch {
	case elapsed < 0:
		return parsed.Local().Format("02 Jan 15:04")
	case elapsed < time.Minute:
		return "baru saja"
	case elapsed < time.Hour:
		return fmt.Sprintf("%d mnt lalu", int(elapsed.Minutes()))
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%d jam lalu", int(elapsed.Hours()))
	default:
		return parsed.Local().Format("02 Jan 15:04")
	}
}

func toolPreview(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return ""
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		if compact, err := json.Marshal(parsed); err == nil {
			raw = string(compact)
		}
	}
	return " " + truncateText(raw, 120)
}
