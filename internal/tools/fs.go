package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type fsArguments struct {
	Action      string  `json:"action"`
	Path        string  `json:"path"`
	Destination string  `json:"destination"`
	Content     *string `json:"content"`
}

func (r *Registry) fsManage(ctx context.Context, rawArguments, cwd string) (string, error) {
	var arguments fsArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	action := strings.ToLower(strings.TrimSpace(arguments.Action))
	switch action {
	case "read":
		return readManagedPath(ctx, cwd, arguments.Path)
	case "write":
		return writeManagedPath(cwd, arguments.Path, arguments.Content)
	case "move":
		return moveManagedPath(cwd, arguments.Path, arguments.Destination)
	case "list":
		return listManagedPath(cwd, arguments.Path)
	case "":
		return "", errors.New("action fs_manage wajib diisi: read, write, move, atau list")
	default:
		return "", fmt.Errorf("action fs_manage tidak dikenal: %q", arguments.Action)
	}
}

func readManagedPath(ctx context.Context, cwd, rawPath string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", errors.New("path wajib diisi untuk read")
	}
	path, err := resolveManagedPath(cwd, rawPath)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membaca metadata berkas: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s adalah direktori; gunakan action list", path)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s bukan berkas reguler", path)
	}

	if text, kind, handled, extractErr := extractDocumentText(ctx, path); handled {
		if extractErr != nil {
			return "", extractErr
		}
		var document strings.Builder
		fmt.Fprintf(&document, "path: %s\nsize: %s\nextracted: %s\n\n", path, formatSize(info.Size()), kind)
		document.WriteString(text)
		return truncateOutput(document.String()), nil
	}

	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membuka berkas: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxFileReadBytes+1))
	if err != nil {
		return "", fmt.Errorf("tidak bisa membaca berkas: %w", err)
	}
	truncated := len(data) > maxFileReadBytes
	if truncated {
		data = data[:maxFileReadBytes]
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "path: %s\nsize: %s\n\n", path, formatSize(info.Size()))
	if bytes.IndexByte(data, 0) >= 0 {
		builder.WriteString("berkas biner terdeteksi; isi tidak ditampilkan")
	} else {
		builder.Write(data)
	}
	if truncated {
		builder.WriteString("\n… (isi berkas dipotong)")
	}
	return truncateOutput(builder.String()), nil
}

func writeManagedPath(cwd, rawPath string, rawContent *string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", errors.New("path wajib diisi untuk write")
	}
	if rawContent == nil {
		return "", errors.New("content wajib diisi untuk write; gunakan string kosong untuk membuat berkas kosong")
	}
	content := *rawContent
	path, err := resolveManagedPath(cwd, rawPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("tidak bisa membuat direktori induk: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("tidak bisa menulis berkas: %w", err)
	}
	return fmt.Sprintf("ditulis: %s (%s)", path, formatSize(int64(len(content)))), nil
}

func moveManagedPath(cwd, rawSource, rawDestination string) (string, error) {
	if strings.TrimSpace(rawSource) == "" {
		return "", errors.New("path wajib diisi untuk move")
	}
	if strings.TrimSpace(rawDestination) == "" {
		return "", errors.New("destination wajib diisi untuk move")
	}

	source, err := resolveManagedPath(cwd, rawSource)
	if err != nil {
		return "", err
	}
	destination, err := resolveManagedPath(cwd, rawDestination)
	if err != nil {
		return "", err
	}
	if source == destination {
		return fmt.Sprintf("tidak ada perubahan: %s", source), nil
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return "", fmt.Errorf("tidak bisa membuat direktori tujuan: %w", err)
	}
	if err := movePath(source, destination); err != nil {
		return "", err
	}
	return fmt.Sprintf("dipindahkan: %s -> %s", source, destination), nil
}

func movePath(source, destination string) error {
	err := os.Rename(source, destination)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("tidak bisa memindahkan: %w", err)
	}

	info, statErr := os.Stat(source)
	if statErr != nil {
		return fmt.Errorf("tidak bisa membaca sumber: %w", statErr)
	}
	if info.IsDir() {
		return errors.New("direktori tidak bisa dipindahkan antar filesystem")
	}
	if err := copyRegularFile(source, destination, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Remove(source); err != nil {
		return fmt.Errorf("berkas tersalin tetapi sumber gagal dihapus: %w", err)
	}
	return nil
}

func copyRegularFile(source, destination string, mode os.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("tidak bisa membuka sumber: %w", err)
	}
	defer input.Close()

	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("tidak bisa membuat tujuan: %w", err)
	}

	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		os.Remove(destination)
		return fmt.Errorf("tidak bisa menyalin berkas: %w", err)
	}
	if err := output.Close(); err != nil {
		os.Remove(destination)
		return fmt.Errorf("tidak bisa menutup berkas tujuan: %w", err)
	}
	return nil
}

func listManagedPath(cwd, rawPath string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		rawPath = "."
	}
	path, err := resolveManagedPath(cwd, rawPath)
	if err != nil {
		return "", err
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		return "", fmt.Errorf("tidak bisa membaca direktori: %w", err)
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "path: %s\nentries: %d\n\n", path, len(entries))
	for index, entry := range entries {
		if index >= maxDirectoryEntries {
			fmt.Fprintf(&builder, "… %d entri lainnya tidak ditampilkan\n", len(entries)-index)
			break
		}
		switch {
		case entry.IsDir():
			fmt.Fprintf(&builder, "dir   %s/\n", entry.Name())
		case entry.Type()&os.ModeSymlink != 0:
			fmt.Fprintf(&builder, "link  %s\n", entry.Name())
		default:
			info, infoErr := entry.Info()
			if infoErr != nil {
				fmt.Fprintf(&builder, "file  %s\n", entry.Name())
				continue
			}
			fmt.Fprintf(&builder, "file  %s (%s)\n", entry.Name(), formatSize(info.Size()))
		}
	}
	return truncateOutput(builder.String()), nil
}
