export interface DaemonMessage {
  id?: string;
  type: string;
  payload?: unknown;
  error?: string;
}

export interface ConfigEntry {
  key: string;
  value: string;
  sensitive: boolean;
  updatedAt?: string;
}

export interface ChatProgress {
  step: number;
  message: string;
}

export interface ChatResult {
  sessionId: string;
  messageId: number;
  content: string;
  notice: boolean;
  silent: boolean;
  textOnly: boolean;
  toolTotalMs: number;
}

export type BackgroundTaskStatus = "queued" | "running" | "completed" | "failed" | "cancelled";

export interface BackgroundTaskEvent {
  jobId: string;
  sessionId: string;
  status: BackgroundTaskStatus;
  tool: string;
  arguments: string;
  output: string;
  error: string;
  userId: string;
  userName: string;
  isOwner: boolean;
  guildId: string;
  textChannelId: string;
  voiceChannelId: string;
  startedAt: string;
  finishedAt: string;
  origin: string;
}

export interface Speech {
  path: string;
  engine: string;
  voice: string;
  audioMs: number;
  sampleRate: number;
}

export interface Transcript {
  text: string;
  model: string;
  audioMs: number;
  elapsedMs: number;
}

export interface ConfigUpdated {
  key: string;
  sensitive: boolean;
}

export interface CharacterState {
  scope: string;
  mood: string;
  moodReason: string;
  closeness: number;
  runningJokes: string[];
  learnedStyle: string[];
  moodUpdatedAt: string;
  updatedAt: string;
}

export interface DiscordVoiceCommand {
  action: "join" | "leave";
  guildId: string;
  textChannelId: string;
  voiceChannelId: string;
}

export interface DiscordMusicCommand {
  requestId: string;
  action: "play" | "pause" | "resume" | "skip" | "stop" | "queue" | "volume";
  guildId: string;
  textChannelId: string;
  voiceChannelId: string;
  userId: string;
  userName: string;
  query: string;
  level: number;
}

export interface DiscordMusicResultPayload {
  requestId: string;
  ok: boolean;
  message: string;
  playing: string;
  paused: boolean;
  volume: number;
  queue: string[];
}

export interface MinecraftActionCommand {
  requestId: string;
  arguments: string;
}

export interface MinecraftActionResultPayload {
  requestId: string;
  ok: boolean;
  output: string;
  error: string;
}

export interface SessionInfo {
  id: string;
  name: string;
  cwd: string;
  source: string;
  messageCount: number;
  createdAt: string;
  updatedAt: string;
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readString(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? value : "";
}

function readNumber(record: Record<string, unknown>, key: string): number {
  const value = record[key];
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function readBoolean(record: Record<string, unknown>, key: string): boolean {
  return record[key] === true;
}

function readStringArray(record: Record<string, unknown>, key: string): string[] {
  const value = record[key];
  if (!Array.isArray(value)) {
    return [];
  }
  return value.filter((item): item is string => typeof item === "string");
}

export function parseCharacterState(payload: unknown): CharacterState {
  if (!isRecord(payload)) {
    throw new Error("payload character_state tidak valid");
  }
  return {
    scope: readString(payload, "scope"),
    mood: readString(payload, "mood"),
    moodReason: readString(payload, "mood_reason"),
    closeness: readNumber(payload, "closeness"),
    runningJokes: readStringArray(payload, "running_jokes"),
    learnedStyle: readStringArray(payload, "learned_style"),
    moodUpdatedAt: readString(payload, "mood_updated_at"),
    updatedAt: readString(payload, "updated_at"),
  };
}

export function parseConfigEntries(payload: unknown): ConfigEntry[] {
  if (!isRecord(payload) || !Array.isArray(payload.entries)) {
    throw new Error("payload config_get tidak valid");
  }
  const entries: ConfigEntry[] = [];
  for (const raw of payload.entries) {
    if (!isRecord(raw)) {
      continue;
    }
    const updatedAt = readString(raw, "updated_at");
    const entry: ConfigEntry = {
      key: readString(raw, "key"),
      value: readString(raw, "value"),
      sensitive: readBoolean(raw, "sensitive"),
    };
    if (updatedAt !== "") {
      entry.updatedAt = updatedAt;
    }
    entries.push(entry);
  }
  return entries;
}

export function parseConfigUpdated(payload: unknown): ConfigUpdated | null {
  if (!isRecord(payload)) {
    return null;
  }
  const key = readString(payload, "key");
  if (key === "") {
    return null;
  }
  return { key, sensitive: readBoolean(payload, "sensitive") };
}

export function parseDiscordVoiceCommand(payload: unknown): DiscordVoiceCommand | null {
  if (!isRecord(payload)) {
    return null;
  }
  const rawAction = readString(payload, "action");
  if (rawAction !== "join" && rawAction !== "leave") {
    return null;
  }
  const guildId = readString(payload, "guild_id");
  const textChannelId = readString(payload, "text_channel_id");
  if (guildId === "" || textChannelId === "") {
    return null;
  }
  return {
    action: rawAction,
    guildId,
    textChannelId,
    voiceChannelId: readString(payload, "voice_channel_id"),
  };
}

export function parseDiscordMusicCommand(payload: unknown): DiscordMusicCommand | null {
  if (!isRecord(payload)) {
    return null;
  }
  const requestId = readString(payload, "request_id");
  const action = readString(payload, "action");
  const guildId = readString(payload, "guild_id");
  if (requestId === "" || guildId === "") {
    return null;
  }
  if (
    action !== "play" &&
    action !== "pause" &&
    action !== "resume" &&
    action !== "skip" &&
    action !== "stop" &&
    action !== "queue" &&
    action !== "volume"
  ) {
    return null;
  }
  return {
    requestId,
    action,
    guildId,
    textChannelId: readString(payload, "text_channel_id"),
    voiceChannelId: readString(payload, "voice_channel_id"),
    userId: readString(payload, "user_id"),
    userName: readString(payload, "user_name"),
    query: readString(payload, "query"),
    level: readNumber(payload, "level"),
  };
}

export function parseMinecraftActionCommand(payload: unknown): MinecraftActionCommand | null {
  if (!isRecord(payload)) {
    return null;
  }
  const requestId = readString(payload, "request_id");
  if (requestId === "") {
    return null;
  }
  return {
    requestId,
    arguments: readString(payload, "arguments"),
  };
}

export function parseChatProgress(payload: unknown): ChatProgress | null {
  if (!isRecord(payload)) {
    return null;
  }
  return {
    step: readNumber(payload, "step"),
    message: readString(payload, "message"),
  };
}

export function parseBackgroundTaskEvent(payload: unknown): BackgroundTaskEvent | null {
  if (!isRecord(payload)) {
    return null;
  }
  const jobId = readString(payload, "job_id");
  const sessionId = readString(payload, "session_id");
  const rawStatus = readString(payload, "status");
  if (jobId === "" || sessionId === "") {
    return null;
  }
  if (
    rawStatus !== "queued" &&
    rawStatus !== "running" &&
    rawStatus !== "completed" &&
    rawStatus !== "failed" &&
    rawStatus !== "cancelled"
  ) {
    return null;
  }
  return {
    jobId,
    sessionId,
    status: rawStatus,
    tool: readString(payload, "tool"),
    arguments: readString(payload, "arguments"),
    output: readString(payload, "output"),
    error: readString(payload, "error"),
    userId: readString(payload, "user_id"),
    userName: readString(payload, "user_name"),
    isOwner: readBoolean(payload, "is_owner"),
    guildId: readString(payload, "guild_id"),
    textChannelId: readString(payload, "text_channel_id"),
    voiceChannelId: readString(payload, "voice_channel_id"),
    startedAt: readString(payload, "started_at"),
    finishedAt: readString(payload, "finished_at"),
    origin: readString(payload, "origin"),
  };
}

export function parseBackgroundTaskList(payload: unknown): BackgroundTaskEvent[] {
  if (!isRecord(payload) || !Array.isArray(payload.jobs)) {
    return [];
  }
  const events: BackgroundTaskEvent[] = [];
  for (const raw of payload.jobs) {
    const event = parseBackgroundTaskEvent(raw);
    if (event !== null) {
      events.push(event);
    }
  }
  return events;
}

export interface BackgroundAckResult {
  acknowledged: number;
}

export function parseBackgroundAckResult(payload: unknown): BackgroundAckResult {
  if (!isRecord(payload)) {
    return { acknowledged: 0 };
  }
  return { acknowledged: Math.max(0, Math.trunc(readNumber(payload, "acknowledged"))) };
}

export interface BackgroundCancelResult {
  cancelled: number;
  jobIds: string[];
}

export function parseBackgroundCancelResult(payload: unknown): BackgroundCancelResult {
  if (!isRecord(payload)) {
    return { cancelled: 0, jobIds: [] };
  }
  const rawIds = payload.job_ids;
  const jobIds: string[] = [];
  if (Array.isArray(rawIds)) {
    for (const item of rawIds) {
      if (typeof item === "string" && item !== "") {
        jobIds.push(item);
      }
    }
  }
  const cancelled = readNumber(payload, "cancelled");
  return { cancelled: Math.max(0, Math.trunc(cancelled)), jobIds };
}

export function parseChatResult(payload: unknown): ChatResult {
  if (!isRecord(payload)) {
    throw new Error("payload chat tidak valid");
  }
  return {
    sessionId: readString(payload, "session_id"),
    messageId: readNumber(payload, "message_id"),
    content: readString(payload, "content"),
    notice: readBoolean(payload, "notice"),
    silent: readBoolean(payload, "silent"),
    textOnly: readBoolean(payload, "text_only"),
    toolTotalMs: readNumber(payload, "tool_total_ms"),
  };
}

export function parseSpeech(payload: unknown): Speech {
  if (!isRecord(payload) || !isRecord(payload.speech)) {
    throw new Error("payload synthesize_speech tidak valid");
  }
  const speech = payload.speech;
  const path = readString(speech, "path");
  if (path === "") {
    throw new Error("daemon tidak mengembalikan berkas suara");
  }
  return {
    path,
    engine: readString(speech, "engine"),
    voice: readString(speech, "voice"),
    audioMs: readNumber(speech, "audio_ms"),
    sampleRate: readNumber(speech, "sample_rate"),
  };
}

function parseSessionRecord(raw: unknown): SessionInfo {
  if (!isRecord(raw)) {
    throw new Error("payload session tidak valid");
  }
  const id = readString(raw, "id");
  if (id === "") {
    throw new Error("session tidak memiliki id");
  }
  return {
    id,
    name: readString(raw, "name"),
    cwd: readString(raw, "cwd"),
    source: readString(raw, "source"),
    messageCount: readNumber(raw, "message_count"),
    createdAt: readString(raw, "created_at"),
    updatedAt: readString(raw, "updated_at"),
  };
}

export function parseSessionPayload(payload: unknown): SessionInfo {
  if (!isRecord(payload)) {
    throw new Error("payload session tidak valid");
  }
  return parseSessionRecord(payload.session);
}

export function parseSessionsPayload(payload: unknown): SessionInfo[] {
  if (!isRecord(payload) || !Array.isArray(payload.sessions)) {
    throw new Error("payload sessions_list tidak valid");
  }
  const sessions: SessionInfo[] = [];
  for (const raw of payload.sessions) {
    try {
      sessions.push(parseSessionRecord(raw));
    } catch {
      continue;
    }
  }
  return sessions;
}

export function parseTranscription(payload: unknown): Transcript {
  if (!isRecord(payload) || !isRecord(payload.transcript)) {
    throw new Error("payload transcribe_audio tidak valid");
  }
  const transcript = payload.transcript;
  return {
    text: readString(transcript, "text"),
    model: readString(transcript, "model"),
    audioMs: readNumber(transcript, "audio_ms"),
    elapsedMs: readNumber(transcript, "elapsed_ms"),
  };
}
