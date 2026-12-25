package voice

import (
	"errors"
	"strings"
)

const (
	engineEdge       = "edge"
	engineElevenLabs = "elevenlabs"
	engineCartesia   = "cartesia"

	defaultEdgeBinary = "edge-tts"
	defaultSTTBinary  = "whisper-cli"
)

type Settings struct {
	STTBinPath           string
	STTModelPath         string
	STTModel             string
	STTLanguage          string
	STTInitialPrompt     string
	STTPrompt            string
	STTEngine            string
	STTAPIKey            string
	STTAPIURL            string
	STTAPIModel          string
	Engine               string
	EdgeVoice            string
	EdgeRate             string
	EdgePitch            string
	ElevenLabsAPIKey     string
	ElevenLabsVoiceID    string
	ElevenLabsModel      string
	ElevenLabsStability  string
	ElevenLabsSimilarity string
	ElevenLabsSpeed      string
	ElevenLabsStyle      string
	ElevenLabsLanguage   string
	CartesiaAPIKey       string
	CartesiaVoiceID      string
	CartesiaModel        string
	CartesiaLanguage     string
	CartesiaSpeed        string
}

func normalizeEngine(value string) (string, error) {
	engine := strings.ToLower(strings.TrimSpace(value))
	if engine == "" {
		return engineEdge, nil
	}
	switch engine {
	case engineEdge, engineElevenLabs, engineCartesia:
		return engine, nil
	default:
		return "", errors.New("tts_engine harus edge, elevenlabs, atau cartesia")
	}
}
