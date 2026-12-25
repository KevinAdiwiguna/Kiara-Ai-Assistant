import { describe, expect, test } from "bun:test";
import type { AddressInfo } from "node:net";

import { buildConfigSnapshot, createConfigUiHandler, normalizeConfigUpdates, updateConfigEntries } from "../src/config/config-ui.ts";
import type { ConfigSnapshot, ConfigUpdateResponse } from "../src/config/config-ui.ts";
import { startControlServer, type VoiceStatusPayload } from "../src/config/control-server.ts";
import type { Logger } from "../src/shared/logger.ts";
import type { ConfigEntry } from "../src/daemon/protocol.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

function sampleEntries(): ConfigEntry[] {
  return [
    { key: "llm_base_url", value: "https://api.openai.com/v1", sensitive: false, updatedAt: "2026-12-18T10:00:00Z" },
    { key: "llm_api_key", value: "sk-1…cdef", sensitive: true },
    { key: "llm_model", value: "gpt-4o-mini", sensitive: false },
    { key: "system_persona", value: "Kamu Kiara.", sensitive: false },
    { key: "vision_base_url", value: "", sensitive: false },
    { key: "vision_api_key", value: "", sensitive: true },
    { key: "vision_model", value: "meta-llama/llama-4-scout-17b-16e-instruct", sensitive: false },
    { key: "discord_token", value: "", sensitive: true },
    { key: "discord_allowed_user_ids", value: "123, 456", sensitive: false },
    { key: "stt_engine", value: "groq", sensitive: false },
    { key: "tts_engine", value: "elevenlabs", sensitive: false },
    { key: "tts_elevenlabs_model", value: "eleven_flash_v2_5", sensitive: false },
    { key: "tts_elevenlabs_speed", value: "1.05", sensitive: false },
    { key: "tts_cartesia_api_key", value: "sk_car_1…abcd, sk_car_2…wxyz", sensitive: true },
    { key: "tts_cartesia_voice_id", value: "voice-cartesia", sensitive: false },
    { key: "tts_cartesia_model", value: "sonic-3.6", sensitive: false },
    { key: "tts_cartesia_language", value: "id", sensitive: false },
    { key: "tts_cartesia_speed", value: "1.0", sensitive: false },
    { key: "custom_extra_key", value: "abc", sensitive: false },
    { key: "custom_token", value: "tok…1234", sensitive: true },
  ];
}

const sampleStatus: VoiceStatusPayload = {
  owner_in_voice: false,
  bot_in_voice: false,
  bot_in_owner_voice: false,
  owner_voice_guild_id: "",
  owner_voice_channel_id: "",
  guild_id: "",
  channel_id: "",
  is_speaking: false,
  last_owner_activity_at: "",
  session_duration_minutes: 0,
  session_id: "",
};

async function waitListening(server: ReturnType<typeof startControlServer>): Promise<number> {
  if (server.address() === null) {
    await new Promise<void>((resolve) => {
      server.once("listening", () => resolve());
    });
  }
  return (server.address() as AddressInfo).port;
}

describe("config UI snapshot", () => {
  test("grouped known fields plus unknown entries", () => {
    const snapshot = buildConfigSnapshot(sampleEntries(), "2026-12-18T11:00:00Z");
    expect(snapshot.ok).toBe(true);
    expect(snapshot.fetchedAt).toBe("2026-12-18T11:00:00Z");
    expect(snapshot.groups.map((group) => group.id)).toEqual(["llm", "vision", "discord", "stt", "tts", "other"]);

    const llmKey = snapshot.fields.find((field) => field.key === "llm_api_key");
    expect(llmKey?.kind).toBe("password");
    expect(llmKey?.sensitive).toBe(true);
    const sttEngine = snapshot.fields.find((field) => field.key === "stt_engine");
    expect(sttEngine?.kind).toBe("select");
    expect(sttEngine?.options).toEqual(["local", "groq"]);
    const ttsModel = snapshot.fields.find((field) => field.key === "tts_elevenlabs_model");
    expect(ttsModel?.kind).toBe("combobox");
    expect(ttsModel?.options).toContain("eleven_flash_v2_5");
    const ttsEngine = snapshot.fields.find((field) => field.key === "tts_engine");
    expect(ttsEngine?.options).toEqual(["edge", "elevenlabs", "cartesia"]);
    const cartesiaKey = snapshot.fields.find((field) => field.key === "tts_cartesia_api_key");
    expect(cartesiaKey?.kind).toBe("password");
    expect(cartesiaKey?.sensitive).toBe(true);
    expect(cartesiaKey?.provider).toBe("Cartesia");
    const cartesiaModel = snapshot.fields.find((field) => field.key === "tts_cartesia_model");
    expect(cartesiaModel?.kind).toBe("combobox");
    expect(cartesiaModel?.options).toContain("sonic-3.6");
    const cartesiaSpeed = snapshot.fields.find((field) => field.key === "tts_cartesia_speed");
    expect(cartesiaSpeed?.min).toBe(0.6);
    expect(cartesiaSpeed?.max).toBe(1.5);

    const other = snapshot.fields.filter((field) => field.group === "other");
    expect(other.map((field) => field.key)).toEqual(["custom_extra_key", "custom_token"]);
    expect(other[1]?.kind).toBe("password");
    expect(other[1]?.sensitive).toBe(true);

    const entryKeys = snapshot.entries.map((entry) => entry.key);
    expect(entryKeys).toContain("custom_token");
    expect(entryKeys.at(-1)).toBe("custom_token");
  });

  test("omits the other group when there are no unknown entries", () => {
    const knownOnly = sampleEntries().filter((entry) => !entry.key.startsWith("custom_"));
    const snapshot = buildConfigSnapshot(knownOnly);
    expect(snapshot.groups.map((group) => group.id)).toEqual(["llm", "vision", "discord", "stt", "tts"]);
  });
});

describe("config UI updates", () => {
  test("normalizes updates and keeps the last value per key", () => {
    expect(
      normalizeConfigUpdates({
        updates: [
          { key: "llm_model", value: "model-a" },
          { key: "stt_engine", value: "groq" },
          { key: "llm_model", value: "model-b" },
        ],
      }),
    ).toEqual([
      { key: "llm_model", value: "model-b" },
      { key: "stt_engine", value: "groq" },
    ]);
  });

  test("rejects malformed update payloads", () => {
    expect(normalizeConfigUpdates(null)).toBeNull();
    expect(normalizeConfigUpdates({})).toBeNull();
    expect(normalizeConfigUpdates({ updates: [] })).toBeNull();
    expect(normalizeConfigUpdates({ updates: "x" })).toBeNull();
    expect(normalizeConfigUpdates({ updates: [{ key: " ", value: "x" }] })).toBeNull();
    expect(normalizeConfigUpdates({ updates: [{ key: "llm_model", value: 5 }] })).toBeNull();
    expect(normalizeConfigUpdates({ updates: [null] })).toBeNull();
  });

  test("updates entries sequentially and reports partial failures", async () => {
    const calls: string[] = [];
    const result = await updateConfigEntries(
      {
        call: async (type, payload) => {
          if (type !== "config_set") {
            throw new Error(`unexpected type ${type}`);
          }
          const record = payload as { key: string; value: string };
          calls.push(`${record.key}=${record.value}`);
          if (record.key === "tts_elevenlabs_speed") {
            throw new Error("speed must be between 0.7 and 1.2");
          }
          return { id: "1", type: "result", payload: { ok: true } };
        },
      },
      [
        { key: "llm_model", value: "gpt-4o-mini" },
        { key: "tts_elevenlabs_speed", value: "9.0" },
        { key: "tts_engine", value: "elevenlabs" },
      ],
    );
    expect(calls).toEqual([
      "llm_model=gpt-4o-mini",
      "tts_elevenlabs_speed=9.0",
      "tts_engine=elevenlabs",
    ]);
    expect(result.ok).toBe(false);
    expect(result.results).toEqual([
      { key: "llm_model", ok: true },
      { key: "tts_elevenlabs_speed", ok: false, error: "speed must be between 0.7 and 1.2" },
      { key: "tts_engine", ok: true },
    ]);
  });
});

describe("config web API", () => {
  test("serves web assets, reads config and applies updates", async () => {
    const snapshot: ConfigSnapshot = buildConfigSnapshot(sampleEntries(), "2026-12-18T11:00:00Z");
    let receivedUpdates: { key: string; value: string }[] = [];
    const updateResponse: ConfigUpdateResponse = {
      ok: true,
      results: [{ key: "llm_model", ok: true }],
    };
    const server = startControlServer(
      "127.0.0.1",
      0,
      {
        getVoiceStatus: () => sampleStatus,
        pushProactiveSpeech: () => ({ ok: false, sent: false, message: "tidak dipakai" }),
        autoJoinOwner: () => ({ ok: false, joined: false, guild_id: "", channel_id: "", message: "tidak dipakai" }),
        configUi: {
          getConfig: () => snapshot,
          updateConfig: async (updates) => {
            receivedUpdates = updates;
            return updateResponse;
          },
        },
      },
      silentLogger,
    );
    try {
      const port = await waitListening(server);
      const base = `http://127.0.0.1:${port}`;

      const page = await fetch(`${base}/`);
      expect(page.status).toBe(200);
      expect(page.headers.get("content-type")).toContain("text/html");
      expect(page.headers.get("content-security-policy")).toContain("default-src 'self'");
      const html = await page.text();
      expect(html).toContain("Ruang kendali");
      expect(html).toContain("/assets/app.js");

      const configPage = await fetch(`${base}/config`);
      expect(configPage.status).toBe(200);
      expect(await configPage.text()).toBe(html);

      const script = await fetch(`${base}/assets/app.js`);
      expect(script.status).toBe(200);
      expect(script.headers.get("content-type")).toContain("text/javascript");
      expect((await script.text()).length).toBeGreaterThan(100);

      const style = await fetch(`${base}/assets/styles.css`);
      expect(style.status).toBe(200);
      expect(style.headers.get("content-type")).toContain("text/css");

      const icon = await fetch(`${base}/favicon.svg`);
      expect(icon.status).toBe(200);
      expect(icon.headers.get("content-type")).toContain("image/svg+xml");

      const configResponse = await fetch(`${base}/api/config`);
      expect(configResponse.status).toBe(200);
      const configPayload = (await configResponse.json()) as ConfigSnapshot;
      expect(configPayload.groups.length).toBeGreaterThan(0);
      expect(configPayload.entries.length).toBe(sampleEntries().length);

      const putResponse = await fetch(`${base}/api/config`, {
        method: "PUT",
        headers: { "content-type": "application/json; charset=utf-8" },
        body: JSON.stringify({ updates: [{ key: "llm_model", value: "gpt-4.1-mini" }] }),
      });
      expect(putResponse.status).toBe(200);
      expect(await putResponse.json()).toEqual(updateResponse);
      expect(receivedUpdates).toEqual([{ key: "llm_model", value: "gpt-4.1-mini" }]);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });

  test("rejects invalid config API requests", async () => {
    const snapshot = buildConfigSnapshot(sampleEntries());
    const server = startControlServer(
      "127.0.0.1",
      0,
      {
        getVoiceStatus: () => sampleStatus,
        pushProactiveSpeech: () => ({ ok: false, sent: false, message: "tidak dipakai" }),
        autoJoinOwner: () => ({ ok: false, joined: false, guild_id: "", channel_id: "", message: "tidak dipakai" }),
        configUi: {
          getConfig: () => snapshot,
          updateConfig: () => ({ ok: true, results: [] }),
        },
      },
      silentLogger,
    );
    try {
      const port = await waitListening(server);
      const base = `http://127.0.0.1:${port}`;

      const missingType = await fetch(`${base}/api/config`, {
        method: "PUT",
        body: JSON.stringify({ updates: [{ key: "llm_model", value: "x" }] }),
      });
      expect(missingType.status).toBe(415);

      const badJson = await fetch(`${base}/api/config`, {
        method: "PUT",
        headers: { "content-type": "application/json" },
        body: "{",
      });
      expect(badJson.status).toBe(400);

      const badShape = await fetch(`${base}/api/config`, {
        method: "PUT",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ updates: [] }),
      });
      expect(badShape.status).toBe(400);

      const unknownAsset = await fetch(`${base}/assets/unknown.js`);
      expect(unknownAsset.status).toBe(404);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });

  test("returns 503 when config UI handler is absent", async () => {
    const server = startControlServer(
      "127.0.0.1",
      0,
      {
        getVoiceStatus: () => sampleStatus,
        pushProactiveSpeech: () => ({ ok: false, sent: false, message: "tidak dipakai" }),
        autoJoinOwner: () => ({ ok: false, joined: false, guild_id: "", channel_id: "", message: "tidak dipakai" }),
      },
      silentLogger,
    );
    try {
      const port = await waitListening(server);
      const base = `http://127.0.0.1:${port}`;
      const getResponse = await fetch(`${base}/api/config`);
      expect(getResponse.status).toBe(503);
      const putResponse = await fetch(`${base}/api/config`, {
        method: "PUT",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ updates: [{ key: "llm_model", value: "x" }] }),
      });
      expect(putResponse.status).toBe(503);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });

  test("createConfigUiHandler wires daemon config_get and config_set", async () => {
    const calls: { type: string; payload: unknown }[] = [];
    const handler = createConfigUiHandler({
      call: async (type, payload) => {
        calls.push({ type, payload });
        if (type === "config_get") {
          return { id: "1", type: "result", payload: { entries: sampleEntries() } };
        }
        return { id: "2", type: "result", payload: { ok: true } };
      },
    });
    const config = await handler.getConfig();
    expect(calls[0]).toEqual({ type: "config_get", payload: {} });
    expect(config.entries.length).toBe(sampleEntries().length);
    expect(config.fields.some((field) => field.key === "discord_token")).toBe(true);

    const result = await handler.updateConfig([{ key: "tts_engine", value: "edge" }]);
    expect(calls[1]).toEqual({ type: "config_set", payload: { key: "tts_engine", value: "edge" } });
    expect(result.ok).toBe(true);
  });
});
