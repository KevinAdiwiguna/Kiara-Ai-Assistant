import { describeError, type Logger } from "../shared/logger.ts";

const defaultDeepgramBaseUrl = "wss://api.deepgram.com/v1/listen";
const defaultDeepgramModel = "nova-2";
const defaultDeepgramLanguage = "id";
const inputSampleRate = 48_000;
const outputSampleRate = 16_000;

export function normalizeSttLanguage(raw: string | undefined): string {
  const cleaned = (raw ?? "")
    .trim()
    .replace(/^['"]|['"]$/g, "")
    .toLowerCase()
    .replace(/_/g, "-");
  const base = cleaned.split("-")[0] ?? "";
  if (
    base === ""
    || base === "auto"
    || base === "detect"
    || base === "default"
    || base === "indonesia"
    || base === "indonesian"
    || base === "bahasa"
  ) {
    return defaultDeepgramLanguage;
  }
  if (base === "english") {
    return "en";
  }
  return /^[a-z]{2,3}$/.test(base) ? base : defaultDeepgramLanguage;
}

function envInt(env: NodeJS.ProcessEnv, name: string, fallback: number): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export interface DeepgramConfig {
  apiKey: string;
  model: string;
  language: string;
  endpointingMs: number;
  baseUrl: string;
  finalTimeoutMs: number;
}

export function resolveDeepgramConfig(env: NodeJS.ProcessEnv = process.env): DeepgramConfig | null {
  const enabled = (env.VOICE_STREAMING_STT_ENABLED ?? "true").trim().toLowerCase();
  if (enabled === "false" || enabled === "0" || enabled === "off") {
    return null;
  }
  const apiKey = env.DEEPGRAM_API_KEY?.trim() ?? "";
  if (apiKey === "") {
    return null;
  }
  const model = env.DEEPGRAM_MODEL?.trim() || defaultDeepgramModel;
  const language = normalizeSttLanguage(env.DEEPGRAM_LANGUAGE?.trim() || env.STT_LANGUAGE?.trim() || defaultDeepgramLanguage);
  const endpointingMs = envInt(env, "DEEPGRAM_ENDPOINTING_MS", envInt(env, "VOICE_ENDPOINT_SILENCE_MS", 700));
  const baseUrl = (env.DEEPGRAM_BASE_URL?.trim() || defaultDeepgramBaseUrl).replace(/\/+$/, "");
  return {
    apiKey,
    model,
    language,
    endpointingMs,
    baseUrl,
    finalTimeoutMs: envInt(env, "DEEPGRAM_FINAL_TIMEOUT_MS", 3000),
  };
}

export class Pcm48kStereoTo16kMono {
  private readonly ratio = inputSampleRate / outputSampleRate;
  private leftover = Buffer.alloc(0);
  private samples: number[] = [];
  private baseIndex = 0;
  private nextPos = 0;

  push(stereoPcm: Buffer): Buffer {
    if (stereoPcm.length === 0) {
      return Buffer.alloc(0);
    }
    const data = this.leftover.length > 0 ? Buffer.concat([this.leftover, stereoPcm]) : stereoPcm;
    const usable = data.length - (data.length % 4);
    this.leftover = usable < data.length ? Buffer.from(data.subarray(usable)) : Buffer.alloc(0);
    for (let offset = 0; offset < usable; offset += 4) {
      const left = data.readInt16LE(offset);
      const right = data.readInt16LE(offset + 2);
      this.samples.push(Math.round((left + right) / 2));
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
    const output: number[] = [];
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
      if (index === lastGlobalIndex) {
        if (!final) {
          break;
        }
        output.push(this.samples[local] ?? 0);
        this.nextPos = lastGlobalIndex + 1;
        break;
      }
      let value: number;
      if (fraction === 0) {
        value = this.samples[local] ?? 0;
      } else {
        const first = this.samples[local] ?? 0;
        const second = this.samples[local + 1] ?? first;
        value = first + (second - first) * fraction;
      }
      output.push(Math.max(-32768, Math.min(32767, Math.round(value))));
      this.nextPos += this.ratio;
    }
    const keepFromGlobal = Math.max(0, Math.floor(this.nextPos) - 1);
    const drop = Math.min(this.samples.length, keepFromGlobal - this.baseIndex);
    if (drop > 0) {
      this.samples.splice(0, drop);
      this.baseIndex += drop;
    }
    if (output.length === 0) {
      return Buffer.alloc(0);
    }
    const buffer = Buffer.allocUnsafe(output.length * 2);
    for (let index = 0; index < output.length; index += 1) {
      buffer.writeInt16LE(output[index] ?? 0, index * 2);
    }
    return buffer;
  }
}

export interface SttStreamOptions {
  onPartial?: (text: string, isFinal: boolean) => void;
  onEndpoint?: () => void;
}

export interface SttStreamSession {
  readonly provider: string;
  readonly done: Promise<string>;
  pushPcm48kStereo(chunk: Buffer): void;
  finish(): Promise<string>;
  cancel(): void;
}

export type BatchTranscriber = (pcm: Buffer) => Promise<string>;

export interface STTProvider {
  readonly name: string;
  readonly streaming: boolean;
  startStream(options: SttStreamOptions): SttStreamSession | null;
  transcribeBatch(pcm: Buffer): Promise<string>;
}

export type WebSocketWithProtocolsFactory = (url: string, protocols?: string | string[]) => WebSocket;

function toError(error: unknown): Error {
  if (error instanceof Error) {
    return error;
  }
  return new Error(describeError(error));
}

function readTranscriptFromDeepgramMessage(data: string): { transcript: string; isFinal: boolean; speechFinal: boolean; error: string } | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    return null;
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return null;
  }
  const record = parsed as Record<string, unknown>;
  if (record.type === "Error") {
    const message = typeof record.message === "string" ? record.message : typeof record.description === "string" ? record.description : "Deepgram error";
    return { transcript: "", isFinal: true, speechFinal: false, error: message };
  }
  if (record.type !== "Results") {
    return null;
  }
  let transcript = "";
  const channel = record.channel;
  if (typeof channel === "object" && channel !== null && !Array.isArray(channel)) {
    const alternatives = (channel as Record<string, unknown>).alternatives;
    if (Array.isArray(alternatives) && alternatives.length > 0) {
      const first = alternatives[0];
      if (typeof first === "object" && first !== null && !Array.isArray(first)) {
        const value = (first as Record<string, unknown>).transcript;
        if (typeof value === "string") {
          transcript = value;
        }
      }
    }
  }
  return {
    transcript,
    isFinal: record.is_final === true,
    speechFinal: record.speech_final === true,
    error: "",
  };
}

class DeepgramStreamSession implements SttStreamSession {
  readonly provider = "deepgram-streaming";
  readonly done: Promise<string>;
  private resolveDone: (transcript: string) => void = () => undefined;
  private rejectDone: (error: Error) => void = () => undefined;
  private socket: WebSocket | null = null;
  private readonly resampler = new Pcm48kStereoTo16kMono();
  private readonly pendingAudio: Buffer[] = [];
  private pendingAudioBytes = 0;
  private finalParts: string[] = [];
  private interim = "";
  private opened = false;
  private finishRequested = false;
  private finished = false;
  private cancelled = false;
  private finalTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly config: DeepgramConfig,
    private readonly options: SttStreamOptions,
    private readonly socketFactory: WebSocketWithProtocolsFactory,
  ) {
    this.done = new Promise<string>((resolve, reject) => {
      this.resolveDone = resolve;
      this.rejectDone = reject;
    });
    void this.done.catch(() => undefined);
    this.connect();
  }

  pushPcm48kStereo(chunk: Buffer): void {
    if (this.finished || this.cancelled || this.finishRequested) {
      return;
    }
    const mono16k = this.resampler.push(chunk);
    if (mono16k.length > 0) {
      this.sendAudio(mono16k);
    }
  }

  finish(): Promise<string> {
    if (this.finished) {
      return this.done;
    }
    if (this.cancelled) {
      return this.done;
    }
    if (this.finishRequested) {
      return this.done;
    }
    this.finishRequested = true;
    const tail = this.resampler.flush();
    if (tail.length > 0) {
      this.sendAudio(tail);
    }
    this.sendCloseStreamIfOpen();
    this.armFinalTimer();
    return this.done;
  }

  cancel(): void {
    if (this.cancelled || this.finished) {
      return;
    }
    this.cancelled = true;
    this.clearFinalTimer();
    this.detachSocket();
    this.closeSocket();
    this.pendingAudio.length = 0;
    this.pendingAudioBytes = 0;
    this.finished = true;
    this.resolveDone("");
  }

  private connect(): void {
    let socket: WebSocket;
    try {
      socket = this.socketFactory(this.buildUrl(), ["token", this.config.apiKey]);
    } catch (error) {
      this.fail(toError(error));
      return;
    }
    socket.binaryType = "arraybuffer";
    this.socket = socket;
    socket.addEventListener("open", this.onOpen);
    socket.addEventListener("message", this.onMessage);
    socket.addEventListener("error", this.onSocketError);
    socket.addEventListener("close", this.onSocketClose);
  }

  private buildUrl(): string {
    const params = new URLSearchParams({
      encoding: "linear16",
      sample_rate: String(outputSampleRate),
      channels: "1",
      model: this.config.model,
      language: this.config.language,
      detect_language: "false",
      interim_results: "true",
      smart_format: "true",
      punctuate: "true",
      endpointing: String(this.config.endpointingMs),
      vad_events: "true",
    });
    return `${this.config.baseUrl}?${params.toString()}`;
  }

  private onOpen = (): void => {
    if (this.finished || this.cancelled) {
      this.closeSocket();
      return;
    }
    this.opened = true;
    const socket = this.socket;
    if (socket === null || socket.readyState !== WebSocket.OPEN) {
      return;
    }
    for (const chunk of this.pendingAudio) {
      try {
        socket.send(chunk);
      } catch (error) {
        this.fail(toError(error));
        return;
      }
    }
    this.pendingAudio.length = 0;
    this.pendingAudioBytes = 0;
    this.sendCloseStreamIfOpen();
  };

  private onMessage = (event: MessageEvent): void => {
    if (this.finished || this.cancelled) {
      return;
    }
    const data: unknown = event.data;
    if (typeof data !== "string") {
      return;
    }
    const parsed = readTranscriptFromDeepgramMessage(data);
    if (parsed === null) {
      return;
    }
    if (parsed.error !== "") {
      this.fail(new Error(`Deepgram: ${parsed.error}`));
      return;
    }
    const transcript = parsed.transcript.trim();
    if (transcript === "") {
      if (parsed.speechFinal) {
        this.options.onEndpoint?.();
        if (this.finishRequested) {
          this.completeSuccess();
        }
      }
      return;
    }
    if (parsed.isFinal) {
      this.interim = "";
      const last = this.finalParts[this.finalParts.length - 1] ?? "";
      if (last !== transcript) {
        this.finalParts.push(transcript);
      }
      this.options.onPartial?.(this.currentTranscript(), true);
    } else {
      this.interim = transcript;
      this.options.onPartial?.(this.currentTranscript(), false);
    }
    if (parsed.speechFinal) {
      this.options.onEndpoint?.();
      if (this.finishRequested) {
        this.completeSuccess();
      }
    }
  };

  private onSocketError = (): void => {
    this.fail(new Error("Deepgram WebSocket error"));
  };

  private onSocketClose = (): void => {
    if (this.finished || this.cancelled) {
      return;
    }
    if (this.finishRequested) {
      this.completeSuccess();
      return;
    }
    this.fail(new Error("koneksi Deepgram WebSocket tertutup sebelum selesai"));
  };

  private currentTranscript(): string {
    return [...this.finalParts, this.interim].map((part) => part.trim()).filter((part) => part !== "").join(" ");
  }

  private sendAudio(chunk: Buffer): void {
    const socket = this.socket;
    if (socket !== null && this.opened && socket.readyState === WebSocket.OPEN) {
      try {
        socket.send(chunk);
      } catch (error) {
        this.fail(toError(error));
      }
      return;
    }
    if (this.pendingAudioBytes + chunk.length > 1024 * 1024) {
      return;
    }
    this.pendingAudio.push(Buffer.from(chunk));
    this.pendingAudioBytes += chunk.length;
  }

  private sendCloseStreamIfOpen(): void {
    if (!this.finishRequested) {
      return;
    }
    const socket = this.socket;
    if (socket === null || !this.opened || socket.readyState !== WebSocket.OPEN) {
      return;
    }
    try {
      socket.send(JSON.stringify({ type: "CloseStream" }));
    } catch (error) {
      this.fail(toError(error));
    }
  }

  private armFinalTimer(): void {
    if (this.finalTimer !== null || this.finished || this.cancelled) {
      return;
    }
    this.finalTimer = setTimeout(() => {
      if (this.finished || this.cancelled) {
        return;
      }
      this.completeSuccess();
    }, this.config.finalTimeoutMs);
  }

  private completeSuccess(): void {
    if (this.finished || this.cancelled) {
      return;
    }
    this.finished = true;
    this.clearFinalTimer();
    this.detachSocket();
    this.closeSocket();
    this.resolveDone(this.currentTranscript());
  }

  private fail(error: Error): void {
    if (this.finished || this.cancelled) {
      return;
    }
    this.finished = true;
    this.clearFinalTimer();
    this.detachSocket();
    this.closeSocket();
    this.rejectDone(error);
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
    socket.removeEventListener("open", this.onOpen);
    socket.removeEventListener("message", this.onMessage);
    socket.removeEventListener("error", this.onSocketError);
    socket.removeEventListener("close", this.onSocketClose);
  }

  private closeSocket(): void {
    const socket = this.socket;
    this.socket = null;
    if (socket === null) {
      return;
    }
    try {
      if (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING) {
        socket.close();
      }
    } catch {
      // ignore
    }
  }
}

export class DeepgramSTTProvider implements STTProvider {
  readonly name = "deepgram-streaming";
  readonly streaming = true;

  constructor(
    private readonly config: DeepgramConfig,
    private readonly batchTranscriber: BatchTranscriber,
    private readonly socketFactory: WebSocketWithProtocolsFactory = (url, protocols) => new WebSocket(url, protocols),
  ) {}

  startStream(options: SttStreamOptions): SttStreamSession | null {
    return new DeepgramStreamSession(this.config, options, this.socketFactory);
  }

  transcribeBatch(pcm: Buffer): Promise<string> {
    return this.batchTranscriber(pcm);
  }
}

export class BatchSTTProvider implements STTProvider {
  readonly name = "daemon-batch";
  readonly streaming = false;

  constructor(private readonly batchTranscriber: BatchTranscriber) {}

  startStream(_options: SttStreamOptions): SttStreamSession | null {
    return null;
  }

  transcribeBatch(pcm: Buffer): Promise<string> {
    return this.batchTranscriber(pcm);
  }
}

export function createSTTProvider(
  logger: Logger,
  batchTranscriber: BatchTranscriber,
  env: NodeJS.ProcessEnv = process.env,
): STTProvider {
  const deepgram = resolveDeepgramConfig(env);
  if (deepgram !== null) {
    logger.info(`STT streaming aktif: Deepgram ${deepgram.model} endpointing=${deepgram.endpointingMs}ms`);
    return new DeepgramSTTProvider(deepgram, batchTranscriber);
  }
  return new BatchSTTProvider(batchTranscriber);
}
