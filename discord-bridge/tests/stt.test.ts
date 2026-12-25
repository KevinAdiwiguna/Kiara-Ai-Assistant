import { describe, expect, test } from "bun:test";

import {
  BatchSTTProvider,
  DeepgramSTTProvider,
  Pcm48kStereoTo16kMono,
  normalizeSttLanguage,
  resolveDeepgramConfig,
} from "../src/voice/stt.ts";
import type { Logger } from "../src/shared/logger.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

class FakeSocket {
  readyState = WebSocket.CONNECTING;
  binaryType = "arraybuffer";
  sent: Array<string | Buffer> = [];
  closed = false;
  private readonly listeners = new Map<string, Set<(event: unknown) => void>>();

  constructor(readonly url: string, readonly protocols?: string | string[]) {}

  addEventListener(type: string, listener: (event: unknown) => void): void {
    const set = this.listeners.get(type) ?? new Set();
    set.add(listener);
    this.listeners.set(type, set);
  }

  removeEventListener(type: string, listener: (event: unknown) => void): void {
    this.listeners.get(type)?.delete(listener);
  }

  emit(type: string, event: unknown = {}): void {
    for (const listener of this.listeners.get(type) ?? []) {
      listener(event);
    }
  }

  send(data: string | Buffer): void {
    this.sent.push(data);
  }

  close(): void {
    this.closed = true;
    this.readyState = WebSocket.CLOSED;
    this.emit("close");
  }

  open(): void {
    this.readyState = WebSocket.OPEN;
    this.emit("open");
  }

  message(payload: unknown): void {
    this.emit("message", { data: JSON.stringify(payload) });
  }
}

describe("Deepgram config and resampler", () => {
  test("resolves Deepgram only when key exists", () => {
    expect(resolveDeepgramConfig({})).toBeNull();
    const config = resolveDeepgramConfig({
      DEEPGRAM_API_KEY: "key",
      DEEPGRAM_MODEL: "nova-3",
      DEEPGRAM_LANGUAGE: "id",
      DEEPGRAM_ENDPOINTING_MS: "350",
    });
    expect(config?.model).toBe("nova-3");
    expect(config?.endpointingMs).toBe(350);
    expect(resolveDeepgramConfig({ DEEPGRAM_API_KEY: "key", VOICE_STREAMING_STT_ENABLED: "false" })).toBeNull();
  });

  test("locks Deepgram language to Indonesian unless an explicit language is given", () => {
    expect(normalizeSttLanguage(undefined)).toBe("id");
    expect(normalizeSttLanguage("auto")).toBe("id");
    expect(normalizeSttLanguage("detect")).toBe("id");
    expect(normalizeSttLanguage("id-ID")).toBe("id");
    expect(normalizeSttLanguage("indonesia")).toBe("id");
    expect(normalizeSttLanguage("en-US")).toBe("en");
    expect(normalizeSttLanguage("not a code")).toBe("id");
    const config = resolveDeepgramConfig({ DEEPGRAM_API_KEY: "key", DEEPGRAM_LANGUAGE: "auto" });
    expect(config?.language).toBe("id");
  });

  test("downmixes stereo and resamples to 16k mono", () => {
    const resampler = new Pcm48kStereoTo16kMono();
    const frames = 480; // 10 ms at 48 kHz stereo
    const input = Buffer.alloc(frames * 4);
    for (let index = 0; index < frames; index += 1) {
      input.writeInt16LE(1000, index * 4);
      input.writeInt16LE(3000, index * 4 + 2);
    }
    const output = resampler.push(input);
    expect(output.length).toBe(160 * 2);
    expect(output.readInt16LE(0)).toBe(2000);
  });
});

describe("Deepgram streaming session", () => {
  test("streams audio chunks, receives partial/final transcript, and detects endpoint", async () => {
    const sockets: FakeSocket[] = [];
    const provider = new DeepgramSTTProvider(
      {
        apiKey: "secret",
        model: "nova-2",
        language: "id",
        endpointingMs: 400,
        baseUrl: "wss://deepgram.test/v1/listen",
        finalTimeoutMs: 500,
      },
      async () => "batch",
      (url, protocols) => {
        const socket = new FakeSocket(url, protocols);
        sockets.push(socket);
        return socket as unknown as WebSocket;
      },
    );
    const partials: Array<{ text: string; final: boolean }> = [];
    let endpoints = 0;
    const session = provider.startStream({
      onPartial: (text, final) => partials.push({ text, final }),
      onEndpoint: () => {
        endpoints += 1;
      },
    });
    expect(session).not.toBeNull();
    const socket = sockets[0];
    expect(socket?.protocols).toEqual(["token", "secret"]);
    expect(socket?.url).toContain("sample_rate=16000");
    expect(socket?.url).toContain("language=id");
    expect(socket?.url).toContain("detect_language=false");
    socket?.open();
    const pcm = Buffer.alloc(480 * 4);
    session?.pushPcm48kStereo(pcm);
    expect(socket?.sent.some((item) => Buffer.isBuffer(item))).toBe(true);
    socket?.message({
      type: "Results",
      is_final: false,
      speech_final: false,
      channel: { alternatives: [{ transcript: "halo" }] },
    });
    expect(partials.at(-1)).toEqual({ text: "halo", final: false });
    socket?.message({
      type: "Results",
      is_final: true,
      speech_final: true,
      channel: { alternatives: [{ transcript: "halo kiara" }] },
    });
    expect(partials.at(-1)).toEqual({ text: "halo kiara", final: true });
    expect(endpoints).toBe(1);
    const done = session?.finish();
    expect(socket?.sent.some((item) => typeof item === "string" && item.includes("CloseStream"))).toBe(true);
    socket?.close();
    await expect(done).resolves.toBe("halo kiara");
  });

  test("falls back provider reports non-streaming when no API key", () => {
    const provider = new BatchSTTProvider(async () => "ok");
    expect(provider.streaming).toBe(false);
    expect(provider.startStream({})).toBeNull();
    expect(silentLogger).toBeDefined();
  });
});
