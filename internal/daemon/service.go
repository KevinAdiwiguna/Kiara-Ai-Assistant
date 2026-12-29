package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/mcp"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/minecraft"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

const sessionListLimit = 100

type Service struct {
	cfg              *config.Store
	mem              *memory.Store
	profile          *memory.ProfileStore
	visual           *memory.VisualStore
	llm              *llm.Client
	registry         *tools.Registry
	voice            *voice.Engine
	socket           string
	version          string
	startedAt        time.Time
	broadcast        func(typ string, payload any)
	musicMu          sync.Mutex
	musicPending     map[string]chan ipc.DiscordMusicResult
	musicSeq         atomic.Uint64
	background       *backgroundState
	summary          *summaryWorker
	character        *CharacterStore
	characterWorker  *characterWorker
	localNode        *localNodeClient
	minecraftRcon    *minecraft.Client
	minecraftMu      sync.Mutex
	minecraftPending map[string]chan ipc.MinecraftActionResult
	minecraftSeq     atomic.Uint64
}

func NewService(ctx context.Context, database *sql.DB, socket, buildVersion string) (*Service, error) {
	cfg := config.NewStore(database)
	if err := cfg.Seed(ctx); err != nil {
		return nil, err
	}

	mem := memory.NewStore(database)
	profile := memory.NewProfileStore(memory.MemoryFilePath())
	visual := memory.NewVisualStore(database, memory.VisualMemoryDir())
	registry := tools.NewRegistry(mem)
	registry.SetProfileStore(profile)
	registry.SetVisualMemory(visual)
	service := &Service{
		cfg:              cfg,
		mem:              mem,
		profile:          profile,
		visual:           visual,
		llm:              llm.NewClient(),
		registry:         registry,
		voice:            voice.NewEngine(),
		socket:           socket,
		version:          buildVersion,
		startedAt:        time.Now(),
		broadcast:        func(string, any) {},
		musicPending:     make(map[string]chan ipc.DiscordMusicResult),
		minecraftPending: make(map[string]chan ipc.MinecraftActionResult),
		background:       newBackgroundState(),
	}
	service.character = NewCharacterStore(database)
	service.summary = newSummaryWorker(service)
	service.characterWorker = newCharacterWorker(service)
	service.localNode = newLocalNodeClientFromEnv()
	if service.localNode != nil {
		if service.localNode.ShouldRoute("mcp_list_tools") {
			registry.SetMCP(&localNodeMCPManager{client: service.localNode})
		}
		log.Printf("daemon: local node aktif di %s (%d tool diarahkan)", service.localNode.baseURL, len(service.localNode.tools))
	}
	if minecraftIntegrationEnabled() {
		service.minecraftRcon = newMinecraftRCONClientFromEnv()
		registry.SetMinecraftAdmin(service.minecraftAdmin)
		registry.SetMinecraftAction(service.dispatchMinecraftAction)
		logMinecraftIntegration(service.minecraftRcon)
	}
	registry.SetVoiceCommand(service.dispatchDiscordVoice)
	registry.SetMusicCommand(service.dispatchMusicCommand)
	registry.SetVisionAnalyzer(service.analyzeVision)
	registry.SetBackgroundStatus(service.backgroundStatus)
	return service, nil
}

func (s *Service) SetBroadcast(broadcast func(typ string, payload any)) {
	if broadcast != nil {
		s.broadcast = broadcast
	}
}

func (s *Service) EnableMCP(ctx context.Context) error {
	logger := log.New(os.Stderr, "mcp: ", log.LstdFlags)
	manager, err := mcp.Load(mcp.ConfigPath(), logger)
	if err != nil {
		return err
	}
	if manager == nil {
		return nil
	}
	manager.Start(ctx)
	s.registry.SetMCP(manager)
	return nil
}

func (s *Service) dispatchDiscordVoice(_ context.Context, command tools.VoiceCommand) error {
	s.broadcast(ipc.TypeDiscordVoice, ipc.DiscordVoiceCommand{
		Action:         command.Action,
		GuildID:        command.GuildID,
		TextChannelID:  command.TextChannelID,
		VoiceChannelID: command.VoiceChannelID,
	})
	return nil
}

func (s *Service) dispatchMusicCommand(ctx context.Context, command tools.MusicCommand) (tools.MusicResult, error) {
	requestID := fmt.Sprintf("music-%d-%d", time.Now().UnixNano(), s.musicSeq.Add(1))
	pending := make(chan ipc.DiscordMusicResult, 1)
	s.musicMu.Lock()
	s.musicPending[requestID] = pending
	s.musicMu.Unlock()
	defer func() {
		s.musicMu.Lock()
		delete(s.musicPending, requestID)
		s.musicMu.Unlock()
	}()

	s.broadcast(ipc.TypeDiscordMusic, ipc.DiscordMusicCommand{
		RequestID:      requestID,
		Action:         command.Action,
		GuildID:        command.GuildID,
		TextChannelID:  command.TextChannelID,
		VoiceChannelID: command.VoiceChannelID,
		UserID:         command.UserID,
		UserName:       command.UserName,
		Query:          command.Query,
		Level:          command.Level,
	})

	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	select {
	case result := <-pending:
		return tools.MusicResult{
			OK:      result.OK,
			Message: result.Message,
			Playing: result.Playing,
			Paused:  result.Paused,
			Volume:  result.Volume,
			Queue:   result.Queue,
		}, nil
	case <-ctx.Done():
		return tools.MusicResult{}, ctx.Err()
	case <-timer.C:
		return tools.MusicResult{}, errors.New("Discord bridge tidak merespons perintah musik")
	}
}

func (s *Service) resolveMusicResult(result ipc.DiscordMusicResult) {
	s.musicMu.Lock()
	pending := s.musicPending[result.RequestID]
	s.musicMu.Unlock()
	if pending == nil {
		return
	}
	select {
	case pending <- result:
	default:
	}
}

func (s *Service) Close() error {
	if s.characterWorker != nil {
		s.characterWorker.close()
	}
	if s.summary != nil {
		s.summary.close()
	}
	if s.background != nil {
		s.background.close()
	}
	s.registry.Close()
	return s.voice.Close()
}

func (s *Service) APIKeyConfigured(ctx context.Context) bool {
	return strings.TrimSpace(s.cfg.GetOr(ctx, config.KeyLLMAPIKey, "")) != ""
}

func (s *Service) Handle(ctx context.Context, conn *ipc.Conn, msg ipc.Message) error {
	switch msg.Type {
	case ipc.TypeHello:
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.HelloResult{
			ClientID: conn.ID(),
			Version:  s.version,
			Socket:   s.socket,
			PID:      os.Getpid(),
		})

	case ipc.TypePing:
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.PingResult{
			Version: s.version,
			Uptime:  time.Since(s.startedAt).Round(time.Second).String(),
		})

	case ipc.TypeChat:
		var request ipc.ChatRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.chat(ctx, conn, msg.ID, request)

	case ipc.TypeMusicResult:
		var result ipc.DiscordMusicResult
		if err := msg.Decode(&result); err != nil {
			return err
		}
		s.resolveMusicResult(result)
		return conn.Reply(msg.ID, ipc.TypeResult, map[string]bool{"received": true})

	case ipc.TypeMinecraftResult:
		var result ipc.MinecraftActionResult
		if err := msg.Decode(&result); err != nil {
			return err
		}
		s.resolveMinecraftActionResult(result)
		return conn.Reply(msg.ID, ipc.TypeResult, map[string]bool{"received": true})

	case ipc.TypeConfigGet:
		var request ipc.ConfigGetRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		entries, err := s.cfg.Entries(ctx, request.Keys)
		if err != nil {
			return err
		}
		if request.Reveal {
			return conn.Reply(msg.ID, ipc.TypeResult, ipc.ConfigList{Entries: entries})
		}
		masked := make([]config.Entry, 0, len(entries))
		for _, entry := range entries {
			entry.Value = config.Mask(entry.Key, entry.Value)
			masked = append(masked, entry)
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.ConfigList{Entries: masked})

	case ipc.TypeConfigSet:
		var request ipc.ConfigSetRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.setConfig(ctx, conn, msg.ID, request)

	case ipc.TypePersonaGet:
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.Persona{Text: s.cfg.Persona(ctx)})

	case ipc.TypePersonaSet:
		var request ipc.PersonaSetRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.setPersona(ctx, conn, msg.ID, request.Text)

	case ipc.TypeCharacterGet:
		if s.character == nil {
			return errors.New("character store belum dikonfigurasi")
		}
		state, err := s.character.Get(ctx)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, characterIPCState(state))

	case ipc.TypeCharacterSetMood:
		var request ipc.CharacterSetMoodRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.setCharacterMood(ctx, conn, msg.ID, request)

	case ipc.TypeCharacterReset:
		if s.character == nil {
			return errors.New("character store belum dikonfigurasi")
		}
		state, err := s.character.Reset(ctx)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, characterIPCState(state))

	case ipc.TypeSessionsList:
		sessions, err := s.mem.Sessions(ctx, sessionListLimit)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionsPayload{Sessions: sessions})

	case ipc.TypeSessionOpen:
		var request ipc.SessionOpenRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		cwd, err := normalizeCwd(request.Cwd)
		if err != nil {
			return err
		}
		session, err := s.mem.OpenForCwd(ctx, cwd, sourceOrDefault(request.Source))
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionPayload{Session: session})

	case ipc.TypeSessionNew:
		var request ipc.SessionNewRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		cwd, err := normalizeCwd(request.Cwd)
		if err != nil {
			return err
		}
		session, err := s.mem.CreateSession(ctx, request.Name, cwd, sourceOrDefault(request.Source))
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionPayload{Session: session})

	case ipc.TypeSessionSwitch:
		var request ipc.SessionRef
		if err := msg.Decode(&request); err != nil {
			return err
		}
		session, err := s.mem.ResolveSession(ctx, request.SessionID)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionPayload{Session: session})

	case ipc.TypeSessionClear:
		var request ipc.SessionRef
		if err := msg.Decode(&request); err != nil {
			return err
		}
		session, err := s.mem.ResolveSession(ctx, request.SessionID)
		if err != nil {
			return err
		}
		removed, err := s.mem.ClearMessages(ctx, session.ID)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionClearResult{
			SessionID: session.ID,
			Removed:   removed,
		})

	case ipc.TypeSessionDelete:
		var request ipc.SessionRef
		if err := msg.Decode(&request); err != nil {
			return err
		}
		session, err := s.mem.ResolveSession(ctx, request.SessionID)
		if err != nil {
			return err
		}
		removed, err := s.mem.DeleteSession(ctx, session.ID)
		if err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, ipc.SessionDeleteResult{
			SessionID: session.ID,
			Removed:   removed,
		})

	case ipc.TypeTranscribeAudio:
		var request ipc.TranscribeRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.transcribeAudio(ctx, conn, msg.ID, request)

	case ipc.TypeSynthesizeSpeech:
		var request ipc.SpeechRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return s.synthesizeSpeech(ctx, conn, msg.ID, request)

	case ipc.TypeBackgroundList:
		var request ipc.BackgroundListRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, s.listBackgroundTasks(request))

	case ipc.TypeBackgroundAck:
		var request ipc.BackgroundAckRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		return conn.Reply(msg.ID, ipc.TypeResult, s.ackBackgroundTasks(request))

	case ipc.TypeBackgroundCancel:
		var request ipc.BackgroundCancelRequest
		if err := msg.Decode(&request); err != nil {
			return err
		}
		if strings.TrimSpace(request.JobID) == "" && strings.TrimSpace(request.SessionID) == "" {
			return errors.New("job_id atau session_id wajib diisi")
		}
		return conn.Reply(msg.ID, ipc.TypeResult, s.cancelBackgroundTasks(request))

	default:
		return fmt.Errorf("unsupported request type %q", msg.Type)
	}
}

func (s *Service) setConfig(ctx context.Context, conn *ipc.Conn, id string, request ipc.ConfigSetRequest) error {
	key := strings.TrimSpace(request.Key)
	if key == "" {
		return errors.New("config key is required")
	}
	entry, err := s.cfg.Set(ctx, key, request.Value)
	if err != nil {
		return err
	}

	s.broadcast(ipc.TypeConfigUpdate, ipc.ConfigUpdated{
		Key:       entry.Key,
		Sensitive: entry.Sensitive,
		Origin:    conn.ID(),
	})

	entry.Value = config.Mask(entry.Key, entry.Value)
	return conn.Reply(id, ipc.TypeResult, ipc.ConfigEntry{Entry: entry})
}

func characterIPCState(state CharacterState) ipc.CharacterState {
	return ipc.CharacterState{
		Scope:         state.Scope,
		Mood:          state.Mood,
		MoodReason:    state.MoodReason,
		Closeness:     state.Closeness,
		RunningJokes:  append([]string{}, state.RunningJokes...),
		LearnedStyle:  append([]string{}, state.LearnedStyle...),
		MoodUpdatedAt: formatCharacterIPCTime(state.MoodUpdatedAt),
		UpdatedAt:     formatCharacterIPCTime(state.UpdatedAt),
	}
}

func formatCharacterIPCTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func (s *Service) setCharacterMood(ctx context.Context, conn *ipc.Conn, id string, request ipc.CharacterSetMoodRequest) error {
	if s.character == nil {
		return errors.New("character store belum dikonfigurasi")
	}
	mood := normalizeCharacterMood(request.Mood)
	if mood == "" {
		return fmt.Errorf(
			"mood tidak valid: %q. Pilihan: netral, santai, usil, serius, fokus, bete_ringan",
			strings.TrimSpace(request.Mood),
		)
	}
	reason := request.MoodReason
	state, err := s.character.ApplyUpdate(ctx, CharacterUpdate{
		Mood:       &mood,
		MoodReason: &reason,
	}, time.Now())
	if err != nil {
		return err
	}
	return conn.Reply(id, ipc.TypeResult, characterIPCState(state))
}

func (s *Service) setPersona(ctx context.Context, conn *ipc.Conn, id, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("persona text is required")
	}
	entry, err := s.cfg.Set(ctx, config.KeySystemPersona, text)
	if err != nil {
		return err
	}

	s.broadcast(ipc.TypeConfigUpdate, ipc.ConfigUpdated{
		Key:    entry.Key,
		Origin: conn.ID(),
	})
	return conn.Reply(id, ipc.TypeResult, ipc.Persona{Text: text})
}

func normalizeCwd(cwd string) (string, error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		current, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve working directory: %w", err)
		}
		cwd = current
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	return filepath.Clean(absolute), nil
}

func sourceOrDefault(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return "cli"
	}
	return source
}
