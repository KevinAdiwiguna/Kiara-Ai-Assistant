package voice

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	tempDirPattern        = "kiara-voice-*"
	tempFilePattern       = "tts-*.wav"
	tempFileLifetime      = 2 * time.Hour
	maxReportedErrorRunes = 400
)

type Engine struct {
	runner   commandRunner
	lookPath func(string) (string, error)
	logger   *log.Logger

	mu             sync.Mutex
	dir            string
	sttPool        *keyPool
	cartesiaPool   *keyPool
	httpClient     *http.Client
	elevenClient   *http.Client
	cartesiaClient *http.Client
}

func NewEngine() *Engine {
	return &Engine{
		runner:   execRunner{},
		lookPath: exec.LookPath,
		logger:   log.New(os.Stderr, "voice: ", log.LstdFlags),
	}
}

func (e *Engine) warnf(format string, arguments ...any) {
	if e.logger != nil {
		e.logger.Printf(format, arguments...)
		return
	}
	log.Printf("voice: "+format, arguments...)
}

func (e *Engine) logf(format string, arguments ...any) {
	e.warnf(format, arguments...)
}

func (e *Engine) pool() *keyPool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sttPool == nil {
		e.sttPool = &keyPool{cooldowns: make(map[string]time.Time)}
	}
	return e.sttPool
}

func (e *Engine) client() *http.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.httpClient == nil {
		e.httpClient = &http.Client{Timeout: sttAPITimeout}
	}
	return e.httpClient
}

func (e *Engine) elevenHTTPClient() *http.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.elevenClient == nil {
		e.elevenClient = &http.Client{Timeout: elevenLabsTimeout}
	}
	return e.elevenClient
}

func (e *Engine) keyPoolForCartesia() *keyPool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cartesiaPool == nil {
		e.cartesiaPool = &keyPool{cooldowns: make(map[string]time.Time)}
	}
	return e.cartesiaPool
}

func (e *Engine) cartesiaHTTPClient() *http.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cartesiaClient == nil {
		e.cartesiaClient = &http.Client{Timeout: cartesiaTimeout}
	}
	return e.cartesiaClient
}

func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dir == "" {
		return nil
	}
	err := os.RemoveAll(e.dir)
	e.dir = ""
	if err != nil {
		return fmt.Errorf("hapus direktori audio sementara: %w", err)
	}
	return nil
}

func (e *Engine) tempOutput() (string, error) {
	return e.tempFile(tempFilePattern)
}

func (e *Engine) tempFile(pattern string) (string, error) {
	dir, err := e.ensureDir()
	if err != nil {
		return "", err
	}
	e.pruneOldFiles(dir)

	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membuat berkas audio sementara: %w", err)
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("tidak bisa menutup berkas audio sementara: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return "", fmt.Errorf("tidak bisa menyiapkan berkas audio sementara: %w", err)
	}
	return path, nil
}

func (e *Engine) ensureDir() (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dir != "" {
		return e.dir, nil
	}
	dir, err := os.MkdirTemp("", tempDirPattern)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membuat direktori audio sementara: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return "", fmt.Errorf("tidak bisa mengamankan direktori audio sementara: %w", err)
	}
	e.dir = dir
	return dir, nil
}

func (e *Engine) pruneOldFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	deadline := time.Now().Add(-tempFileLifetime)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		if info.ModTime().Before(deadline) {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func (e *Engine) resolveBinary(configured, fallback, hint string) (string, error) {
	name := strings.TrimSpace(configured)
	if name == "" {
		name = fallback
	}
	path, err := e.lookPath(name)
	if err != nil {
		if hint == "" {
			return "", fmt.Errorf("binary %s tidak ditemukan", name)
		}
		return "", fmt.Errorf("binary %s tidak ditemukan; %s", name, hint)
	}
	return path, nil
}

func ensureOutput(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("engine tidak menghasilkan berkas audio")
		}
		return fmt.Errorf("tidak bisa membaca hasil audio: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("hasil audio bukan berkas reguler")
	}
	if info.Size() == 0 {
		return errors.New("hasil audio kosong")
	}
	return nil
}

func runFailure(subject string, err error, stderr []byte) error {
	detail := lastLines(string(stderr), 4)
	if detail == "" {
		detail = err.Error()
	}
	return fmt.Errorf("%s gagal: %s", subject, detail)
}

func lastLines(value string, count int) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	kept := make([]string, 0, count)
	for index := len(lines) - 1; index >= 0 && len(kept) < count; index-- {
		line := strings.TrimSpace(lines[index])
		if line != "" {
			kept = append([]string{line}, kept...)
		}
	}
	message := strings.Join(kept, " ")
	runes := []rune(message)
	if len(runes) > maxReportedErrorRunes {
		return string(runes[:maxReportedErrorRunes]) + "…"
	}
	return message
}
