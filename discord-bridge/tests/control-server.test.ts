import { describe, expect, test } from "bun:test";
import type { AddressInfo } from "node:net";

import { startControlServer, type VoiceStatusPayload } from "../src/config/control-server.ts";
import type { Logger } from "../src/shared/logger.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

async function waitListening(server: ReturnType<typeof startControlServer>): Promise<number> {
  if (server.address() === null) {
    await new Promise<void>((resolve) => {
      server.once("listening", () => resolve());
    });
  }
  return (server.address() as AddressInfo).port;
}

describe("control HTTP server", () => {
  test("GET /voice/status and POST /voice/proactive", async () => {
    const status: VoiceStatusPayload = {
      owner_in_voice: true,
      bot_in_voice: true,
      bot_in_owner_voice: true,
      owner_voice_guild_id: "guild-1",
      owner_voice_channel_id: "voice-1",
      guild_id: "guild-1",
      channel_id: "voice-1",
      is_speaking: false,
      last_owner_activity_at: "2026-12-16T03:00:00.000Z",
      session_duration_minutes: 42,
      session_id: "discord-ch-text",
    };
    let receivedText = "";
    let receivedGuild = "";
    let autoJoinCalls = 0;
    const server = startControlServer(
      "127.0.0.1",
      0,
      {
        getVoiceStatus: () => status,
        pushProactiveSpeech: (text, guildId) => {
          receivedText = text;
          receivedGuild = guildId;
          return { ok: true, sent: true, message: "diputar" };
        },
        autoJoinOwner: () => {
          autoJoinCalls++;
          return { ok: true, joined: true, guild_id: "guild-1", channel_id: "voice-1", message: "bergabung" };
        },
        getObservability: () => ({
          ok: true,
          generatedAt: "2026-12-23T13:00:00.000Z",
          totalSamples: 1,
          sampleLimit: 200,
          metrics: { totalE2e: { count: 1, avgMs: 1200, p50Ms: 1200, p95Ms: 1200, maxMs: 1200 } },
          recent: [],
        }),
      },
      silentLogger,
    );
    try {
      const port = await waitListening(server);
      const statusResponse = await fetch(`http://127.0.0.1:${port}/voice/status`);
      expect(statusResponse.status).toBe(200);
      expect(await statusResponse.json()).toEqual(status);

      const observabilityResponse = await fetch(`http://127.0.0.1:${port}/api/observability`);
      expect(observabilityResponse.status).toBe(200);
      const observabilityPayload = (await observabilityResponse.json()) as { totalSamples: number };
      expect(observabilityPayload.totalSamples).toBe(1);

      const proactiveResponse = await fetch(`http://127.0.0.1:${port}/voice/proactive`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ text: "Istirahat dulu yuk.", guild_id: "guild-1" }),
      });
      expect(proactiveResponse.status).toBe(200);
      expect(await proactiveResponse.json()).toEqual({ ok: true, sent: true, message: "diputar" });
      expect(receivedText).toBe("Istirahat dulu yuk.");
      expect(receivedGuild).toBe("guild-1");

      const autoJoinResponse = await fetch(`http://127.0.0.1:${port}/voice/auto-join`, { method: "POST" });
      expect(autoJoinResponse.status).toBe(200);
      expect(await autoJoinResponse.json()).toEqual({
        ok: true,
        joined: true,
        guild_id: "guild-1",
        channel_id: "voice-1",
        message: "bergabung",
      });
      expect(autoJoinCalls).toBe(1);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });

  test("rejects invalid proactive payload", async () => {
    const server = startControlServer(
      "127.0.0.1",
      0,
      {
        getVoiceStatus: () => ({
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
        }),
        pushProactiveSpeech: () => ({ ok: false, sent: false, message: "tidak dipanggil" }),
        autoJoinOwner: () => ({ ok: false, joined: false, guild_id: "", channel_id: "", message: "tidak dipanggil" }),
      },
      silentLogger,
    );
    try {
      const port = await waitListening(server);
      const response = await fetch(`http://127.0.0.1:${port}/voice/proactive`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ text: "   " }),
      });
      expect(response.status).toBe(400);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });
});
