package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

func llmToolDefinition(name, description, parameters string) llm.Tool {
	return llm.Tool{
		Type: "function",
		Function: llm.ToolFunction{
			Name:        name,
			Description: description,
			Parameters:  json.RawMessage(parameters),
		},
	}
}

type imageEditArguments struct {
	InputImage  string `json:"input_image"`
	Prompt      string `json:"prompt"`
	AspectRatio string `json:"aspect_ratio"`
	OutputPath  string `json:"output_path"`
}

type geminiImageResult struct {
	OK         bool   `json:"ok"`
	OutputPath string `json:"output_path"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Mime       string `json:"mime"`
}

func (r *Registry) imageEdit(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool image_edit hanya tersedia untuk Owner")
	}
	var arguments imageEditArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	prompt := strings.TrimSpace(arguments.Prompt)
	if prompt == "" {
		return "", errors.New("prompt wajib diisi untuk image_edit")
	}
	aspectRatio := strings.TrimSpace(arguments.AspectRatio)
	if aspectRatio == "" {
		aspectRatio = "16:9"
	}
	if !strings.Contains(aspectRatio, ":") {
		return "", errors.New("aspect_ratio harus berformat seperti 16:9, 1:1, atau 21:9")
	}

	var inputImage string
	if rawInput := strings.TrimSpace(arguments.InputImage); rawInput != "" {
		resolved, err := resolveUserPath(options.Cwd, rawInput)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("gambar input tidak ditemukan: %w", err)
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return "", errors.New("input_image harus berupa berkas gambar reguler")
		}
		inputImage = resolved
	}

	outputPath := strings.TrimSpace(arguments.OutputPath)
	if outputPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("tidak bisa menentukan home directory: %w", err)
		}
		outputPath = filepath.Join(
			home,
			"Pictures",
			"Wallpapers",
			fmt.Sprintf("kiara-%s.png", time.Now().Format("20060102-150405")),
		)
	} else {
		resolved, err := resolveUserPath(options.Cwd, outputPath)
		if err != nil {
			return "", err
		}
		if err := ensureAllowedSystemPath(resolved); err != nil {
			return "", err
		}
		outputPath = resolved
		if filepath.Ext(outputPath) == "" {
			outputPath += ".png"
		}
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return "", fmt.Errorf("tidak bisa membuat direktori output: %w", err)
	}

	helper, err := geminiImageHelperPath(options.Cwd)
	if err != nil {
		return "", err
	}
	python := strings.TrimSpace(os.Getenv("KIARA_PYTHON"))
	if python == "" {
		python, err = exec.LookPath("python3")
		if err != nil {
			return "", errors.New("python3 tidak ditemukan untuk menjalankan otomasi Gemini")
		}
	}
	commandArgs := []string{
		helper,
		"--prompt", prompt,
		"--aspect-ratio", aspectRatio,
		"--output", outputPath,
	}
	if inputImage != "" {
		commandArgs = append(commandArgs, "--input-image", inputImage)
	}
	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(ctx, python, commandArgs...)
	command.Stdout = stdout
	command.Stderr = stderr
	err = command.Run()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", errors.New("image_edit melewati batas waktu")
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("image_edit gagal: %s", detail)
	}
	var result geminiImageResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &result); err != nil {
		return "", fmt.Errorf("decode hasil image_edit: %w", err)
	}
	if !result.OK {
		return "", errors.New("image_edit tidak menghasilkan gambar")
	}
	if result.OutputPath == "" {
		result.OutputPath = outputPath
	}
	info, err := os.Stat(result.OutputPath)
	if err != nil || info.Size() == 0 {
		return "", fmt.Errorf("gambar hasil image_edit tidak ditemukan atau kosong: %s", result.OutputPath)
	}
	if result.Width > 0 && result.Height > 0 {
		return fmt.Sprintf("Gambar berhasil dibuat: %s (%dx%d, %s)", result.OutputPath, result.Width, result.Height, result.Mime), nil
	}
	return fmt.Sprintf("Gambar berhasil dibuat: %s (%s)", result.OutputPath, formatSize(info.Size())), nil
}

func geminiImageHelperPath(cwd string) (string, error) {
	if configured := strings.TrimSpace(os.Getenv("KIARA_GEMINI_IMAGE_HELPER")); configured != "" {
		resolved, err := resolveUserPath(cwd, configured)
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(resolved); err == nil && !info.IsDir() {
			return resolved, nil
		}
		return "", fmt.Errorf("helper Gemini tidak ditemukan: %s", resolved)
	}
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "share", "kiara-agent", "scripts", "gemini_image.py"))
	}
	if current, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(current, "scripts", "gemini_image.py"))
	}
	if cwd != "" {
		candidates = append(candidates, filepath.Join(cwd, "scripts", "gemini_image.py"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", errors.New("helper scripts/gemini_image.py tidak ditemukan; jalankan kiara rebuild atau set KIARA_GEMINI_IMAGE_HELPER")
}

var imageEditDefinition = llmToolDefinition(
	"image_edit",
	"Generate atau edit gambar/wallpaper HD memakai browser lokal Brave dengan sesi Google/Gemini yang sudah login (tanpa API key). "+
		"Khusus Owner. Isi prompt dengan deskripsi visual yang jelas; aspect_ratio default 16:9. "+
		"Jika input_image diisi, gambar referensi lokal diunggah ke Gemini dan dipertahankan karakter/elemen utamanya. "+
		"Hasil disimpan ke output_path atau default ~/Pictures/Wallpapers/kiara-<timestamp>.png dan mengembalikan path absolut.",
	`{
		"type": "object",
		"properties": {
			"input_image": {"type": "string", "description": "Opsional path gambar referensi lokal, misalnya ~/Downloads/kiara.jpeg."},
			"prompt": {"type": "string", "description": "Deskripsi detail gaya visual dan komposisi gambar yang diinginkan."},
			"aspect_ratio": {"type": "string", "description": "Rasio aspek output, default 16:9 (contoh 16:9, 1:1, 21:9)."},
			"output_path": {"type": "string", "description": "Opsional path simpan hasil gambar; default ~/Pictures/Wallpapers/kiara-<timestamp>.png."}
		},
		"required": ["prompt"]
	}`,
)
