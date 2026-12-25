package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var blockedSystemPaths = []string{"/boot", "/etc/shadow", "/sys", "/proc"}

var blockedSensitiveComponents = []string{".ssh", ".gnupg", ".env"}

func expandHome(path string) (string, error) {
	if path == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
		}
		return home, nil
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
		}
		return filepath.Join(home, path[2:]), nil
	}
	if strings.HasPrefix(path, "~") {
		return "", errors.New("ekspansi ~ hanya mendukung ~ dan ~/")
	}
	return path, nil
}

func resolveUserPath(cwd, raw string) (string, error) {
	expanded, err := expandHome(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if expanded == "" {
		expanded = "."
	}
	if !filepath.IsAbs(expanded) {
		base := cwd
		if base == "" {
			base, err = os.Getwd()
			if err != nil {
				return "", fmt.Errorf("tidak bisa menentukan working directory: %w", err)
			}
		}
		expanded = filepath.Join(base, expanded)
	}

	absolute, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menyelesaikan path: %w", err)
	}
	resolved, err := resolveSymlinks(absolute)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func resolveManagedPath(cwd, raw string) (string, error) {
	path, err := resolveUserPath(cwd, raw)
	if err != nil {
		return "", err
	}
	if err := ensureAllowedSystemPath(path); err != nil {
		return "", err
	}
	if err := ensureWithinHome(path); err != nil {
		return "", err
	}
	if err := ensureNotSensitivePath(path); err != nil {
		return "", err
	}
	return path, nil
}

func allowedHomeRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
	}
	absolute, err := filepath.Abs(home)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menyelesaikan home directory: %w", err)
	}
	resolved, err := resolveSymlinks(absolute)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func ensureWithinHome(path string) error {
	root, err := allowedHomeRoot()
	if err != nil {
		return err
	}
	clean := filepath.Clean(path)
	if clean == root || strings.HasPrefix(clean, root+string(filepath.Separator)) {
		return nil
	}
	return fmt.Errorf("akses ke %s di luar folder home %s diblokir oleh kebijakan keamanan", clean, root)
}

func ensureNotSensitivePath(path string) error {
	clean := filepath.Clean(path)
	parts := strings.Split(clean, string(filepath.Separator))
	for _, part := range parts {
		lower := strings.ToLower(part)
		for _, blocked := range blockedSensitiveComponents {
			if lower == blocked || (blocked == ".env" && strings.HasPrefix(lower, ".env.")) {
				return fmt.Errorf("akses ke path sensitif %q diblokir oleh kebijakan keamanan", part)
			}
		}
	}
	return nil
}

func ensureAllowedSystemPath(path string) error {
	clean := filepath.Clean(path)
	for _, blocked := range blockedSystemPaths {
		if clean == blocked || strings.HasPrefix(clean, blocked+string(filepath.Separator)) {
			return fmt.Errorf("akses ke %s diblokir oleh kebijakan keamanan", blocked)
		}
	}
	return nil
}

func resolveSymlinks(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("tidak bisa menyelesaikan symlink %s: %w", path, err)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	resolvedParent, err := resolveSymlinks(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
}
