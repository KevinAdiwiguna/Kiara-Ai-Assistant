package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func managedTempDir(t *testing.T) string {
	t.Helper()
	root, err := allowedHomeRoot()
	if err != nil {
		t.Fatalf("allowed home: %v", err)
	}
	dir, err := os.MkdirTemp(root, ".kiara-tools-test-*")
	if err != nil {
		t.Fatalf("create managed temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestFSManageWriteReadListMove(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	output, err := registry.Execute(ctx, "fs_manage", `{"action":"write","path":"catatan.txt","content":"halo dunia"}`, cwd)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !strings.Contains(output, "ditulis") {
		t.Errorf("unexpected write output: %s", output)
	}

	output, err = registry.Execute(ctx, "fs_manage", `{"action":"read","path":"catatan.txt"}`, cwd)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(output, "halo dunia") {
		t.Errorf("unexpected read output: %s", output)
	}

	output, err = registry.Execute(ctx, "fs_manage", `{"action":"list","path":"."}`, cwd)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(output, "catatan.txt") {
		t.Errorf("listing should contain file: %s", output)
	}

	output, err = registry.Execute(ctx, "fs_manage", `{"action":"move","path":"catatan.txt","destination":"arsip/catatan.txt"}`, cwd)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if !strings.Contains(output, "dipindahkan") {
		t.Errorf("unexpected move output: %s", output)
	}
	if _, err := os.Stat(filepath.Join(cwd, "catatan.txt")); !os.IsNotExist(err) {
		t.Errorf("source should no longer exist, stat err: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(cwd, "arsip", "catatan.txt"))
	if err != nil {
		t.Fatalf("read moved file: %v", err)
	}
	if string(content) != "halo dunia" {
		t.Errorf("unexpected moved content: %q", content)
	}
}

func TestFSManageTildeExpansion(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	registry := NewRegistry(nil)

	if _, err := registry.Execute(ctx, "fs_manage", `{"action":"write","path":"~/catatan-home.txt","content":"dari home"}`, home); err != nil {
		t.Fatalf("write with tilde: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(home, "catatan-home.txt"))
	if err != nil {
		t.Fatalf("read expanded file: %v", err)
	}
	if string(content) != "dari home" {
		t.Errorf("unexpected content: %q", content)
	}

	output, err := registry.Execute(ctx, "fs_manage", `{"action":"read","path":"~/catatan-home.txt"}`, home)
	if err != nil {
		t.Fatalf("read with tilde: %v", err)
	}
	if !strings.Contains(output, "dari home") {
		t.Errorf("unexpected read output: %s", output)
	}

	if _, err := registry.Execute(ctx, "fs_manage", `{"action":"read","path":"~lain/berkas"}`, home); err == nil {
		t.Fatal("expected error for unsupported ~user expansion")
	}
}

func TestFSManageBlocksSensitivePaths(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	for _, path := range []string{".ssh/id_rsa", ".gnupg/secring.gpg", ".env", "sub/.env.local"} {
		full := filepath.Join(cwd, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir sensitive parent: %v", err)
		}
		if err := os.WriteFile(full, []byte("secret"), 0o600); err != nil {
			t.Fatalf("write sensitive file: %v", err)
		}
		arguments, _ := json.Marshal(map[string]string{"action": "read", "path": path})
		if _, err := registry.Execute(ctx, "fs_manage", string(arguments), cwd); err == nil {
			t.Errorf("expected sensitive path %s to be blocked", path)
		} else if !strings.Contains(err.Error(), "diblokir") {
			t.Errorf("expected blocked error for %s, got %v", path, err)
		}
	}

	cases := []string{
		`{"action":"read","path":"/etc/shadow"}`,
		`{"action":"list","path":"/proc"}`,
		`{"action":"write","path":"/boot/kiara-test","content":"x"}`,
		`{"action":"list","path":"/sys"}`,
		`{"action":"move","path":"catatan.txt","destination":"/proc/kiara-test"}`,
		`{"action":"read","path":"/tmp/outside-home-test.txt"}`,
	}
	for _, arguments := range cases {
		if _, err := registry.Execute(ctx, "fs_manage", arguments, cwd); err == nil {
			t.Errorf("expected policy error for %s", arguments)
		} else if !strings.Contains(err.Error(), "diblokir") {
			t.Errorf("expected blocked error for %s, got %v", arguments, err)
		}
	}

	link := filepath.Join(cwd, "shadow-link")
	if err := os.Symlink("/etc/shadow", link); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	if _, err := registry.Execute(ctx, "fs_manage", `{"action":"read","path":"shadow-link"}`, cwd); err == nil {
		t.Fatal("expected symlink to sensitive path to be blocked")
	} else if !strings.Contains(err.Error(), "diblokir") {
		t.Errorf("unexpected symlink error: %v", err)
	}
}

func TestFSManageReadBinaryAndLimits(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	if err := os.WriteFile(filepath.Join(cwd, "biner.dat"), []byte{0x00, 0x01, 0x02, 0x00}, 0o644); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	output, err := registry.Execute(ctx, "fs_manage", `{"action":"read","path":"biner.dat"}`, cwd)
	if err != nil {
		t.Fatalf("read binary: %v", err)
	}
	if !strings.Contains(output, "biner") {
		t.Errorf("expected binary notice: %s", output)
	}

	large := strings.Repeat("a", maxFileReadBytes+100)
	arguments, err := json.Marshal(map[string]string{"action": "write", "path": "besar.txt", "content": large})
	if err != nil {
		t.Fatalf("encode arguments: %v", err)
	}
	if _, err := registry.Execute(ctx, "fs_manage", string(arguments), cwd); err != nil {
		t.Fatalf("write large file: %v", err)
	}
	output, err = registry.Execute(ctx, "fs_manage", `{"action":"read","path":"besar.txt"}`, cwd)
	if err != nil {
		t.Fatalf("read large file: %v", err)
	}
	if !strings.Contains(output, "dipotong") {
		t.Errorf("expected truncation marker: %s", output[len(output)-80:])
	}
}

func TestFSManageValidation(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	cases := []string{
		`{"action":"read"}`,
		`{"action":"write","path":"x.txt"}`,
		`{"action":"move","path":"x.txt"}`,
		`{"action":"hapus","path":"x.txt"}`,
		`{"action":"read","path":"tidak-ada.txt"}`,
		`{"action":"read","path":"."}`,
	}
	for _, arguments := range cases {
		if _, err := registry.Execute(ctx, "fs_manage", arguments, cwd); err == nil {
			t.Errorf("expected error for %s", arguments)
		}
	}

	if _, err := registry.Execute(ctx, "fs_manage", `{"action":"list"}`, cwd); err != nil {
		t.Errorf("list without path should default to cwd: %v", err)
	}
}

func TestFSManageWritesEmptyFile(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	if _, err := registry.Execute(ctx, "fs_manage", `{"action":"write","path":"kosong.txt","content":""}`, cwd); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	info, err := os.Stat(filepath.Join(cwd, "kosong.txt"))
	if err != nil {
		t.Fatalf("stat empty file: %v", err)
	}
	if info.Size() != 0 {
		t.Errorf("expected empty file, got %d bytes", info.Size())
	}
}
