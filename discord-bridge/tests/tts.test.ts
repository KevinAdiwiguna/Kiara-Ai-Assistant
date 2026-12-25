import { describe, expect, test } from "bun:test";

import {
  ElevenLabsTTSProvider,
  MonoPcmToDiscordConverter,
  parsePcmSampleRate,
  resolveElevenLabsConfig,
  resolveElevenLabsStreamingConfig,
  type ElevenLabsConfig,
} from "../src/voice/tts.ts";
import type { Logger } from "../src/shared/logger.ts";

describe("ElevenLabs config resolution", () => {
  test("requires API key and voice id and defaults to fast flash PCM model", () => {
    expect(resolveElevenLabsConfig({}, {})).toBeNull();
    expect(resolveElevenLabsConfig({ ELEVENLABS_API_KEY: "key" }, {})).toBeNull();
    const config = resolveElevenLabsConfig(
      { ELEVENLABS_API_KEY: "key", ELEVENLABS_VOICE_ID: "voice" },
      {},
    );
    expect(config?.modelId).toBe("eleven_flash_v2_5");
    expect(config?.outputFormat).toBe("pcm_48000");
    expect(config?.inputSampleRate).toBe(48000);
  });

  test("supports daemon remote config only when engine is elevenlabs, env overrides", () => {
    expect(resolveElevenLabsConfig({}, {
      tts_engine: "edge",
      tts_elevenlabs_api_key: "remote-key",
      tts_elevenlabs_voice_id: "remote-voice",
    })).toBeNull();
    const remote = resolveElevenLabsConfig({}, {
      tts_engine: "elevenlabs",
      tts_elevenlabs_api_key: "remote-key",
      tts_elevenlabs_voice_id: "remote-voice",
      tts_elevenlabs_model: "eleven_turbo_v2_5",
      tts_elevenlabs_output_format: "pcm_44100",
    });
    expect(remote?.apiKey).toBe("remote-key");
    expect(remote?.modelId).toBe("eleven_turbo_v2_5");
    const envOverride = resolveElevenLabsConfig(
      { ELEVENLABS_API_KEY: "env-key", ELEVENLABS_VOICE_ID: "env-voice", ELEVENLABS_MODEL: "eleven_flash_v2_5" },
      {
        tts_engine: "elevenlabs",
        tts_elevenlabs_api_key: "remote-key",
        tts_elevenlabs_voice_id: "remote-voice",
      },
    );
    expect(envOverride?.apiKey).toBe("env-key");
    expect(envOverride?.voiceId).toBe("env-voice");
    expect(resolveElevenLabsConfig(
      { ELEVENLABS_API_KEY: "env-key", ELEVENLABS_VOICE_ID: "env-voice", ELEVENLABS_MODEL: "eleven_flash_v2_5" },
      { tts_engine: "cartesia" },
    )).toBeNull();
  });

  test("disables streaming instead of force-falling back for unsupported models", () => {
    const fromEnv = resolveElevenLabsStreamingConfig(
      { ELEVENLABS_API_KEY: "key", ELEVENLABS_VOICE_ID: "voice", ELEVENLABS_MODEL: "eleven_v3" },
      {},
    );
    expect(fromEnv.enabled).toBe(false);
    if (!fromEnv.enabled) {
      expect(fromEnv.reason).toBe("incompatible-model");
      expect(fromEnv.requestedModelId).toBe("eleven_v3");
      expect(fromEnv.modelSource).toBe("env");
    }
    expect(resolveElevenLabsConfig(
      { ELEVENLABS_API_KEY: "key", ELEVENLABS_VOICE_ID: "voice", ELEVENLABS_MODEL: "eleven_v3" },
      {},
    )).toBeNull();

    const fromConfig = resolveElevenLabsStreamingConfig({}, {
      tts_engine: "elevenlabs",
      tts_elevenlabs_api_key: "remote-key",
      tts_elevenlabs_voice_id: "remote-voice",
      tts_elevenlabs_model: "eleven_v4",
    });
    expect(fromConfig.enabled).toBe(false);
    if (!fromConfig.enabled) {
      expect(fromConfig.reason).toBe("incompatible-model");
      expect(fromConfig.requestedModelId).toBe("eleven_v4");
      expect(fromConfig.modelSource).toBe("db");
    }
    expect(resolveElevenLabsConfig({}, {
      tts_engine: "elevenlabs",
      tts_elevenlabs_api_key: "remote-key",
      tts_elevenlabs_voice_id: "remote-voice",
      tts_elevenlabs_model: "eleven_v4",
    })).toBeNull();

    const compatible = resolveElevenLabsStreamingConfig({}, {
      tts_engine: "elevenlabs",
      tts_elevenlabs_api_key: "remote-key",
      tts_elevenlabs_voice_id: "remote-voice",
      tts_elevenlabs_model: "eleven_turbo_v2_5",
    });
    expect(compatible.enabled).toBe(true);
    if (compatible.enabled) {
      expect(compatible.config.modelId).toBe("eleven_turbo_v2_5");
      expect(compatible.config.modelSource).toBe("db");
    }
  });

  test("disables streaming cleanly and validates PCM format", () => {
    const base = { ELEVENLABS_API_KEY: "key", ELEVENLABS_VOICE_ID: "voice" };
    expect(resolveElevenLabsConfig({ ...base, VOICE_STREAMING_TTS_ENABLED: "false" }, {})).toBeNull();
    expect(resolveElevenLabsConfig({ ...base, ELEVENLABS_OUTPUT_FORMAT: "mp3_44100_128" }, {})).toBeNull();
    expect(parsePcmSampleRate("pcm_48000")).toBe(48000);
    expect(parsePcmSampleRate("mp3_44100_128")).toBeNull();
  });
});

describe("MonoPcmToDiscordConverter", () => {
  test("duplicates 48k mono samples directly into stereo PCM", () => {
    const converter = new MonoPcmToDiscordConverter(48000);
    const input = Buffer.alloc(4);
    input.writeInt16LE(1000, 0);
    input.writeInt16LE(-2000, 2);
    const output = converter.push(input);
    expect(output.length).toBe(8);
    expect(output.readInt16LE(0)).toBe(1000);
    expect(output.readInt16LE(2)).toBe(1000);
    expect(output.readInt16LE(4)).toBe(-2000);
    expect(output.readInt16LE(6)).toBe(-2000);
    expect(converter.flush().length).toBe(0);
  });

  test("resamples mono PCM and carries partial bytes across chunks", () => {
    const converter = new MonoPcmToDiscordConverter(24000);
    const input = Buffer.alloc(6);
    input.writeInt16LE(0, 0);
    input.writeInt16LE(1000, 2);
    input.writeInt16LE(2000, 4);
    const first = converter.push(input.subarray(0, 3));
    const second = converter.push(input.subarray(3));
    const tail = converter.flush();
    const output = Buffer.concat([first, second, tail]);
    expect(output.length % 4).toBe(0);
    expect(output.length).toBeGreaterThanOrEqual(16);
    expect(output.readInt16LE(0)).toBe(0);
    expect(output.readInt16LE(4)).toBe(500);
    expect(output.readInt16LE(8)).toBe(1000);
  });
});


const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

class FakeWebSocket {
  readyState = WebSocket.CONNECTING;
  binaryType = "arraybuffer";
  sent: Array<string | Buffer> = [];
  closed = false;
  private readonly listeners = new Map<string, Set<(event: unknown) => void>>();

  constructor(readonly url: string) {}

  addEventListener(type: string, listener: (event: unknown) => void): void {
    const set = this.listeners.get(type) ?? new Set();
    set.add(listener);
    this.listeners.set(type, set);
  }

  removeEventListener(type: string, listener: (event: unknown) => void): void {
    this.listeners.get(type)?.delete(listener);
  }

  emit(type: string, event: unknown = {}): void {
    for (const listener of [...(this.listeners.get(type) ?? [])]) {
      listener(event);
    }
  }

  open(): void {
    this.readyState = WebSocket.OPEN;
    this.emit("open");
  }

  send(data: string | Buffer): void {
    this.sent.push(data);
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    this.readyState = WebSocket.CLOSED;
    this.emit("close");
  }

  message(payload: unknown): void {
    this.emit("message", { data: JSON.stringify(payload) });
  }
}

async function flushAsync(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 0));
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function ttsTestConfig(): ElevenLabsConfig {
  return {
    apiKey: "secret-key",
    voiceId: "voice-1",
    modelId: "eleven_flash_v2_5",
    outputFormat: "pcm_48000",
    inputSampleRate: 48000,
    stability: 0.45,
    similarityBoost: 0.8,
    style: 0,
    speed: 1.05,
    languageCode: "id",
    wsBaseUrl: "wss://elevenlabs.test/v1/text-to-speech",
    prewarmEnabled: true,
    reconnectDelayMs: 5,
    connectTimeoutMs: 500,
    finalTimeoutMs: 500,
  };
}

describe("ElevenLabs WebSocket streaming provider", () => {
  test("prewarms a socket and streams clauses into decoded PCM 48k stereo", async () => {
    const sockets: FakeWebSocket[] = [];
    const provider = new ElevenLabsTTSProvider(ttsTestConfig(), silentLogger, (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket as unknown as WebSocket;
    });
    provider.prewarm();
    expect(sockets.length).toBe(1);
    sockets[0]?.open();
    const audioChunks: Buffer[] = [];
    const stream = provider.openStream({ onAudio: (pcm) => audioChunks.push(pcm) });
    await flushAsync();
    expect(sockets.length).toBeGreaterThanOrEqual(2);
    const active = sockets[0];
    expect(sockets[1]?.readyState).toBe(WebSocket.CONNECTING);
    expect(active?.url).toContain("model_id=eleven_flash_v2_5");
    expect(active?.url).toContain("output_format=pcm_48000");
    active?.open();
    stream.write("Halo,");
    await flushAsync();
    const init = JSON.parse(String(active?.sent[0])) as Record<string, unknown>;
    expect(init.text).toBe(" ");
    expect(init.xi_api_key).toBe("secret-key");
    const generationConfig = init.generation_config as { chunk_length_schedule?: number[] } | undefined;
    expect(generationConfig?.chunk_length_schedule).toBeDefined();
    for (const value of generationConfig?.chunk_length_schedule ?? []) {
      expect(value).toBeGreaterThanOrEqual(50);
      expect(value).toBeLessThanOrEqual(500);
    }
    const firstText = JSON.parse(String(active?.sent[1])) as Record<string, unknown>;
    expect(firstText.text).toBe("Halo, ");
    expect(firstText.flush).toBe(true);
    const mono = Buffer.alloc(4);
    mono.writeInt16LE(1000, 0);
    mono.writeInt16LE(-500, 2);
    active?.message({ audio: mono.toString("base64"), isFinal: false });
    await flushAsync();
    expect(audioChunks.length).toBe(1);
    expect(audioChunks[0]?.length).toBe(8);
    expect(audioChunks[0]?.readInt16LE(0)).toBe(1000);
    expect(audioChunks[0]?.readInt16LE(4)).toBe(-500);
    stream.end();
    await flushAsync();
    const endMessage = JSON.parse(String(active?.sent[2])) as Record<string, unknown>;
    expect(endMessage.text).toBe("");
    active?.message({ audio: mono.toString("base64"), isFinal: true });
    await expect(stream.done).resolves.toBeUndefined();
    expect(audioChunks.length).toBe(2);
    provider.dispose();
  });

  test("reconnects prewarm socket when it drops", async () => {
    const sockets: FakeWebSocket[] = [];
    const provider = new ElevenLabsTTSProvider(ttsTestConfig(), silentLogger, (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket as unknown as WebSocket;
    });
    provider.prewarm();
    sockets[0]?.open();
    sockets[0]?.close();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(sockets.length).toBe(2);
    provider.dispose();
  });

  test("reports stream failure before audio", async () => {
    const sockets: FakeWebSocket[] = [];
    const provider = new ElevenLabsTTSProvider(ttsTestConfig(), silentLogger, (url) => {
      const socket = new FakeWebSocket(url);
      sockets.push(socket);
      return socket as unknown as WebSocket;
    });
    const errors: Error[] = [];
    const stream = provider.openStream({ onAudio: () => undefined, onError: (error) => errors.push(error) });
    await flushAsync();
    const active = sockets[sockets.length - 1];
    active?.emit("error", {});
    await expect(stream.done).rejects.toThrow("ElevenLabs");
    expect(errors.length).toBe(1);
    provider.dispose();
  });
});
