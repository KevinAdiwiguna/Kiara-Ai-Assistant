package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func (a *App) handleSlash(ctx context.Context, line string) (bool, error) {
	name, rest := splitCommand(line)
	switch name {
	case "/exit", "/quit":
		return true, nil

	case "/help", "/?":
		a.printHelp()
		return false, nil

	case "/config":
		return false, a.handleConfig(ctx, rest)

	case "/discord":
		return false, a.handleDiscord(ctx, rest)

	case "/persona":
		return false, a.handlePersona(ctx, rest)

	case "/voice":
		return false, a.handleVoice(ctx, rest)

	case "/sessions":
		message, err := a.call(ctx, ipc.TypeSessionsList, nil)
		if err != nil {
			return false, err
		}
		var payload ipc.SessionsPayload
		if err := message.Decode(&payload); err != nil {
			return false, err
		}
		a.printSessions(payload.Sessions)
		return false, nil

	case "/new":
		message, err := a.call(ctx, ipc.TypeSessionNew, ipc.SessionNewRequest{
			Name:   strings.TrimSpace(rest),
			Cwd:    a.session.Cwd,
			Source: "cli",
		})
		if err != nil {
			return false, err
		}
		var payload ipc.SessionPayload
		if err := message.Decode(&payload); err != nil {
			return false, err
		}
		a.session = payload.Session
		a.printf("%s sesi baru %s %s\n", a.green("✓"), a.bold(payload.Session.ID), a.dim("("+payload.Session.Name+")"))
		return false, nil

	case "/switch":
		reference := strings.TrimSpace(rest)
		if reference == "" {
			return false, errors.New("pakai: /switch <id>")
		}
		session, err := a.switchSession(ctx, reference)
		if err != nil {
			return false, err
		}
		a.session = session
		a.printf("%s pindah ke %s %s\n", a.green("✓"), a.bold(session.ID), a.dim("("+session.Name+")"))
		return false, nil

	case "/clear":
		if a.session.ID == "" {
			return false, errors.New("belum ada sesi aktif")
		}
		message, err := a.call(ctx, ipc.TypeSessionClear, ipc.SessionRef{SessionID: a.session.ID})
		if err != nil {
			return false, err
		}
		var payload ipc.SessionClearResult
		if err := message.Decode(&payload); err != nil {
			return false, err
		}
		a.printf("%s riwayat sesi %s dibersihkan (%d pesan)\n", a.green("✓"), a.bold(a.session.ID), payload.Removed)
		return false, nil

	case "/delete", "/rm":
		reference := strings.TrimSpace(rest)
		if reference == "" {
			return false, errors.New("pakai: /delete <id>")
		}
		return false, a.deleteSession(ctx, reference)

	default:
		return false, fmt.Errorf("perintah tidak dikenal: %s (ketik /help)", name)
	}
}

func (a *App) deleteSession(ctx context.Context, reference string) error {
	message, err := a.call(ctx, ipc.TypeSessionDelete, ipc.SessionRef{SessionID: reference})
	if err != nil {
		return err
	}
	var payload ipc.SessionDeleteResult
	if err := message.Decode(&payload); err != nil {
		return err
	}
	a.printf("%s sesi %s dihapus (%d pesan)\n", a.green("✓"), a.bold(payload.SessionID), payload.Removed)

	if payload.SessionID != a.session.ID {
		return nil
	}

	cwd := strings.TrimSpace(a.session.Cwd)
	if cwd == "" {
		current, err := os.Getwd()
		if err != nil {
			a.session = memory.Session{}
			return fmt.Errorf("resolve working directory: %w", err)
		}
		cwd = current
	}
	session, err := a.openSession(ctx, cwd)
	if err != nil {
		a.session = memory.Session{}
		return err
	}
	a.session = session
	a.printf("%s sesi aktif dialihkan ke %s %s\n", a.green("✓"), a.bold(session.ID), a.dim("("+session.Name+")"))
	return nil
}

func (a *App) handleConfig(ctx context.Context, rest string) error {
	action, remainder := splitCommand(rest)
	switch action {
	case "", "get", "show":
		var keys []string
		if key := strings.TrimSpace(remainder); key != "" {
			keys = []string{key}
		}
		message, err := a.call(ctx, ipc.TypeConfigGet, ipc.ConfigGetRequest{Keys: keys})
		if err != nil {
			return err
		}
		var payload ipc.ConfigList
		if err := message.Decode(&payload); err != nil {
			return err
		}
		a.printConfig(payload.Entries)
		return nil

	case "set":
		key, value := splitCommand(remainder)
		if key == "" || value == "" {
			return errors.New("pakai: /config set <key> <value>")
		}
		message, err := a.call(ctx, ipc.TypeConfigSet, ipc.ConfigSetRequest{Key: key, Value: value})
		if err != nil {
			return err
		}
		var payload ipc.ConfigEntry
		if err := message.Decode(&payload); err != nil {
			return err
		}
		entry := payload.Entry
		shown := entry.Value
		if shown == "" {
			shown = a.dim("(kosong)")
		}
		a.printf("%s %s = %s\n", a.green("✓"), a.bold(entry.Key), shown)
		if entry.Sensitive {
			a.printf("%s\n", a.dim("  nilai sensitif disamarkan saat ditampilkan"))
		}
		return nil

	case "keys":
		a.printConfigKeys()
		return nil

	default:
		return fmt.Errorf("subcommand config tidak dikenal: %s", action)
	}
}

func (a *App) discordAllowedUsers(ctx context.Context) ([]string, error) {
	message, err := a.call(ctx, ipc.TypeConfigGet, ipc.ConfigGetRequest{Keys: []string{config.KeyDiscordAllowedUsers}})
	if err != nil {
		return nil, err
	}
	var payload ipc.ConfigList
	if err := message.Decode(&payload); err != nil {
		return nil, err
	}
	value := ""
	for _, entry := range payload.Entries {
		if entry.Key == config.KeyDiscordAllowedUsers {
			value = entry.Value
			break
		}
	}
	return config.ParseDiscordAllowedUsers(value), nil
}

func (a *App) saveDiscordAllowedUsers(ctx context.Context, ids []string) error {
	message, err := a.call(ctx, ipc.TypeConfigSet, ipc.ConfigSetRequest{
		Key:   config.KeyDiscordAllowedUsers,
		Value: config.JoinDiscordAllowedUsers(ids),
	})
	if err != nil {
		return err
	}
	var payload ipc.ConfigEntry
	if err := message.Decode(&payload); err != nil {
		return err
	}
	return nil
}

func (a *App) handleDiscord(ctx context.Context, rest string) error {
	action, remainder := splitCommand(rest)
	switch action {
	case "", "list", "ls":
		ids, err := a.discordAllowedUsers(ctx)
		if err != nil {
			return err
		}
		a.printf("%s\n", a.dim("DISCORD ALLOWED USERS"))
		if len(ids) == 0 {
			a.printf("  %s\n", a.dim("(belum ada)"))
			return nil
		}
		for index, id := range ids {
			suffix := ""
			if index == 0 {
				suffix = a.dim("  (owner)")
			}
			a.printf("  %s%s\n", id, suffix)
		}
		return nil

	case "allow":
		userID := strings.TrimSpace(remainder)
		if !config.ValidDiscordUserID(userID) {
			return fmt.Errorf("user ID Discord harus berupa 17-20 digit angka: %q", userID)
		}
		ids, err := a.discordAllowedUsers(ctx)
		if err != nil {
			return err
		}
		for _, existing := range ids {
			if existing == userID {
				a.printf("%s user ID %s sudah terdaftar\n", a.green("✓"), a.bold(userID))
				return nil
			}
		}
		ids = append(ids, userID)
		if err := a.saveDiscordAllowedUsers(ctx, ids); err != nil {
			return err
		}
		a.printf("%s user ID %s ditambahkan ke daftar izin\n", a.green("✓"), a.bold(userID))
		return nil

	case "disallow", "remove":
		userID := strings.TrimSpace(remainder)
		if userID == "" {
			return errors.New("pakai: /discord disallow <user_id>")
		}
		ids, err := a.discordAllowedUsers(ctx)
		if err != nil {
			return err
		}
		filtered := make([]string, 0, len(ids))
		found := false
		for _, existing := range ids {
			if existing == userID {
				found = true
				continue
			}
			filtered = append(filtered, existing)
		}
		if !found {
			return fmt.Errorf("user ID %s tidak ditemukan dalam daftar izin", userID)
		}
		if err := a.saveDiscordAllowedUsers(ctx, filtered); err != nil {
			return err
		}
		a.printf("%s user ID %s dihapus dari daftar izin\n", a.green("✓"), a.bold(userID))
		return nil

	default:
		return fmt.Errorf("subcommand discord tidak dikenal: %s (pakai allow, disallow, atau list)", action)
	}
}

func (a *App) handlePersona(ctx context.Context, rest string) error {
	action, remainder := splitCommand(rest)
	switch action {
	case "", "show":
		message, err := a.call(ctx, ipc.TypePersonaGet, nil)
		if err != nil {
			return err
		}
		var payload ipc.Persona
		if err := message.Decode(&payload); err != nil {
			return err
		}
		a.printPersona(payload.Text)
		return nil

	case "set":
		text := strings.TrimSpace(remainder)
		if text == "" {
			return errors.New("pakai: /persona set <teks>")
		}
		message, err := a.call(ctx, ipc.TypePersonaSet, ipc.PersonaSetRequest{Text: text})
		if err != nil {
			return err
		}
		var payload ipc.Persona
		if err := message.Decode(&payload); err != nil {
			return err
		}
		a.printf("%s persona diperbarui\n", a.green("✓"))
		return nil

	default:
		return fmt.Errorf("subcommand persona tidak dikenal: %s", action)
	}
}

func (a *App) printConfigKeys() {
	entries := make([]config.Entry, 0, len(config.Keys()))
	for _, key := range config.Keys() {
		entries = append(entries, config.Entry{Key: key, Sensitive: config.IsSensitive(key)})
	}
	a.printf("%s\n", a.dim("KEY KONFIGURASI"))
	for _, entry := range entries {
		suffix := ""
		if entry.Sensitive {
			suffix = a.dim("  sensitif")
		}
		a.printf("  %s%s\n", entry.Key, suffix)
	}
}

func splitCommand(value string) (string, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", ""
	}
	index := strings.IndexFunc(trimmed, func(char rune) bool {
		return char == ' ' || char == '\t' || char == '\n'
	})
	if index < 0 {
		return trimmed, ""
	}
	return trimmed[:index], strings.TrimSpace(trimmed[index:])
}

func (a *App) printHelp() {
	var builder strings.Builder
	builder.WriteString(a.dim("PERINTAH"))
	builder.WriteString("\n")
	commands := []struct {
		usage       string
		description string
	}{
		{"/config get [key]", "tampilkan konfigurasi, nilai sensitif disamarkan"},
		{"/config set <key> <value>", "ubah konfigurasi secara langsung"},
		{"/config keys", "daftar key konfigurasi yang didukung"},
		{"/discord allow <user_id>", "tambahkan Discord user ID ke daftar izin"},
		{"/discord disallow <user_id>", "hapus Discord user ID dari daftar izin"},
		{"/discord list", "tampilkan seluruh Discord user ID yang diizinkan"},
		{"/persona show", "tampilkan persona aktif"},
		{"/persona set <teks>", "ubah persona sistem"},
		{`/voice test "teks"`, "sintesis suara lalu putar ke speaker lokal"},
		{"/voice transcribe <berkas>", "transkripsi WAV 16 kHz mono"},
		{"/sessions", "daftar sesi beserta cwd"},
		{"/new [nama]", "buat sesi baru pada cwd ini"},
		{"/switch <id>", "pindah ke sesi lain"},
		{"/clear", "hapus riwayat pesan sesi aktif"},
		{"/delete <id>", "hapus sesi dan seluruh riwayatnya, alias /rm"},
		{"/help", "tampilkan bantuan"},
		{"/exit", "keluar dari CLI"},
	}
	for _, item := range commands {
		fmt.Fprintf(&builder, "  %-28s %s\n", item.usage, a.dim(item.description))
	}
	builder.WriteString("\n")
	builder.WriteString(a.dim("Sesi menyimpan 15 pesan terakhir sebagai konteks; memori jangka panjang selalu disertakan."))
	builder.WriteString("\n")
	a.write(builder.String())
}

func (a *App) sessionLabel(session memory.Session) string {
	label := session.Name
	if label == "" {
		label = session.ID
	}
	return label
}
