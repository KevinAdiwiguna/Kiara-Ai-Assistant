package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

const (
	categoryOwnerFact      = "owner_fact"
	categoryContactProfile = "contact_profile"
)

type memoryArguments struct {
	Action       string `json:"action"`
	Fact         string `json:"fact"`
	Category     string `json:"category"`
	TargetUserID string `json:"target_user_id"`
	TargetName   string `json:"target_name"`
	Note         string `json:"note"`
	Query        string `json:"query"`
	Limit        int    `json:"limit"`
}

func (r *Registry) memorySave(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	var arguments memoryArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	if action == "" {
		action = "save"
	}
	category := strings.ToLower(strings.TrimSpace(arguments.Category))
	if !options.IsOwner {
		if action != "save" {
			return "", errors.New("Guest hanya boleh memakai memory_save untuk menyimpan contact_profile")
		}
		if category != categoryContactProfile {
			return "", errors.New("Guest hanya boleh menyimpan category contact_profile")
		}
		callerID := strings.TrimSpace(options.UserID)
		targetID := strings.TrimSpace(arguments.TargetUserID)
		if callerID == "" || targetID != callerID {
			return "", errors.New("Guest hanya boleh mencatat profil dirinya sendiri sesuai user_id pengirim")
		}
	}

	switch action {
	case "save":
		if category == categoryOwnerFact || category == categoryContactProfile {
			return r.saveProfileMemory(arguments, category, options)
		}
		if strings.TrimSpace(arguments.Note) != "" {
			return "", errors.New("category harus owner_fact atau contact_profile")
		}
		fact := strings.TrimSpace(arguments.Fact)
		if fact == "" {
			return "", errors.New("fact atau note wajib diisi untuk action save")
		}
		if r.memories == nil {
			return "", errors.New("penyimpanan memori tidak tersedia")
		}
		item, err := r.memories.AddMemory(ctx, fact, arguments.Category)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("memori #%d tersimpan [%s]: %s", item.ID, item.Category, item.Fact), nil
	case "search":
		if r.memories == nil {
			return "", errors.New("penyimpanan memori tidak tersedia")
		}
		items, err := r.memories.SearchMemories(ctx, arguments.Query, memoryResultLimit(arguments.Limit))
		if err != nil {
			return "", err
		}
		return formatMemories(items), nil
	case "list":
		if r.memories == nil {
			return "", errors.New("penyimpanan memori tidak tersedia")
		}
		items, err := r.memories.Memories(ctx, memoryResultLimit(arguments.Limit))
		if err != nil {
			return "", err
		}
		return formatMemories(items), nil
	default:
		return "", fmt.Errorf("action memory_save tidak dikenal: %q (pakai save, search, atau list)", arguments.Action)
	}
}

func (r *Registry) saveProfileMemory(arguments memoryArguments, category string, options ExecuteOptions) (string, error) {
	if r.profile == nil {
		return "", errors.New("penyimpanan MEMORY.md tidak tersedia")
	}
	note := strings.TrimSpace(arguments.Note)
	if note == "" {
		note = strings.TrimSpace(arguments.Fact)
	}
	if note == "" {
		return "", errors.New("note wajib diisi")
	}
	if category == categoryOwnerFact {
		if !options.IsOwner {
			return "", errors.New("hanya Owner yang boleh menyimpan owner_fact")
		}
		if err := r.profile.UpsertOwnerFact(note); err != nil {
			return "", err
		}
		return fmt.Sprintf("profil owner diperbarui di MEMORY.md: %s", note), nil
	}
	targetID := strings.TrimSpace(arguments.TargetUserID)
	if targetID == "" {
		return "", errors.New("target_user_id wajib diisi untuk contact_profile")
	}
	if !options.IsOwner && targetID != strings.TrimSpace(options.UserID) {
		return "", errors.New("Guest hanya boleh mencatat profil dirinya sendiri")
	}
	targetName := strings.TrimSpace(arguments.TargetName)
	if targetName == "" && targetID == strings.TrimSpace(options.UserID) {
		targetName = strings.TrimSpace(options.UserName)
	}
	if targetName == "" {
		return "", errors.New("target_name wajib diisi untuk contact_profile")
	}
	contact, err := r.profile.UpsertContact(targetID, targetName, note)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("profil kontak diperbarui di MEMORY.md: [UserID: %s] %s", contact.UserID, contact.Name), nil
}

func memoryResultLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func formatMemories(items []memory.Memory) string {
	if len(items) == 0 {
		return "(belum ada memori tersimpan)"
	}
	var builder strings.Builder
	for index, item := range items {
		if index > 0 {
			builder.WriteString("\n")
		}
		fmt.Fprintf(&builder, "#%d [%s] %s", item.ID, item.Category, item.Fact)
	}
	return truncateOutput(builder.String())
}
