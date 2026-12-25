// Deterministic, low-latency post-correction for Indonesian voice transcripts.
//
// Whisper/Groq with language=id still mangles code-switched proper nouns and
// common Indonesian homophones. Keep these rules conservative: only replace
// complete words/phrases that are known recurring ASR variants in this project.
// Add new entries here (and a test) when a new consistent variant is observed.

interface CorrectionRule {
  pattern: RegExp;
  replacement: string;
}

const correctionRules: CorrectionRule[] = [
  // Project / product names commonly misheard in mixed Indonesian-English.
  { pattern: /\b(?:elvin|alvin|alven|elsen|elven)\s+(?:lopes|lope|labs?|laps)\b/gi, replacement: "ElevenLabs" },
  { pattern: /\balson\s+labs?\b/gi, replacement: "ElevenLabs" },
  { pattern: /\beleven\s+labs?\b/gi, replacement: "ElevenLabs" },
  { pattern: /\belevenlabs\b/gi, replacement: "ElevenLabs" },
  { pattern: /\b(?:videl|vidal|vedel)\b/gi, replacement: "Vedal" },
  { pattern: /\b(?:chiara|kiyara|ciara|kyara|kiera|keara|kekara)\b/gi, replacement: "Kiara" },
  { pattern: /^\s*kira\b(?!-)/i, replacement: "Kiara" },
  {
    pattern: /\b(hai|halo|oh|eh|ya|oke|ok|makasih|terima\s+kasih|thanks|thank\s+you)([\s,]+)kira\b(?!-)/gi,
    replacement: "$1$2Kiara",
  },
  { pattern: /\bkefin\b/gi, replacement: "Kevin" },
  { pattern: /\bdeep\s+gram\b/gi, replacement: "Deepgram" },
  { pattern: /\bdip\s*gram\b/gi, replacement: "Deepgram" },
  { pattern: /\bdeep\s+seek\b/gi, replacement: "DeepSeek" },
  { pattern: /\bdeepseek\b/gi, replacement: "DeepSeek" },
  { pattern: /\bopen\s+code\b/gi, replacement: "OpenCode" },
  { pattern: /\bopencode\b/gi, replacement: "OpenCode" },
  { pattern: /\bword\s*craft\b/gi, replacement: "WordCraft" },
  { pattern: /\bdeck\s*craft\b/gi, replacement: "DeckCraft" },
  { pattern: /\bfig\s*craft\b/gi, replacement: "FigCraft" },
  { pattern: /\bsound\s*board\b/gi, replacement: "soundboard" },
  { pattern: /\bheart\s*beat\b/gi, replacement: "heartbeat" },
  { pattern: /\bbarge\s+in\b/gi, replacement: "barge-in" },
  { pattern: /\b(?:kiara)\b/gi, replacement: "Kiara" },
  { pattern: /\b(?:kevin)\b/gi, replacement: "Kevin" },
  { pattern: /\b(?:vedal)\b/gi, replacement: "Vedal" },
  { pattern: /\b(?:deepgram)\b/gi, replacement: "Deepgram" },
  { pattern: /\b(?:elevenlabs)\b/gi, replacement: "ElevenLabs" },
  { pattern: /\b(?:wordcraft)\b/gi, replacement: "WordCraft" },
  { pattern: /\b(?:deckcraft)\b/gi, replacement: "DeckCraft" },
  { pattern: /\b(?:figcraft)\b/gi, replacement: "FigCraft" },
  { pattern: /\b(?:discord)\b/gi, replacement: "Discord" },
  { pattern: /\b(?:mcp)\b/gi, replacement: "MCP" },
  { pattern: /\b(?:tts)\b/gi, replacement: "TTS" },
  { pattern: /\b(?:stt)\b/gi, replacement: "STT" },
  { pattern: /\b(?:vad)\b/gi, replacement: "VAD" },
  { pattern: /\b(?:whisper)\b/gi, replacement: "Whisper" },

  // Common Indonesian ASR homophones in this voice workflow.
  { pattern: /\btas\s+suara\b/gi, replacement: "tes suara" },
];

export function correctTranscript(raw: string): string {
  let text = raw.replace(/\s+/g, " ").trim();
  if (text === "") {
    return "";
  }
  for (const rule of correctionRules) {
    text = text.replace(rule.pattern, rule.replacement);
  }
  return text
    .replace(/\s+([,.;:!?])/g, "$1")
    .replace(/\s+/g, " ")
    .trim();
}
