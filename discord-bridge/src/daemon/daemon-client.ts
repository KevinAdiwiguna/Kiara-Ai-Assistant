import { createConnection } from "node:net";
import type { Socket } from "node:net";

import { describeError, type Logger } from "../shared/logger.ts";
import { isRecord, parseCharacterState, parseChatProgress, type CharacterState, type ChatProgress, type DaemonMessage } from "./protocol.ts";

export interface CallOptions {
  timeoutMs?: number;
  idleTimeoutMs?: number;
  onDelta?: (text: string) => void;
  onProgress?: (progress: ChatProgress) => void;
  signal?: AbortSignal;
}

interface PendingCall {
  resolve: (message: DaemonMessage) => void;
  reject: (error: Error) => void;
  onDelta: ((text: string) => void) | undefined;
  onProgress: ((progress: ChatProgress) => void) | undefined;
  timer: ReturnType<typeof setTimeout> | undefined;
  refreshTimer?: () => void;
  cleanup?: () => void;
}

export type EventListener = (message: DaemonMessage) => void;

export class DaemonUnavailableError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "DaemonUnavailableError";
  }
}

const connectTimeoutMs = 5000;
const defaultTimeoutMs = 600_000;

export class DaemonClient {
  private socket: Socket | null = null;
  private buffer = "";
  private pending = new Map<string, PendingCall>();
  private eventListeners = new Set<EventListener>();
  private disconnectListeners = new Set<() => void>();
  private counter = 0;
  private connecting: Promise<void> | null = null;
  private closing = false;

  constructor(
    readonly socketPath: string,
    private readonly log: Logger,
  ) {}

  get connected(): boolean {
    return this.socket !== null && !this.socket.destroyed;
  }

  connect(): Promise<void> {
    if (this.connected) {
      return Promise.resolve();
    }
    if (this.connecting !== null) {
      return this.connecting;
    }
    this.closing = false;
    const attempt = this.openSocket();
    this.connecting = attempt;
    const reset = (): void => {
      if (this.connecting === attempt) {
        this.connecting = null;
      }
    };
    attempt.then(reset, reset);
    return attempt;
  }

  private openSocket(): Promise<void> {
    return new Promise((resolve, reject) => {
      const socket = createConnection({ path: this.socketPath });
      let settled = false;

      const timer = setTimeout(() => {
        if (settled) {
          return;
        }
        settled = true;
        socket.destroy();
        reject(new DaemonUnavailableError(`timeout menghubungkan socket ${this.socketPath}`));
      }, connectTimeoutMs);

      socket.setEncoding("utf8");
      socket.once("connect", () => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        this.socket = socket;
        this.buffer = "";
        resolve();
      });
      socket.on("data", (chunk: Buffer | string) => {
        this.handleData(typeof chunk === "string" ? chunk : chunk.toString("utf8"));
      });
      socket.on("error", (error: Error) => {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          reject(error);
          return;
        }
        this.log.warn(`socket error: ${describeError(error)}`);
      });
      socket.on("close", () => {
        clearTimeout(timer);
        const wasActive = this.socket === socket;
        if (wasActive) {
          this.socket = null;
          this.buffer = "";
        }
        this.rejectPending(new DaemonUnavailableError("koneksi daemon terputus"));
        if (!settled) {
          settled = true;
          reject(new DaemonUnavailableError("koneksi daemon ditutup sebelum siap"));
          return;
        }
        if (wasActive && !this.closing) {
          for (const listener of this.disconnectListeners) {
            listener();
          }
        }
      });
    });
  }

  private handleData(chunk: string): void {
    this.buffer += chunk;
    for (;;) {
      const index = this.buffer.indexOf("\n");
      if (index < 0) {
        return;
      }
      const line = this.buffer.slice(0, index).trim();
      this.buffer = this.buffer.slice(index + 1);
      if (line === "") {
        continue;
      }
      this.handleLine(line);
    }
  }

  private handleLine(line: string): void {
    let message: DaemonMessage;
    try {
      const parsed: unknown = JSON.parse(line);
      if (!isRecord(parsed) || typeof parsed.type !== "string") {
        this.log.warn(`mengabaikan frame daemon yang tidak valid: ${line.slice(0, 200)}`);
        return;
      }
      message = {
        type: parsed.type,
        ...(typeof parsed.id === "string" ? { id: parsed.id } : {}),
        ...(parsed.payload !== undefined ? { payload: parsed.payload } : {}),
        ...(typeof parsed.error === "string" ? { error: parsed.error } : {}),
      };
    } catch (error) {
      this.log.warn(`gagal mengurai frame daemon: ${describeError(error)}`);
      return;
    }

    const id = message.id;
    if (id !== undefined) {
      const pending = this.pending.get(id);
      if (pending !== undefined) {
        pending.refreshTimer?.();
        if (message.type === "chat_delta" && pending.onDelta !== undefined) {
          const delta = extractDelta(message.payload);
          if (delta !== "") {
            pending.onDelta(delta);
          }
          return;
        }
        if (message.type === "chat_progress") {
          if (pending.onProgress !== undefined) {
            const progress = parseChatProgress(message.payload);
            if (progress !== null) {
              pending.onProgress(progress);
            }
          }
          return;
        }
        if (message.type === "result") {
          this.settle(id);
          pending.resolve(message);
          return;
        }
        if (message.type === "error") {
          this.settle(id);
          pending.reject(new Error(message.error ?? "daemon mengembalikan error tanpa pesan"));
          return;
        }
      }
    }

    if (message.type === "result" || message.type === "error" || message.type === "chat_delta" || message.type === "chat_progress") {
      return;
    }
    for (const listener of this.eventListeners) {
      listener(message);
    }
  }

  private settle(id: string): void {
    const pending = this.pending.get(id);
    if (pending === undefined) {
      return;
    }
    if (pending.timer !== undefined) {
      clearTimeout(pending.timer);
    }
    pending.cleanup?.();
    this.pending.delete(id);
  }

  private rejectPending(error: Error): void {
    const pending = [...this.pending.values()];
    this.pending.clear();
    for (const call of pending) {
      if (call.timer !== undefined) {
        clearTimeout(call.timer);
      }
      call.cleanup?.();
      call.reject(error);
    }
  }

  async call(type: string, payload?: unknown, options: CallOptions = {}): Promise<DaemonMessage> {
    await this.connect();
    const socket = this.socket;
    if (socket === null || socket.destroyed) {
      throw new DaemonUnavailableError("socket daemon tidak tersedia");
    }

    const id = `${Date.now().toString(36)}-${(this.counter += 1).toString(36)}`;
    const frame: Record<string, unknown> = { id, type };
    if (payload !== undefined) {
      frame.payload = payload;
    }
    const encoded = `${JSON.stringify(frame)}\n`;
    const idleMode = options.idleTimeoutMs !== undefined;
    const timeoutMs = options.idleTimeoutMs ?? options.timeoutMs ?? defaultTimeoutMs;
    if (options.signal?.aborted) {
      const aborted = new Error("request dibatalkan");
      aborted.name = "AbortError";
      throw aborted;
    }

    return new Promise((resolve, reject) => {
      const pending: PendingCall = {
        resolve,
        reject,
        onDelta: options.onDelta,
        onProgress: options.onProgress,
        timer: undefined,
      };
      const armTimer = (): void => {
        if (pending.timer !== undefined) {
          clearTimeout(pending.timer);
        }
        pending.timer = setTimeout(() => {
          this.settle(id);
          reject(new Error(
            idleMode
              ? `timeout idle ${Math.round(timeoutMs / 1000)} detik menunggu data ${type}`
              : `timeout menunggu balasan ${type}`,
          ));
        }, timeoutMs);
      };
      armTimer();
      if (idleMode) {
        pending.refreshTimer = () => {
          if (this.pending.has(id)) {
            armTimer();
          }
        };
      }
      if (options.signal !== undefined) {
        const signal = options.signal;
        const onAbort = (): void => {
          if (!this.pending.has(id)) {
            return;
          }
          this.settle(id);
          this.sendCancel(id);
          const aborted = new Error("request dibatalkan");
          aborted.name = "AbortError";
          reject(aborted);
        };
        signal.addEventListener("abort", onAbort, { once: true });
        pending.cleanup = () => {
          signal.removeEventListener("abort", onAbort);
        };
      }
      this.pending.set(id, pending);
      socket.write(encoded, (error?: Error | null) => {
        if (error === undefined || error === null) {
          return;
        }
        this.settle(id);
        reject(error);
      });
    });
  }

  async getCharacterState(): Promise<CharacterState> {
    const message = await this.call("character_get", undefined, { timeoutMs: 8000 });
    return parseCharacterState(message.payload);
  }

  async setCharacterMood(mood: string, reason?: string): Promise<CharacterState> {
    const payload: Record<string, unknown> = { mood };
    if (reason !== undefined) {
      payload.mood_reason = reason;
    }
    const message = await this.call("character_set_mood", payload, { timeoutMs: 8000 });
    return parseCharacterState(message.payload);
  }

  async resetCharacterState(): Promise<CharacterState> {
    const message = await this.call("character_reset", {}, { timeoutMs: 8000 });
    return parseCharacterState(message.payload);
  }

  private sendCancel(targetId: string): void {
    const socket = this.socket;
    if (socket === null || socket.destroyed) {
      return;
    }
    const id = `cancel-${targetId}`;
    const encoded = `${JSON.stringify({ id, type: "cancel", payload: { request_id: targetId } })}\n`;
    socket.write(encoded);
  }

  onEvent(listener: EventListener): () => void {
    this.eventListeners.add(listener);
    return () => {
      this.eventListeners.delete(listener);
    };
  }

  onDisconnect(listener: () => void): () => void {
    this.disconnectListeners.add(listener);
    return () => {
      this.disconnectListeners.delete(listener);
    };
  }

  close(): void {
    this.closing = true;
    const socket = this.socket;
    this.socket = null;
    if (socket !== null) {
      socket.destroy();
    }
    this.rejectPending(new DaemonUnavailableError("client daemon ditutup"));
    this.eventListeners.clear();
    this.disconnectListeners.clear();
  }
}

function extractDelta(payload: unknown): string {
  if (!isRecord(payload)) {
    return "";
  }
  const content = payload.content;
  return typeof content === "string" ? content : "";
}
