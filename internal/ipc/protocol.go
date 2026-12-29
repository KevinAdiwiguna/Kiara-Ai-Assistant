package ipc

import (
	"encoding/json"
	"fmt"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

const (
	TypeHello            = "hello"
	TypePing             = "ping"
	TypeChat             = "chat"
	TypeChatDelta        = "chat_delta"
	TypeChatTool         = "chat_tool"
	TypeChatProgress     = "chat_progress"
	TypeConfigGet        = "config_get"
	TypeConfigSet        = "config_set"
	TypeConfigUpdate     = "config_updated"
	TypeCharacterGet     = "character_get"
	TypeCharacterSetMood = "character_set_mood"
	TypeCharacterReset   = "character_reset"
	TypeCancel           = "cancel"
	TypeDiscordVoice     = "discord_voice_command"
	TypeDiscordMusic     = "discord_music_command"
	TypeMusicResult      = "music_result"
	TypeMinecraftAction  = "minecraft_action"
	TypeMinecraftResult  = "minecraft_action_result"
	TypePersonaGet       = "persona_get"
	TypePersonaSet       = "persona_set"
	TypeSessionsList     = "sessions_list"
	TypeSessionOpen      = "session_open"
	TypeSessionNew       = "session_new"
	TypeSessionSwitch    = "session_switch"
	TypeSessionClear     = "session_clear"
	TypeSessionDelete    = "session_delete"
	TypeTranscribeAudio  = "transcribe_audio"
	TypeSynthesizeSpeech = "synthesize_speech"
	TypeBackgroundTask   = "background_task"
	TypeBackgroundList   = "background_list"
	TypeBackgroundCancel = "background_cancel"
	TypeBackgroundAck    = "background_ack"
	TypeResult           = "result"
	TypeError            = "error"
)

type Message struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func (m Message) Decode(target any) error {
	if len(m.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(m.Payload, target); err != nil {
		return fmt.Errorf("decode %s payload: %w", m.Type, err)
	}
	return nil
}

type HelloResult struct {
	ClientID string `json:"client_id"`
	Version  string `json:"version"`
	Socket   string `json:"socket"`
	PID      int    `json:"pid"`
}

type PingResult struct {
	Version string `json:"version"`
	Uptime  string `json:"uptime"`
	Clients int    `json:"clients"`
}

type ChatRequest struct {
	SessionID              string          `json:"session_id"`
	Content                string          `json:"content"`
	UserID                 string          `json:"user_id,omitempty"`
	UserName               string          `json:"user_name,omitempty"`
	IsOwner                bool            `json:"is_owner"`
	IsDirectMention        bool            `json:"is_direct_mention"`
	LastInteractedUserID   string          `json:"last_interacted_user_id,omitempty"`
	LastInteractedUserName string          `json:"last_interacted_user_name,omitempty"`
	IsContinuation         bool            `json:"is_continuation"`
	AvailableSFX           []string        `json:"available_sfx,omitempty"`
	RecentTranscripts      []string        `json:"recent_transcripts,omitempty"`
	SystemHint             string          `json:"system_hint,omitempty"`
	DiscordContext         *DiscordContext `json:"discord_context,omitempty"`
	Origin                 string          `json:"origin,omitempty"`
	ReasoningEffort        string          `json:"reasoning_effort,omitempty"`
}

type DiscordContext struct {
	GuildID            string `json:"guild_id"`
	ChannelID          string `json:"channel_id"`
	UserVoiceChannelID string `json:"user_voice_channel_id"`
}

type DiscordVoiceCommand struct {
	Action         string `json:"action"`
	GuildID        string `json:"guild_id"`
	TextChannelID  string `json:"text_channel_id"`
	VoiceChannelID string `json:"voice_channel_id"`
}

type DiscordMusicCommand struct {
	RequestID      string `json:"request_id"`
	Action         string `json:"action"`
	GuildID        string `json:"guild_id"`
	TextChannelID  string `json:"text_channel_id"`
	VoiceChannelID string `json:"voice_channel_id"`
	UserID         string `json:"user_id,omitempty"`
	UserName       string `json:"user_name,omitempty"`
	Query          string `json:"query,omitempty"`
	Level          int    `json:"level,omitempty"`
}

type DiscordMusicResult struct {
	RequestID string   `json:"request_id"`
	OK        bool     `json:"ok"`
	Message   string   `json:"message"`
	Playing   string   `json:"playing,omitempty"`
	Paused    bool     `json:"paused,omitempty"`
	Volume    int      `json:"volume,omitempty"`
	Queue     []string `json:"queue,omitempty"`
}

type MinecraftActionCommand struct {
	RequestID string `json:"request_id"`
	Arguments string `json:"arguments"`
}

type MinecraftActionResult struct {
	RequestID string `json:"request_id"`
	OK        bool   `json:"ok"`
	Output    string `json:"output,omitempty"`
	Error     string `json:"error,omitempty"`
}

type ChatDelta struct {
	Content string `json:"content"`
}

type ChatProgress struct {
	Step    int    `json:"step"`
	Message string `json:"message"`
}

type ChatTool struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ChatResult struct {
	SessionID   string `json:"session_id"`
	MessageID   int64  `json:"message_id"`
	Content     string `json:"content"`
	Notice      bool   `json:"notice,omitempty"`
	Silent      bool   `json:"silent,omitempty"`
	TextOnly    bool   `json:"text_only,omitempty"`
	ToolTotalMS int64  `json:"tool_total_ms,omitempty"`
}

type ConfigGetRequest struct {
	Keys   []string `json:"keys,omitempty"`
	Reveal bool     `json:"reveal,omitempty"`
}

type ConfigSetRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type CancelRequest struct {
	RequestID string `json:"request_id"`
}

type ConfigList struct {
	Entries []config.Entry `json:"entries"`
}

type ConfigEntry struct {
	Entry config.Entry `json:"entry"`
}

type ConfigUpdated struct {
	Key       string `json:"key"`
	Sensitive bool   `json:"sensitive"`
	Origin    string `json:"origin,omitempty"`
}

type PersonaSetRequest struct {
	Text string `json:"text"`
}

type Persona struct {
	Text string `json:"text"`
}

type CharacterState struct {
	Scope         string   `json:"scope,omitempty"`
	Mood          string   `json:"mood"`
	MoodReason    string   `json:"mood_reason"`
	Closeness     int      `json:"closeness"`
	RunningJokes  []string `json:"running_jokes"`
	LearnedStyle  []string `json:"learned_style"`
	MoodUpdatedAt string   `json:"mood_updated_at,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

type CharacterSetMoodRequest struct {
	Mood       string `json:"mood"`
	MoodReason string `json:"mood_reason,omitempty"`
}

type SessionOpenRequest struct {
	Cwd    string `json:"cwd"`
	Source string `json:"source"`
}

type SessionNewRequest struct {
	Name   string `json:"name"`
	Cwd    string `json:"cwd"`
	Source string `json:"source"`
}

type SessionRef struct {
	SessionID string `json:"session_id"`
}

type SessionPayload struct {
	Session memory.Session `json:"session"`
}

type SessionsPayload struct {
	Sessions []memory.Session `json:"sessions"`
}

type SessionClearResult struct {
	SessionID string `json:"session_id"`
	Removed   int64  `json:"removed"`
}

type SessionDeleteResult struct {
	SessionID string `json:"session_id"`
	Removed   int64  `json:"removed"`
}

type TranscribeRequest struct {
	Path string `json:"path"`
}

type TranscriptionPayload struct {
	Transcript voice.Transcript `json:"transcript"`
}

type SpeechRequest struct {
	Text   string `json:"text"`
	Engine string `json:"engine,omitempty"`
}

type SpeechPayload struct {
	Speech voice.Speech `json:"speech"`
}

type BackgroundTaskEvent struct {
	JobID          string `json:"job_id"`
	SessionID      string `json:"session_id"`
	Status         string `json:"status"`
	Tool           string `json:"tool"`
	Arguments      string `json:"arguments,omitempty"`
	Output         string `json:"output,omitempty"`
	Error          string `json:"error,omitempty"`
	UserID         string `json:"user_id,omitempty"`
	UserName       string `json:"user_name,omitempty"`
	IsOwner        bool   `json:"is_owner"`
	GuildID        string `json:"guild_id,omitempty"`
	TextChannelID  string `json:"text_channel_id,omitempty"`
	VoiceChannelID string `json:"voice_channel_id,omitempty"`
	StartedAt      string `json:"started_at,omitempty"`
	FinishedAt     string `json:"finished_at,omitempty"`
	Origin         string `json:"origin,omitempty"`
}

type BackgroundListRequest struct {
	SessionID       string `json:"session_id,omitempty"`
	ActiveOnly      bool   `json:"active_only,omitempty"`
	UndeliveredOnly bool   `json:"undelivered_only,omitempty"`
}

type BackgroundAckRequest struct {
	JobIDs []string `json:"job_ids"`
}

type BackgroundAckResult struct {
	Acknowledged int `json:"acknowledged"`
}

type BackgroundList struct {
	Jobs []BackgroundTaskEvent `json:"jobs"`
}

type BackgroundCancelRequest struct {
	JobID     string `json:"job_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Origin    string `json:"origin,omitempty"`
}

type BackgroundCancelResult struct {
	Cancelled int      `json:"cancelled"`
	JobIDs    []string `json:"job_ids,omitempty"`
}
