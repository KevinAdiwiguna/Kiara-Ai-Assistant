package daemon

import (
	"context"
	"errors"
	"strings"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/config"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/voice"
)

func (s *Service) voiceSettings(ctx context.Context) voice.Settings {
	return voice.Settings{
		STTBinPath:           s.cfg.GetOr(ctx, config.KeySTTBinPath, ""),
		STTModelPath:         s.cfg.GetOr(ctx, config.KeySTTModelPath, ""),
		STTModel:             s.cfg.GetOr(ctx, config.KeySTTModel, ""),
		STTLanguage:          s.cfg.GetOr(ctx, config.KeySTTLanguage, ""),
		STTInitialPrompt:     s.cfg.GetOr(ctx, config.KeySTTInitialPrompt, ""),
		STTPrompt:            s.cfg.GetOr(ctx, config.KeySTTPrompt, ""),
		STTEngine:            s.cfg.GetOr(ctx, config.KeySTTEngine, ""),
		STTAPIKey:            s.cfg.GetOr(ctx, config.KeySTTAPIKey, ""),
		STTAPIURL:            s.cfg.GetOr(ctx, config.KeySTTAPIURL, ""),
		STTAPIModel:          s.cfg.GetOr(ctx, config.KeySTTAPIModel, ""),
		Engine:               s.cfg.GetOr(ctx, config.KeyTTSEngine, ""),
		EdgeVoice:            s.cfg.GetOr(ctx, config.KeyTTSEdgeVoice, ""),
		EdgeRate:             s.cfg.GetOr(ctx, config.KeyTTSEdgeRate, ""),
		EdgePitch:            s.cfg.GetOr(ctx, config.KeyTTSEdgePitch, ""),
		ElevenLabsAPIKey:     s.cfg.GetOr(ctx, config.KeyTTSElevenLabsAPIKey, ""),
		ElevenLabsVoiceID:    s.cfg.GetOr(ctx, config.KeyTTSElevenLabsVoiceID, ""),
		ElevenLabsModel:      s.cfg.GetOr(ctx, config.KeyTTSElevenLabsModel, ""),
		ElevenLabsStability:  s.cfg.GetOr(ctx, config.KeyTTSElevenLabsStab, ""),
		ElevenLabsSimilarity: s.cfg.GetOr(ctx, config.KeyTTSElevenLabsSim, ""),
		ElevenLabsSpeed:      s.cfg.GetOr(ctx, config.KeyTTSElevenLabsSpeed, ""),
		ElevenLabsStyle:      s.cfg.GetOr(ctx, config.KeyTTSElevenLabsStyle, ""),
		ElevenLabsLanguage:   s.cfg.GetOr(ctx, config.KeyTTSElevenLabsLang, ""),
		CartesiaAPIKey:       s.cfg.GetOr(ctx, config.KeyTTSCartesiaAPIKey, ""),
		CartesiaVoiceID:      s.cfg.GetOr(ctx, config.KeyTTSCartesiaVoiceID, ""),
		CartesiaModel:        s.cfg.GetOr(ctx, config.KeyTTSCartesiaModel, ""),
		CartesiaLanguage:     s.cfg.GetOr(ctx, config.KeyTTSCartesiaLanguage, ""),
		CartesiaSpeed:        s.cfg.GetOr(ctx, config.KeyTTSCartesiaSpeed, ""),
	}
}

func (s *Service) transcribeAudio(ctx context.Context, conn *ipc.Conn, requestID string, request ipc.TranscribeRequest) error {
	path := strings.TrimSpace(request.Path)
	if path == "" {
		return errors.New("path audio wajib diisi")
	}

	transcript, err := s.voice.Transcribe(ctx, s.voiceSettings(ctx), path)
	if err != nil {
		return err
	}
	return conn.Reply(requestID, ipc.TypeResult, ipc.TranscriptionPayload{Transcript: transcript})
}

func (s *Service) synthesizeSpeech(ctx context.Context, conn *ipc.Conn, requestID string, request ipc.SpeechRequest) error {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return errors.New("teks wajib diisi")
	}

	speech, err := s.voice.Synthesize(ctx, s.voiceSettings(ctx), text, request.Engine)
	if err != nil {
		return err
	}
	return conn.Reply(requestID, ipc.TypeResult, ipc.SpeechPayload{Speech: speech})
}
