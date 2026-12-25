package memory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	VisualMemoryDirEnv       = "KIARA_VISUAL_MEMORY_DIR"
	VisualMemoryMaxEnv       = "KIARA_VISUAL_MEMORY_MAX"
	defaultVisualMemoryLimit = 240
	maxVisualImageBytes      = 16 << 20
)

type VisualMemory struct {
	ID          int64  `json:"id"`
	CreatedAt   string `json:"created_at"`
	Source      string `json:"source"`
	SourceLabel string `json:"source_label"`
	SourcePath  string `json:"source_path,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	Question    string `json:"question,omitempty"`
	Description string `json:"description"`
	ImagePath   string `json:"image_path"`
	ImageBytes  int64  `json:"image_bytes"`
}

type VisualObservation struct {
	Source       string
	SourceLabel  string
	SourcePath   string
	SessionID    string
	Question     string
	Description  string
	ImageDataURL string
}

type VisualStore struct {
	db         *sql.DB
	dir        string
	maxEntries int
}

func VisualMemoryDir() string {
	if configured := strings.TrimSpace(os.Getenv(VisualMemoryDirEnv)); configured != "" {
		if expanded, err := expandHomePath(configured); err == nil {
			return expanded
		}
		return configured
	}
	if base := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); base != "" {
		return filepath.Join(base, "kiara-agent", "visual-memory")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".kiara-visual-memory"
	}
	return filepath.Join(home, ".local", "share", "kiara-agent", "visual-memory")
}

func VisualMemoryMaxEntries() int {
	raw := strings.TrimSpace(os.Getenv(VisualMemoryMaxEnv))
	if raw == "" {
		return defaultVisualMemoryLimit
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 1 {
		return defaultVisualMemoryLimit
	}
	return parsed
}

func NewVisualStore(database *sql.DB, dir string) *VisualStore {
	if strings.TrimSpace(dir) == "" {
		dir = VisualMemoryDir()
	}
	return &VisualStore{db: database, dir: dir, maxEntries: VisualMemoryMaxEntries()}
}

func (s *VisualStore) Dir() string {
	return s.dir
}

func (s *VisualStore) Save(ctx context.Context, observation VisualObservation) (VisualMemory, error) {
	if s == nil || s.db == nil {
		return VisualMemory{}, errors.New("penyimpanan ingatan visual tidak tersedia")
	}
	description := strings.TrimSpace(observation.Description)
	if description == "" {
		return VisualMemory{}, errors.New("deskripsi ingatan visual wajib diisi")
	}
	imageBytes, err := decodeVisualDataURL(observation.ImageDataURL)
	if err != nil {
		return VisualMemory{}, err
	}
	if len(imageBytes) == 0 {
		return VisualMemory{}, errors.New("gambar ingatan visual kosong")
	}
	if len(imageBytes) > maxVisualImageBytes {
		return VisualMemory{}, fmt.Errorf("gambar ingatan visual terlalu besar (%d bytes)", len(imageBytes))
	}

	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return VisualMemory{}, fmt.Errorf("buat folder ingatan visual: %w", err)
	}
	suffix, err := randomVisualSuffix()
	if err != nil {
		return VisualMemory{}, err
	}
	filename := fmt.Sprintf("visual-%s-%s.jpg", time.Now().UTC().Format("20060102-150405"), suffix)
	imagePath := filepath.Join(s.dir, filename)
	if err := os.WriteFile(imagePath, imageBytes, 0o600); err != nil {
		return VisualMemory{}, fmt.Errorf("simpan gambar ingatan visual: %w", err)
	}

	source := strings.ToLower(strings.TrimSpace(observation.Source))
	if source == "" {
		source = "image"
	}
	createdAt := timestamp()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO visual_memories
			(created_at, source, source_label, source_path, session_id, question, description, image_file, image_bytes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		createdAt, source, strings.TrimSpace(observation.SourceLabel), strings.TrimSpace(observation.SourcePath),
		strings.TrimSpace(observation.SessionID), strings.TrimSpace(observation.Question), description,
		filename, len(imageBytes),
	)
	if err != nil {
		_ = os.Remove(imagePath)
		return VisualMemory{}, fmt.Errorf("simpan metadata ingatan visual: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		_ = os.Remove(imagePath)
		return VisualMemory{}, fmt.Errorf("ambil id ingatan visual: %w", err)
	}
	if err := s.prune(ctx); err != nil {
		// Pruning is best-effort; the new memory remains valid.
		_ = err
	}
	return VisualMemory{
		ID:          id,
		CreatedAt:   createdAt,
		Source:      source,
		SourceLabel: strings.TrimSpace(observation.SourceLabel),
		SourcePath:  strings.TrimSpace(observation.SourcePath),
		SessionID:   strings.TrimSpace(observation.SessionID),
		Question:    strings.TrimSpace(observation.Question),
		Description: description,
		ImagePath:   imagePath,
		ImageBytes:  int64(len(imageBytes)),
	}, nil
}

func (s *VisualStore) Get(ctx context.Context, id int64) (VisualMemory, error) {
	if s == nil || s.db == nil {
		return VisualMemory{}, errors.New("penyimpanan ingatan visual tidak tersedia")
	}
	if id <= 0 {
		return VisualMemory{}, errors.New("memory_id ingatan visual harus positif")
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, created_at, source, source_label, source_path, session_id, question, description, image_file, image_bytes
		FROM visual_memories WHERE id = ?`, id)
	record, err := s.scanVisualMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return VisualMemory{}, fmt.Errorf("ingatan visual #%d tidak ditemukan", id)
	}
	return record, err
}

func (s *VisualStore) LatestBySource(ctx context.Context, source string) (VisualMemory, bool, error) {
	if s == nil || s.db == nil {
		return VisualMemory{}, false, nil
	}
	source = strings.ToLower(strings.TrimSpace(source))
	row := s.db.QueryRowContext(ctx, `
		SELECT id, created_at, source, source_label, source_path, session_id, question, description, image_file, image_bytes
		FROM visual_memories WHERE (? = '' OR source = ?)
		ORDER BY id DESC LIMIT 1`, source, source)
	record, err := s.scanVisualMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return VisualMemory{}, false, nil
	}
	if err != nil {
		return VisualMemory{}, false, err
	}
	return record, true, nil
}

func (s *VisualStore) Recent(ctx context.Context, source string, limit int) ([]VisualMemory, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("penyimpanan ingatan visual tidak tersedia")
	}
	limit = normalizeVisualLimit(limit)
	source = strings.ToLower(strings.TrimSpace(source))
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, source, source_label, source_path, session_id, question, description, image_file, image_bytes
		FROM visual_memories
		WHERE (? = '' OR source = ?)
		ORDER BY id DESC LIMIT ?`, source, source, limit)
	if err != nil {
		return nil, fmt.Errorf("daftar ingatan visual: %w", err)
	}
	defer rows.Close()
	return s.scanVisualRows(rows)
}

func (s *VisualStore) Search(ctx context.Context, query, source string, limit int) ([]VisualMemory, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return s.Recent(ctx, source, limit)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("penyimpanan ingatan visual tidak tersedia")
	}
	limit = normalizeVisualLimit(limit)
	source = strings.ToLower(strings.TrimSpace(source))
	pattern := "%" + query + "%"
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, source, source_label, source_path, session_id, question, description, image_file, image_bytes
		FROM visual_memories
		WHERE (? = '' OR source = ?)
		  AND (description LIKE ? OR source_label LIKE ? OR source LIKE ? OR question LIKE ?)
		ORDER BY id DESC LIMIT ?`, source, source, pattern, pattern, pattern, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("cari ingatan visual: %w", err)
	}
	defer rows.Close()
	return s.scanVisualRows(rows)
}

func (s *VisualStore) prune(ctx context.Context) error {
	if s.maxEntries <= 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, image_file FROM visual_memories
		ORDER BY id DESC LIMIT -1 OFFSET ?`, s.maxEntries)
	if err != nil {
		return err
	}
	type staleEntry struct {
		id   int64
		file string
	}
	var stale []staleEntry
	for rows.Next() {
		var entry staleEntry
		if err := rows.Scan(&entry.id, &entry.file); err != nil {
			rows.Close()
			return err
		}
		stale = append(stale, entry)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, entry := range stale {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM visual_memories WHERE id = ?`, entry.id); err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(s.dir, entry.file))
	}
	return nil
}

type visualScanner interface {
	Scan(dest ...any) error
}

func (s *VisualStore) scanVisualMemory(row visualScanner) (VisualMemory, error) {
	var record VisualMemory
	var created any
	var imageFile string
	err := row.Scan(
		&record.ID, &created, &record.Source, &record.SourceLabel, &record.SourcePath,
		&record.SessionID, &record.Question, &record.Description, &imageFile, &record.ImageBytes,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return VisualMemory{}, sql.ErrNoRows
		}
		return VisualMemory{}, fmt.Errorf("baca ingatan visual: %w", err)
	}
	record.CreatedAt = formatTimestamp(created)
	record.ImagePath = filepath.Join(s.dir, imageFile)
	return record, nil
}

func (s *VisualStore) scanVisualRows(rows *sql.Rows) ([]VisualMemory, error) {
	records := make([]VisualMemory, 0, 16)
	for rows.Next() {
		record, err := s.scanVisualMemory(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("baca ingatan visual: %w", err)
	}
	return records, nil
}

func normalizeVisualLimit(limit int) int {
	if limit <= 0 {
		return 10
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func decodeVisualDataURL(dataURL string) ([]byte, error) {
	trimmed := strings.TrimSpace(dataURL)
	if trimmed == "" {
		return nil, errors.New("data gambar vision kosong")
	}
	comma := strings.Index(trimmed, ",")
	if comma < 0 {
		return nil, errors.New("format data URL gambar tidak valid")
	}
	header := trimmed[:comma]
	if !strings.HasPrefix(header, "data:image/") || !strings.Contains(header, ";base64") {
		return nil, errors.New("data URL harus berupa gambar base64")
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed[comma+1:])
	if err != nil {
		return nil, fmt.Errorf("decode gambar base64: %w", err)
	}
	return decoded, nil
}

func EncodeVisualDataURL(path string) (string, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, fmt.Errorf("baca gambar ingatan visual: %w", err)
	}
	if len(data) == 0 {
		return "", 0, errors.New("berkas gambar ingatan visual kosong")
	}
	if len(data) > maxVisualImageBytes {
		return "", 0, fmt.Errorf("berkas gambar ingatan visual terlalu besar (%d bytes)", len(data))
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), int64(len(data)), nil
}

func randomVisualSuffix() (string, error) {
	buffer := make([]byte, 4)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate nama gambar visual: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}
