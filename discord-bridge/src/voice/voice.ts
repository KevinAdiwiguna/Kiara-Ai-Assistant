import { spawn, type ChildProcess } from "node:child_process";
import { existsSync } from "node:fs";
import {
  AudioPlayerStatus,
  EndBehaviorType,
  StreamType,
  VoiceConnectionStatus,
  createAudioPlayer,
  createAudioResource,
  entersState,
  joinVoiceChannel,
  type AudioPlayer,
  type AudioReceiveStream,
  type AudioResource,
  type DiscordGatewayAdapterCreator,
  type VoiceConnection,
} from "@discordjs/voice";
import type { Guild, Message, SendableChannels, VoiceState } from "discord.js";
import prism from "prism-media";

import { allowedChannelIds, isChannelAllowed, isOwnerUser, resolveOwnerName, type AccessControl } from "../bot/access.ts";
import { LatestAnswerQueue } from "./answer-queue.ts";
import { analyzePcm, convertPcmToWav, createTempWav, removeFile, saveSttDebugCapture, writeSttDebugResult } from "./audio.ts";
import {
  formatBackgroundFollowUp,
  isBackgroundCancelCommand,
  isReportableBackgroundStatus,
} from "../daemon/background-task.ts";
import { ClauseBuffer } from "./clause-buffer.ts";
import type { DaemonClient } from "../daemon/daemon-client.ts";
import { evaluateVoiceTranscript, voiceHotWindowMs } from "../bot/gatekeeper.ts";
import { voiceGuestSessionId, voiceSessionId } from "../bot/session-keys.ts";
import { describeError, type Logger } from "../shared/logger.ts";
import {
  buildMusicFfmpegArgs,
  createMusicCache,
  ffmpegPath,
  type MusicAction,
  type MusicCache,
  type MusicControlOptions,
  type MusicControlResult,
  type MusicTrack,
} from "../music/music.ts";
import {
  parseBackgroundCancelResult,
  parseChatResult,
  parseConfigEntries,
  parseSpeech,
  parseTranscription,
} from "../daemon/protocol.ts";
import type { BackgroundTaskEvent, ChatProgress, DaemonMessage, Speech } from "../daemon/protocol.ts";
import { PcmPlaybackQueue } from "./playback-queue.ts";
import {
  FillerScheduler,
  SoundboardLoader,
  detectSoundboardTrigger,
  extractSfxTags,
  isFillerCooldownActive,
  resolveSoundboardDir,
  soundboardCooldownMs,
} from "./soundboard.ts";
import { createSTTProvider, type SttStreamSession, type STTProvider } from "./stt.ts";
import { correctTranscript } from "./stt-postprocess.ts";
import {
  ElevenLabsTTSProvider,
  elevenLabsConfigKeys,
  resolveElevenLabsStreamingConfig,
  type TTSStream,
} from "./tts.ts";
import {
  isSilentResponse,
  LeadingTextOnlyFilter,
  parseTextOnlyResponse,
  sanitizeDSML,
  splitMessage,
  splitSentences,
} from "../shared/util.ts";
import {
  VoiceActivityDetector,
  evaluateSegmentCut,
  resolveEndpointSilenceMs,
  resolveMaxUtteranceMs,
  type SegmentCutReason,
} from "./vad.ts";

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

function envNonNegativeInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

const silenceDurationMs = resolveEndpointSilenceMs();
const maxUtteranceMs = resolveMaxUtteranceMs();
const minimumAudioMs = envInt("MIN_SPEECH_DURATION_MS", 650);
const bargeInMs = envInt("BARGE_IN_MS", 300);
const bargeInPrerollMs = envInt("BARGE_IN_PREROLL_MS", 200);
const postTtsCooldownMs = envInt("POST_TTS_COOLDOWN_MS", 250);
const minimumPeak = 500;
const minimumRms = envInt("MIN_RMS_THRESHOLD", 300);
const vadThreshold = envInt("VAD_RMS_THRESHOLD", 160);
const captureBytesPerMs = (48_000 * 2 * 2) / 1000;
const maxPrerollBytes = Math.round(captureBytesPerMs * bargeInPrerollMs);
const minClauseChars = envInt("VOICE_TTS_MIN_CLAUSE_CHARS", 4);
const maxClauseChars = envInt("VOICE_TTS_MAX_CLAUSE_CHARS", 180);
const hallucinationBlacklist = new Set([
  "thank you",
  "thanks",
  "so",
  "you",
  "bye",
  "subtitles by",
]);

const voiceSystemHint =
  "Lagi ngobrol langsung di voice call Discord. Jawab spontan kayak teman dekat di telepon, pakai aku-kamu, maksimal 1-2 kalimat pendek sekitar 10-18 kata per giliran bicara yang enak diucapkan lisan. Tanpa daftar bernomor, simbol markdown, atau emoji. Jangan menjelaskan panjang kecuali diminta secara eksplisit. " +
  "Jika user meminta konten untuk dibaca sendiri (misalnya lirik, kode, tabel, atau daftar panjang) atau meminta jangan dibacakan/tulis di chat, jangan mengucapkannya sebagai jawaban lisan: awali balasan dengan [TEXT_ONLY] diikuti teks lengkapnya. Tag itu membuat bridge mengirim teks ke channel tanpa TTS. Jangan memakai [TEXT_ONLY] untuk jawaban lisan biasa, dan jangan mengarang lirik bila tidak punya sumbernya.";

const voicePresenceHint =
  "Kamu sudah berada di voice channel yang sama dengan user. Jangan memanggil discord_voice dengan action join dan jangan menganggap user belum masuk room.";
const transcribeTimeoutMs = 600_000;
const chatIdleTimeoutMs = 120_000;
const speechTimeoutMs = 180_000;
const playbackTimeoutMs = 180_000;
const maxCaptureBytes = 48_000 * 2 * 2 * 120;

function normalizeVoiceReasoningEffort(raw: string | undefined): string {
  const normalized = (raw ?? "none").trim().toLowerCase();
  switch (normalized) {
    case "none":
    case "low":
    case "medium":
    case "high":
      return normalized;
    default:
      return "";
  }
}

const voiceReasoningEffort = normalizeVoiceReasoningEffort(process.env.VOICE_LLM_REASONING_EFFORT);

function isHallucinationTranscript(transcript: string): boolean {
  const normalized = transcript
    .trim()
    .toLowerCase()
    .replace(/[\s.!?,]+$/g, "")
    .replace(/\s+/g, " ");
  return hallucinationBlacklist.has(normalized);
}

export interface VoiceDependencies {
  daemon: DaemonClient;
  access: AccessControl;
  logger: Logger;
  onOwnerActivity?: () => void;
}

export interface VoiceJoinTarget {
  guildId: string;
  guild?: Guild;
  adapterCreator: DiscordGatewayAdapterCreator;
  channel: SendableChannels;
  voiceChannelId: string;
  voiceChannelName: string;
  sessionId: string;
}

export interface VoiceConnectionState {
  guildId: string;
  voiceChannelId: string;
  textChannelId: string;
  sessionId: string;
}

interface AudioSegment {
  userId: string;
  startedDuringTts: boolean;
  bargeIn: boolean;
  startedAt: number;
  vadEndAt: number;
  sttPromise: Promise<string> | null;
  epoch: number;
  captureEpoch: number;
}

interface VoiceLatency {
  captureStartedAt: number;
  vadEndAt: number;
  sttFinalAt?: number;
  llmRequestStartedAt?: number;
  llmFirstContentAt?: number;
  toolTotalMs?: number;
  ttsRequestStartedAt?: number;
  ttsFirstAudioAt?: number;
  firstAudioPlayedAt?: number;
  emitted: boolean;
}

export interface VoiceLatencySample {
  capturedAt: string;
  vadEndMs: number | null;
  sttFinalMs: number | null;
  queueWaitMs: number | null;
  llmFirstContentMs: number | null;
  toolTotalMs: number | null;
  ttsFirstAudioMs: number | null;
  totalE2eMs: number | null;
}

export interface VoiceLatencyStat {
  count: number;
  avgMs: number;
  p50Ms: number;
  p95Ms: number;
  maxMs: number;
}

export interface VoiceObservability {
  ok: true;
  generatedAt: string;
  totalSamples: number;
  sampleLimit: number;
  metrics: {
    vadEnd: VoiceLatencyStat | null;
    sttFinal: VoiceLatencyStat | null;
    queueWait: VoiceLatencyStat | null;
    llmFirstContent: VoiceLatencyStat | null;
    toolTotal: VoiceLatencyStat | null;
    ttsFirstAudio: VoiceLatencyStat | null;
    totalE2e: VoiceLatencyStat | null;
  };
  recent: VoiceLatencySample[];
}

type VoiceLatencyMetricKey = Exclude<keyof VoiceLatencySample, "capturedAt">;

const latencySampleLimit = 200;
const latencyRecentLimit = 50;

function summarizeLatencyMetric(
  samples: VoiceLatencySample[],
  key: VoiceLatencyMetricKey,
): VoiceLatencyStat | null {
  const values: number[] = [];
  for (const sample of samples) {
    const value = sample[key];
    if (value !== null) {
      values.push(value);
    }
  }
  if (values.length === 0) {
    return null;
  }
  values.sort((left, right) => left - right);
  const sum = values.reduce((total, value) => total + value, 0);
  const percentile = (p: number): number => {
    const index = Math.min(values.length - 1, Math.max(0, Math.ceil(p * values.length) - 1));
    return values[index] ?? 0;
  };
  return {
    count: values.length,
    avgMs: Math.round(sum / values.length),
    p50Ms: percentile(0.5),
    p95Ms: percentile(0.95),
    maxMs: values[values.length - 1] ?? 0,
  };
}

interface ActiveStreamingTurn {
  epoch: number;
  queue: PcmPlaybackQueue;
  stream: TTSStream;
  failed: Error | null;
  receivedAudio: boolean;
  playbackPromise: Promise<void> | null;
  stopPlayback: (() => void) | null;
  aborted: boolean;
  abort: () => void;
}

interface SpeakerIdentity {
  userId: string;
  userName: string;
  isOwner: boolean;
}

interface PrerollChunk {
  buffer: Buffer;
  size: number;
}

interface GuildMusicState {
  queue: MusicTrack[];
  current: MusicTrack | null;
  paused: boolean;
  pausedForTts: boolean;
  volume: number;
  elapsedMs: number;
  segmentStartedAt: number;
  resource: AudioResource | null;
  stream: ChildProcess | null;
}

function isProgressFillerCandidate(progressMessage: string): boolean {
  const normalized = progressMessage.trim().toLowerCase();
  if (normalized.includes("background")) {
    return false;
  }
  return normalized !== "";
}

function progressFillerPhrase(progressMessage: string): string {
  const normalized = progressMessage.trim().toLowerCase();
  if (normalized.includes("melihat gambar") || normalized.includes("vision")) {
    return "Bentar ya, aku lihat dulu.";
  }
  if (normalized.includes("musik")) {
    return "Bentar ya, aku siapin lagunya.";
  }
  return "Bentar ya, aku cek dulu.";
}

async function resolveVoiceState(guild: Guild, userId: string): Promise<VoiceState | null> {
  const cached = guild.voiceStates.cache.get(userId);
  if (cached !== undefined) {
    return cached;
  }
  try {
    return await guild.voiceStates.fetch(userId, { force: true });
  } catch {
    return null;
  }
}

export class VoiceController {
  private connection: VoiceConnection | null = null;
  private player: AudioPlayer | null = null;
  private channel: SendableChannels | null = null;
  private sessionId = "";
  private connectedGuildId = "";
  private connectedGuild: Guild | null = null;
  private connectedVoiceChannelId = "";
  private speakingHandler: ((userId: string) => void) | null = null;
  private subscriptions = new Set<string>();
  private tempFiles = new Set<string>();
  private queue: Promise<void> = Promise.resolve();
  private readonly answerQueue: LatestAnswerQueue;
  private captureEpoch = 0;
  private activeCaptures = 0;
  private activeSegments = 0;
  private pendingBackgroundEvents: BackgroundTaskEvent[] = [];
  private readonly handledBackgroundJobIds = new Set<string>();
  private activeBackgroundFollowUpJobId = "";
  private leaving = false;
  private ttsActive = false;
  private suppressCaptureUntil = 0;
  private interruptionEpoch = 0;
  private activeControllers = new Set<AbortController>();
  private abortPlayback: (() => void) | null = null;
  private readonly lastBotSpokeAt = new Map<string, number>();
  private readonly lastInteractedUserId = new Map<string, string>();
  private readonly lastInteractedUserName = new Map<string, string>();
  private readonly recentTranscripts = new Map<string, string[]>();
  private readonly lastBargeInAt = new Map<string, number>();
  private readonly lastFastSoundboardAt = new Map<string, number>();
  private readonly soundboard: SoundboardLoader;
  private pendingTurnUserId = "";
  private pendingTurnUserName = "";
  private readonly musicStates = new Map<string, GuildMusicState>();
  private readonly musicCache: MusicCache;
  private musicCommandChain: Promise<void> = Promise.resolve();
  private currentMusicResource: AudioResource | null = null;
  private currentMusicGuildId = "";
  private readonly sttProvider: STTProvider;
  private ttsProvider: ElevenLabsTTSProvider | null = null;
  private ttsProviderResolvedAt = 0;
  private ttsProviderLoading: Promise<ElevenLabsTTSProvider | null> | null = null;
  private ttsConfigVersion = 0;
  private activeStreamingTurn: ActiveStreamingTurn | null = null;
  private activeFillerAbort: (() => void) | null = null;
  private lastFillerPath = "";
  private lastFillerPlayedAt = 0;
  private readonly latencySamples: VoiceLatencySample[] = [];

  constructor(private readonly deps: VoiceDependencies) {
    this.answerQueue = new LatestAnswerQueue({
      onDrop: (job, reason) => {
        deps.logger.info(`antrean jawaban dibuang (${job.label}): ${reason}`);
      },
      onError: (error, job) => {
        if (!this.isAbortError(error)) {
          deps.logger.error(`pemrosesan jawaban gagal (${job.label}): ${describeError(error)}`);
        }
      },
      onIdle: () => {
        this.flushPendingBackgroundFollowUp();
      },
    });
    this.soundboard = new SoundboardLoader(resolveSoundboardDir(), deps.logger);
    this.soundboard.load();
    this.sttProvider = createSTTProvider(deps.logger, (pcm) => this.transcribeBatchViaDaemon(pcm));
    this.musicCache = createMusicCache({ logger: deps.logger });
  }

  get active(): boolean {
    return this.connection !== null && this.player !== null;
  }

  get speaking(): boolean {
    return this.ttsActive;
  }

  getVoiceObservability(): VoiceObservability {
    const samples = this.latencySamples;
    return {
      ok: true,
      generatedAt: new Date().toISOString(),
      totalSamples: samples.length,
      sampleLimit: latencySampleLimit,
      metrics: {
        vadEnd: summarizeLatencyMetric(samples, "vadEndMs"),
        sttFinal: summarizeLatencyMetric(samples, "sttFinalMs"),
        queueWait: summarizeLatencyMetric(samples, "queueWaitMs"),
        llmFirstContent: summarizeLatencyMetric(samples, "llmFirstContentMs"),
        toolTotal: summarizeLatencyMetric(samples, "toolTotalMs"),
        ttsFirstAudio: summarizeLatencyMetric(samples, "ttsFirstAudioMs"),
        totalE2e: summarizeLatencyMetric(samples, "totalE2eMs"),
      },
      recent: samples.slice(-latencyRecentLimit).reverse(),
    };
  }

  get state(): VoiceConnectionState | null {
    if (this.connection === null) {
      return null;
    }
    return {
      guildId: this.connectedGuildId,
      voiceChannelId: this.connectedVoiceChannelId,
      textChannelId: this.channel?.id ?? "",
      sessionId: this.sessionId,
    };
  }

  async join(message: Message, sessionId?: string): Promise<void> {
    const channel = message.channel;
    if (!channel.isSendable()) {
      return;
    }
    const guild = message.guild;
    if (guild === null) {
      await this.sendTo(channel, "Perintah !join hanya tersedia di server, bukan DM.");
      return;
    }

    const member = message.member ?? (await guild.members.fetch(message.author.id).catch(() => null));
    const voiceState = await resolveVoiceState(guild, message.author.id);
    const voiceChannel = voiceState?.channel ?? member?.voice.channel ?? null;
    if (voiceChannel === null) {
      await this.sendTo(channel, "Masuk ke voice channel dulu, lalu ketik !join lagi.");
      return;
    }

    await this.joinTarget({
      guildId: guild.id,
      guild,
      adapterCreator: guild.voiceAdapterCreator,
      channel,
      voiceChannelId: voiceChannel.id,
      voiceChannelName: voiceChannel.name,
      sessionId: sessionId ?? voiceSessionId(guild.id),
    });
  }

  async joinTarget(target: VoiceJoinTarget): Promise<void> {
    if (!isChannelAllowed(allowedChannelIds(this.deps.access), target.channel.id, target.channel.isDMBased())) {
      this.deps.logger.warn(`join voice dibatalkan: text channel ${target.channel.id} tidak ada di allowlist`);
      return;
    }
    await this.leave();
    this.invalidateTTSProvider("bergabung ke voice channel");

    this.channel = target.channel;
    this.sessionId = target.sessionId;
    this.connectedGuild = target.guild ?? null;

    const connection = joinVoiceChannel({
      channelId: target.voiceChannelId,
      guildId: target.guildId,
      adapterCreator: target.adapterCreator,
      selfDeaf: false,
      selfMute: false,
    });
    this.connection = connection;

    connection.on("error", (error: Error) => {
      this.deps.logger.error(`voice connection: ${describeError(error)}`);
    });
    connection.on("stateChange", (_previous, next) => {
      if (this.connection !== connection) {
        return;
      }
      if (next.status === VoiceConnectionStatus.Disconnected && !this.leaving) {
        this.deps.logger.warn("terputus dari voice channel");
        connection.destroy();
        this.connection = null;
        this.player = null;
        this.channel = null;
        this.speakingHandler = null;
        this.sessionId = "";
        this.clearGuildVoiceWindow(this.connectedGuildId);
        this.connectedGuildId = "";
        this.connectedGuild = null;
        this.connectedVoiceChannelId = "";
        this.ttsActive = false;
        this.suppressCaptureUntil = 0;
        this.abortPlayback = null;
        this.answerQueue.clearPending("koneksi voice terputus");
        this.pendingBackgroundEvents = [];
        this.activeBackgroundFollowUpJobId = "";
        this.cancelBackgroundJobsForSession(this.sessionId, "koneksi voice terputus");
        this.abortActiveRequests();
        this.clearAllMusic();
        this.subscriptions.clear();
        void this.clearTempFiles();
      }
    });

    try {
      await entersState(connection, VoiceConnectionStatus.Ready, 15_000);
    } catch (error) {
      this.deps.logger.error(`gagal menyiapkan voice: ${describeError(error)}`);
      connection.destroy();
      this.connection = null;
      this.channel = null;
      this.sessionId = "";
      this.connectedGuildId = "";
      this.connectedGuild = null;
      this.connectedVoiceChannelId = "";
      await this.sendTo(target.channel, "Gagal bergabung ke voice channel. Periksa izin Connect dan Speak.");
      return;
    }

    const player = createAudioPlayer();
    this.player = player;
    this.connectedGuildId = target.guildId;
    this.connectedVoiceChannelId = target.voiceChannelId;
    player.on("error", (error: Error) => {
      this.deps.logger.error(`audio player: ${describeError(error)}`);
    });
    player.on(AudioPlayerStatus.Idle, () => {
      this.handleMusicPlayerIdle();
    });
    connection.subscribe(player);

    this.speakingHandler = (userId: string) => {
      this.capture(userId);
    };
    connection.receiver.speaking.on("start", this.speakingHandler);

    await this.sendTo(target.channel, `Bergabung ke voice channel **${target.voiceChannelName}**.`);
    this.deps.logger.info(`bergabung ke voice channel ${target.voiceChannelId} untuk sesi ${this.sessionId} reasoning_effort=${voiceReasoningEffort || "default"}`);
    this.warmStreamingTTS();
  }

  async leave(): Promise<void> {
    const leavingSessionId = this.sessionId;
    this.leaving = true;
    this.interruptionEpoch += 1;
    this.answerQueue.clearPending("keluar dari voice channel");
    this.pendingBackgroundEvents = [];
    this.activeBackgroundFollowUpJobId = "";
    this.cancelBackgroundJobsForSession(leavingSessionId, "keluar dari voice channel");
    this.abortActiveRequests();
    const streamingTurn = this.activeStreamingTurn;
    this.activeStreamingTurn = null;
    streamingTurn?.abort();
    this.stopFillerClip();
    const abortPlayback = this.abortPlayback;
    this.abortPlayback = null;
    abortPlayback?.();
    this.invalidateTTSProvider("keluar dari voice channel");
    try {
      this.clearAllMusic();
      this.player?.stop(true);
      const connection = this.connection;
      if (connection !== null) {
        if (this.speakingHandler !== null) {
          connection.receiver.speaking.off("start", this.speakingHandler);
        }
        connection.destroy();
      }
      this.connection = null;
      this.player = null;
      this.channel = null;
      this.speakingHandler = null;
      this.sessionId = "";
      this.clearGuildVoiceWindow(this.connectedGuildId);
      this.connectedGuildId = "";
      this.connectedGuild = null;
      this.connectedVoiceChannelId = "";
      this.ttsActive = false;
      this.suppressCaptureUntil = 0;
      this.subscriptions.clear();
      this.pendingTurnUserId = "";
      this.pendingTurnUserName = "";
      await this.clearTempFiles();
    } finally {
      this.leaving = false;
    }
  }

  async speak(text: string): Promise<void> {
    if (!this.active || this.leaving) {
      return;
    }
    const cleaned = sanitizeDSML(text);
    if (cleaned === "" || isSilentResponse(cleaned)) {
      return;
    }
    const epoch = this.interruptionEpoch;
    try {
      await this.enqueueAndWait(async () => {
        const streamed = await this.speakStreamingText(cleaned, epoch);
        if (!streamed) {
          await this.synthesizeAndPlay(cleaned, epoch);
        }
      });
    } finally {
      this.flushPendingBackgroundFollowUp();
    }
  }

  hasActiveVoiceConnection(guildId: string): boolean {
    return guildId !== "" && this.active && !this.leaving && this.connectedGuildId === guildId;
  }

  refreshSoundboard(): string[] {
    return this.soundboard.refresh();
  }

  async speakChatResponse(guildId: string, text: string, sfxName: string): Promise<void> {
    if (!this.hasActiveVoiceConnection(guildId)) {
      return;
    }
    const cleanedText = sanitizeDSML(text).trim();
    const clipPath = sfxName !== "" ? this.soundboard.resolve(sfxName) : null;
    if (cleanedText === "" && clipPath === null) {
      return;
    }
    this.pauseMusicForTts();
    try {
      if (clipPath !== null) {
        this.deps.logger.info(`soundboard text response [${sfxName}] di guild ${guildId}`);
        try {
          await this.playFile(clipPath);
        } catch (error) {
          this.deps.logger.warn(`gagal memutar soundboard ${sfxName}: ${describeError(error)}`);
        }
      }
      if (cleanedText !== "" && !isSilentResponse(cleanedText)) {
        await this.speak(cleanedText);
      }
    } finally {
      this.restoreMusicAfterTts();
      this.flushPendingBackgroundFollowUp();
    }
  }

  async speakProactive(text: string, guildId: string): Promise<boolean> {
    if (!this.active || this.leaving || this.ttsActive) {
      return false;
    }
    if (guildId !== "" && this.connectedGuildId !== guildId) {
      return false;
    }
    const cleaned = sanitizeDSML(text).trim();
    if (cleaned === "" || isSilentResponse(cleaned)) {
      return false;
    }
    this.deps.logger.info(`proactive speech di guild ${this.connectedGuildId}: ${cleaned}`);
    await this.sendLong(`🔊 ${cleaned}`);
    await this.speak(cleaned);
    return true;
  }

  musicControl(action: MusicAction, options: MusicControlOptions): Promise<MusicControlResult> {
    const run = this.musicCommandChain.then(() => this.performMusicControl(action, options));
    this.musicCommandChain = run.then(
      () => undefined,
      () => undefined,
    );
    return run;
  }

  private async performMusicControl(action: MusicAction, options: MusicControlOptions): Promise<MusicControlResult> {
    const guildId = options.guildId.trim();
    if (guildId === "") {
      return this.musicResult(false, "Guild Discord tidak diketahui.", undefined);
    }
    const state = this.getOrCreateMusicState(guildId);
    switch (action) {
      case "play": {
        const query = (options.query ?? "").trim();
        if (query === "") {
          return this.musicResult(false, "Query lagu wajib diisi.", state);
        }
        if (this.connectedGuildId !== guildId || this.player === null || this.connection === null) {
          return this.musicResult(false, "Bot belum bergabung ke voice channel di server ini.", state);
        }
        let track: MusicTrack;
        try {
          track = await this.musicCache.resolve(query);
        } catch (error) {
          return this.musicResult(false, describeError(error), state);
        }
        if (state.current === null) {
          state.current = track;
          state.paused = false;
          state.pausedForTts = false;
          state.elapsedMs = 0;
          if (!this.startCurrentTrack(guildId, state)) {
            state.current = null;
            state.elapsedMs = 0;
            return this.musicResult(false, `Gagal memulai pemutaran: ${track.title}`, state);
          }
          const suffix = this.ttsActive ? " (diputar setelah Kiara selesai bicara)" : "";
          return this.musicResult(true, `Memutar: ${track.title}${suffix}`, state);
        }
        state.queue.push(track);
        return this.musicResult(true, `Ditambahkan ke antrean: ${track.title} (posisi ${state.queue.length})`, state);
      }
      case "pause": {
        if (state.current === null) {
          return this.musicResult(false, "Tidak ada lagu yang sedang diputar.", state);
        }
        if (state.paused) {
          return this.musicResult(true, `Musik sudah dijeda: ${state.current.title}`, state);
        }
        state.paused = true;
        if (!state.pausedForTts) {
          this.stopMusicSegment(state, true);
        }
        return this.musicResult(true, `Musik dijeda: ${state.current.title}`, state);
      }
      case "resume": {
        if (state.current === null) {
          return this.musicResult(false, "Tidak ada lagu di antrean.", state);
        }
        if (!state.paused && !state.pausedForTts) {
          return this.musicResult(true, `Musik sedang diputar: ${state.current.title}`, state);
        }
        if (state.pausedForTts) {
          state.paused = false;
          if (this.ttsActive) {
            return this.musicResult(true, `Musik akan dilanjutkan setelah Kiara selesai bicara: ${state.current.title}`, state);
          }
          state.pausedForTts = false;
          if (!this.startCurrentTrack(guildId, state)) {
            return this.musicResult(false, `Gagal melanjutkan musik: ${state.current.title}`, state);
          }
          return this.musicResult(true, `Melanjutkan: ${state.current.title}`, state);
        }
        state.paused = false;
        if (!this.startCurrentTrack(guildId, state)) {
          return this.musicResult(false, `Gagal melanjutkan musik: ${state.current.title}`, state);
        }
        return this.musicResult(true, `Melanjutkan: ${state.current.title}`, state);
      }
      case "skip": {
        if (state.current === null && state.queue.length === 0) {
          return this.musicResult(false, "Tidak ada lagu yang bisa dilewati.", state);
        }
        const skippedTitle = state.current?.title ?? "";
        this.stopMusicSegment(state, false);
        state.elapsedMs = 0;
        state.paused = false;
        state.pausedForTts = false;
        const next = state.queue.shift();
        state.current = next ?? null;
        if (next === undefined) {
          const message = skippedTitle === "" ? "Antrean kosong." : `Lagu ${skippedTitle} dilewati. Antrean kosong.`;
          return this.musicResult(true, message, state);
        }
        if (this.ttsActive) {
          state.pausedForTts = true;
          return this.musicResult(true, `Lagu ${skippedTitle} dilewati. Berikutnya: ${next.title} (diputar setelah Kiara selesai bicara)`, state);
        }
        if (!this.startCurrentTrack(guildId, state)) {
          return this.musicResult(false, `Gagal memutar lagu berikutnya: ${next.title}`, state);
        }
        const message = skippedTitle === ""
          ? `Sekarang memutar: ${next.title}`
          : `Lagu ${skippedTitle} dilewati. Sekarang memutar: ${next.title}`;
        return this.musicResult(true, message, state);
      }
      case "stop": {
        this.stopMusicSegment(state, false);
        state.queue = [];
        state.current = null;
        state.paused = false;
        state.pausedForTts = false;
        state.elapsedMs = 0;
        return this.musicResult(true, "Musik dihentikan dan antrean dikosongkan.", state);
      }
      case "volume": {
        const level = options.level ?? 0;
        if (level < 10 || level > 100) {
          return this.musicResult(false, "Level volume harus berada di antara 10 dan 100.", state);
        }
        state.volume = level / 100;
        state.resource?.volume?.setVolume(state.volume);
        return this.musicResult(true, `Volume musik diatur ke ${level}%.`, state);
      }
      case "queue": {
        const lines: string[] = [];
        if (state.current === null) {
          lines.push("Tidak ada lagu yang sedang diputar.");
        } else {
          const pausedLabel = state.paused || state.pausedForTts ? " (dijeda)" : "";
          lines.push(`Sedang diputar: ${state.current.title}${pausedLabel}.`);
        }
        if (state.queue.length === 0) {
          lines.push("Antrean kosong.");
        } else {
          const items = state.queue.map((item, index) => `${index + 1}. ${item.title}`).join(", ");
          lines.push(`Antrean (${state.queue.length}): ${items}.`);
        }
        return this.musicResult(true, lines.join(" "), state);
      }
      default:
        return this.musicResult(false, `Action musik tidak dikenal: ${String(action)}`, state);
    }
  }

  private getOrCreateMusicState(guildId: string): GuildMusicState {
    const existing = this.musicStates.get(guildId);
    if (existing !== undefined) {
      return existing;
    }
    const state: GuildMusicState = {
      queue: [],
      current: null,
      paused: false,
      pausedForTts: false,
      volume: 0.65,
      elapsedMs: 0,
      segmentStartedAt: 0,
      resource: null,
      stream: null,
    };
    this.musicStates.set(guildId, state);
    return state;
  }

  private musicResult(ok: boolean, message: string, state: GuildMusicState | undefined): MusicControlResult {
    return {
      ok,
      message,
      playing: state?.current?.title ?? "",
      paused: state !== undefined && (state.paused || state.pausedForTts),
      volume: state === undefined ? 0 : Math.round(state.volume * 100),
      queue: state?.queue.map((item) => item.title) ?? [],
    };
  }

  private startCurrentTrack(guildId: string, state: GuildMusicState): boolean {
    const player = this.player;
    if (player === null || this.connection === null || this.leaving || state.current === null) {
      return false;
    }
    if (!existsSync(state.current.filePath)) {
      this.deps.logger.warn(`berkas musik tidak ditemukan: ${state.current.filePath}`);
      return false;
    }
    if (this.ttsActive) {
      state.pausedForTts = true;
      return true;
    }
    const offsetMs = Math.max(0, state.elapsedMs);
    const args = buildMusicFfmpegArgs(state.current.filePath, offsetMs);
    let proc: ChildProcess;
    try {
      proc = spawn(ffmpegPath, args, { stdio: ["ignore", "pipe", "pipe"] });
    } catch (error) {
      this.deps.logger.warn(`gagal menjalankan ffmpeg musik: ${describeError(error)}`);
      return false;
    }
    const stdout = proc.stdout;
    if (stdout === null) {
      try {
        proc.kill("SIGKILL");
      } catch {
        return false;
      }
      return false;
    }
    proc.stderr?.on("data", (chunk: Buffer) => {
      const text = chunk.toString("utf8").trim();
      if (text !== "") {
        this.deps.logger.warn(`ffmpeg musik: ${text.slice(0, 240)}`);
      }
    });
    proc.on("error", (error: Error) => {
      this.deps.logger.warn(`ffmpeg musik gagal: ${describeError(error)}`);
    });
    let resource: AudioResource;
    try {
      resource = createAudioResource(stdout, { inputType: StreamType.Raw, inlineVolume: true });
    } catch (error) {
      try {
        proc.kill("SIGKILL");
      } catch {
        return false;
      }
      this.deps.logger.warn(`gagal membuat resource musik: ${describeError(error)}`);
      return false;
    }
    resource.volume?.setVolume(state.volume);
    this.currentMusicResource = null;
    this.currentMusicGuildId = "";
    player.stop(true);
    state.resource = resource;
    state.stream = proc;
    state.segmentStartedAt = Date.now();
    state.pausedForTts = false;
    this.currentMusicResource = resource;
    this.currentMusicGuildId = guildId;
    player.play(resource);
    this.deps.logger.info(
      `memutar musik di guild ${guildId}: ${state.current.title} (offset ${Math.round(offsetMs)}ms, volume ${Math.round(state.volume * 100)}%)`,
    );
    return true;
  }

  private stopMusicSegment(state: GuildMusicState, accumulateElapsed: boolean): void {
    if (accumulateElapsed && state.segmentStartedAt > 0) {
      state.elapsedMs += Date.now() - state.segmentStartedAt;
    }
    state.segmentStartedAt = 0;
    if (state.resource !== null && this.currentMusicResource === state.resource) {
      this.currentMusicResource = null;
      this.currentMusicGuildId = "";
    }
    const proc = state.stream;
    state.stream = null;
    state.resource = null;
    if (proc !== null) {
      this.killMusicProcess(proc);
    }
    this.player?.stop(true);
  }

  private killMusicProcess(proc: ChildProcess): void {
    try {
      proc.stdout?.destroy();
    } catch {
      return;
    }
    try {
      proc.kill("SIGKILL");
    } catch {
      return;
    }
  }

  private handleMusicPlayerIdle(): void {
    const resource = this.currentMusicResource;
    if (resource === null) {
      return;
    }
    const guildId = this.currentMusicGuildId;
    this.currentMusicResource = null;
    this.currentMusicGuildId = "";
    const state = this.musicStates.get(guildId);
    if (state === undefined || state.resource !== resource) {
      return;
    }
    const finishedTitle = state.current?.title ?? "";
    const proc = state.stream;
    state.stream = null;
    state.resource = null;
    state.segmentStartedAt = 0;
    state.elapsedMs = 0;
    state.current = null;
    if (proc !== null) {
      this.killMusicProcess(proc);
    }
    if (this.ttsActive) {
      state.pausedForTts = true;
      return;
    }
    const next = state.queue.shift();
    if (next === undefined) {
      this.deps.logger.info(`pemutaran musik selesai di guild ${guildId}: ${finishedTitle}`);
      return;
    }
    state.current = next;
    this.startCurrentTrack(guildId, state);
  }

  private pauseMusicForTts(): void {
    const guildId = this.connectedGuildId;
    if (guildId === "") {
      return;
    }
    const state = this.musicStates.get(guildId);
    if (state === undefined || state.current === null || state.paused || state.pausedForTts) {
      return;
    }
    if (state.resource !== null) {
      this.stopMusicSegment(state, true);
    }
    state.pausedForTts = true;
    this.deps.logger.info(`musik dijeda sementara untuk TTS di guild ${guildId}: ${state.current.title}`);
  }

  private restoreMusicAfterTts(): void {
    const guildId = this.connectedGuildId;
    if (guildId === "") {
      return;
    }
    const state = this.musicStates.get(guildId);
    if (state === undefined || !state.pausedForTts) {
      return;
    }
    state.pausedForTts = false;
    if (state.paused || state.current === null) {
      return;
    }
    if (this.startCurrentTrack(guildId, state)) {
      this.deps.logger.info(`musik dilanjutkan setelah TTS di guild ${guildId}: ${state.current.title}`);
    }
  }

  private clearAllMusic(): void {
    for (const state of this.musicStates.values()) {
      const proc = state.stream;
      state.stream = null;
      state.resource = null;
      if (proc !== null) {
        this.killMusicProcess(proc);
      }
    }
    this.musicStates.clear();
    this.currentMusicResource = null;
    this.currentMusicGuildId = "";
  }

  private clearGuildVoiceWindow(guildId: string): void {
    if (guildId === "") {
      return;
    }
    this.lastBotSpokeAt.delete(guildId);
    this.lastInteractedUserId.delete(guildId);
    this.lastInteractedUserName.delete(guildId);
    this.lastBargeInAt.delete(guildId);
    this.lastFastSoundboardAt.delete(guildId);
    this.recentTranscripts.delete(guildId);
  }

  setSessionId(sessionId: string): void {
    const trimmed = sessionId.trim();
    if (this.connection !== null && trimmed !== "") {
      this.sessionId = trimmed;
    }
  }

  private createAbortController(): AbortController {
    const controller = new AbortController();
    this.activeControllers.add(controller);
    return controller;
  }

  private releaseAbortController(controller: AbortController): void {
    this.activeControllers.delete(controller);
  }

  private abortActiveRequests(): void {
    for (const controller of this.activeControllers) {
      controller.abort();
    }
    this.activeControllers.clear();
  }

  private isAbortError(error: unknown): boolean {
    return error instanceof Error && (error.name === "AbortError" || error.message.includes("request dibatalkan"));
  }

  private async callDaemon(
    type: string,
    payload: unknown,
    timeoutMs: number,
    idleTimeoutMs?: number,
    onDelta?: (text: string) => void,
    onProgress?: (progressMessage: string) => void,
  ): Promise<DaemonMessage> {
    const controller = this.createAbortController();
    try {
      const options: {
        timeoutMs?: number;
        idleTimeoutMs?: number;
        signal: AbortSignal;
        onDelta?: (text: string) => void;
        onProgress?: (progress: ChatProgress) => void;
      } = idleTimeoutMs === undefined
        ? { timeoutMs, signal: controller.signal }
        : { idleTimeoutMs, signal: controller.signal };
      if (onDelta !== undefined) {
        options.onDelta = onDelta;
      }
      if (onProgress !== undefined) {
        options.onProgress = (progress) => onProgress(progress.message);
      }
      return await this.deps.daemon.call(type, payload, options);
    } finally {
      this.releaseAbortController(controller);
    }
  }

  private isBotResponding(): boolean {
    // Only treat speech as barge-in once Kiara has actually started producing/playing audio.
    // While the LLM is still thinking (activeControllers), a new utterance is queued as the next
    // turn instead of cancelling the current request; this prevents noise/late speech from
    // starving every reply before it ever reaches TTS.
    return this.ttsActive
      || this.activeStreamingTurn !== null
      || this.abortPlayback !== null
      || this.activeFillerAbort !== null;
  }

  private handleBargeIn(): void {
    if (!this.isBotResponding()) {
      return;
    }
    this.interruptionEpoch += 1;
    this.ttsActive = false;
    this.suppressCaptureUntil = 0;
    this.answerQueue.clearPending("barge-in");
    if (this.connectedGuildId !== "") {
      this.lastBargeInAt.set(this.connectedGuildId, Date.now());
    }
    this.abortActiveRequests();
    const streamingTurn = this.activeStreamingTurn;
    this.activeStreamingTurn = null;
    streamingTurn?.abort();
    this.stopFillerClip();
    const abortPlayback = this.abortPlayback;
    this.abortPlayback = null;
    abortPlayback?.();
    this.deps.logger.info("barge-in terdeteksi; pemutaran TTS dihentikan dan request dibatalkan");
  }

  private shouldCancelThinkingTurn(): boolean {
    return this.answerQueue.active && !this.isBotResponding();
  }

  private cancelThinkingTurn(reason: string): void {
    const previousEpoch = this.interruptionEpoch;
    this.interruptionEpoch += 1;
    this.ttsActive = false;
    this.suppressCaptureUntil = 0;
    const hadActiveJob = this.answerQueue.cancelActive(reason);
    this.abortActiveRequests();
    const streamingTurn = this.activeStreamingTurn;
    if (streamingTurn !== null) {
      this.activeStreamingTurn = null;
      streamingTurn.abort();
    }
    this.stopFillerClip();
    const abortPlayback = this.abortPlayback;
    if (abortPlayback !== null) {
      this.abortPlayback = null;
      abortPlayback();
    }
    this.deps.logger.info(
      `request lama dibatalkan sebelum audio (${reason}; active_job=${hadActiveJob}; epoch ${previousEpoch} -> ${this.interruptionEpoch})`,
    );
  }

  private warmStreamingTTS(): void {
    void this.ensureTTSProvider()
      .then((provider) => provider?.prewarm())
      .catch((error: unknown) => this.deps.logger.warn(`prewarm TTS streaming gagal: ${describeError(error)}`));
  }

  private async ensureTTSProvider(): Promise<ElevenLabsTTSProvider | null> {
    if (this.ttsProvider !== null) {
      return this.ttsProvider;
    }
    if (this.ttsProviderLoading !== null) {
      return this.ttsProviderLoading;
    }
    if (this.ttsProviderResolvedAt > 0 && Date.now() - this.ttsProviderResolvedAt < 60_000) {
      return null;
    }
    this.ttsProviderLoading = this.loadTTSProvider();
    try {
      return await this.ttsProviderLoading;
    } finally {
      this.ttsProviderLoading = null;
    }
  }

  invalidateTTSProvider(reason: string): void {
    this.ttsConfigVersion += 1;
    const provider = this.ttsProvider;
    this.ttsProvider = null;
    this.ttsProviderResolvedAt = 0;
    this.ttsProviderLoading = null;
    if (provider !== null) {
      provider.dispose();
    }
    this.deps.logger.info(`TTS provider di-reset: ${reason}`);
  }

  private async loadTTSProvider(): Promise<ElevenLabsTTSProvider | null> {
    const version = this.ttsConfigVersion;
    const remote: Record<string, string> = {};
    try {
      const message = await this.deps.daemon.call(
        "config_get",
        { keys: elevenLabsConfigKeys, reveal: true },
        { timeoutMs: 5000 },
      );
      for (const entry of parseConfigEntries(message.payload)) {
        remote[entry.key] = entry.value;
      }
    } catch (error) {
      this.deps.logger.info(`konfigurasi TTS streaming tidak terbaca dari daemon: ${describeError(error)}`);
    }
    if (version !== this.ttsConfigVersion) {
      return null;
    }
    const decision = resolveElevenLabsStreamingConfig(process.env, remote);
    this.ttsProviderResolvedAt = Date.now();
    if (!decision.enabled) {
      if (decision.reason === "incompatible-model") {
        this.deps.logger.info(
          `TTS streaming nonaktif: ${decision.requestedModelId ?? "tidak diketahui"} memakai REST daemon (sumber_model=${decision.modelSource ?? "db"})`,
        );
      } else if (decision.reason === "invalid-output-format") {
        this.deps.logger.warn(
          `TTS streaming nonaktif: output format tidak valid; memakai REST daemon (sumber_model=${decision.modelSource ?? "db"})`,
        );
      }
      return null;
    }
    const config = decision.config;
    const provider = new ElevenLabsTTSProvider(config, this.deps.logger);
    this.ttsProvider = provider;
    provider.prewarm();
    this.deps.logger.info(
      `TTS streaming aktif: ${config.modelId} output_format=${config.outputFormat} prewarm=${config.prewarmEnabled} sumber_model=${config.modelSource ?? "default"}`,
    );
    return provider;
  }

  private async transcribeBatchViaDaemon(pcm: Buffer): Promise<string> {
    const wavPath = createTempWav("stt");
    this.tempFiles.add(wavPath);
    let debugPrefix: string | null = null;
    try {
      await convertPcmToWav(pcm, wavPath);
      debugPrefix = await saveSttDebugCapture(pcm, wavPath);
      if (debugPrefix !== null) {
        this.deps.logger.info(`STT debug dump disimpan: ${debugPrefix}-*.wav`);
      }
      const message = await this.callDaemon("transcribe_audio", { path: wavPath }, transcribeTimeoutMs);
      const text = parseTranscription(message.payload).text.trim();
      if (debugPrefix !== null) {
        await writeSttDebugResult(debugPrefix, text, "");
      }
      return text;
    } catch (error) {
      if (debugPrefix !== null) {
        await writeSttDebugResult(debugPrefix, "", describeError(error));
      }
      throw error;
    } finally {
      await removeFile(wavPath);
      this.tempFiles.delete(wavPath);
    }
  }

  private createStreamingTurn(
    provider: ElevenLabsTTSProvider,
    epoch: number,
    telemetry: VoiceLatency,
    onFirstAudio: () => void,
  ): ActiveStreamingTurn {
    const queue = new PcmPlaybackQueue();
    let state: ActiveStreamingTurn | null = null;
    const stream = provider.openStream({
      onAudio: (pcm) => {
        const turn = state;
        if (turn === null || turn.aborted || turn.epoch !== this.interruptionEpoch) {
          return;
        }
        if (!turn.receivedAudio) {
          turn.receivedAudio = true;
          telemetry.ttsFirstAudioAt = performance.now();
          onFirstAudio();
        }
        if (!turn.queue.push(pcm) && !turn.queue.closed) {
          this.deps.logger.warn("buffer audio TTS penuh; chunk dibuang");
        }
        if (turn.playbackPromise === null) {
          this.startStreamingPlayback(turn, telemetry);
        }
      },
      onError: (error) => {
        const turn = state;
        if (turn === null) {
          return;
        }
        if (turn.failed === null) {
          turn.failed = error;
        }
        turn.queue.abort(error);
        this.stopStreamingPlayback(turn);
      },
    });
    const turn: ActiveStreamingTurn = {
      epoch,
      queue,
      stream,
      failed: null,
      receivedAudio: false,
      playbackPromise: null,
      stopPlayback: null,
      aborted: false,
      abort: () => undefined,
    };
    turn.abort = (): void => {
      if (turn.aborted) {
        return;
      }
      turn.aborted = true;
      stream.cancel();
      queue.abort();
      this.stopStreamingPlayback(turn);
    };
    state = turn;
    void stream.done.catch((error: unknown) => {
      if (turn.failed === null) {
        turn.failed = error instanceof Error ? error : new Error(describeError(error));
      }
      turn.queue.abort(turn.failed);
      this.stopStreamingPlayback(turn);
    });
    this.activeStreamingTurn = turn;
    return turn;
  }

  private startStreamingPlayback(turn: ActiveStreamingTurn, telemetry: VoiceLatency): void {
    const player = this.player;
    if (player === null || this.leaving || turn.aborted || turn.epoch !== this.interruptionEpoch) {
      turn.queue.abort();
      return;
    }
    this.ttsActive = true;
    this.pauseMusicForTts();
    this.stopFillerClip();
    player.stop(true);
    let resource: AudioResource;
    try {
      resource = createAudioResource(turn.queue.readable, { inputType: StreamType.Raw });
    } catch (error) {
      if (turn.failed === null) {
        turn.failed = error instanceof Error ? error : new Error(describeError(error));
      }
      turn.queue.abort(turn.failed);
      return;
    }
    turn.playbackPromise = new Promise<void>((resolve) => {
      let settled = false;
      const cleanup = (): void => {
        clearTimeout(timer);
        player.off(AudioPlayerStatus.Idle, onIdle);
        player.off(AudioPlayerStatus.Playing, onPlaying);
        player.off("error", onError);
        if (this.abortPlayback === stop) {
          this.abortPlayback = null;
        }
        if (turn.stopPlayback === stop) {
          turn.stopPlayback = null;
        }
      };
      const finish = (): void => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        resolve();
      };
      const onIdle = (): void => {
        turn.queue.end();
        finish();
      };
      const onPlaying = (): void => {
        if (telemetry.firstAudioPlayedAt === undefined) {
          telemetry.firstAudioPlayedAt = performance.now();
          this.emitLatency(telemetry);
        }
      };
      const onError = (error: Error): void => {
        if (turn.failed === null) {
          turn.failed = error;
        }
        turn.queue.abort(error);
        finish();
      };
      const stop = (): void => {
        turn.queue.abort();
        try {
          player.stop(true);
        } catch {
          // ignore stop failure during cleanup
        }
        finish();
      };
      const timer = setTimeout(() => {
        if (turn.failed === null) {
          turn.failed = new Error("pemutaran audio streaming melebihi batas waktu");
        }
        turn.abort();
      }, playbackTimeoutMs);
      turn.stopPlayback = stop;
      this.abortPlayback = stop;
      player.on(AudioPlayerStatus.Idle, onIdle);
      player.on(AudioPlayerStatus.Playing, onPlaying);
      player.on("error", onError);
      try {
        player.play(resource);
      } catch (error) {
        if (turn.failed === null) {
          turn.failed = error instanceof Error ? error : new Error(describeError(error));
        }
        finish();
      }
    });
  }

  private stopStreamingPlayback(turn: ActiveStreamingTurn): void {
    const stop = turn.stopPlayback;
    turn.stopPlayback = null;
    if (this.abortPlayback === stop) {
      this.abortPlayback = null;
    }
    stop?.();
  }

  private clearActiveStreamingTurn(turn: ActiveStreamingTurn): void {
    if (this.activeStreamingTurn === turn) {
      this.activeStreamingTurn = null;
    }
    if (turn.epoch === this.interruptionEpoch) {
      this.ttsActive = false;
      if (turn.receivedAudio) {
        this.suppressCaptureUntil = Date.now() + postTtsCooldownMs;
      }
    }
  }

  private stopFillerClip(): void {
    const abort = this.activeFillerAbort;
    this.activeFillerAbort = null;
    abort?.();
  }

  private async playFillerClip(path: string): Promise<void> {
    if (!this.active || this.leaving || this.ttsActive || this.abortPlayback !== null) {
      return;
    }
    this.pauseMusicForTts();
    const task = this.playFile(path);
    const abort = this.abortPlayback;
    this.activeFillerAbort = abort;
    try {
      await task;
    } finally {
      if (this.activeFillerAbort === abort) {
        this.activeFillerAbort = null;
      }
    }
  }

  private async playSpokenProgressFiller(
    text: string,
    epoch: number,
    isCancelled: () => boolean,
  ): Promise<void> {
    if (epoch !== this.interruptionEpoch || this.leaving || isCancelled()) {
      return;
    }
    const message = await this.callDaemon("synthesize_speech", { text }, 8000);
    const speech = parseSpeech(message.payload);
    try {
      if (epoch !== this.interruptionEpoch || this.leaving || isCancelled()) {
        return;
      }
      await this.playFillerClip(speech.path);
    } finally {
      await removeFile(speech.path);
    }
  }

  private async speakStreamingText(text: string, epoch: number): Promise<boolean> {
    if (epoch !== this.interruptionEpoch || this.leaving) {
      return true;
    }
    const provider = await this.ensureTTSProvider().catch((error: unknown) => {
      this.deps.logger.warn(`gagal memuat TTS streaming: ${describeError(error)}`);
      return null;
    });
    if (provider === null) {
      return false;
    }
    if (epoch !== this.interruptionEpoch || this.leaving) {
      return true;
    }
    const now = performance.now();
    const telemetry: VoiceLatency = {
      captureStartedAt: now,
      vadEndAt: now,
      emitted: true,
    };
    const turn = this.createStreamingTurn(provider, epoch, telemetry, () => undefined);
    turn.stream.write(text);
    turn.stream.end();
    let doneError: Error | null = null;
    try {
      await turn.stream.done;
    } catch (error) {
      doneError = error instanceof Error ? error : new Error(describeError(error));
    }
    turn.queue.end();
    if (turn.playbackPromise !== null) {
      await turn.playbackPromise;
    }
    const failed = turn.failed ?? doneError;
    const hadAudio = turn.receivedAudio;
    this.clearActiveStreamingTurn(turn);
    if (epoch !== this.interruptionEpoch) {
      return true;
    }
    if (failed !== null) {
      if (hadAudio) {
        this.deps.logger.warn(`TTS streaming terputus setelah audio berjalan: ${describeError(failed)}`);
        this.markVoiceReplyFinished(this.connectedGuildId, epoch);
        return true;
      }
      this.deps.logger.warn(`TTS streaming gagal sebelum audio, fallback ke daemon: ${describeError(failed)}`);
      return false;
    }
    if (!hadAudio) {
      return false;
    }
    this.markVoiceReplyFinished(this.connectedGuildId, epoch);
    return true;
  }

  private emitLatency(telemetry: VoiceLatency): void {
    if (telemetry.emitted) {
      return;
    }
    telemetry.emitted = true;
    const metric = (value: number | undefined): string => {
      if (value === undefined) {
        return "-1";
      }
      return String(Math.max(0, Math.round(value)));
    };
    const vadEnd = telemetry.vadEndAt - telemetry.captureStartedAt;
    const sttFinal = telemetry.sttFinalAt !== undefined ? telemetry.sttFinalAt - telemetry.vadEndAt : undefined;
    const queueWait = telemetry.llmRequestStartedAt !== undefined && telemetry.sttFinalAt !== undefined
      ? telemetry.llmRequestStartedAt - telemetry.sttFinalAt
      : undefined;
    const llmFirstContent = telemetry.llmFirstContentAt !== undefined && telemetry.llmRequestStartedAt !== undefined
      ? telemetry.llmFirstContentAt - telemetry.llmRequestStartedAt
      : undefined;
    const toolTotal = telemetry.toolTotalMs;
    const ttsFirst = telemetry.ttsFirstAudioAt !== undefined && telemetry.ttsRequestStartedAt !== undefined
      ? telemetry.ttsFirstAudioAt - telemetry.ttsRequestStartedAt
      : undefined;
    const total = telemetry.firstAudioPlayedAt !== undefined
      ? telemetry.firstAudioPlayedAt - telemetry.vadEndAt
      : undefined;
    this.deps.logger.info(
      `voice latency vad_end_ms=${metric(vadEnd)} stt_final_ms=${metric(sttFinal)} ` +
      `queue_wait_ms=${metric(queueWait)} llm_request_to_first_content_ms=${metric(llmFirstContent)} ` +
      `tool_total_ms=${metric(toolTotal)} tts_first_audio_ms=${metric(ttsFirst)} total_e2e_ms=${metric(total)}`,
    );
    const clean = (value: number | undefined): number | null => (
      value === undefined ? null : Math.max(0, Math.round(value))
    );
    this.latencySamples.push({
      capturedAt: new Date().toISOString(),
      vadEndMs: clean(vadEnd),
      sttFinalMs: clean(sttFinal),
      queueWaitMs: clean(queueWait),
      llmFirstContentMs: clean(llmFirstContent),
      toolTotalMs: clean(toolTotal),
      ttsFirstAudioMs: clean(ttsFirst),
      totalE2eMs: clean(total),
    });
    if (this.latencySamples.length > latencySampleLimit) {
      this.latencySamples.splice(0, this.latencySamples.length - latencySampleLimit);
    }
  }

  private capture(userId: string): void {
    if (this.leaving || this.connection === null) {
      return;
    }
    if (Date.now() < this.suppressCaptureUntil) {
      return;
    }
    if (this.connectedGuild?.members.cache.get(userId)?.user.bot === true) {
      return;
    }
    if (this.subscriptions.has(userId)) {
      return;
    }

    let stream: AudioReceiveStream;
    try {
      stream = this.connection.receiver.subscribe(userId, {
        end: { behavior: EndBehaviorType.AfterSilence, duration: silenceDurationMs },
      });
    } catch (error) {
      this.deps.logger.warn(`gagal berlangganan audio user ${userId}: ${describeError(error)}`);
      return;
    }

    this.subscriptions.add(userId);
    this.activeCaptures += 1;
    const decoder = new prism.opus.Decoder({ rate: 48_000, channels: 2, frameSize: 960 });
    const vad = new VoiceActivityDetector({ sampleRate: 48_000, channels: 2, minimumThreshold: vadThreshold });
    const captureStartedAt = performance.now();
    const startedDuringResponse = this.isBotResponding();
    let recording = !startedDuringResponse;
    let bargeInTriggered = false;
    const chunks: Buffer[] = [];
    const prerollChunks: PrerollChunk[] = [];
    let prerollBytes = 0;
    let total = 0;
    let finished = false;
    let speechSeen = false;
    let speechStartedAt = 0;
    let silentMs = 0;
    let peakRms = 0;
    let sttSession: SttStreamSession | null = null;
    let finish: (reason?: SegmentCutReason) => void = () => undefined;
    let segmentEpoch = 0;
    let segmentCaptureEpoch = 0;

    const markSpeechCapture = (force: boolean): void => {
      if (!force && segmentCaptureEpoch !== 0) {
        return;
      }
      this.captureEpoch += 1;
      segmentCaptureEpoch = this.captureEpoch;
      segmentEpoch = this.interruptionEpoch;
      this.answerQueue.dropPendingBefore(this.captureEpoch);
      this.deps.logger.info(`voice capture baru epoch=${segmentEpoch} capture=${segmentCaptureEpoch}`);
    };

    const ensureSttSession = (): void => {
      if (sttSession !== null || !this.sttProvider.streaming) {
        return;
      }
      sttSession = this.sttProvider.startStream({
        onPartial: (text, isFinal) => {
          if (finished || text.trim() === "") {
            return;
          }
          if (isFinal) {
            this.deps.logger.info(`STT partial final (${userId}): ${text}`);
          }
        },
        onEndpoint: () => {
          if (finished || !recording || !speechSeen) {
            return;
          }
          finish(silentMs >= silenceDurationMs ? "silence" : "manual");
        },
      });
    };

    const addPreroll = (buffer: Buffer): void => {
      prerollChunks.push({ buffer, size: buffer.length });
      prerollBytes += buffer.length;
      while (prerollBytes > maxPrerollBytes && prerollChunks.length > 0) {
        const dropped = prerollChunks.shift();
        if (dropped !== undefined) {
          prerollBytes -= dropped.size;
        }
      }
    };

    const startRecordingFromPreroll = (): void => {
      recording = true;
      speechSeen = true;
      if (speechStartedAt === 0) {
        speechStartedAt = performance.now();
      }
      markSpeechCapture(false);
      ensureSttSession();
      for (const item of prerollChunks) {
        if (total >= maxCaptureBytes) {
          break;
        }
        chunks.push(item.buffer);
        total += item.size;
        sttSession?.pushPcm48kStereo(item.buffer);
      }
      prerollChunks.length = 0;
      prerollBytes = 0;
    };

    finish = (reason = "manual"): void => {
      if (finished) {
        return;
      }
      finished = true;
      this.subscriptions.delete(userId);
      this.activeCaptures = Math.max(0, this.activeCaptures - 1);
      try {
        stream.destroy();
      } catch {
        // ignore stream destroy failure
      }
      const speechMs = speechStartedAt > 0 ? performance.now() - speechStartedAt : 0;
      if (speechSeen && segmentCaptureEpoch !== 0) {
        this.deps.logger.info(
          `voice segment cut reason=${reason} speech_ms=${Math.max(0, Math.round(speechMs))} ` +
          `silence_wait_ms=${Math.max(0, Math.round(silentMs))} peak_rms=${Math.max(0, Math.round(peakRms))} ` +
          `noise_floor=${Math.max(0, Math.round(vad.getNoiseFloor()))}`,
        );
      }
      if (startedDuringResponse && !bargeInTriggered) {
        sttSession?.cancel();
        this.flushPendingBackgroundFollowUp();
        return;
      }
      if (segmentCaptureEpoch === 0) {
        sttSession?.cancel();
        this.flushPendingBackgroundFollowUp();
        return;
      }
      const pcm = Buffer.concat(chunks);
      let sttPromise: Promise<string> | null = null;
      if (sttSession !== null) {
        sttPromise = sttSession.finish().catch((error: unknown) => {
          this.deps.logger.warn(`STT streaming gagal: ${describeError(error)}`);
          return "";
        });
      }
      const segment: AudioSegment = {
        userId,
        startedDuringTts: startedDuringResponse,
        bargeIn: bargeInTriggered,
        startedAt: captureStartedAt,
        vadEndAt: performance.now(),
        sttPromise,
        epoch: segmentEpoch,
        captureEpoch: segmentCaptureEpoch,
      };
      this.activeSegments += 1;
      void this.handleCapturedSegment(pcm, segment)
        .catch((error: unknown) => {
          if (!this.isAbortError(error)) {
            this.deps.logger.error(`pemrosesan voice gagal: ${describeError(error)}`);
          }
        })
        .finally(() => {
          this.activeSegments = Math.max(0, this.activeSegments - 1);
          this.flushPendingBackgroundFollowUp();
        });
    };

    if (recording) {
      ensureSttSession();
    }

    decoder.on("data", (chunk: Buffer) => {
      if (finished) {
        return;
      }
      const buffer = Buffer.from(chunk);
      if (recording) {
        if (total < maxCaptureBytes) {
          chunks.push(buffer);
          total += buffer.length;
          sttSession?.pushPcm48kStereo(buffer);
        }
      } else {
        addPreroll(buffer);
      }

      const result = vad.process(buffer);
      peakRms = Math.max(peakRms, result.filteredRms);
      if (this.isBotResponding() && !bargeInTriggered && result.consecutiveActiveMs >= bargeInMs) {
        bargeInTriggered = true;
        this.handleBargeIn();
        if (!recording) {
          startRecordingFromPreroll();
        } else {
          markSpeechCapture(true);
        }
      }
      if (recording) {
        if (result.active) {
          if (!speechSeen) {
            speechStartedAt = performance.now();
          }
          speechSeen = true;
          markSpeechCapture(false);
          silentMs = 0;
        } else if (speechSeen) {
          silentMs += buffer.length / captureBytesPerMs;
        }
        if (speechSeen) {
          const speechMs = speechStartedAt > 0 ? performance.now() - speechStartedAt : 0;
          const cutReason = evaluateSegmentCut({
            speechMs,
            silenceMs: silentMs,
            silenceThresholdMs: silenceDurationMs,
            maxUtteranceMs,
          });
          if (cutReason !== null) {
            finish(cutReason);
          }
        }
      }
    });
    decoder.once("end", () => {
      finish(speechSeen && silentMs >= silenceDurationMs ? "silence" : "manual");
    });
    decoder.once("error", (error: Error) => {
      if (!finished) {
        this.deps.logger.warn(`gagal decode opus: ${describeError(error)}`);
      }
      finish("manual");
    });
    stream.once("error", (error: Error) => {
      if (!finished) {
        this.deps.logger.warn(`stream audio gagal: ${describeError(error)}`);
      }
      finish("manual");
    });
    stream.pipe(decoder);
  }

  private enqueueAndWait(task: () => Promise<void>): Promise<void> {
    const next = this.queue
      .then(task)
      .catch((error: unknown) => {
        if (this.isAbortError(error)) {
          this.deps.logger.info("pemrosesan voice dibatalkan karena barge-in");
          return;
        }
        this.deps.logger.error(`pemrosesan voice gagal: ${describeError(error)}`);
      });
    this.queue = next;
    return next;
  }

  private cancelBackgroundJobsForSession(sessionId: string, reason: string): void {
    const trimmed = sessionId.trim();
    if (trimmed === "") {
      return;
    }
    void this.deps.daemon
      .call("background_cancel", { session_id: trimmed, origin: "voice" }, { timeoutMs: 5000 })
      .then((message) => {
        const result = parseBackgroundCancelResult(message.payload);
        if (result.cancelled > 0) {
          this.deps.logger.info(
            `membatalkan ${result.cancelled} tugas background sesi ${trimmed} (${reason})`,
          );
        }
      })
      .catch((error: unknown) => {
        this.deps.logger.warn(
          `gagal membatalkan tugas background sesi ${trimmed} (${reason}): ${describeError(error)}`,
        );
      });
  }

  private isBusyForBackgroundFollowUp(): boolean {
    return this.answerQueue.busy
      || this.ttsActive
      || this.activeStreamingTurn !== null
      || this.abortPlayback !== null
      || this.activeFillerAbort !== null
      || this.activeCaptures > 0
      || this.activeSegments > 0
      || this.activeBackgroundFollowUpJobId !== "";
  }

  handleBackgroundTaskEvent(event: BackgroundTaskEvent): boolean {
    const voiceOrigin = event.origin === "voice" || (event.origin === "" && event.sessionId === this.sessionId);
    if (!voiceOrigin) {
      return false;
    }
    if (!this.active || this.leaving || this.connection === null) {
      return false;
    }
    if (event.guildId !== "" && event.guildId !== this.connectedGuildId) {
      return false;
    }
    if (!isReportableBackgroundStatus(event.status)) {
      if (event.status === "cancelled") {
        this.pendingBackgroundEvents = this.pendingBackgroundEvents.filter((item) => item.jobId !== event.jobId);
      }
      return true;
    }
    if (this.handledBackgroundJobIds.has(event.jobId)) {
      return true;
    }
    this.handledBackgroundJobIds.add(event.jobId);
    if (this.handledBackgroundJobIds.size > 200) {
      const oldest = this.handledBackgroundJobIds.values().next().value;
      if (typeof oldest === "string") {
        this.handledBackgroundJobIds.delete(oldest);
      }
    }
    this.pendingBackgroundEvents.push(event);
    this.flushPendingBackgroundFollowUp();
    return true;
  }

  private flushPendingBackgroundFollowUp(): void {
    if (this.pendingBackgroundEvents.length === 0) {
      return;
    }
    if (this.leaving || !this.active || this.connection === null) {
      return;
    }
    if (this.isBusyForBackgroundFollowUp() || this.answerQueue.busy) {
      return;
    }
    const event = this.pendingBackgroundEvents.shift();
    if (event === undefined) {
      return;
    }
    this.startBackgroundFollowUp(event);
  }

  private startBackgroundFollowUp(event: BackgroundTaskEvent): void {
    if (!this.active || this.leaving || this.connection === null) {
      return;
    }
    const epoch = this.interruptionEpoch;
    const speaker: SpeakerIdentity = {
      userId: event.userId.trim(),
      userName: event.userName.trim() === "" ? "Owner" : event.userName.trim(),
      isOwner: event.isOwner,
    };
    const payload: Record<string, unknown> = {
      session_id: this.sessionId,
      content: formatBackgroundFollowUp(event),
      user_id: speaker.userId,
      user_name: speaker.userName,
      is_owner: speaker.isOwner,
      is_direct_mention: true,
      available_sfx: this.soundboard.listNames(),
      system_hint:
        `${voiceSystemHint} ${voicePresenceHint} Ini laporan otomatis hasil tugas background, ` +
        "bukan ucapan baru user. Jika tujuan awal masih perlu langkah lanjutan, lanjutkan pekerjaan itu sekarang tanpa mengumumkan setiap langkah; " +
        "jika sudah selesai atau butuh keputusan user, beri ringkasan singkat 1-2 kalimat. Jangan mengulang ack 'bentar ya'.",
      origin: "voice",
    };
    if (voiceReasoningEffort !== "") {
      payload.reasoning_effort = voiceReasoningEffort;
    }
    if (this.connectedGuildId !== "") {
      payload.discord_context = {
        guild_id: this.connectedGuildId,
        channel_id: this.channel?.id ?? event.textChannelId,
        user_voice_channel_id: this.connectedVoiceChannelId,
      };
    }
    const statusLabel = event.status === "completed" ? "selesai" : "gagal";
    const now = performance.now();
    const telemetry: VoiceLatency = {
      captureStartedAt: now,
      vadEndAt: now,
      emitted: true,
    };
    this.activeBackgroundFollowUpJobId = event.jobId;
    this.deps.logger.info(
      `mengirim follow-up chat background ${event.jobId} tool=${event.tool} status=${event.status}`,
    );
    this.answerQueue.submit({
      epoch,
      captureEpoch: this.captureEpoch,
      label: `background ${event.jobId}`,
      cancel: () => {
        this.abortActiveRequests();
      },
      run: async () => {
        try {
          if (epoch !== this.interruptionEpoch) {
            return;
          }
          await this.enqueueAndWait(() => this.runAnswerTurn({
            epoch,
            payload,
            speaker,
            header: `🔔 Tugas background ${statusLabel} (${event.tool}).`,
            telemetry,
          }));
        } finally {
          if (this.activeBackgroundFollowUpJobId === event.jobId) {
            this.activeBackgroundFollowUpJobId = "";
          }
        }
      },
    });
  }

  private async handleOwnerCancelCommand(transcript: string): Promise<boolean> {
    const hadPendingNotice = this.pendingBackgroundEvents.length > 0;
    const hadActiveFollowUp = this.activeBackgroundFollowUpJobId !== "";
    let cancelled = 0;
    try {
      const message = await this.callDaemon(
        "background_cancel",
        { session_id: this.sessionId, origin: "voice" },
        8000,
      );
      cancelled = parseBackgroundCancelResult(message.payload).cancelled;
    } catch (error) {
      this.deps.logger.warn(`gagal membatalkan background task: ${describeError(error)}`);
    }
    if (cancelled === 0 && !hadPendingNotice && !hadActiveFollowUp) {
      return false;
    }
    this.interruptionEpoch += 1;
    this.ttsActive = false;
    this.suppressCaptureUntil = 0;
    this.answerQueue.clearPending("stop background dari user");
    this.pendingBackgroundEvents = [];
    this.activeBackgroundFollowUpJobId = "";
    if (this.connectedGuildId !== "") {
      this.lastBargeInAt.set(this.connectedGuildId, Date.now());
    }
    this.abortActiveRequests();
    const streamingTurn = this.activeStreamingTurn;
    this.activeStreamingTurn = null;
    streamingTurn?.abort();
    this.stopFillerClip();
    const abortPlayback = this.abortPlayback;
    this.abortPlayback = null;
    abortPlayback?.();
    this.deps.logger.info(
      `user membatalkan background task lewat "${transcript}": cancelled=${cancelled} pending=${hadPendingNotice} followup=${hadActiveFollowUp}`,
    );
    const acknowledgement = cancelled > 0
      ? `Oke, ${cancelled} tugas background sudah kubatalkan.`
      : "Oke, laporan tugas background-nya kulewati.";
    void this.speakCancelAcknowledgement(acknowledgement).catch((error: unknown) => {
      if (!this.isAbortError(error)) {
        this.deps.logger.warn(`gagal mengucapkan konfirmasi pembatalan: ${describeError(error)}`);
      }
    });
    return true;
  }

  private async speakCancelAcknowledgement(text: string): Promise<void> {
    const epoch = this.interruptionEpoch;
    if (!this.active || this.leaving || this.connection === null) {
      return;
    }
    try {
      await this.enqueueAndWait(async () => {
        if (epoch !== this.interruptionEpoch || this.leaving || this.connection === null) {
          return;
        }
        await this.sendLong(`🛑 ${text}`);
        const streamed = await this.speakStreamingText(text, epoch);
        if (!streamed) {
          await this.synthesizeAndPlay(text, epoch);
        }
      });
    } finally {
      this.flushPendingBackgroundFollowUp();
    }
  }

  private async handleCapturedSegment(pcm: Buffer, segment: AudioSegment): Promise<void> {
    if (this.leaving || this.connection === null) {
      return;
    }
    if (segment.startedDuringTts && !segment.bargeIn) {
      return;
    }
    if (Date.now() < this.suppressCaptureUntil) {
      return;
    }
    const stats = analyzePcm(pcm);
    if (stats.durationMs < minimumAudioMs) {
      return;
    }
    if (stats.rms < minimumRms) {
      this.deps.logger.info(`mengabaikan audio dengan RMS terlalu rendah (${Math.round(stats.rms)})`);
      return;
    }
    if (stats.peak < minimumPeak) {
      this.deps.logger.info("mengabaikan audio tanpa sinyal suara yang cukup");
      return;
    }

    let epoch = segment.epoch;
    const telemetry: VoiceLatency = {
      captureStartedAt: segment.startedAt,
      vadEndAt: segment.vadEndAt,
      emitted: false,
    };
    let transcript = "";
    try {
      if (segment.sttPromise !== null) {
        try {
          transcript = (await segment.sttPromise).trim();
        } catch (error) {
          if (this.isAbortError(error) || epoch !== this.interruptionEpoch) {
            return;
          }
          this.deps.logger.warn(`STT streaming gagal, fallback batch: ${describeError(error)}`);
        }
        if (epoch !== this.interruptionEpoch || segment.captureEpoch !== this.captureEpoch) {
          this.deps.logger.info(
            `hasil STT capture=${segment.captureEpoch} dibuang; epoch=${epoch} capture terbaru=${this.captureEpoch}`,
          );
          return;
        }
      }
      if (transcript === "") {
        try {
          transcript = (await this.sttProvider.transcribeBatch(pcm)).trim();
        } catch (error) {
          if (this.isAbortError(error) || epoch !== this.interruptionEpoch) {
            return;
          }
          throw error;
        }
      }
    } catch (error) {
      if (this.isAbortError(error) || epoch !== this.interruptionEpoch) {
        return;
      }
      throw error;
    }
    telemetry.sttFinalAt = performance.now();
    if (epoch !== this.interruptionEpoch || segment.captureEpoch !== this.captureEpoch) {
      this.deps.logger.info(
        `transkripsi capture=${segment.captureEpoch} dibuang; capture terbaru=${this.captureEpoch}`,
      );
      return;
    }
    const rawTranscript = transcript.trim();
    transcript = correctTranscript(rawTranscript);
    if (transcript !== rawTranscript) {
      this.deps.logger.info(`transkrip dikoreksi: ${rawTranscript} -> ${transcript}`);
    }
    if (transcript === "") {
      this.deps.logger.info("transkripsi kosong; audio diabaikan");
      return;
    }
    if (isHallucinationTranscript(transcript)) {
      this.deps.logger.info(`transkrip halusinasi diabaikan: ${transcript}`);
      return;
    }

    const speaker = await this.resolveSpeaker(segment.userId);
    if (epoch !== this.interruptionEpoch || segment.captureEpoch !== this.captureEpoch) {
      return;
    }
    if (speaker.isOwner) {
      this.deps.onOwnerActivity?.();
    }
    if (speaker.isOwner && isBackgroundCancelCommand(transcript)) {
      if (await this.handleOwnerCancelCommand(transcript)) {
        return;
      }
    }
    const guildId = this.connectedGuildId;
    const now = Date.now();
    this.soundboard.refresh();
    const fastClip = detectSoundboardTrigger(transcript);
    if (fastClip !== null) {
      const lastSpoke = this.lastBotSpokeAt.get(guildId) ?? 0;
      const inHotWindow = lastSpoke > 0 && now >= lastSpoke && now - lastSpoke <= voiceHotWindowMs;
      if (inHotWindow && await this.playFastSoundboard(guildId, fastClip, now)) {
        this.deps.logger.info(`soundboard trigger [${fastClip}] zero-token untuk transkrip: ${transcript}`);
        return;
      }
    }
    const lastInteractedUserId = this.lastInteractedUserId.get(guildId) ?? "";
    const lastInteractedUserName = this.lastInteractedUserName.get(guildId) ?? "";
    const gate = evaluateVoiceTranscript({
      transcript,
      lastBotSpokeAt: this.lastBotSpokeAt.get(guildId),
      lastBargeInAt: this.lastBargeInAt.get(guildId),
      bargeIn: segment.bargeIn,
      speakerUserId: speaker.userId,
      lastInteractedUserId,
      now: Date.now(),
    });
    const recentBuffer = this.recentTranscripts.get(guildId) ?? [];
    recentBuffer.push(`${speaker.userName} (user_id ${speaker.userId}): ${transcript}`);
    const recentTranscripts = recentBuffer.slice(-4);
    this.recentTranscripts.set(guildId, recentTranscripts);
    if (!gate.allowed) {
      this.deps.logger.info(`transkrip (${speaker.userName}) diabaikan [${gate.reason}]: ${transcript}`);
      return;
    }
    const speakerRole = speaker.isOwner ? "Owner" : "Guest";
    this.deps.logger.info(
      `transkrip (${speaker.userName} ${speakerRole}) [${gate.reason}] continuation=${gate.isContinuation}: ${transcript}`,
    );
    if (speaker.isOwner && this.shouldCancelThinkingTurn()) {
      this.cancelThinkingTurn("ucapan Owner baru saat request lama masih menunggu/reasoning/tool");
      epoch = this.interruptionEpoch;
    }
    if (
      this.leaving
      || this.connection === null
      || epoch !== this.interruptionEpoch
      || segment.captureEpoch !== this.captureEpoch
    ) {
      return;
    }

    const payload: Record<string, unknown> = {
      session_id: speaker.isOwner
        ? this.sessionId
        : voiceGuestSessionId(this.connectedGuildId, speaker.userId),
      content: transcript,
      user_id: speaker.userId,
      user_name: speaker.userName,
      is_owner: speaker.isOwner,
      is_direct_mention: gate.isDirectMention,
      is_continuation: gate.isContinuation,
      available_sfx: this.soundboard.listNames(),
      system_hint: `${voiceSystemHint} ${voicePresenceHint}`,
      origin: "voice",
    };
    if (voiceReasoningEffort !== "") {
      payload.reasoning_effort = voiceReasoningEffort;
    }
    if (lastInteractedUserId !== "") {
      payload.last_interacted_user_id = lastInteractedUserId;
    }
    if (lastInteractedUserName !== "") {
      payload.last_interacted_user_name = lastInteractedUserName;
    }
    if (gate.hotWindow) {
      payload.recent_transcripts = recentTranscripts;
    }
    if (this.connectedGuildId !== "") {
      payload.discord_context = {
        guild_id: this.connectedGuildId,
        channel_id: this.channel?.id ?? "",
        user_voice_channel_id: this.connectedVoiceChannelId,
      };
    }

    this.answerQueue.submit({
      epoch,
      captureEpoch: segment.captureEpoch,
      label: `suara ${speaker.userName}`,
      cancel: () => {
        this.abortActiveRequests();
      },
      run: () => {
        if (segment.captureEpoch !== this.captureEpoch) {
          this.deps.logger.info(
            `jawaban capture=${segment.captureEpoch} dibuang; capture terbaru=${this.captureEpoch}`,
          );
          return Promise.resolve();
        }
        return this.enqueueAndWait(() => this.runAnswerTurn({
          epoch,
          payload,
          speaker,
          header: `🎤 ${speaker.userName}: ${transcript}`,
          telemetry,
        }));
      },
    });
  }

  private async runAnswerTurn(input: {
    epoch: number;
    payload: Record<string, unknown>;
    speaker: SpeakerIdentity;
    header: string;
    telemetry: VoiceLatency;
  }): Promise<void> {
    if (input.epoch !== this.interruptionEpoch || this.leaving || this.connection === null) {
      this.deps.logger.info("giliran jawaban dilewati karena epoch atau koneksi sudah berubah");
      return;
    }
    this.pendingTurnUserId = input.speaker.userId;
    this.pendingTurnUserName = input.speaker.userName;
    try {
      await this.sendLong(input.header);
      if (input.epoch !== this.interruptionEpoch || this.leaving || this.connection === null) {
        return;
      }
      await this.streamChatAndReply(input.payload, input.epoch, input.speaker.userName, input.telemetry);
    } finally {
      this.pendingTurnUserId = "";
      this.pendingTurnUserName = "";
      this.restoreMusicAfterTts();
      if (input.telemetry.sttFinalAt !== undefined || input.telemetry.firstAudioPlayedAt !== undefined) {
        this.emitLatency(input.telemetry);
      }
    }
  }

  private async streamChatAndReply(
    payload: Record<string, unknown>,
    epoch: number,
    speakerName: string,
    telemetry: VoiceLatency,
  ): Promise<void> {
    const guildId = this.connectedGuildId;
    let anyAudioReceived = false;
    let fillerCancelled = false;
    let progressFillerTimer: ReturnType<typeof setTimeout> | null = null;
    let progressFillerStarted = false;
    let contentDeltaSeen = false;
    let textOnlyMode = false;
    const directiveFilter = new LeadingTextOnlyFilter();

    const clearProgressFillerTimer = (): void => {
      if (progressFillerTimer !== null) {
        clearTimeout(progressFillerTimer);
        progressFillerTimer = null;
      }
    };
    let fillerScheduler: FillerScheduler | null = null;
    const cancelFiller = (stopClip: boolean): void => {
      fillerCancelled = true;
      fillerScheduler?.cancel();
      clearProgressFillerTimer();
      if (stopClip) {
        this.stopFillerClip();
      }
    };

    const fillerEnabledRaw = (process.env.VOICE_FILLER_ENABLED ?? "true").trim().toLowerCase();
    const fillerEnabled = !["false", "0", "no", "off"].includes(fillerEnabledRaw);
    const fillerDelay = envNonNegativeInt("VOICE_FILLER_DELAY_MS", 2500);
    const fillerMaxPlays = Math.min(Math.max(envInt("VOICE_FILLER_MAX_PLAYS", 1), 1), 5);
    const fillerGapMs = envNonNegativeInt("VOICE_FILLER_GAP_MS", 350);
    const fillerCooldownMs = envNonNegativeInt("VOICE_FILLER_COOLDOWN_MS", 60_000);
    const isOwnerTurn = payload.is_owner === true;
    const progressFillerDelay = envNonNegativeInt("VOICE_PROGRESS_FILLER_DELAY_MS", 1200);
    const isProgressFillerCancelled = (): boolean =>
      fillerCancelled
      || contentDeltaSeen
      || anyAudioReceived
      || epoch !== this.interruptionEpoch
      || this.leaving;

    fillerScheduler = new FillerScheduler({
      enabled: fillerEnabled && isOwnerTurn,
      delayMs: fillerDelay,
      maxPlays: fillerMaxPlays,
      gapMs: fillerGapMs,
      pickClip: () => {
        if (isFillerCooldownActive(this.lastFillerPlayedAt, Date.now(), fillerCooldownMs)) {
          return null;
        }
        return this.soundboard.pickFiller(this.lastFillerPath);
      },
      onPlay: (clip, waitedMs) => {
        if (fillerCancelled || anyAudioReceived || epoch !== this.interruptionEpoch || this.leaving) {
          return;
        }
        clearProgressFillerTimer();
        progressFillerStarted = true;
        this.lastFillerPlayedAt = Date.now();
        const waitMs = telemetry.llmRequestStartedAt !== undefined
          ? Math.max(0, Math.round(performance.now() - telemetry.llmRequestStartedAt))
          : waitedMs;
        this.lastFillerPath = clip.path;
        this.deps.logger.info(`voice filler clip=${clip.name} waited_ms=${waitMs}`);
        return this.playFillerClip(clip.path).catch((error: unknown) => {
          this.deps.logger.warn(`filler soundboard gagal: ${describeError(error)}`);
        });
      },
    });

    const startProgressFiller = (progressMessage: string): void => {
      if (
        !isProgressFillerCandidate(progressMessage)
        || progressFillerStarted
        || progressFillerTimer !== null
        || fillerCancelled
        || anyAudioReceived
        || contentDeltaSeen
        || progressFillerDelay <= 0
        || this.leaving
        || epoch !== this.interruptionEpoch
      ) {
        return;
      }
      progressFillerTimer = setTimeout(() => {
        progressFillerTimer = null;
        if (isProgressFillerCancelled()) {
          return;
        }
        fillerScheduler?.cancel();
        progressFillerStarted = true;
        const phrase = progressFillerPhrase(progressMessage);
        void this.playSpokenProgressFiller(phrase, epoch, isProgressFillerCancelled).catch((error: unknown) => {
          if (!this.isAbortError(error)) {
            this.deps.logger.warn(`filler progress gagal: ${describeError(error)}`);
          }
        });
      }, progressFillerDelay);
    };

    let clauseBuffer: ClauseBuffer | null = null;
    let clauseChain: Promise<void> = Promise.resolve();
    const streaming: { turn: ActiveStreamingTurn | null } = { turn: null };
    const sfxNames: string[] = [];
    let sfxPlayed = false;

    try {
      const provider = await this.ensureTTSProvider().catch((error: unknown) => {
        this.deps.logger.warn(`gagal memuat TTS streaming: ${describeError(error)}`);
        return null;
      });
      if (epoch !== this.interruptionEpoch) {
        return;
      }

      const handleClause = async (clause: string): Promise<void> => {
        if (textOnlyMode || epoch !== this.interruptionEpoch || this.leaving) {
          return;
        }
        const parsed = extractSfxTags(clause);
        sfxNames.push(...parsed.names);
        const clean = sanitizeDSML(parsed.text).trim();
        if (clean === "" || isSilentResponse(clean)) {
          return;
        }
        if (provider === null) {
          return;
        }
        if (sfxNames.length > 0 && !sfxPlayed && streaming.turn === null) {
          const clipName = sfxNames[0] ?? "";
          const clipPath = this.soundboard.resolve(clipName);
          if (clipPath !== null) {
            sfxPlayed = true;
            cancelFiller(true);
            this.pauseMusicForTts();
            try {
              await this.playFile(clipPath);
            } catch (error) {
              this.deps.logger.warn(`gagal memutar soundboard ${clipName}: ${describeError(error)}`);
            }
          }
        }
        if (epoch !== this.interruptionEpoch || this.leaving) {
          return;
        }
        if (streaming.turn === null) {
          streaming.turn = this.createStreamingTurn(provider, epoch, telemetry, () => {
            anyAudioReceived = true;
            cancelFiller(true);
          });
        }
        if (telemetry.ttsRequestStartedAt === undefined) {
          telemetry.ttsRequestStartedAt = performance.now();
        }
        streaming.turn.stream.write(clean);
      };

      if (provider !== null) {
        clauseBuffer = new ClauseBuffer({
          minClauseChars,
          maxClauseChars,
          onClause: (clause) => {
            clauseChain = clauseChain
              .then(() => handleClause(clause))
              .catch((error: unknown) => {
                this.deps.logger.warn(`pemrosesan klausa TTS gagal: ${describeError(error)}`);
              });
          },
        });
      }

      const feedTtsDelta = (delta: string): void => {
        if (epoch !== this.interruptionEpoch || textOnlyMode) {
          return;
        }
        contentDeltaSeen = true;
        clearProgressFillerTimer();
        clauseBuffer?.push(delta);
      };

      const onDelta = (delta: string): void => {
        if (epoch !== this.interruptionEpoch || textOnlyMode) {
          return;
        }
        if (telemetry.llmFirstContentAt === undefined && delta.trim() !== "") {
          telemetry.llmFirstContentAt = performance.now();
        }
        const emitted = directiveFilter.push(delta);
        if (directiveFilter.textOnly) {
          textOnlyMode = true;
          clearProgressFillerTimer();
          cancelFiller(true);
          if (streaming.turn !== null) {
            streaming.turn.abort();
            this.clearActiveStreamingTurn(streaming.turn);
            streaming.turn = null;
          }
          return;
        }
        if (emitted !== "") {
          feedTtsDelta(emitted);
        }
      };

      telemetry.llmRequestStartedAt = performance.now();
      fillerScheduler.schedule();
      let chatMessage: DaemonMessage;
      try {
        chatMessage = await this.callDaemon(
          "chat",
          payload,
          chatIdleTimeoutMs,
          chatIdleTimeoutMs,
          onDelta,
          (progressMessage) => {
            startProgressFiller(progressMessage);
          },
        );
      } catch (error) {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
          streaming.turn = null;
        }
        if (this.isAbortError(error) || epoch !== this.interruptionEpoch) {
          return;
        }
        throw error;
      }
      if (epoch !== this.interruptionEpoch) {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
        }
        return;
      }

      const chatResult = parseChatResult(chatMessage.payload);
      telemetry.toolTotalMs = chatResult.toolTotalMs;
      const rawContent = sanitizeDSML(chatResult.content).trim();
      const marker = parseTextOnlyResponse(rawContent);
      const textOnly = textOnlyMode || chatResult.textOnly || marker.textOnly;
      if (chatResult.silent || isSilentResponse(rawContent)) {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
          streaming.turn = null;
        }
        this.deps.logger.info(`respons [SILENT] untuk ${speakerName}; tidak mengirim balasan atau TTS`);
        return;
      }
      if (textOnly) {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
          streaming.turn = null;
        }
        const contentForReply = marker.textOnly ? marker.text : rawContent;
        const replyText = sanitizeDSML(extractSfxTags(contentForReply).text).trim();
        if (replyText !== "") {
          await this.sendLong(replyText);
        }
        this.deps.logger.info(`respons [TEXT_ONLY] untuk ${speakerName}; dikirim ke chat tanpa TTS`);
        this.markVoiceReplyFinished(guildId, epoch);
        return;
      }

      const flushed = directiveFilter.flush();
      if (flushed !== "") {
        feedTtsDelta(flushed);
      }
      const parsedSfx = extractSfxTags(rawContent);
      const reply = sanitizeDSML(parsedSfx.text).trim();
      const sfxName = parsedSfx.names[0] ?? "";
      if (parsedSfx.names.length > 1) {
        this.deps.logger.warn(`LLM mengirim lebih dari satu tag SFX; hanya ${sfxName} yang diputar`);
      }
      if (reply === "" && sfxName === "") {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
        }
        return;
      }
      if (clauseBuffer !== null) {
        clauseBuffer.flush();
      }
      await clauseChain;
      if (epoch !== this.interruptionEpoch || this.leaving) {
        cancelFiller(true);
        if (streaming.turn !== null) {
          streaming.turn.abort();
          this.clearActiveStreamingTurn(streaming.turn);
        }
        return;
      }
      if (streaming.turn !== null) {
        streaming.turn.stream.end();
      }
      if (reply !== "") {
        await this.sendLong(`🔊 ${reply}`);
      }

      let streamingUsed = false;
      if (streaming.turn !== null) {
        const turn = streaming.turn;
        let doneError: Error | null = null;
        try {
          await turn.stream.done;
        } catch (error) {
          doneError = error instanceof Error ? error : new Error(describeError(error));
        }
        turn.queue.end();
        if (turn.playbackPromise !== null) {
          await turn.playbackPromise;
        }
        const failed = turn.failed ?? doneError;
        const hadAudio = turn.receivedAudio;
        this.clearActiveStreamingTurn(turn);
        streaming.turn = null;
        if (epoch !== this.interruptionEpoch) {
          cancelFiller(true);
          return;
        }
        if (failed === null && hadAudio) {
          streamingUsed = true;
        } else if (failed !== null) {
          if (hadAudio) {
            this.deps.logger.warn(`TTS streaming terputus setelah audio berjalan: ${describeError(failed)}`);
            streamingUsed = true;
          } else {
            this.deps.logger.warn(`TTS streaming gagal sebelum audio, fallback ke daemon: ${describeError(failed)}`);
          }
        }
      }
      if (streamingUsed) {
        cancelFiller(true);
        this.markVoiceReplyFinished(guildId, epoch);
        return;
      }
      cancelFiller(true);
      if (reply === "") {
        if (!sfxPlayed && sfxName !== "") {
          const clipPath = this.soundboard.resolve(sfxName);
          if (clipPath !== null) {
            this.pauseMusicForTts();
            try {
              await this.playFile(clipPath);
            } catch (error) {
              this.deps.logger.warn(`gagal memutar soundboard ${sfxName}: ${describeError(error)}`);
            }
          }
        }
        return;
      }
      if (!sfxPlayed && sfxName !== "") {
        const clipPath = this.soundboard.resolve(sfxName);
        if (clipPath !== null) {
          this.pauseMusicForTts();
          try {
            await this.playFile(clipPath);
          } catch (error) {
            this.deps.logger.warn(`gagal memutar soundboard ${sfxName}: ${describeError(error)}`);
          }
        }
      }
      if (epoch !== this.interruptionEpoch || this.leaving) {
        return;
      }
      await this.synthesizeAndPlay(reply, epoch, telemetry);
    } finally {
      cancelFiller(true);
      if (streaming.turn !== null) {
        streaming.turn.abort();
        this.clearActiveStreamingTurn(streaming.turn);
        streaming.turn = null;
      }
    }
  }

  private markVoiceReplyFinished(guildId: string, epoch: number): void {
    if (guildId === "" || epoch !== this.interruptionEpoch) {
      return;
    }
    this.lastBotSpokeAt.set(guildId, Date.now());
    const interactedUserId = this.pendingTurnUserId;
    if (interactedUserId !== "") {
      this.lastInteractedUserId.set(guildId, interactedUserId);
      const interactedUserName = this.pendingTurnUserName;
      if (interactedUserName !== "") {
        this.lastInteractedUserName.set(guildId, interactedUserName);
      }
    }
    const lastInteracted = this.lastInteractedUserId.get(guildId) ?? "";
    this.deps.logger.info(`TTS selesai di guild ${guildId}; hot window aktif (last_interacted=${lastInteracted})`);
  }

  private async playFastSoundboard(guildId: string, clipName: string, now: number): Promise<boolean> {
    const lastTriggered = this.lastFastSoundboardAt.get(guildId);
    if (lastTriggered !== undefined && now - lastTriggered < soundboardCooldownMs) {
      return false;
    }
    if (!this.active || this.leaving || this.ttsActive) {
      return false;
    }
    const clipPath = this.soundboard.resolve(clipName);
    if (clipPath === null) {
      return false;
    }
    this.pauseMusicForTts();
    try {
      await this.playFile(clipPath);
    } catch (error) {
      this.deps.logger.warn(`gagal memutar soundboard ${clipName}: ${describeError(error)}`);
      return false;
    } finally {
      this.restoreMusicAfterTts();
    }
    this.lastFastSoundboardAt.set(guildId, Date.now());
    return true;
  }

  private async resolveSpeaker(userId: string): Promise<SpeakerIdentity> {
    if (isOwnerUser(this.deps.access, userId)) {
      return { userId, userName: resolveOwnerName(), isOwner: true };
    }
    let userName = "";
    const guild = this.connectedGuild;
    if (guild !== null) {
      const cached = guild.members.cache.get(userId);
      if (cached !== undefined) {
        userName = cached.displayName;
      } else {
        const member = await guild.members.fetch(userId).catch(() => null);
        if (member !== null) {
          userName = member.displayName;
        }
      }
      if (userName === "") {
        const user = guild.client.users.cache.get(userId);
        userName = user?.globalName ?? user?.username ?? "";
      }
    }
    const normalized = userName.trim() === "" ? userId : userName.trim();
    return { userId, userName: normalized, isOwner: false };
  }

  private async releasePendingSpeech(pending: Promise<Speech> | null): Promise<void> {
    if (pending === null) {
      return;
    }
    try {
      await this.releaseSpeech(await pending);
    } catch (error) {
      if (!this.isAbortError(error)) {
        this.deps.logger.warn(`sintesis kalimat tertunda gagal: ${describeError(error)}`);
      }
    }
  }

  private async synthesizeAndPlay(text: string, epoch: number, telemetry?: VoiceLatency): Promise<void> {
    if (epoch !== this.interruptionEpoch) {
      return;
    }
    if (isSilentResponse(text)) {
      return;
    }
    const sentences = splitSentences(sanitizeDSML(text));
    if (sentences.length === 0) {
      return;
    }

    this.ttsActive = true;
    this.pauseMusicForTts();
    try {
      if (telemetry !== undefined && telemetry.ttsRequestStartedAt === undefined) {
        telemetry.ttsRequestStartedAt = performance.now();
      }
      let pending: Promise<Speech> | null = this.synthesizeSentence(sentences[0] ?? "");
      let index = 0;
      while (pending !== null) {
        const current = pending;
        pending = null;
        let speech: Speech;
        try {
          speech = await current;
        } catch (error) {
          if (this.isAbortError(error) || epoch !== this.interruptionEpoch) {
            return;
          }
          this.deps.logger.error(`sintesis kalimat gagal: ${describeError(error)}`);
          return;
        }

        if (index + 1 < sentences.length) {
          pending = this.synthesizeSentence(sentences[index + 1] ?? "");
          void pending.catch(() => undefined);
        }

        if (this.leaving || this.connection === null || epoch !== this.interruptionEpoch) {
          await this.releaseSpeech(speech);
          await this.releasePendingSpeech(pending);
          return;
        }

        if (telemetry !== undefined && telemetry.ttsFirstAudioAt === undefined) {
          telemetry.ttsFirstAudioAt = performance.now();
          if (telemetry.firstAudioPlayedAt === undefined) {
            telemetry.firstAudioPlayedAt = telemetry.ttsFirstAudioAt;
          }
        }
        let playbackError: unknown = null;
        try {
          await this.playFile(speech.path);
        } catch (error) {
          playbackError = error;
        } finally {
          await this.releaseSpeech(speech);
        }
        if (epoch !== this.interruptionEpoch) {
          await this.releasePendingSpeech(pending);
          return;
        }
        if (playbackError !== null) {
          await this.releasePendingSpeech(pending);
          throw playbackError;
        }
        index += 1;
      }
      const guildId = this.connectedGuildId;
      if (guildId !== "" && this.interruptionEpoch === epoch) {
        this.lastBotSpokeAt.set(guildId, Date.now());
        const interactedUserId = this.pendingTurnUserId;
        if (interactedUserId !== "") {
          this.lastInteractedUserId.set(guildId, interactedUserId);
          const interactedUserName = this.pendingTurnUserName;
          if (interactedUserName !== "") {
            this.lastInteractedUserName.set(guildId, interactedUserName);
          }
        }
        const lastInteracted = this.lastInteractedUserId.get(guildId) ?? "";
        this.deps.logger.info(`TTS selesai di guild ${guildId}; hot window aktif (last_interacted=${lastInteracted})`);
      }
    } finally {
      if (this.interruptionEpoch === epoch) {
        this.ttsActive = false;
        this.suppressCaptureUntil = Date.now() + postTtsCooldownMs;
      }
      this.pendingTurnUserId = "";
      this.pendingTurnUserName = "";
      this.restoreMusicAfterTts();
    }
  }

  private async synthesizeSentence(text: string): Promise<Speech> {
    const message = await this.callDaemon("synthesize_speech", { text }, speechTimeoutMs);
    const speech = parseSpeech(message.payload);
    this.tempFiles.add(speech.path);
    return speech;
  }

  private async releaseSpeech(speech: Speech): Promise<void> {
    await removeFile(speech.path);
    this.tempFiles.delete(speech.path);
  }

  private async playFile(path: string): Promise<void> {
    const player = this.player;
    if (player === null) {
      return;
    }
    player.stop(true);

    const stream = new prism.FFmpeg({
      args: [
        "-hide_banner",
        "-loglevel",
        "error",
        "-i",
        path,
        "-f",
        "s16le",
        "-ar",
        "48000",
        "-ac",
        "2",
      ],
    });
    const resource = createAudioResource(stream, { inputType: StreamType.Raw });

    await new Promise<void>((resolve, reject) => {
      let settled = false;
      let stopPlayback: (() => void) | null = null;
      const cleanup = (): void => {
        clearTimeout(timer);
        player.off(AudioPlayerStatus.Idle, onIdle);
        player.off("error", onError);
        stream.off("error", onError);
        if (this.abortPlayback === stopPlayback) {
          this.abortPlayback = null;
        }
      };
      const finish = (error?: Error): void => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        if (error === undefined) {
          resolve();
          return;
        }
        player.stop(true);
        stream.destroy();
        reject(error);
      };
      const onIdle = (): void => {
        finish();
      };
      const onError = (error: Error): void => {
        finish(error);
      };
      const timer = setTimeout(() => {
        finish(new Error("pemutaran audio melebihi batas waktu"));
      }, playbackTimeoutMs);

      stopPlayback = (): void => {
        player.stop(true);
        stream.destroy();
        finish();
      };
      this.abortPlayback = stopPlayback;
      player.on(AudioPlayerStatus.Idle, onIdle);
      player.on("error", onError);
      stream.on("error", onError);
      player.play(resource);
    });
  }

  private async sendTo(channel: SendableChannels, content: string): Promise<void> {
    if (!isChannelAllowed(allowedChannelIds(this.deps.access), channel.id, channel.isDMBased())) {
      this.deps.logger.warn(`pesan text ke channel ${channel.id} dicegah: channel tidak ada di allowlist`);
      return;
    }
    try {
      await channel.send({ content, allowedMentions: { parse: [] } });
    } catch (error) {
      this.deps.logger.warn(`gagal mengirim pesan Discord: ${describeError(error)}`);
    }
  }

  private async sendLong(content: string): Promise<void> {
    const channel = this.channel;
    if (channel === null) {
      return;
    }
    for (const chunk of splitMessage(content, 1900)) {
      await this.sendTo(channel, chunk);
    }
  }

  private async clearTempFiles(): Promise<void> {
    const files = [...this.tempFiles];
    this.tempFiles.clear();
    for (const file of files) {
      await removeFile(file);
    }
  }
}
