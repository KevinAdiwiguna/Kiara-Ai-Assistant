package tools

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

const (
	visionMaxImageBytes     = 25 << 20
	visionMaxPreparedBytes  = 12 << 20
	visionMaxDimension      = "1024x1024>"
	visionPrepareTimeout    = 30 * time.Second
	visionScreenshotTimeout = 15 * time.Second
)

type VisionRequest struct {
	ImageDataURL          string
	ReferenceImageDataURL string
	ReferenceSource       string
	Question              string
	Source                string
}

type VisionAnalyzeFunc func(ctx context.Context, request VisionRequest) (string, error)

type visionLookArguments struct {
	Action      string `json:"action"`
	Path        string `json:"path"`
	Question    string `json:"question"`
	Monitor     string `json:"monitor"`
	CompareWith string `json:"compare_with"`
	MemoryID    int64  `json:"memory_id"`
	Query       string `json:"query"`
	Source      string `json:"source"`
	Limit       int    `json:"limit"`
}

var visionLookDefinition = llmToolDefinition(
	"vision_look",
	"Lihat dan analisis isi gambar, screenshot desktop, atau wallpaper aktif memakai model multimodal (Owner-only). "+
		"Wajib dipakai saat Owner meminta melihat tampilan visual, wallpaper, layar, screenshot, foto, atau attachment gambar; "+
		"tanpa tool ini Kiara tidak punya penglihatan visual. Actions: image (path gambar di dalam home), "+
		"screen (ambil screenshot monitor fokus; monitor opsional, isi 'all' untuk semua monitor), "+
		"wallpaper (analisis wallpaper Caelestia yang sedang aktif), recall (lihat ingatan visual tersimpan, filter opsional source/query), "+
		"compare (bandingkan dua ingatan visual lama dengan memory_id dan compare_with). "+
		"Semua hasil image/screen/wallpaper otomatis disimpan sebagai ingatan visual berisi gambar JPEG + deskripsi; "+
		"untuk membandingkan tampilan baru dengan yang terakhir, isi compare_with dengan 'last' atau ID ingatan visual. "+
		"question opsional untuk pertanyaan spesifik; kosongkan untuk deskripsi umum. "+
		"Gambar otomatis di-resize dan dikonversi ke JPEG sebelum dikirim ke model.",
	`{
		"type": "object",
		"properties": {
			"action": {"type": "string", "enum": ["image", "screen", "wallpaper", "recall", "compare"], "description": "Operasi vision: lihat gambar/screen/wallpaper, recall ingatan visual, atau compare dua ingatan visual."},
			"path": {"type": "string", "description": "Path berkas gambar untuk action image, misalnya ~/Pictures/Wallpapers/kiara-final.jpg atau path lampiran Discord."},
			"question": {"type": "string", "description": "Opsional: pertanyaan spesifik tentang gambar atau fokus perbandingan."},
			"monitor": {"type": "string", "description": "Opsional untuk action screen: nama monitor seperti eDP-1, atau 'all' untuk semua monitor. Kosong berarti monitor yang sedang fokus."},
			"compare_with": {"type": "string", "description": "Opsional untuk image/screen/wallpaper: 'last' atau ID ingatan visual untuk dibandingkan. Untuk action compare: ID ingatan visual kedua."},
			"memory_id": {"type": "integer", "minimum": 1, "description": "ID ingatan visual pertama untuk action compare."},
			"query": {"type": "string", "description": "Opsional untuk action recall: cari di deskripsi/label/pertanyaan ingatan visual."},
			"source": {"type": "string", "enum": ["image", "screen", "wallpaper"], "description": "Opsional untuk action recall: filter sumber ingatan visual."},
			"limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Opsional untuk action recall: jumlah hasil maksimal, default 10."}
		},
		"required": ["action"]
	}`,
)

func (r *Registry) SetVisionAnalyzer(analyzer VisionAnalyzeFunc) {
	r.vision = analyzer
}

func (r *Registry) SetVisualMemory(store *memory.VisualStore) {
	r.visual = store
}

type VisionSource struct {
	ImageDataURL string `json:"image_data_url"`
	SourceKind   string `json:"source_kind"`
	SourceLabel  string `json:"source_label"`
	SourcePath   string `json:"source_path"`
}

// PrepareVisionSource mengambil gambar/screenshot/wallpaper dan menyiapkan
// data URL JPEG. Dipakai oleh agent-node agar capture dilakukan di perangkat
// lokal, sementara analisis model dan ingatan visual tetap di daemon.
func PrepareVisionSource(ctx context.Context, rawArguments string, options ExecuteOptions) (VisionSource, error) {
	if !options.IsOwner {
		return VisionSource{}, errors.New("tool vision_look hanya tersedia untuk Owner")
	}
	var arguments visionLookArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return VisionSource{}, err
	}
	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	if action == "" {
		action = "image"
	}
	if action == "recall" || action == "memory" || action == "memories" || action == "compare" {
		return VisionSource{}, fmt.Errorf("action vision_look %q tidak memerlukan capture lokal", arguments.Action)
	}

	imagePath := ""
	sourceLabel := ""
	sourceKind := action
	sourcePath := ""
	cleanup := func() {}
	switch action {
	case "image":
		rawPath := strings.TrimSpace(arguments.Path)
		if rawPath == "" {
			return VisionSource{}, errors.New("path wajib diisi untuk vision_look action image")
		}
		resolved, err := resolveManagedPath(options.Cwd, rawPath)
		if err != nil {
			return VisionSource{}, err
		}
		imagePath = resolved
		sourceLabel = "gambar " + filepath.Base(resolved)
		sourceKind = "image"
		sourcePath = resolved
	case "screen", "screenshot":
		if monitor := strings.TrimSpace(arguments.Monitor); monitor != "" && !strings.EqualFold(monitor, "all") {
			if _, err := cleanDesktopValue("monitor", monitor); err != nil {
				return VisionSource{}, err
			}
		}
		path, label, cleanupFn, err := captureVisionScreenshot(ctx, arguments.Monitor)
		if err != nil {
			return VisionSource{}, err
		}
		imagePath = path
		sourceLabel = label
		sourceKind = "screen"
		cleanup = cleanupFn
	case "wallpaper":
		path, err := activeWallpaperPath(ctx)
		if err != nil {
			return VisionSource{}, err
		}
		imagePath = path
		sourceLabel = "wallpaper aktif " + filepath.Base(path)
		sourceKind = "wallpaper"
		sourcePath = path
	default:
		return VisionSource{}, fmt.Errorf("action vision_look tidak dikenal: %q (gunakan image, screen, wallpaper, recall, atau compare)", arguments.Action)
	}
	defer cleanup()

	dataURL, err := prepareVisionImage(ctx, imagePath)
	if err != nil {
		return VisionSource{}, err
	}
	return VisionSource{
		ImageDataURL: dataURL,
		SourceKind:   sourceKind,
		SourceLabel:  sourceLabel,
		SourcePath:   sourcePath,
	}, nil
}

func (r *Registry) visionLook(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool vision_look hanya tersedia untuk Owner")
	}
	if r.vision == nil {
		return "", errors.New("kemampuan vision belum dikonfigurasi di agentd")
	}
	var arguments visionLookArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	if action == "" {
		action = "image"
	}
	switch action {
	case "recall", "memory", "memories":
		return r.visionRecall(ctx, arguments)
	case "compare":
		return r.visionCompare(ctx, arguments)
	}
	source, err := PrepareVisionSource(ctx, rawArguments, options)
	if err != nil {
		return "", err
	}
	return r.VisionLookFromSource(ctx, rawArguments, source, options)
}

// VisionLookFromSource menyelesaikan analisis model vision dan penyimpanan
// ingatan visual dari gambar yang sudah disiapkan (mis. oleh local node).
func (r *Registry) VisionLookFromSource(ctx context.Context, rawArguments string, source VisionSource, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool vision_look hanya tersedia untuk Owner")
	}
	if r.vision == nil {
		return "", errors.New("kemampuan vision belum dikonfigurasi di agentd")
	}
	if strings.TrimSpace(source.ImageDataURL) == "" {
		return "", errors.New("sumber gambar vision kosong")
	}
	var arguments visionLookArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}
	sourceKind := strings.ToLower(strings.TrimSpace(source.SourceKind))
	if sourceKind == "" {
		sourceKind = "image"
	}
	sourceLabel := strings.TrimSpace(source.SourceLabel)
	if sourceLabel == "" {
		sourceLabel = "gambar"
	}
	sourcePath := strings.TrimSpace(source.SourcePath)
	dataURL := source.ImageDataURL

	var reference *memory.VisualMemory
	var referenceDataURL string
	if compareWith := strings.TrimSpace(arguments.CompareWith); compareWith != "" {
		record, resolveErr := r.resolveVisualReference(ctx, sourceKind, compareWith)
		if resolveErr != nil {
			return "", resolveErr
		}
		encoded, _, encodeErr := memory.EncodeVisualDataURL(record.ImagePath)
		if encodeErr != nil {
			return "", fmt.Errorf("buka gambar referensi ingatan visual #%d: %w", record.ID, encodeErr)
		}
		reference = &record
		referenceDataURL = encoded
	}
	referenceSource := ""
	if reference != nil {
		referenceSource = reference.SourceLabel + " (ingatan visual #" + strconv.FormatInt(reference.ID, 10) + ", " + reference.CreatedAt + ")"
	}

	analysis, err := r.vision(ctx, VisionRequest{
		ImageDataURL:          dataURL,
		ReferenceImageDataURL: referenceDataURL,
		ReferenceSource:       referenceSource,
		Question:              strings.TrimSpace(arguments.Question),
		Source:                sourceLabel,
	})
	if err != nil {
		return "", fmt.Errorf("vision_look gagal: %w", err)
	}
	analysis = strings.TrimSpace(analysis)
	if analysis == "" {
		return "", errors.New("model vision tidak mengembalikan deskripsi")
	}

	var builder strings.Builder
	if reference != nil {
		fmt.Fprintf(&builder, "Hasil vision_look (%s vs ingatan visual #%d %s):\n%s", sourceLabel, reference.ID, reference.SourceLabel, analysis)
	} else {
		fmt.Fprintf(&builder, "Hasil vision_look (%s):\n%s", sourceLabel, analysis)
	}
	if r.visual != nil {
		record, saveErr := r.visual.Save(ctx, memory.VisualObservation{
			Source:       sourceKind,
			SourceLabel:  sourceLabel,
			SourcePath:   sourcePath,
			SessionID:    options.SessionID,
			Question:     strings.TrimSpace(arguments.Question),
			Description:  analysis,
			ImageDataURL: dataURL,
		})
		if saveErr != nil {
			builder.WriteString("\n\nCatatan: gagal menyimpan ingatan visual: " + saveErr.Error())
		} else {
			fmt.Fprintf(&builder, "\n\nIngatan visual: #%d (%s, %s) — gambar tersimpan: %s", record.ID, record.Source, record.CreatedAt, record.ImagePath)
		}
	}
	return builder.String(), nil
}

func normalizeVisionSource(raw string) string {
	source := strings.ToLower(strings.TrimSpace(raw))
	switch source {
	case "screenshot", "layar":
		return "screen"
	case "gambar", "foto", "attachment":
		return "image"
	case "wallpaper":
		return "wallpaper"
	default:
		return source
	}
}

func (r *Registry) resolveVisualReference(ctx context.Context, sourceKind, rawReference string) (memory.VisualMemory, error) {
	if r.visual == nil {
		return memory.VisualMemory{}, errors.New("ingatan visual belum dikonfigurasi di agentd")
	}
	reference := strings.ToLower(strings.TrimSpace(rawReference))
	switch reference {
	case "last", "latest", "previous", "terakhir", "sebelumnya":
		record, found, err := r.visual.LatestBySource(ctx, sourceKind)
		if err != nil {
			return memory.VisualMemory{}, fmt.Errorf("baca ingatan visual terakhir: %w", err)
		}
		if !found {
			return memory.VisualMemory{}, fmt.Errorf("belum ada ingatan visual untuk sumber %q yang bisa dibandingkan", sourceKind)
		}
		return record, nil
	default:
		id, err := strconv.ParseInt(reference, 10, 64)
		if err != nil || id <= 0 {
			return memory.VisualMemory{}, fmt.Errorf("compare_with harus \"last\" atau ID ingatan visual, bukan %q", rawReference)
		}
		record, err := r.visual.Get(ctx, id)
		if err != nil {
			return memory.VisualMemory{}, err
		}
		return record, nil
	}
}

func (r *Registry) visionRecall(ctx context.Context, arguments visionLookArguments) (string, error) {
	if r.visual == nil {
		return "", errors.New("ingatan visual belum dikonfigurasi di agentd")
	}
	source := normalizeVisionSource(arguments.Source)
	switch source {
	case "", "image", "screen", "wallpaper":
	default:
		return "", fmt.Errorf("source recall tidak dikenal: %q (gunakan image, screen, atau wallpaper)", arguments.Source)
	}
	limit := arguments.Limit
	if limit <= 0 {
		limit = 10
	}
	var records []memory.VisualMemory
	var err error
	if strings.TrimSpace(arguments.Query) != "" {
		records, err = r.visual.Search(ctx, arguments.Query, source, limit)
	} else {
		records, err = r.visual.Recent(ctx, source, limit)
	}
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "Belum ada ingatan visual tersimpan.", nil
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "Ingatan visual tersimpan (%d):", len(records))
	for _, record := range records {
		fmt.Fprintf(&builder, "\n#%d [%s] %s — %s", record.ID, record.CreatedAt, record.Source, record.SourceLabel)
		fmt.Fprintf(&builder, "\n  gambar: %s", record.ImagePath)
		if strings.TrimSpace(record.SessionID) != "" {
			fmt.Fprintf(&builder, "\n  sesi: %s", record.SessionID)
		}
		if strings.TrimSpace(record.Question) != "" {
			fmt.Fprintf(&builder, "\n  pertanyaan: %s", shortenText(record.Question, 160))
		}
		fmt.Fprintf(&builder, "\n  isi: %s", shortenText(record.Description, 400))
	}
	return builder.String(), nil
}

func (r *Registry) visionCompare(ctx context.Context, arguments visionLookArguments) (string, error) {
	if r.visual == nil {
		return "", errors.New("ingatan visual belum dikonfigurasi di agentd")
	}
	if arguments.MemoryID <= 0 {
		return "", errors.New("memory_id wajib diisi untuk vision_look action compare")
	}
	if strings.TrimSpace(arguments.CompareWith) == "" {
		return "", errors.New("compare_with wajib diisi untuk vision_look action compare")
	}
	current, err := r.visual.Get(ctx, arguments.MemoryID)
	if err != nil {
		return "", err
	}
	reference, err := r.resolveVisualReference(ctx, current.Source, arguments.CompareWith)
	if err != nil {
		return "", err
	}
	if reference.ID == current.ID {
		return "", errors.New("compare_with menunjuk ingatan visual yang sama; gunakan ID ingatan lain")
	}
	currentURL, _, err := memory.EncodeVisualDataURL(current.ImagePath)
	if err != nil {
		return "", fmt.Errorf("buka gambar ingatan visual #%d: %w", current.ID, err)
	}
	referenceURL, _, err := memory.EncodeVisualDataURL(reference.ImagePath)
	if err != nil {
		return "", fmt.Errorf("buka gambar ingatan visual #%d: %w", reference.ID, err)
	}
	analysis, err := r.vision(ctx, VisionRequest{
		ImageDataURL:          currentURL,
		ReferenceImageDataURL: referenceURL,
		Question:              strings.TrimSpace(arguments.Question),
		Source:                current.SourceLabel,
		ReferenceSource:       reference.SourceLabel + " (ingatan visual #" + strconv.FormatInt(reference.ID, 10) + ", " + reference.CreatedAt + ")",
	})
	if err != nil {
		return "", fmt.Errorf("vision_look gagal: %w", err)
	}
	analysis = strings.TrimSpace(analysis)
	if analysis == "" {
		return "", errors.New("model vision tidak mengembalikan deskripsi")
	}
	return fmt.Sprintf("Hasil vision_look (bandingkan ingatan visual #%d [%s] dengan #%d [%s]):\n%s",
		current.ID, current.SourceLabel, reference.ID, reference.SourceLabel, analysis), nil
}

func activeWallpaperPath(ctx context.Context) (string, error) {
	output, err := runCaelestiaCommand(ctx, "caelestia", "wallpaper")
	if err != nil {
		return "", err
	}
	current := strings.TrimSpace(output)
	if current == "" || strings.Contains(strings.ToLower(current), "no wallpaper set") {
		return "", errors.New("belum ada wallpaper aktif yang bisa dilihat")
	}
	return current, nil
}

func focusedMonitorName(ctx context.Context) (string, error) {
	var monitors []struct {
		Name    string `json:"name"`
		Focused bool   `json:"focused"`
	}
	if err := runHyprctlJSON(ctx, &monitors, "monitors", "-j"); err != nil {
		return "", err
	}
	for _, monitor := range monitors {
		if monitor.Focused && strings.TrimSpace(monitor.Name) != "" {
			return monitor.Name, nil
		}
	}
	for _, monitor := range monitors {
		if strings.TrimSpace(monitor.Name) != "" {
			return monitor.Name, nil
		}
	}
	return "", errors.New("tidak ada monitor yang bisa diambil screenshot")
}

func captureVisionScreenshot(ctx context.Context, rawMonitor string) (string, string, func(), error) {
	if err := requireBinary("grim"); err != nil {
		return "", "", nil, err
	}
	monitor := strings.TrimSpace(rawMonitor)
	arguments := make([]string, 0, 3)
	label := "screenshot semua monitor"
	if !strings.EqualFold(monitor, "all") {
		target := monitor
		if target == "" {
			focused, err := focusedMonitorName(ctx)
			if err != nil {
				return "", "", nil, err
			}
			target = focused
		}
		cleaned, err := cleanDesktopValue("monitor", target)
		if err != nil {
			return "", "", nil, err
		}
		arguments = append(arguments, "-o", cleaned)
		label = "screenshot monitor " + cleaned
	}
	file, err := os.CreateTemp("", "kiara-vision-screen-*.png")
	if err != nil {
		return "", "", nil, fmt.Errorf("tidak bisa membuat berkas screenshot sementara: %w", err)
	}
	path := file.Name()
	file.Close()
	cleanup := func() {
		_ = os.Remove(path)
	}
	arguments = append(arguments, path)

	commandCtx, cancel := context.WithTimeout(ctx, visionScreenshotTimeout)
	defer cancel()
	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, "grim", arguments...)
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		cleanup()
		if commandCtx.Err() == context.DeadlineExceeded {
			return "", "", nil, fmt.Errorf("grim melewati batas waktu %s", visionScreenshotTimeout)
		}
		if commandCtx.Err() != nil {
			return "", "", nil, commandCtx.Err()
		}
		detail := joinOutput(stdout.String(), stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return "", "", nil, fmt.Errorf("gagal mengambil screenshot: %s", detail)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		cleanup()
		return "", "", nil, errors.New("screenshot yang dihasilkan kosong")
	}
	return path, label, cleanup, nil
}

func prepareVisionImage(ctx context.Context, inputPath string) (string, error) {
	info, err := os.Stat(inputPath)
	if err != nil {
		return "", fmt.Errorf("gambar tidak ditemukan: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", errors.New("path gambar harus berupa berkas reguler")
	}
	if info.Size() <= 0 {
		return "", errors.New("berkas gambar kosong")
	}
	if info.Size() > visionMaxImageBytes {
		return "", fmt.Errorf("berkas gambar terlalu besar (maksimal %s)", formatSize(visionMaxImageBytes))
	}
	tempDir, err := os.MkdirTemp("", "kiara-vision-*")
	if err != nil {
		return "", fmt.Errorf("tidak bisa membuat direktori sementara vision: %w", err)
	}
	defer os.RemoveAll(tempDir)
	outputPath := filepath.Join(tempDir, "prepared.jpg")
	if err := convertImageForVision(ctx, inputPath, outputPath); err != nil {
		return "", err
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membaca gambar hasil konversi: %w", err)
	}
	if len(data) == 0 {
		return "", errors.New("gambar hasil konversi kosong")
	}
	if len(data) > visionMaxPreparedBytes {
		return "", fmt.Errorf("gambar hasil konversi terlalu besar (%s)", formatSize(int64(len(data))))
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), nil
}

func convertImageForVision(ctx context.Context, inputPath, outputPath string) error {
	attempts := make([]string, 0, 2)
	if magickPath, err := exec.LookPath("magick"); err == nil {
		inputArgument := inputPath
		extension := strings.ToLower(filepath.Ext(inputPath))
		if extension == ".gif" || extension == ".webp" {
			inputArgument += "[0]"
		}
		arguments := []string{inputArgument, "-auto-orient", "-thumbnail", visionMaxDimension, "-quality", "78", outputPath}
		output, runErr := runVisionConvertCommand(ctx, magickPath, arguments...)
		if runErr == nil {
			if info, statErr := os.Stat(outputPath); statErr == nil && info.Size() > 0 {
				return nil
			}
			attempts = append(attempts, "magick: output kosong")
		} else {
			attempts = append(attempts, "magick: "+visionConvertFailure(runErr, output))
		}
	} else {
		attempts = append(attempts, "magick tidak ditemukan di PATH")
	}
	if ffmpegPath, err := exec.LookPath("ffmpeg"); err == nil {
		arguments := []string{
			"-loglevel", "error",
			"-y",
			"-i", inputPath,
			"-frames:v", "1",
			"-vf", "scale='min(1024,iw)':'min(1024,ih)':force_original_aspect_ratio=decrease",
			"-q:v", "3",
			outputPath,
		}
		output, runErr := runVisionConvertCommand(ctx, ffmpegPath, arguments...)
		if runErr == nil {
			if info, statErr := os.Stat(outputPath); statErr == nil && info.Size() > 0 {
				return nil
			}
			attempts = append(attempts, "ffmpeg: output kosong")
		} else {
			attempts = append(attempts, "ffmpeg: "+visionConvertFailure(runErr, output))
		}
	} else {
		attempts = append(attempts, "ffmpeg tidak ditemukan di PATH")
	}
	return fmt.Errorf("gagal mengonversi gambar untuk vision: %s", strings.Join(attempts, "; "))
}

func runVisionConvertCommand(ctx context.Context, binary string, arguments ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, visionPrepareTimeout)
	defer cancel()
	stdout := newLimitedBuffer(maxCommandOutputBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(commandCtx, binary, arguments...)
	command.Stdout = stdout
	command.Stderr = stderr
	err := command.Run()
	output := joinOutput(stdout.String(), stderr.String())
	if commandCtx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("%s melewati batas waktu %s", binary, visionPrepareTimeout)
	}
	if commandCtx.Err() != nil {
		return output, commandCtx.Err()
	}
	return output, err
}

func visionConvertFailure(runErr error, output string) string {
	detail := shortenText(output, 400)
	if detail == "" {
		detail = runErr.Error()
	}
	return detail
}
