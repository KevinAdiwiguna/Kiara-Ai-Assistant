package tools

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

type safetyError struct {
	reason string
}

func (e *safetyError) Error() string {
	return "perintah diblokir: " + e.reason
}

var forkBombPattern = regexp.MustCompile(`:\s*\(\s*\)\s*\{[^}]*:\s*\|\s*:[^}]*&[^}]*\}`)

var dangerousRoots = map[string]bool{
	"/":      true,
	"/boot":  true,
	"/etc":   true,
	"/usr":   true,
	"/var":   true,
	"/home":  true,
	"/root":  true,
	"/bin":   true,
	"/sbin":  true,
	"/lib":   true,
	"/lib64": true,
	"/opt":   true,
	"/dev":   true,
	"/proc":  true,
	"/sys":   true,
	"/mnt":   true,
	"/media": true,
	"/run":   true,
}

var diskTools = map[string]bool{
	"fdisk":      true,
	"sfdisk":     true,
	"cfdisk":     true,
	"gdisk":      true,
	"sgdisk":     true,
	"parted":     true,
	"wipefs":     true,
	"mke2fs":     true,
	"mkswap":     true,
	"blkdiscard": true,
}

var interactiveTools = map[string]bool{
	"vim":    true,
	"nvim":   true,
	"vi":     true,
	"nano":   true,
	"emacs":  true,
	"less":   true,
	"more":   true,
	"top":    true,
	"htop":   true,
	"tmux":   true,
	"screen": true,
}

func checkCommandSafety(command string) error {
	if forkBombPattern.MatchString(command) {
		return &safetyError{reason: "pola fork bomb terdeteksi"}
	}

	for _, segment := range commandSegments(command) {
		executable, arguments := commandExecutable(segment)
		if executable == "" {
			continue
		}

		switch {
		case executable == "rm":
			if reason := inspectRemove(arguments); reason != "" {
				return &safetyError{reason: reason}
			}
		case executable == "dd":
			if reason := inspectDD(arguments); reason != "" {
				return &safetyError{reason: reason}
			}
		case strings.HasPrefix(executable, "mkfs"):
			return &safetyError{reason: "pembuatan filesystem dengan mkfs tidak diizinkan"}
		case diskTools[executable]:
			return &safetyError{reason: "operasi partisi atau perangkat penyimpanan tidak diizinkan"}
		case executable == "shutdown" || executable == "reboot" || executable == "poweroff" || executable == "halt":
			return &safetyError{reason: "perintah mematikan atau me-reboot sistem tidak diizinkan"}
		case executable == "systemctl" && systemPowerAction(arguments):
			return &safetyError{reason: "perintah mematikan atau me-reboot sistem tidak diizinkan"}
		case interactiveTools[executable]:
			return &safetyError{reason: fmt.Sprintf("program interaktif %s tidak diizinkan di shell_exec", executable)}
		case executable == "opencode" && !opencodeNonInteractive(arguments):
			return &safetyError{reason: "opencode interaktif tidak diizinkan di shell_exec; gunakan: opencode run \"<instruksi>\""}
		case isShell(executable):
			for index, argument := range arguments {
				if argument == "-c" && index+1 < len(arguments) {
					if err := checkCommandSafety(arguments[index+1]); err != nil {
						return err
					}
					break
				}
			}
		}
	}
	return nil
}

func commandSegments(command string) [][]string {
	var segments [][]string
	var current []string
	var word strings.Builder
	inWord := false

	flushWord := func() {
		if inWord {
			current = append(current, word.String())
			word.Reset()
			inWord = false
		}
	}
	flushSegment := func() {
		flushWord()
		if len(current) > 0 {
			segments = append(segments, current)
			current = nil
		}
	}

	for index := 0; index < len(command); index++ {
		char := command[index]
		switch char {
		case '\'', '"':
			quote := char
			inWord = true
			index++
			for ; index < len(command); index++ {
				inner := command[index]
				if quote == '"' && inner == '\\' && index+1 < len(command) {
					index++
					word.WriteByte(command[index])
					continue
				}
				if inner == quote {
					break
				}
				word.WriteByte(inner)
			}
		case '\\':
			inWord = true
			if index+1 < len(command) {
				index++
				word.WriteByte(command[index])
			} else {
				word.WriteByte('\\')
			}
		case ' ', '\t', '\r':
			flushWord()
		case ';', '\n', '&', '|', '(', ')', '{', '}', '`':
			flushSegment()
			if (char == '&' || char == '|') && index+1 < len(command) && command[index+1] == char {
				index++
			}
		default:
			inWord = true
			word.WriteByte(char)
		}
	}
	flushSegment()
	return segments
}

var commandWrappers = map[string]bool{
	"sudo":    true,
	"doas":    true,
	"env":     true,
	"command": true,
	"builtin": true,
	"exec":    true,
	"nohup":   true,
	"setsid":  true,
	"time":    true,
	"nice":    true,
	"ionice":  true,
	"stdbuf":  true,
	"timeout": true,
	"xargs":   true,
	"chroot":  true,
	"strace":  true,
}

func commandExecutable(tokens []string) (string, []string) {
	index := 0
	for index < len(tokens) {
		token := tokens[index]
		if token == "" || isAssignment(token) {
			index++
			continue
		}

		base := strings.ToLower(filepath.Base(token))
		if !commandWrappers[base] {
			return base, tokens[index+1:]
		}
		index++

		for index < len(tokens) {
			option := tokens[index]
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
	return "", nil
}

func wrapperOptionTakesValue(wrapper, option string) bool {
	valueOptions := map[string]map[string]bool{
		"sudo":    {"-u": true, "-g": true, "-C": true, "-p": true, "-h": true, "-r": true, "-t": true, "-U": true, "-T": true},
		"env":     {"-u": true, "-C": true},
		"timeout": {"-s": true, "-k": true},
		"nice":    {"-n": true},
		"ionice":  {"-c": true, "-n": true, "-p": true},
		"stdbuf":  {"-i": true, "-o": true, "-e": true},
		"xargs":   {"-I": true, "-L": true, "-n": true, "-P": true, "-s": true, "-d": true, "-a": true, "-E": true},
		"chroot":  {"--userspec": true, "--groups": true},
		"strace":  {"-e": true, "-o": true, "-p": true, "-s": true},
	}
	return valueOptions[wrapper][option]
}

func isAssignment(token string) bool {
	separator := strings.IndexByte(token, '=')
	if separator <= 0 {
		return false
	}
	for index, char := range token[:separator] {
		switch {
		case char == '_':
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case index > 0 && char >= '0' && char <= '9':
		default:
			return false
		}
	}
	return true
}

func opencodeNonInteractive(arguments []string) bool {
	if len(arguments) == 0 {
		return false
	}
	switch strings.ToLower(arguments[0]) {
	case "run", "version", "help", "--version", "--help":
		return true
	default:
		return false
	}
}

func isShell(executable string) bool {
	switch executable {
	case "sh", "bash", "zsh", "dash", "ksh", "fish":
		return true
	default:
		return false
	}
}

func inspectRemove(arguments []string) string {
	recursive := false
	force := false
	endOfOptions := false
	var targets []string

	for _, argument := range arguments {
		if !endOfOptions && argument == "--" {
			endOfOptions = true
			continue
		}
		if !endOfOptions && strings.HasPrefix(argument, "--") {
			switch argument {
			case "--recursive":
				recursive = true
			case "--force":
				force = true
			}
			continue
		}
		if !endOfOptions && strings.HasPrefix(argument, "-") && argument != "-" {
			for _, flag := range argument[1:] {
				if flag == 'r' || flag == 'R' {
					recursive = true
				}
				if flag == 'f' {
					force = true
				}
			}
			continue
		}
		targets = append(targets, argument)
	}

	if !recursive || !force {
		return ""
	}
	for _, target := range targets {
		if dangerousRemoveTarget(target) {
			return fmt.Sprintf("rm recursive-force pada target berisiko %q tidak diizinkan", target)
		}
	}
	return ""
}

func dangerousRemoveTarget(target string) bool {
	value := filepath.Clean(strings.TrimSpace(target))
	if value == "" || value == "." {
		return value == "."
	}
	if value == "/*" || value == "~/*" || value == "$HOME/*" || value == "${HOME}/*" || value == "*" {
		return true
	}
	switch value {
	case "/", "~", "$HOME", "${HOME}", "..":
		return true
	}

	base := strings.TrimSuffix(value, "/*")
	if dangerousRoots[base] {
		return true
	}
	if strings.HasPrefix(value, "/home/") {
		remainder := strings.TrimPrefix(value, "/home/")
		if remainder != "" && !strings.Contains(remainder, "/") {
			return true
		}
	}
	return false
}

func inspectDD(arguments []string) string {
	sawNull := false
	for _, argument := range arguments {
		if !strings.HasPrefix(argument, "of=") {
			continue
		}
		target := strings.TrimPrefix(argument, "of=")
		if target == "/dev/null" {
			sawNull = true
			continue
		}
		return fmt.Sprintf("dd dengan target %q tidak diizinkan", target)
	}
	if sawNull {
		return ""
	}
	return "perintah dd tidak diizinkan"
}

func systemPowerAction(arguments []string) bool {
	for _, argument := range arguments {
		if strings.HasPrefix(argument, "-") {
			continue
		}
		switch argument {
		case "poweroff", "reboot", "halt", "kexec", "soft-reboot":
			return true
		default:
			return false
		}
	}
	return false
}
