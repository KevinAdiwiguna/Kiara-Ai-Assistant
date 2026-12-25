package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const wallpaperCommandTimeout = 15 * time.Second

type wallpaperArguments struct {
	ImagePath string `json:"image_path"`
}

func (r *Registry) setWallpaper(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool set_wallpaper hanya tersedia untuk Owner")
	}
	var arguments wallpaperArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	rawPath := strings.TrimSpace(arguments.ImagePath)
	if rawPath == "" {
		return "", errors.New("image_path wajib diisi untuk set_wallpaper")
	}
	imagePath, err := resolveUserPath(options.Cwd, rawPath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(imagePath)
	if err != nil {
		return "", fmt.Errorf("gambar wallpaper tidak ditemukan: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", errors.New("image_path harus berupa berkas gambar reguler")
	}
	fileName := filepath.Base(imagePath)

	var attempts []string
	if caelestiaPath, err := exec.LookPath("caelestia"); err == nil {
		output, runErr := runWallpaperCommand(ctx, caelestiaPath, "wallpaper", "-f", imagePath)
		if runErr == nil {
			return fmt.Sprintf("Wallpaper terpasang via Caelestia: %s (%s)", fileName, imagePath), nil
		}
		attempts = append(attempts, "caelestia: "+wallpaperFailure(runErr, output))
	} else {
		attempts = append(attempts, "caelestia tidak ditemukan di PATH")
	}

	if swwwPath, err := exec.LookPath("swww"); err == nil {
		output, runErr := runWallpaperCommand(
			ctx,
			swwwPath,
			"img",
			imagePath,
			"--transition-type",
			"wipe",
			"--transition-fps",
			"60",
		)
		if runErr == nil {
			return fmt.Sprintf("Wallpaper terpasang via swww: %s (%s)", fileName, imagePath), nil
		}
		attempts = append(attempts, "swww: "+wallpaperFailure(runErr, output))
	} else {
		attempts = append(attempts, "swww tidak ditemukan di PATH")
	}

	if hyprctlPath, err := exec.LookPath("hyprctl"); err == nil {
		output, runErr := runWallpaperCommand(ctx, hyprctlPath, "hyprpaper", "wallpaper", ","+imagePath)
		if runErr == nil {
			return fmt.Sprintf("Wallpaper terpasang via hyprpaper: %s (%s)", fileName, imagePath), nil
		}
		attempts = append(attempts, "hyprpaper: "+wallpaperFailure(runErr, output))
	} else {
		attempts = append(attempts, "hyprctl tidak ditemukan di PATH")
	}

	return "", fmt.Errorf("gagal memasang wallpaper %s (%s)", fileName, strings.Join(attempts, "; "))
}

func runWallpaperCommand(ctx context.Context, binary string, arguments ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, wallpaperCommandTimeout)
	defer cancel()
	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, binary, arguments...)
	command.Stdout = stdout
	command.Stderr = stderr
	err := command.Run()
	return joinOutput(stdout.String(), stderr.String()), err
}

func wallpaperFailure(err error, output string) string {
	if strings.TrimSpace(output) != "" {
		return strings.TrimSpace(output)
	}
	return err.Error()
}

var setWallpaperDefinition = llmToolDefinition(
	"set_wallpaper",
	"Pasang gambar wallpaper di desktop CachyOS/Hyprland (khusus Owner). Menjalankan caelestia wallpaper -f <path> bila tersedia, "+
		"dengan fallback swww img <path> --transition-type wipe --transition-fps 60 lalu hyprctl hyprpaper.",
	`{
		"type": "object",
		"properties": {
			"image_path": {"type": "string", "description": "Path gambar wallpaper yang akan dipasang, misalnya ~/Pictures/Wallpapers/kiara.png."}
		},
		"required": ["image_path"]
	}`,
)
