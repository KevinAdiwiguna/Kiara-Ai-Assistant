package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLinuxExecSuccessAndWorkingDirectory(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	registry := NewRegistry(nil)

	output, err := registry.Execute(ctx, "shell_exec", `{"command":"printf 'halo shell'"}`, cwd)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(output, "exit_code: 0") || !strings.Contains(output, "halo shell") {
		t.Errorf("unexpected output: %s", output)
	}

	output, err = registry.Execute(ctx, "shell_exec", `{"command":"pwd"}`, cwd)
	if err != nil {
		t.Fatalf("execute pwd: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		resolved = cwd
	}
	if !strings.Contains(output, resolved) {
		t.Errorf("expected working directory %s in output: %s", resolved, output)
	}
}

func TestLinuxExecNonZeroExit(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry(nil)

	output, err := registry.Execute(ctx, "shell_exec", `{"command":"echo galat >&2; exit 3"}`, t.TempDir())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(output, "exit_code: 3") || !strings.Contains(output, "galat") {
		t.Errorf("unexpected output: %s", output)
	}
}

func TestLinuxExecTimeout(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry(nil)

	started := time.Now()
	output, err := registry.Execute(ctx, "shell_exec", `{"command":"sleep 5","timeout_seconds":1}`, t.TempDir())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if time.Since(started) > 4*time.Second {
		t.Errorf("timeout took too long: %s", time.Since(started))
	}
	if !strings.Contains(output, "timeout") || !strings.Contains(output, "exit_code: -1") {
		t.Errorf("unexpected timeout output: %s", output)
	}
}

func TestLinuxExecTimeoutKillsProcessGroup(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry(nil)

	started := time.Now()
	output, err := registry.Execute(ctx, "shell_exec", `{"command":"sleep 20 | cat","timeout_seconds":1}`, t.TempDir())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("pipeline timeout took too long: %s", time.Since(started))
	}
	if !strings.Contains(output, "timeout") {
		t.Errorf("unexpected timeout output: %s", output)
	}
}

func TestLinuxExecSafetyGuard(t *testing.T) {
	ctx := context.Background()
	registry := NewRegistry(nil)

	blocked := []string{
		`{"command":"rm -rf /"}`,
		`{"command":"sudo rm -rf / --no-preserve-root"}`,
		`{"command":"rm -fr ~"}`,
		`{"command":"rm -rf /home/kevin"}`,
		`{"command":"mkfs.ext4 /dev/sda1"}`,
		`{"command":"dd if=/dev/zero of=/dev/nvme0n1"}`,
		`{"command":"shutdown -h now"}`,
		`{"command":"systemctl reboot"}`,
		`{"command":"bash -c 'rm -rf /'"}`,
		`{"command":":(){ :|:& };:"}`,
	}
	for _, arguments := range blocked {
		if _, err := registry.Execute(ctx, "shell_exec", arguments, t.TempDir()); err == nil {
			t.Errorf("expected safety error for %s", arguments)
		} else if !strings.Contains(err.Error(), "diblokir") {
			t.Errorf("expected blocked error for %s, got %v", arguments, err)
		}
	}
}

func TestCommandSafetyAllowsNormalCommands(t *testing.T) {
	safe := []string{
		"rm -rf ./build",
		"rm -rf build/cache",
		"rm -rf /tmp/kiara-build",
		"rm -rf ~/project/build",
		"dd if=/dev/zero of=/dev/null bs=1M count=1",
		"systemctl status sshd",
		"echo mkfs",
		"ls -la /boot",
		"bash -c 'echo aman'",
		"find . -name '*.go' | head",
	}
	for _, command := range safe {
		if err := checkCommandSafety(command); err != nil {
			t.Errorf("command should be allowed: %q: %v", command, err)
		}
	}
}

func TestCommandSafetyBlocksVariants(t *testing.T) {
	blocked := []string{
		"rm -r -f /",
		"rm --recursive --force /",
		"env FOO=bar rm -rf /",
		"timeout 10 rm -rf /",
		"xargs -0 rm -rf /",
		"sh -c 'dd if=/dev/zero of=/dev/sda'",
		"wipefs -a /dev/sda",
		"parted /dev/sda mklabel gpt",
		"rm -rf /etc",
		"rm -rf /usr/*",
		"rm -rf ..",
	}
	for _, command := range blocked {
		if err := checkCommandSafety(command); err == nil {
			t.Errorf("command should be blocked: %q", command)
		}
	}
}

func TestLinuxExecEmptyCommand(t *testing.T) {
	registry := NewRegistry(nil)
	if _, err := registry.Execute(context.Background(), "shell_exec", `{"command":"   "}`, t.TempDir()); err == nil {
		t.Fatal("expected error for empty command")
	}
}

func TestShellExecTruncatesOutput(t *testing.T) {
	registry := NewRegistry(nil)
	output, err := registry.Execute(context.Background(), "shell_exec", `{"command":"head -c 20000 /dev/zero | tr '\\0' 'a'"}`, t.TempDir())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len([]rune(output)) > maxShellOutputRunes {
		t.Errorf("output should be capped at %d runes, got %d", maxShellOutputRunes, len([]rune(output)))
	}
	if !strings.Contains(output, "dipotong") {
		t.Errorf("expected truncation marker: %q", output[len(output)-80:])
	}
	if maxExecTimeout != 15*time.Second {
		t.Errorf("max shell_exec timeout should be 15s, got %s", maxExecTimeout)
	}
}

func TestShellExecBlocksDDAndMkfs(t *testing.T) {
	registry := NewRegistry(nil)
	blocked := []string{
		`{"command":"dd if=/dev/zero of=/tmp/kiara-dd-test bs=1 count=1"}`,
		`{"command":"dd if=/dev/zero of=/dev/sda bs=1M count=1"}`,
		`{"command":"mkfs.ext4 /tmp/disk.img"}`,
	}
	for _, arguments := range blocked {
		if _, err := registry.Execute(context.Background(), "shell_exec", arguments, t.TempDir()); err == nil {
			t.Errorf("expected blocked shell command: %s", arguments)
		}
	}
}

func TestShellExecInteractiveCommandsSafety(t *testing.T) {
	safe := []string{
		`opencode run "echo ok"`,
		`hyprctl dispatch exec "kitty -d /home/kevin/Documents/project/agents -e opencode"`,
		`dd if=/dev/zero of=/dev/null bs=1 count=1`,
	}
	for _, command := range safe {
		if err := checkCommandSafety(command); err != nil {
			t.Errorf("command should be allowed: %q: %v", command, err)
		}
	}
	blocked := []string{
		`vim catatan.txt`,
		`nvim file.go`,
		`opencode`,
		`opencode serve`,
	}
	for _, command := range blocked {
		if err := checkCommandSafety(command); err == nil {
			t.Errorf("interactive command should be blocked: %q", command)
		}
	}
}

func TestShellExecRejectsPrivilegeEscalationForNonOwner(t *testing.T) {
	registry := NewRegistry(nil)
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker")
	commands := []string{
		fmt.Sprintf("sudo touch %s", marker),
		fmt.Sprintf("env FOO=bar sudo touch %s", marker),
		fmt.Sprintf("sh -c 'sudo touch %s'", marker),
		fmt.Sprintf("pkexec touch %s", marker),
		fmt.Sprintf("su -c 'touch %s'", marker),
	}
	for _, command := range commands {
		raw, err := json.Marshal(map[string]string{"command": command})
		if err != nil {
			t.Fatalf("encode command: %v", err)
		}
		_, err = registry.ExecuteIn(context.Background(), "shell_exec", string(raw), ExecuteOptions{
			Cwd:     dir,
			IsOwner: false,
		})
		if err == nil || !strings.Contains(err.Error(), "Akses sudo hanya diizinkan untuk Owner.") {
			t.Fatalf("expected owner-only rejection for %q, got %v", command, err)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("non-owner command should not execute %q", command)
		}
	}
}

func TestShellExecOwnerSudoUsesNonInteractiveFlag(t *testing.T) {
	registry := NewRegistry(nil)
	dir := t.TempDir()
	binDir := t.TempDir()
	logPath := filepath.Join(dir, "sudo.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$SUDO_LOG\"\nprintf 'fake-sudo-ok'\n"
	if err := os.WriteFile(filepath.Join(binDir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake sudo: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SUDO_LOG", logPath)
	raw, _ := json.Marshal(map[string]string{"command": "sudo true"})
	output, err := registry.ExecuteIn(context.Background(), "shell_exec", string(raw), ExecuteOptions{
		Cwd:     dir,
		IsOwner: true,
	})
	if err != nil {
		t.Fatalf("owner sudo should be allowed: %v", err)
	}
	if !strings.Contains(output, "exit_code: 0") || !strings.Contains(output, "fake-sudo-ok") {
		t.Fatalf("unexpected sudo output: %s", output)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read sudo log: %v", err)
	}
	if strings.TrimSpace(string(logged)) != "-n true" {
		t.Fatalf("sudo should receive -n, got %q", string(logged))
	}
}

func readPIDFile(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid %q", string(raw))
	}
	return pid
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitProcessGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !processAlive(pid)
}

func TestShellExecCleansResidualForegroundChildren(t *testing.T) {
	registry := NewRegistry(nil)
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "child.pid")
	command := fmt.Sprintf("sleep 30 >/dev/null 2>&1 & echo $! > %s", pidPath)
	raw, _ := json.Marshal(map[string]string{"command": command})
	output, err := registry.ExecuteIn(context.Background(), "shell_exec", string(raw), ExecuteOptions{
		Cwd:     dir,
		IsOwner: true,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(output, "exit_code: 0") {
		t.Fatalf("unexpected output: %s", output)
	}
	pid := readPIDFile(t, pidPath)
	if !waitProcessGone(pid, 2*time.Second) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("residual foreground child %d should have been terminated", pid)
	}
}

func TestShellExecBackgroundExecutionPreservesResidualChildOnSuccess(t *testing.T) {
	registry := NewRegistry(nil)
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "child.pid")
	command := fmt.Sprintf("sleep 30 >/dev/null 2>&1 & echo $! > %s", pidPath)
	raw, _ := json.Marshal(map[string]string{"command": command})
	_, err := registry.ExecuteIn(WithBackgroundExecution(context.Background()), "shell_exec", string(raw), ExecuteOptions{
		Cwd:     dir,
		IsOwner: true,
	})
	if err != nil {
		t.Fatalf("execute background-context command: %v", err)
	}
	pid := readPIDFile(t, pidPath)
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	if !processAlive(pid) {
		t.Fatalf("background-context child %d should stay alive", pid)
	}
}

func TestShellExecOwnerYayGetsNonInteractiveSudoShim(t *testing.T) {
	registry := NewRegistry(nil)
	dir := t.TempDir()
	binDir := t.TempDir()
	logPath := filepath.Join(dir, "sudo.log")
	sudoScript := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$SUDO_LOG\"\nprintf 'fake-sudo-from-yay'\n"
	if err := os.WriteFile(filepath.Join(binDir, "sudo"), []byte(sudoScript), 0o755); err != nil {
		t.Fatalf("write fake sudo: %v", err)
	}
	yayScript := "#!/bin/sh\nif sudo true; then echo yay-ok; else echo yay-fail; exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(binDir, "yay"), []byte(yayScript), 0o755); err != nil {
		t.Fatalf("write fake yay: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SUDO_LOG", logPath)
	raw, _ := json.Marshal(map[string]string{"command": "yay -S dummy"})
	output, err := registry.ExecuteIn(context.Background(), "shell_exec", string(raw), ExecuteOptions{
		Cwd:     dir,
		IsOwner: true,
	})
	if err != nil {
		t.Fatalf("owner yay should be allowed: %v", err)
	}
	if !strings.Contains(output, "fake-sudo-from-yay") || !strings.Contains(output, "exit_code: 0") {
		t.Fatalf("unexpected yay output: %s", output)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read sudo log: %v", err)
	}
	if strings.TrimSpace(string(logged)) != "-n true" {
		t.Fatalf("yay internal sudo should receive -n, got %q", string(logged))
	}
}
