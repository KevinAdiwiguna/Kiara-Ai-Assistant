import { describeError, type Logger } from "../shared/logger.ts";

const defaultElevenLabsModel = "eleven_flash_v2_5";
const streamingCompatibleModels = new Set([
  "eleven_flash_v2_5",
  "eleven_turbo_v2_5",
  "eleven_multilingual_v2",
  "eleven_flash_v2",
  "eleven_turbo_v2",
  "eleven_monolingual_v1",
]);
const defaultElevenLabsOutputFormat = "pcm_48000";
const defaultElevenLabsBaseUrl = "wss://api.elevenlabs.io/v1/text-to-speech";
const defaultStability = 0.45;
const defaultSimilarity = 0.8;
const defaultStyle = 0;
const defaultSpeed = 1.05;
const discordSampleRate = 48_000;

function envInt(env: NodeJS.ProcessEnv, name: string, fallback: number): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

function parseBounded(raw: string, fallback: number, minimum: number, maximum: number): number {
  const trimmed = raw.trim();
  if (trimmed === "") {
    return fallback;
  }
  const value = Number.parseFloat(trimmed);
  if (!Number.isFinite(value) || value < minimum || value > maximum) {
    return fallback;
  }
  return value;
}

function pickFirst(env: NodeJS.ProcessEnv, names: string[], remote: Record<string, string>, remoteKey: string): string {
  for (const name of names) {
    const value = env[name]?.trim() ?? "";
    if (value !== "") {
      return value;
    }
  }
  return (remote[remoteKey] ?? "").trim();
}

export type ElevenLabsModelSource = "env" | "db" | "default";

export type ElevenLabsStreamingDecision =
  | { enabled: true; config: ElevenLabsConfig }
  | {
      enabled: false;
      reason: "disabled" | "not-configured" | "invalid-output-format" | "incompatible-model";
      requestedModelId?: string;
      modelSource?: ElevenLabsModelSource;
    };

export function isStreamingCompatibleModel(modelId: string): boolean {
  return streamingCompatibleModels.has(modelId.trim().toLowerCase());
}

function pickModel(env: NodeJS.ProcessEnv, remote: Record<string, string>): {
  requestedModelId: string;
  modelSource: ElevenLabsModelSource;
} {
  for (const name of ["ELEVENLABS_MODEL", "TTS_ELEVENLABS_MODEL"]) {
    const value = env[name]?.trim() ?? "";
    if (value !== "") {
      return { requestedModelId: value, modelSource: "env" };
    }
  }
  const remoteValue = (remote.tts_elevenlabs_model ?? "").trim();
  if (remoteValue !== "") {
    return { requestedModelId: remoteValue, modelSource: "db" };
  }
  return { requestedModelId: defaultElevenLabsModel, modelSource: "default" };
}

export function parsePcmSampleRate(outputFormat: string): number | null {
  const match = /^pcm_(\d{5})$/i.exec(outputFormat.trim());
  if (match === null) {
    return null;
  }
  const sampleRate = Number.parseInt(match[1] ?? "", 10);
  if (!Number.isFinite(sampleRate) || sampleRate < 8_000 || sampleRate > 96_000) {
    return null;
  }
  return sampleRate;
}

export interface ElevenLabsConfig {
  apiKey: string;
  voiceId: string;
  modelId: string;
  requestedModelId?: string;
  modelSource?: ElevenLabsModelSource;
  outputFormat: string;
  inputSampleRate: number;
  stability: number;
  similarityBoost: number;
  style: number;
  speed: number;
  languageCode: string;
  wsBaseUrl: string;
  prewarmEnabled: boolean;
  reconnectDelayMs: number;
  connectTimeoutMs: number;
  finalTimeoutMs: number;
}

export function resolveElevenLabsStreamingConfig(
  env: NodeJS.ProcessEnv = process.env,
  remote: Record<string, string> = {},
): ElevenLabsStreamingDecision {
  const streamingEnabled = (env.VOICE_STREAMING_TTS_ENABLED ?? "true").trim().toLowerCase();
  if (streamingEnabled === "false" || streamingEnabled === "0" || streamingEnabled === "off") {
    return { enabled: false, reason: "disabled" };
  }
  const remoteEngine = (remote.tts_engine ?? "").trim().toLowerCase();
  if (remoteEngine !== "" && remoteEngine !== "elevenlabs") {
    return { enabled: false, reason: "disabled" };
  }
  const apiKey = pickFirst(env, ["ELEVENLABS_API_KEY", "TTS_ELEVENLABS_API_KEY"], remote, "tts_elevenlabs_api_key");
  if (apiKey === "") {
    return { enabled: false, reason: "not-configured" };
  }
  const voiceId = pickFirst(env, ["ELEVENLABS_VOICE_ID", "TTS_ELEVENLABS_VOICE_ID"], remote, "tts_elevenlabs_voice_id");
  if (voiceId === "") {
    return { enabled: false, reason: "not-configured" };
  }
  const modelChoice = pickModel(env, remote);
  const requestedModelId = modelChoice.requestedModelId;
  if (!isStreamingCompatibleModel(requestedModelId)) {
    return {
      enabled: false,
      reason: "incompatible-model",
      requestedModelId,
      modelSource: modelChoice.modelSource,
    };
  }
  const modelId = requestedModelId;
  const outputFormat = pickFirst(
    env,
    ["ELEVENLABS_OUTPUT_FORMAT", "TTS_ELEVENLABS_OUTPUT_FORMAT"],
    {},
    "",
  ) || defaultElevenLabsOutputFormat;
  const inputSampleRate = parsePcmSampleRate(outputFormat);
  if (inputSampleRate === null) {
    return {
      enabled: false,
      reason: "invalid-output-format",
      requestedModelId,
      modelSource: modelChoice.modelSource,
    };
  }
  const language = modelId.toLowerCase() === "eleven_multilingual_v2"
    ? ""
    : pickFirst(
        env,
        ["ELEVENLABS_LANGUAGE_CODE", "ELEVENLABS_LANGUAGE", "TTS_ELEVENLABS_LANGUAGE"],
        remote,
        "tts_elevenlabs_language",
      ).replace(/^['"]|['"]$/g, "").trim();
  const wsBaseUrl = pickFirst(env, ["ELEVENLABS_WS_BASE_URL"], {}, "").replace(/\/+$/, "") || defaultElevenLabsBaseUrl;
  return {
    enabled: true,
    config: {
      apiKey,
      voiceId,
      modelId,
      requestedModelId,
      modelSource: modelChoice.modelSource,
      outputFormat,
      inputSampleRate,
      stability: parseBounded(
        pickFirst(env, ["ELEVENLABS_STABILITY", "TTS_ELEVENLABS_STABILITY"], remote, "tts_elevenlabs_stability"),
        defaultStability,
        0,
        1,
      ),
      similarityBoost: parseBounded(
        pickFirst(env, ["ELEVENLABS_SIMILARITY_BOOST", "TTS_ELEVENLABS_SIMILARITY"], remote, "tts_elevenlabs_similarity"),
        defaultSimilarity,
        0,
        1,
      ),
      style: parseBounded(
        pickFirst(env, ["ELEVENLABS_STYLE", "TTS_ELEVENLABS_STYLE"], remote, "tts_elevenlabs_style"),
        defaultStyle,
        0,
        1,
      ),
      speed: parseBounded(
        pickFirst(env, ["ELEVENLABS_SPEED", "TTS_ELEVENLABS_SPEED"], remote, "tts_elevenlabs_speed"),
        defaultSpeed,
        0.7,
        1.2,
      ),
      languageCode: language,
      wsBaseUrl,
      prewarmEnabled: (env.ELEVENLABS_PREWARM ?? "true").trim().toLowerCase() !== "false",
      reconnectDelayMs: envInt(env, "ELEVENLABS_RECONNECT_MS", 1000),
      connectTimeoutMs: envInt(env, "ELEVENLABS_CONNECT_TIMEOUT_MS", 5000),
      finalTimeoutMs: envInt(env, "ELEVENLABS_FINAL_TIMEOUT_MS", 30000),
    },
  };
}

export function resolveElevenLabsConfig(
  env: NodeJS.ProcessEnv = process.env,
  remote: Record<string, string> = {},
): ElevenLabsConfig | null {
  const decision = resolveElevenLabsStreamingConfig(env, remote);
  return decision.enabled ? decision.config : null;
}

export const elevenLabsConfigKeys = [
  "tts_engine",
  "tts_elevenlabs_api_key",
  "tts_elevenlabs_voice_id",
  "tts_elevenlabs_model",
  "tts_elevenlabs_stability",
  "tts_elevenlabs_similarity",
  "tts_elevenlabs_speed",
  "tts_elevenlabs_style",
  "tts_elevenlabs_language",
];

export class MonoPcmToDiscordConverter {
  private readonly ratio: number;
  private leftover = Buffer.alloc(0);
  private samples: number[] = [];
  private baseIndex = 0;
  private nextPos = 0;

  constructor(inputSampleRate: number) {
    if (!Number.isFinite(inputSampleRate) || inputSampleRate <= 0) {
      throw new Error(`sample rate TTS tidak valid: ${inputSampleRate}`);
    }
    this.ratio = inputSampleRate / discordSampleRate;
  }

  push(monoPcm: Buffer): Buffer {
    if (monoPcm.length === 0) {
      return Buffer.alloc(0);
    }
    const data = this.leftover.length > 0 ? Buffer.concat([this.leftover, monoPcm]) : monoPcm;
    const usable = data.length - (data.length % 2);
    this.leftover = usable < data.length ? Buffer.from(data.subarray(usable)) : Buffer.alloc(0);
    if (Math.abs(this.ratio - 1) < 1e-9) {
      const frames = Buffer.allocUnsafe((usable / 2) * 4);
      let outputOffset = 0;
      for (let offset = 0; offset < usable; offset += 2) {
        const sample = data.readInt16LE(offset);
        frames.writeInt16LE(sample, outputOffset);
        frames.writeInt16LE(sample, outputOffset + 2);
        outputOffset += 4;
      }
      return frames;
    }
    for (let offset = 0; offset < usable; offset += 2) {
      this.samples.push(data.readInt16LE(offset));
    }
    return this.produce(false);
  }

  flush(): Buffer {
    const output = this.produce(true);
    this.leftover = Buffer.alloc(0);
    this.samples = [];
    this.baseIndex = 0;
    this.nextPos = 0;
    return output;
  }

  private produce(final: boolean): Buffer {
    const chunks: Buffer[] = [];
    const lastGlobalIndex = this.baseIndex + this.samples.length - 1;
    while (true) {
      const index = Math.floor(this.nextPos);
      if (index > lastGlobalIndex) {
        break;
      }
      const local = index - this.baseIndex;
      if (local < 0) {
        this.nextPos = this.baseIndex;
        continue;
      }
      const fraction = this.nextPos - index;
      let value: number;
      if (index === lastGlobalIndex) {
        if (!final) {
          break;
        }
        value = this.samples[local] ?? 0;
        const sample = Math.max(-32768, Math.min(32767, Math.round(value)));
        chunks.push(stereoFrame(sample));
        this.nextPos = lastGlobalIndex + 1;
        break;
      }
      if (fraction === 0) {
        value = this.samples[local] ?? 0;
      } else if (local + 1 < this.samples.length) {
        const first = this.samples[local] ?? 0;
        const second = this.samples[local + 1] ?? first;
        value = first + (second - first) * fraction;
      } else if (final) {
        value = this.samples[local] ?? 0;
      } else {
        break;
      }
      const sample = Math.max(-32768, Math.min(32767, Math.round(value)));
      chunks.push(stereoFrame(sample));
      this.nextPos += this.ratio;
    }
    const keepFromGlobal = Math.max(0, Math.floor(this.nextPos) - 1);
    const drop = Math.min(this.samples.length, keepFromGlobal - this.baseIndex);
    if (drop > 0) {
      this.samples.splice(0, drop);
      this.baseIndex += drop;
    }
    return chunks.length === 0 ? Buffer.alloc(0) : Buffer.concat(chunks);
  }
}

function stereoFrame(sample: number): Buffer {
  const frame = Buffer.allocUnsafe(4);
  frame.writeInt16LE(sample, 0);
  frame.writeInt16LE(sample, 2);
  return frame;
}

export interface TTSStreamHandlers {
  onAudio: (pcm48kStereo: Buffer) => void;
  onError?: (error: Error) => void;
}

export interface TTSStream {
  readonly provider: string;
  readonly done: Promise<void>;
  write(text: string): void;
  end(): void;
  cancel(): void;
}

export type WebSocketFactory = (url: string) => WebSocket;

function toError(error: unknown): Error {
  if (error instanceof Error) {
    return error;
  }
  return new Error(describeError(error));
}

class ElevenLabsTTSStream implements TTSStream {
  readonly provider = "elevenlabs-ws";
  readonly done: Promise<void>;
  private resolveDone: () => void = () => undefined;
  private rejectDone: (error: Error) => void = () => undefined;
  private socket: WebSocket | null = null;
  private readonly converter: MonoPcmToDiscordConverter;
  private pendingText: string[] = [];
  private finishRequested = false;
  private finished = false;
  private cancelled = false;
  private hasAudio = false;
  private flushed = false;
  private finalTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly config: ElevenLabsConfig,
    socketPromise: Promise<WebSocket>,
    private readonly handlers: TTSStreamHandlers,
    private readonly onSocketReleased: () => void,
  ) {
    this.converter = new MonoPcmToDiscordConverter(config.inputSampleRate);
    this.done = new Promise<void>((resolve, reject) => {
      this.resolveDone = resolve;
      this.rejectDone = reject;
    });
    void this.done.catch(() => undefined);
    void this.connect(socketPromise);
  }

  write(text: string): void {
    const cleaned = text.trim();
    if (cleaned === "" || this.finished || this.cancelled || this.finishRequested) {
      return;
    }
    this.pendingText.push(cleaned);
    this.flushPending();
  }

  end(): void {
    if (this.finished || this.cancelled || this.finishRequested) {
      return;
    }
    this.finishRequested = true;
    this.flushPending();
    this.sendEndMarker();
  }

  cancel(): void {
    if (this.finished || this.cancelled) {
      return;
    }
    this.cancelled = true;
    this.clearFinalTimer();
    this.detachSocket();
    if (this.socket !== null) {
      const socket = this.socket;
      this.socket = null;
      try {
        if (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING) {
          socket.close();
        }
      } catch {
        // ignore close failure during cancel
      }
    }
    this.pendingText = [];
    this.onSocketReleased();
    this.resolveDone();
  }

  private async connect(socketPromise: Promise<WebSocket>): Promise<void> {
    let socket: WebSocket;
    try {
      socket = await socketPromise;
    } catch (error) {
      this.fail(toError(error));
      return;
    }
    if (this.cancelled || this.finished) {
      try {
        socket.close();
      } catch {
        // ignore
      }
      return;
    }
    if (socket.readyState !== WebSocket.OPEN) {
      this.fail(new Error("koneksi ElevenLabs WebSocket belum terbuka"));
      return;
    }
    this.socket = socket;
    socket.addEventListener("message", this.onMessage);
    socket.addEventListener("error", this.onSocketError);
    socket.addEventListener("close", this.onSocketClose);
    try {
      this.sendJson({
        text: " ",
        voice_settings: {
          stability: this.config.stability,
          similarity_boost: this.config.similarityBoost,
          style: this.config.style,
          use_speaker_boost: true,
          speed: this.config.speed,
        },
        generation_config: {
          // ElevenLabs requires each value to be in [50, 500]; values outside
          // that range are rejected with invalid_generation_config.
          chunk_length_schedule: [50, 120, 160, 290],
        },
        xi_api_key: this.config.apiKey,
      });
      this.flushPending();
      if (this.finishRequested) {
        this.sendEndMarker();
      }
    } catch (error) {
      this.fail(toError(error));
    }
  }

  private flushPending(): void {
    const socket = this.socket;
    if (socket === null || socket.readyState !== WebSocket.OPEN || this.cancelled || this.finished) {
      return;
    }
    while (this.pendingText.length > 0) {
      const text = this.pendingText.shift();
      if (text === undefined) {
        break;
      }
      try {
        this.sendJson({ text: `${text} `, flush: true });
      } catch (error) {
        this.fail(toError(error));
        return;
      }
    }
  }

  private sendEndMarker(): void {
    const socket = this.socket;
    if (socket === null || socket.readyState !== WebSocket.OPEN || this.cancelled || this.finished) {
      if (socket === null && !this.cancelled && !this.finished) {
        // Pending connect will send the end marker once the socket opens.
        return;
      }
      return;
    }
    if (this.finalTimer !== null) {
      return;
    }
    try {
      this.sendJson({ text: "" });
    } catch (error) {
      this.fail(toError(error));
      return;
    }
    this.finalTimer = setTimeout(() => {
      if (this.finished || this.cancelled) {
        return;
      }
      if (this.hasAudio) {
        this.completeSuccess();
      } else {
        this.fail(new Error("ElevenLabs streaming TTS timeout menunggu audio final"));
      }
    }, this.config.finalTimeoutMs);
  }

  private onMessage = (event: MessageEvent): void => {
    if (this.finished || this.cancelled) {
      return;
    }
    const data: unknown = event.data;
    if (typeof data !== "string") {
      return;
    }
    let parsed: unknown;
    try {
      parsed = JSON.parse(data);
    } catch {
      return;
    }
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      return;
    }
    const record = parsed as Record<string, unknown>;
    if (typeof record.error === "string" && record.error !== "") {
      this.fail(new Error(`ElevenLabs stream error: ${record.error}`));
      return;
    }
    if (typeof record.audio === "string" && record.audio !== "") {
      try {
        const mono = Buffer.from(record.audio, "base64");
        if (mono.length > 0) {
          this.hasAudio = true;
          const pcm = this.converter.push(mono);
          if (pcm.length > 0) {
            this.handlers.onAudio(pcm);
          }
        }
      } catch (error) {
        this.fail(toError(error));
        return;
      }
    }
    if (record.isFinal === true) {
      this.completeSuccess();
    }
  };

  private onSocketError = (): void => {
    this.fail(new Error("ElevenLabs WebSocket error"));
  };

  private onSocketClose = (): void => {
    if (this.finished || this.cancelled) {
      return;
    }
    if (this.hasAudio && this.finishRequested) {
      this.completeSuccess();
      return;
    }
    this.fail(new Error("koneksi ElevenLabs WebSocket tertutup sebelum audio selesai"));
  };

  private completeSuccess(): void {
    if (this.finished || this.cancelled) {
      return;
    }
    if (!this.flushed) {
      this.flushed = true;
      const tail = this.converter.flush();
      if (tail.length > 0) {
        this.handlers.onAudio(tail);
      }
    }
    this.finished = true;
    this.clearFinalTimer();
    this.detachSocket();
    const socket = this.socket;
    this.socket = null;
    if (socket !== null) {
      try {
        socket.close();
      } catch {
        // ignore
      }
    }
    this.onSocketReleased();
    this.resolveDone();
  }

  private fail(error: Error): void {
    if (this.finished || this.cancelled) {
      return;
    }
    this.finished = true;
    this.clearFinalTimer();
    this.detachSocket();
    const socket = this.socket;
    this.socket = null;
    if (socket !== null) {
      try {
        socket.close();
      } catch {
        // ignore
      }
    }
    this.onSocketReleased();
    this.rejectDone(error);
    this.handlers.onError?.(error);
  }

  private clearFinalTimer(): void {
    if (this.finalTimer !== null) {
      clearTimeout(this.finalTimer);
      this.finalTimer = null;
    }
  }

  private detachSocket(): void {
    const socket = this.socket;
    if (socket === null) {
      return;
    }
    socket.removeEventListener("message", this.onMessage);
    socket.removeEventListener("error", this.onSocketError);
    socket.removeEventListener("close", this.onSocketClose);
  }

  private sendJson(payload: Record<string, unknown>): void {
    const socket = this.socket;
    if (socket === null || socket.readyState !== WebSocket.OPEN) {
      throw new Error("WebSocket ElevenLabs belum terbuka");
    }
    socket.send(JSON.stringify(payload));
  }
}

interface IdleSocketEntry {
  socket: WebSocket;
  ready: Promise<WebSocket>;
  cleanup: () => void;
}

export class ElevenLabsTTSProvider {
  private idle: IdleSocketEntry | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private disposed = false;

  constructor(
    private readonly config: ElevenLabsConfig,
    private readonly logger: Logger,
    private readonly socketFactory: WebSocketFactory = (url) => new WebSocket(url),
  ) {}

  prewarm(): void {
    if (!this.config.prewarmEnabled || this.disposed || this.idle !== null) {
      return;
    }
    const socket = this.socketFactory(this.buildUrl());
    socket.binaryType = "arraybuffer";
    let opened = false;
    let resolveReady: (value: WebSocket) => void = () => undefined;
    let rejectReady: (reason: Error) => void = () => undefined;
    const ready = new Promise<WebSocket>((resolve, reject) => {
      resolveReady = resolve;
      rejectReady = reject;
    });
    void ready.catch(() => undefined);

    const onOpen = (): void => {
      opened = true;
      resolveReady(socket);
    };
    const onError = (): void => {
      if (!opened) {
        rejectReady(new Error("prewarm ElevenLabs WebSocket gagal"));
      }
      if (this.idle?.socket === socket) {
        this.idle.cleanup();
        this.idle = null;
        this.scheduleReconnect();
      }
    };
    const onClose = (): void => {
      if (!opened) {
        rejectReady(new Error("prewarm ElevenLabs WebSocket tertutup"));
      }
      if (this.idle?.socket === socket) {
        this.idle.cleanup();
        this.idle = null;
        this.scheduleReconnect();
      }
    };
    const cleanup = (): void => {
      socket.removeEventListener("open", onOpen);
      socket.removeEventListener("error", onError);
      socket.removeEventListener("close", onClose);
    };
    socket.addEventListener("open", onOpen);
    socket.addEventListener("error", onError);
    socket.addEventListener("close", onClose);
    this.idle = { socket, ready, cleanup };
  }

  openStream(handlers: TTSStreamHandlers): TTSStream {
    const socketPromise = this.takeSocket();
    return new ElevenLabsTTSStream(this.config, socketPromise, handlers, () => {
      if (!this.disposed) {
        this.prewarm();
      }
    });
  }

  closeIdle(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    const idle = this.idle;
    this.idle = null;
    if (idle !== null) {
      idle.cleanup();
      try {
        idle.socket.close();
      } catch {
        // ignore
      }
    }
  }

  dispose(): void {
    this.disposed = true;
    this.closeIdle();
  }

  private scheduleReconnect(): void {
    if (this.disposed || !this.config.prewarmEnabled || this.reconnectTimer !== null) {
      return;
    }
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      try {
        this.prewarm();
      } catch (error) {
        this.logger.warn(`prewarm ElevenLabs TTS gagal: ${describeError(error)}`);
      }
    }, this.config.reconnectDelayMs);
  }

  private buildUrl(): string {
    const params = new URLSearchParams({
      model_id: this.config.modelId,
      output_format: this.config.outputFormat,
    });
    if (this.config.languageCode !== "") {
      params.set("language_code", this.config.languageCode);
    }
    return `${this.config.wsBaseUrl}/${encodeURIComponent(this.config.voiceId)}/stream-input?${params.toString()}`;
  }

  private async takeSocket(): Promise<WebSocket> {
    const entry = this.idle;
    if (entry !== null) {
      this.idle = null;
      try {
        const socket = await entry.ready;
        entry.cleanup();
        if (socket.readyState === WebSocket.OPEN) {
          this.prewarm();
          return socket;
        }
      } catch {
        entry.cleanup();
      }
    }
    this.prewarm();
    return this.openFreshSocket();
  }

  private openFreshSocket(): Promise<WebSocket> {
    return new Promise<WebSocket>((resolve, reject) => {
      let socket: WebSocket;
      try {
        socket = this.socketFactory(this.buildUrl());
      } catch (error) {
        reject(toError(error));
        return;
      }
      socket.binaryType = "arraybuffer";
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        try {
          socket.close();
        } catch {
          // ignore
        }
        reject(new Error("timeout membuka koneksi ElevenLabs WebSocket"));
      }, this.config.connectTimeoutMs);
      const cleanup = (): void => {
        clearTimeout(timer);
        socket.removeEventListener("open", onOpen);
        socket.removeEventListener("error", onError);
        socket.removeEventListener("close", onClose);
      };
      const onOpen = (): void => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        resolve(socket);
      };
      const onError = (): void => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        reject(new Error("gagal membuka koneksi ElevenLabs WebSocket"));
      };
      const onClose = (): void => {
        if (settled) {
          return;
        }
        settled = true;
        cleanup();
        reject(new Error("koneksi ElevenLabs WebSocket tertutup sebelum terbuka"));
      };
      socket.addEventListener("open", onOpen);
      socket.addEventListener("error", onError);
      socket.addEventListener("close", onClose);
    });
  }
}
