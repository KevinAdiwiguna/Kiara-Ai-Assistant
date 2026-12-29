package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/minecraft"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const (
	minecraftActionTimeout = 90 * time.Second
	minecraftMaxTextLength = 180
)

var (
	minecraftPlayerPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	minecraftItemPattern   = regexp.MustCompile(`^[a-z0-9_.:-]{1,64}$`)
)

func minecraftIntegrationEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("MINECRAFT_ENABLED")))
	if raw == "false" || raw == "0" || raw == "no" || raw == "off" {
		return false
	}
	if raw == "true" || raw == "1" || raw == "yes" || raw == "on" {
		return true
	}
	return strings.TrimSpace(os.Getenv("MINECRAFT_RCON_PASSWORD")) != ""
}

func newMinecraftRCONClientFromEnv() *minecraft.Client {
	host := strings.TrimSpace(os.Getenv("MINECRAFT_RCON_HOST"))
	if host == "" {
		host = "127.0.0.1"
	}
	port := strings.TrimSpace(os.Getenv("MINECRAFT_RCON_PORT"))
	if port == "" {
		port = "25575"
	}
	password := os.Getenv("MINECRAFT_RCON_PASSWORD")
	if strings.TrimSpace(password) == "" {
		return nil
	}
	return minecraft.NewClient(net.JoinHostPort(host, port), password, 8*time.Second)
}

type minecraftAdminArguments struct {
	Action  string   `json:"action"`
	Player  string   `json:"player"`
	Target  string   `json:"target"`
	Reason  string   `json:"reason"`
	Item    string   `json:"item"`
	Count   int      `json:"count"`
	X       *float64 `json:"x"`
	Y       *float64 `json:"y"`
	Z       *float64 `json:"z"`
	Value   string   `json:"value"`
	Message string   `json:"message"`
}

func cleanMinecraftText(raw string, limit int) string {
	cleaned := strings.Map(func(char rune) rune {
		if char == '\n' || char == '\r' || char == '\t' {
			return ' '
		}
		if char < 32 || char == 127 {
			return -1
		}
		return char
	}, raw)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if limit > 0 && len(runes) > limit {
		cleaned = string(runes[:limit])
	}
	return strings.TrimSpace(cleaned)
}

func validateMinecraftPlayer(raw string) (string, error) {
	player := strings.TrimSpace(raw)
	if !minecraftPlayerPattern.MatchString(player) {
		return "", errors.New("nama pemain Minecraft tidak valid (1-16 huruf, angka, underscore)")
	}
	return player, nil
}

func buildMinecraftAdminCommand(rawArguments string) (string, error) {
	var args minecraftAdminArguments
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawArguments)), &args); err != nil {
		return "", fmt.Errorf("argumen minecraft_ctl tidak valid: %w", err)
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	switch action {
	case "status", "list_players":
		return "list", nil
	case "whitelist_list":
		return "whitelist list", nil
	case "whitelist_add":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		return "whitelist add " + player, nil
	case "whitelist_remove":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		return "whitelist remove " + player, nil
	case "kick", "ban":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		command := action + " " + player
		if reason := cleanMinecraftText(args.Reason, minecraftMaxTextLength); reason != "" {
			command += " " + reason
		}
		return command, nil
	case "pardon", "op", "deop":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		return action + " " + player, nil
	case "tp":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		if target := strings.TrimSpace(args.Target); target != "" {
			targetPlayer, targetErr := validateMinecraftPlayer(target)
			if targetErr != nil {
				return "", targetErr
			}
			return "tp " + player + " " + targetPlayer, nil
		}
		if args.X == nil || args.Y == nil || args.Z == nil {
			return "", errors.New("tp butuh target pemain atau koordinat x,y,z")
		}
		for _, coordinate := range []float64{*args.X, *args.Y, *args.Z} {
			if math.IsNaN(coordinate) || math.IsInf(coordinate, 0) || math.Abs(coordinate) > 30000000 {
				return "", errors.New("koordinat tp tidak valid")
			}
		}
		return fmt.Sprintf("tp %s %s %s %s", player,
			strconv.FormatFloat(*args.X, 'f', -1, 64),
			strconv.FormatFloat(*args.Y, 'f', -1, 64),
			strconv.FormatFloat(*args.Z, 'f', -1, 64)), nil
	case "give":
		player, err := validateMinecraftPlayer(args.Player)
		if err != nil {
			return "", err
		}
		item := strings.ToLower(strings.TrimSpace(args.Item))
		if !minecraftItemPattern.MatchString(item) {
			return "", errors.New("nama item Minecraft tidak valid")
		}
		count := args.Count
		if count <= 0 {
			count = 1
		}
		if count > 6400 {
			return "", errors.New("jumlah item maksimal 6400")
		}
		return fmt.Sprintf("give %s %s %d", player, item, count), nil
	case "time_set":
		value := strings.ToLower(strings.TrimSpace(args.Value))
		switch value {
		case "day", "noon", "night", "midnight":
		default:
			number, err := strconv.Atoi(value)
			if err != nil || number < 0 || number > 24000 {
				return "", errors.New("value time_set harus day/noon/night/midnight atau angka 0-24000")
			}
		}
		return "time set " + value, nil
	case "weather":
		value := strings.ToLower(strings.TrimSpace(args.Value))
		switch value {
		case "clear", "rain", "thunder":
			return "weather " + value, nil
		default:
			return "", errors.New("value weather harus clear, rain, atau thunder")
		}
	case "broadcast":
		message := cleanMinecraftText(args.Message, minecraftMaxTextLength)
		if message == "" {
			return "", errors.New("message wajib diisi untuk broadcast")
		}
		payload, err := json.Marshal(map[string]any{"text": message})
		if err != nil {
			return "", err
		}
		return "tellraw @a " + string(payload), nil
	case "save":
		return "save-all", nil
	default:
		return "", fmt.Errorf("action minecraft_ctl tidak dikenal: %q", args.Action)
	}
}

func (s *Service) minecraftAdmin(ctx context.Context, rawArguments string, options tools.ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool minecraft_ctl hanya tersedia untuk Owner")
	}
	command, err := buildMinecraftAdminCommand(rawArguments)
	if err != nil {
		return "", err
	}
	if s.minecraftRcon == nil {
		return "", errors.New("RCON Minecraft belum dikonfigurasi (MINECRAFT_RCON_PASSWORD)")
	}
	output, err := s.minecraftRcon.Command(ctx, command)
	if err != nil {
		return "", fmt.Errorf("perintah RCON gagal: %w", err)
	}
	if strings.TrimSpace(output) == "" {
		return "Perintah Minecraft dijalankan.", nil
	}
	return output, nil
}

func (s *Service) dispatchMinecraftAction(ctx context.Context, rawArguments string, options tools.ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool minecraft_act hanya tersedia untuk Owner")
	}
	requestID := fmt.Sprintf("mc-%d-%d", time.Now().UnixNano(), s.minecraftSeq.Add(1))
	pending := make(chan ipc.MinecraftActionResult, 1)
	s.minecraftMu.Lock()
	s.minecraftPending[requestID] = pending
	s.minecraftMu.Unlock()
	defer func() {
		s.minecraftMu.Lock()
		delete(s.minecraftPending, requestID)
		s.minecraftMu.Unlock()
	}()

	s.broadcast(ipc.TypeMinecraftAction, ipc.MinecraftActionCommand{
		RequestID: requestID,
		Arguments: rawArguments,
	})

	timer := time.NewTimer(minecraftActionTimeout)
	defer timer.Stop()
	select {
	case result := <-pending:
		if !result.OK {
			message := strings.TrimSpace(result.Error)
			if message == "" {
				message = "aksi Minecraft gagal dijalankan"
			}
			return "", errors.New(message)
		}
		return strings.TrimSpace(result.Output), nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-timer.C:
		return "", errors.New("bot Minecraft tidak merespons aksi (pastikan bot Kiara online)")
	}
}

func (s *Service) resolveMinecraftActionResult(result ipc.MinecraftActionResult) {
	s.minecraftMu.Lock()
	pending := s.minecraftPending[result.RequestID]
	s.minecraftMu.Unlock()
	if pending == nil {
		return
	}
	select {
	case pending <- result:
	default:
	}
}

func logMinecraftIntegration(rcon *minecraft.Client) {
	log.Printf("daemon: Minecraft integration aktif (rcon=%t, action bridge=ya)", rcon != nil)
}
