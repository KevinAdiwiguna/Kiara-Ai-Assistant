function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export const voiceHotWindowMs = envInt("VOICE_HOT_WINDOW_MS", 25_000);
export const voiceContinuationWindowMs = envInt("VOICE_CONTINUATION_WINDOW_MS", 60_000);
export const voiceWakeWordPattern = /\b(kiara|kia|chiara|tiara|yara|kiarra|ciara)\b/i;

export interface TextMessageGateInput {
  isDM: boolean;
  isOwner: boolean;
  mentioned: boolean;
  replyToBot: boolean;
  content: string;
  hasAttachments?: boolean;
}

export interface VoiceTranscriptGateInput {
  transcript: string;
  lastBotSpokeAt?: number;
  lastBargeInAt?: number;
  bargeIn?: boolean;
  speakerUserId?: string;
  lastInteractedUserId?: string;
  now?: number;
}

export interface VoiceTranscriptGateResult {
  allowed: boolean;
  isDirectMention: boolean;
  isContinuation: boolean;
  hotWindow: boolean;
  reason: "wake_word" | "hot_window" | "continuation" | "barge_in" | "cold_drop";
}

export function shouldProcessTextMessage(input: TextMessageGateInput): boolean {
  const hasContent = input.content.trim() !== "" || input.hasAttachments === true;
  if (!hasContent) {
    return false;
  }
  if (input.isDM) {
    return input.isOwner;
  }
  return input.mentioned || input.replyToBot;
}

export function hasVoiceWakeWord(transcript: string): boolean {
  return voiceWakeWordPattern.test(transcript);
}

export function evaluateVoiceTranscript(input: VoiceTranscriptGateInput): VoiceTranscriptGateResult {
  const now = input.now ?? Date.now();
  const last = input.lastBotSpokeAt ?? 0;
  const hotWindow = last > 0 && now >= last && now - last <= voiceHotWindowMs;
  const lastBargeIn = input.lastBargeInAt ?? 0;
  const bargeInHot = lastBargeIn > 0 && now >= lastBargeIn && now - lastBargeIn <= voiceHotWindowMs;
  const speaker = (input.speakerUserId ?? "").trim();
  const lastInteracted = (input.lastInteractedUserId ?? "").trim();
  const isContinuation = speaker !== "" && lastInteracted !== "" && speaker === lastInteracted;
  const continuationWindow = isContinuation && last > 0 && now >= last && now - last <= voiceContinuationWindowMs;
  const warmWindow = hotWindow || continuationWindow;
  if (hasVoiceWakeWord(input.transcript)) {
    return { allowed: true, isDirectMention: true, isContinuation, hotWindow: warmWindow, reason: "wake_word" };
  }
  if (input.bargeIn === true || bargeInHot) {
    return { allowed: true, isDirectMention: true, isContinuation, hotWindow: warmWindow, reason: "barge_in" };
  }
  if (continuationWindow && !hotWindow) {
    return { allowed: true, isDirectMention: false, isContinuation: true, hotWindow: true, reason: "continuation" };
  }
  if (hotWindow) {
    return { allowed: true, isDirectMention: false, isContinuation, hotWindow: true, reason: "hot_window" };
  }
  return { allowed: false, isDirectMention: false, isContinuation, hotWindow: false, reason: "cold_drop" };
}
