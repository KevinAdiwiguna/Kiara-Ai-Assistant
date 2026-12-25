package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	defaultExecTimeout = 15 * time.Second
	maxExecTimeout     = 15 * time.Second
)

type execArguments struct {
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Background     bool   `json:"background,omitempty"`
}

type backgroundExecutionKey struct{}

// WithBackgroundExecution marks a context as an already-scheduled background job.
// Susunan child process yang ditinggalkan setelah command sukses tidak dibersihkan
// paksa, sedangkan foreground shell_exec selalu membersihkan sisa process group.
func WithBackgroundExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundExecutionKey{}, true)
}

func isBackgroundExecution(ctx context.Context) bool {
	value, _ := ctx.Value(backgroundExecutionKey{}).(bool)
	return value
}

func cleanupResidualProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	err := syscall.Kill(-pid, syscall.SIGTERM)
	if errors.Is(err, syscall.ESRCH) {
		return
	}
	if err != nil {
		return
	}
	deadline := time.Now().Add(150 * time.Millisecond)
	for time.Now().Before(deadline) {
		if checkErr := syscall.Kill(-pid, 0); errors.Is(checkErr, syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

var privilegeEscalationCommands = map[string]bool{
	"sudo":     true,
	"sudoedit": true,
	"pkexec":   true,
	"su":       true,
}

func containsPrivilegeEscalation(command string) bool {
	return scanPrivilegeEscalation(command, 0)
}

func scanPrivilegeEscalation(command string, depth int) bool {
	if depth > 5 {
		return false
	}
	for _, segment := range commandSegments(command) {
		if segmentInvokesPrivilegeEscalation(segment) {
			return true
		}
		executable, arguments := commandExecutable(segment)
		if isShell(executable) {
			for index, argument := range arguments {
				if argument == "-c" && index+1 < len(arguments) {
					if scanPrivilegeEscalation(arguments[index+1], depth+1) {
						return true
					}
					break
				}
			}
		}
	}
	return false
}

func segmentInvokesPrivilegeEscalation(tokens []string) bool {
	index := 0
	for index < len(tokens) {
		token := tokens[index]
		if token == "" || isAssignment(token) {
			index++
			continue
		}
		base := strings.ToLower(filepath.Base(token))
		if privilegeEscalationCommands[base] {
			return true
		}
		if !commandWrappers[base] {
			return false
		}
		index++
		for index < len(tokens) {
			option := tokens[index]
			if option == "" {
				index++
				continue
			}
			if option == "--" {
				index++
				break
			}
			if !strings.HasPrefix(option, "-") || option == "-" {
				break
			}
			index++
			if wrapperOptionTakesValue(base, option) && index < len(tokens) {
				index++
			}
		}
		switch base {
		case "timeout", "chroot":
			if index < len(tokens) {
				index++
			}
		}
	}
	return false
}

func commandInvokesExecutable(command, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, segment := range commandSegments(command) {
		executable, _ := commandExecutable(segment)
		if executable == target {
			return true
		}
	}
	return false
}

func withPathEnv(env []string, pathValue string) []string {
	result := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			continue
		}
		result = append(result, entry)
	}
	return append(result, "PATH="+pathValue)
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func prepareSudoShim() (string, error) {
	sudoPath, err := exec.LookPath("sudo")
	if err != nil || strings.TrimSpace(sudoPath) == "" {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "kiara-sudo-*")
	if err != nil {
		return "", err
	}
	quoted := shellSingleQuote(sudoPath)
	script := "#!/bin/sh\n" +
		"case \" $* \" in\n" +
		"  *\" -n \"*|*\" --non-interactive \"*) exec " + quoted + " \"$@\" ;;\n" +
		"  *) exec " + quoted + " -n \"$@\" ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func (r *Registry) shellExec(ctx context.Context, rawArguments, cwd string, isOwner bool) (string, error) {
	var arguments execArguments
	if err := decodeArguments(rawArguments, &arguments); err != nil {
		return "", err
	}

	commandText := strings.TrimSpace(arguments.Command)
	if commandText == "" {
		return "", errors.New("command wajib diisi")
	}
	privilegeEscalation := containsPrivilegeEscalation(commandText)
	if privilegeEscalation && !isOwner {
		return "", errors.New("Akses sudo hanya diizinkan untuk Owner.")
	}
	if err := checkCommandSafety(commandText); err != nil {
		return "", err
	}
	sudoShimDir := ""
	if isOwner && (privilegeEscalation || commandInvokesExecutable(commandText, "yay")) {
		if dir, err := prepareSudoShim(); err == nil {
			sudoShimDir = dir
		}
	}
	defer func() {
		if sudoShimDir != "" {
			_ = os.RemoveAll(sudoShimDir)
		}
	}()

	timeout := defaultExecTimeout
	if arguments.TimeoutSeconds > 0 {
		requested := time.Duration(arguments.TimeoutSeconds) * time.Second
		if requested > maxExecTimeout {
			timeout = maxExecTimeout
		} else {
			timeout = requested
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	output := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(execCtx, "sh", "-c", commandText)
	command.Stdout = output
	command.Stderr = output
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	if sudoShimDir != "" {
		currentPath := os.Getenv("PATH")
		if currentPath == "" {
			command.Env = withPathEnv(os.Environ(), sudoShimDir)
		} else {
			command.Env = withPathEnv(os.Environ(), sudoShimDir+string(os.PathListSeparator)+currentPath)
		}
	}
	if cwd != "" {
		command.Dir = cwd
	}

	started := time.Now()
	runErr := command.Run()
	elapsed := time.Since(started).Round(time.Millisecond)
	if command.Process != nil {
		preserveChildren := isBackgroundExecution(ctx) && execCtx.Err() == nil && runErr == nil
		if !preserveChildren {
			cleanupResidualProcessGroup(command.Process.Pid)
		}
	}

	rendered := output.String()
	if output.Truncated() {
		rendered += "\n… (output dipotong)"
	}

	if execCtx.Err() == context.DeadlineExceeded {
		return truncateRunes(fmt.Sprintf(
			"timeout: perintah dihentikan setelah %s\nexit_code: -1\nduration: %s\noutput:\n%s",
			timeout, elapsed, outputOrPlaceholder(rendered),
		), maxShellOutputRunes), nil
	}
	if execCtx.Err() != nil {
		return "", execCtx.Err()
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return "", fmt.Errorf("tidak bisa menjalankan perintah: %w", runErr)
		}
	}

	return truncateRunes(fmt.Sprintf(
		"exit_code: %d\nduration: %s\noutput:\n%s",
		exitCode, elapsed, outputOrPlaceholder(rendered),
	), maxShellOutputRunes), nil
}
