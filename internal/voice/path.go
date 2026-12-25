package voice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func expandHome(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, path[2:]), nil
	}
	if strings.HasPrefix(path, "~") {
		return "", errors.New("ekspansi ~ hanya mendukung ~ dan ~/")
	}
	return path, nil
}

func resolveInputPath(raw string) (string, error) {
	path, err := expandHome(trimAudioPath(raw))
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("path audio wajib diisi")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menyelesaikan path audio: %w", err)
	}
	return filepath.Clean(absolute), nil
}

func resolveModelPath(raw, key string) (string, error) {
	path, err := expandHome(raw)
	if err != nil {
		return "", err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("%s belum diatur", key)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menyelesaikan %s: %w", key, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("model %s tidak ditemukan di %s", key, absolute)
		}
		return "", fmt.Errorf("tidak bisa membaca %s: %w", key, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s mengarah ke direktori, bukan model: %s", key, absolute)
	}
	return absolute, nil
}

func looksLikeFile(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	expanded, err := expandHome(path)
	if err != nil {
		return false
	}
	info, err := os.Stat(expanded)
	return err == nil && info.Mode().IsRegular()
}
