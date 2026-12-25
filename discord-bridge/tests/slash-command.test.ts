import { describe, expect, test } from "bun:test";
import { readFile } from "node:fs/promises";
import { MessageFlags } from "discord.js";

import { DiscordBot } from "../src/bot/bot.ts";
import type { Logger } from "../src/shared/logger.ts";

const logs: string[] = [];
const logger: Logger = {
  info: (message) => logs.push(message),
  warn: (message) => logs.push(message),
  error: (message) => logs.push(message),
};

function ownerId(): string {
  return (process.env.OWNER_DISCORD_ID ?? "").trim() || "owner-test";
}

interface Harness {
  bot: DiscordBot;
  events: string[];
  daemonCalls: Array<{ type: string; payload: unknown }>;
  daemonPayloads: Record<string, unknown>;
}

function makeHarness(): Harness {
  const events: string[] = [];
  const daemonCalls: Array<{ type: string; payload: unknown }> = [];
  const daemonPayloads: Record<string, unknown> = {};
  const bot = Object.create(DiscordBot.prototype) as DiscordBot;
  const owner = ownerId();
  const defaultCharacter = {
    scope: "owner",
    mood: "santai",
    moodReason: "ngobrol santai",
    closeness: 64,
    runningJokes: ["deploy Jumat"],
    learnedStyle: ["jawab singkat"],
    moodUpdatedAt: "2026-12-20T02:00:00Z",
    updatedAt: "2026-12-20T02:00:00Z",
  };
  const deps = {
    access: { userIds: [owner], allowedChannelIds: [] as string[] },
    logger,
    daemon: {
      call: async (type: string, payload: unknown) => {
        events.push(`ipc:${type}`);
        daemonCalls.push({ type, payload });
        return { type: "result", payload: daemonPayloads[type] ?? {} };
      },
      getCharacterState: async () => {
        events.push("ipc:character_get");
        daemonCalls.push({ type: "character_get", payload: undefined });
        return daemonPayloads.character_get ?? defaultCharacter;
      },
      setCharacterMood: async (mood: string, reason?: string) => {
        events.push("ipc:character_set_mood");
        daemonCalls.push({ type: "character_set_mood", payload: { mood, mood_reason: reason ?? "" } });
        return daemonPayloads.character_set_mood ?? { ...defaultCharacter, mood, moodReason: reason ?? "" };
      },
      resetCharacterState: async () => {
        events.push("ipc:character_reset");
        daemonCalls.push({ type: "character_reset", payload: {} });
        return daemonPayloads.character_reset ?? {
          ...defaultCharacter,
          mood: "netral",
          moodReason: "",
          closeness: 50,
          runningJokes: [],
          learnedStyle: [],
        };
      },
    },
  };
  Object.defineProperty(bot, "deps", { value: deps, enumerable: true });
  Object.defineProperty(bot, "activeSessions", { value: new Map<string, string>(), enumerable: true });
  Object.defineProperty(bot, "textAccess", {
    value: { persistedUserIds: () => [] },
    enumerable: true,
  });
  Object.defineProperty(bot, "setActiveSession", {
    value: async () => undefined,
    configurable: true,
  });
  return { bot, events, daemonCalls, daemonPayloads };
}

interface MockInteractionOptions {
  commandName: string;
  userId?: string;
  channelId?: string;
  subcommand?: string;
  channel?: unknown;
  guild?: unknown;
  strings?: Record<string, string | null>;
}

function makeInteraction(events: string[], options: MockInteractionOptions): {
  interaction: Record<string, unknown>;
  replies: Array<{ method: string; payload: Record<string, unknown> }>;
  deferPayloads: unknown[];
} {
  const replies: Array<{ method: string; payload: Record<string, unknown> }> = [];
  const deferPayloads: unknown[] = [];
  const interaction: Record<string, unknown> = {
    commandName: options.commandName,
    user: { id: options.userId ?? ownerId() },
    channelId: options.channelId ?? "channel-current",
    channel: null,
    guild: options.guild ?? null,
    deferred: false,
    replied: false,
    isChatInputCommand: () => true,
    deferReply: async (payload: unknown) => {
      events.push("defer");
      deferPayloads.push(payload);
      interaction.deferred = true;
    },
    editReply: async (payload: unknown) => {
      events.push("edit");
      replies.push({ method: "edit", payload: payload as Record<string, unknown> });
      interaction.replied = true;
    },
    reply: async (payload: unknown) => {
      events.push("reply");
      replies.push({ method: "reply", payload: payload as Record<string, unknown> });
      interaction.replied = true;
    },
    followUp: async (payload: unknown) => {
      events.push("followUp");
      replies.push({ method: "followUp", payload: payload as Record<string, unknown> });
    },
    options: {
      getSubcommand: () => options.subcommand ?? "list",
      getChannel: () => options.channel ?? null,
      getString: (name: string) => options.strings?.[name] ?? null,
    },
  };
  return { interaction, replies, deferPayloads };
}

async function callPrivate(
  bot: DiscordBot,
  methodName: string,
  interaction: Record<string, unknown>,
): Promise<void> {
  const method = (bot as unknown as Record<string, (value: unknown) => Promise<void>>)[methodName];
  if (typeof method !== "function") {
    throw new Error(`method ${methodName} tidak ditemukan`);
  }
  await method.call(bot, interaction);
}

describe("slash command deferReply dan editReply", () => {
  test("/new melakukan defer sebelum IPC dan membalas lewat editReply", async () => {
    const harness = makeHarness();
    harness.daemonPayloads.session_new = {
      session: { id: "sess-baru", name: "discord-baru" },
    };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "new",
    });
    await callPrivate(harness.bot, "handleNewSessionCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:session_new", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies).toHaveLength(1);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("sess-baru");
  });

  test("/session list melakukan defer sebelum IPC dan membalas lewat editReply", async () => {
    const harness = makeHarness();
    harness.daemonPayloads.sessions_list = { sessions: [] };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "session",
      subcommand: "list",
    });
    await callPrivate(harness.bot, "handleSessionCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:sessions_list", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("Belum ada session Discord");
  });

  test("/access list dan /channel list melakukan defer sebelum membalas lewat editReply", async () => {
    const accessHarness = makeHarness();
    const access = makeInteraction(accessHarness.events, {
      commandName: "access",
      subcommand: "list",
    });
    await callPrivate(accessHarness.bot, "handleAccessCommand", access.interaction);
    expect(accessHarness.events).toEqual(["defer", "edit"]);
    expect(access.deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(access.replies[0]?.method).toBe("edit");
    expect(String(access.replies[0]?.payload.content)).toContain("Discord allowed users:");

    const channelHarness = makeHarness();
    const channel = makeInteraction(channelHarness.events, {
      commandName: "channel",
      subcommand: "list",
    });
    await callPrivate(channelHarness.bot, "handleChannelCommand", channel.interaction);
    expect(channelHarness.events).toEqual(["defer", "edit"]);
    expect(channel.deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(channel.replies[0]?.method).toBe("edit");
    expect(String(channel.replies[0]?.payload.content)).toContain("Allowlist channel server:");
  });

  test("/channel allow melakukan defer sebelum fetch channel dan IPC", async () => {
    const harness = makeHarness();
    const fetchEvents = harness.events;
    const guild = {
      id: "guild-1",
      channels: {
        cache: new Map<string, unknown>(),
        fetch: async (id: string) => {
          fetchEvents.push(`fetch:${id}`);
          return { id };
        },
      },
    };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "channel",
      subcommand: "allow",
      guild,
      channel: { id: "channel-baru" },
    });
    await callPrivate(harness.bot, "handleChannelCommand", interaction);
    expect(harness.events).toEqual([
      "defer",
      "fetch:channel-baru",
      "ipc:config_set",
      "edit",
    ]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("channel-baru");
  });

  test("catch onInteraction memakai editReply untuk interaction yang sudah di-defer", async () => {
    const harness = makeHarness();
    const { interaction, replies } = makeInteraction(harness.events, {
      commandName: "session",
      subcommand: "list",
    });
    Object.defineProperty(harness.bot, "handleSessionCommand", {
      value: async (value: Record<string, unknown>) => {
        await (value.deferReply as (payload: unknown) => Promise<void>)({
          flags: MessageFlags.Ephemeral,
        });
        throw new Error("boom");
      },
      configurable: true,
    });
    const onInteraction = (
      harness.bot as unknown as Record<string, (value: unknown) => Promise<void>>
    )["onInteraction"];
    await onInteraction?.call(harness.bot, interaction);
    expect(harness.events).toEqual(["defer", "edit"]);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("Gagal memproses /session: boom");
  });

  test("catch onInteraction aman saat interaction sudah timeout", async () => {
    const harness = makeHarness();
    const { interaction } = makeInteraction(harness.events, {
      commandName: "session",
      subcommand: "list",
    });
    interaction.deferReply = async () => {
      harness.events.push("defer-timeout");
      throw new Error("Unknown interaction");
    };
    interaction.reply = async () => {
      harness.events.push("reply-timeout");
      throw new Error("Unknown interaction");
    };
    const onInteraction = (
      harness.bot as unknown as Record<string, (value: unknown) => Promise<void>>
    )["onInteraction"];
    await expect(onInteraction?.call(harness.bot, interaction)).resolves.toBeUndefined();
  });

  test("/mood tanpa argumen menampilkan mood aktif setelah defer lalu IPC", async () => {
    const harness = makeHarness();
    harness.daemonPayloads.character_get = {
      scope: "owner",
      mood: "santai",
      moodReason: "ngobrol santai",
      closeness: 64,
      runningJokes: ["deploy Jumat"],
      learnedStyle: ["jawab singkat"],
      moodUpdatedAt: "2026-12-20T02:00:00Z",
      updatedAt: "2026-12-20T02:00:00Z",
    };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "mood",
      strings: { status: null, alasan: null },
    });
    await callPrivate(harness.bot, "handleMoodCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:character_get", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies[0]?.method).toBe("edit");
    const content = String(replies[0]?.payload.content);
    expect(content).toContain("Mood aktif: santai");
    expect(content).toContain("Alasan: ngobrol santai");
    expect(content).toContain("Terakhir diubah: 2026-12-20 02:00 UTC");
  });

  test("/mood dengan status dan alasan mengubah mood lewat IPC", async () => {
    const harness = makeHarness();
    harness.daemonPayloads.character_set_mood = {
      scope: "owner",
      mood: "fokus",
      moodReason: "debugging",
      closeness: 64,
      runningJokes: [],
      learnedStyle: [],
      moodUpdatedAt: "2026-12-20T02:10:00Z",
      updatedAt: "2026-12-20T02:10:00Z",
    };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "mood",
      strings: { status: "fokus", alasan: "debugging" },
    });
    await callPrivate(harness.bot, "handleMoodCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:character_set_mood", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(harness.daemonCalls).toEqual([
      { type: "character_set_mood", payload: { mood: "fokus", mood_reason: "debugging" } },
    ]);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("Mood diubah ke fokus — debugging.");
  });

  test("/character view menampilkan ringkasan character state lewat editReply", async () => {
    const harness = makeHarness();
    harness.daemonPayloads.character_get = {
      scope: "owner",
      mood: "santai",
      moodReason: "ngobrol santai",
      closeness: 64,
      runningJokes: ["deploy Jumat"],
      learnedStyle: ["jawab singkat"],
      moodUpdatedAt: "2026-12-20T02:00:00Z",
      updatedAt: "2026-12-20T02:00:00Z",
    };
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "character",
      subcommand: "view",
    });
    await callPrivate(harness.bot, "handleCharacterCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:character_get", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies[0]?.method).toBe("edit");
    const content = String(replies[0]?.payload.content);
    expect(content).toContain("Mood: santai — ngobrol santai");
    expect(content).toContain("Closeness: 64/100");
    expect(content).toContain("Gaya dipelajari: jawab singkat");
    expect(content).toContain("Running jokes: deploy Jumat");
  });

  test("/character reset mereset state lewat IPC", async () => {
    const harness = makeHarness();
    const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
      commandName: "character",
      subcommand: "reset",
    });
    await callPrivate(harness.bot, "handleCharacterCommand", interaction);
    expect(harness.events).toEqual(["defer", "ipc:character_reset", "edit"]);
    expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
    expect(replies[0]?.method).toBe("edit");
    expect(String(replies[0]?.payload.content)).toContain("direset ke default");
    expect(String(replies[0]?.payload.content)).toContain("mood: netral");
  });

  test("/mood dan /character menolak non-Owner secara ephemeral tanpa IPC", async () => {
    for (const testCase of [
      { commandName: "mood", method: "handleMoodCommand" },
      { commandName: "character", method: "handleCharacterCommand" },
    ]) {
      const harness = makeHarness();
      const { interaction, replies, deferPayloads } = makeInteraction(harness.events, {
        commandName: testCase.commandName,
        userId: "non-owner-user",
        subcommand: "view",
      });
      await callPrivate(harness.bot, testCase.method, interaction);
      expect(harness.events).toEqual(["defer", "edit"]);
      expect(deferPayloads).toEqual([{ flags: MessageFlags.Ephemeral }]);
      expect(harness.daemonCalls).toHaveLength(0);
      expect(replies[0]?.method).toBe("edit");
      expect(String(replies[0]?.payload.content)).toContain("Hanya owner");
    }
  });

  test("bot.ts tidak memakai opsi ephemeral yang deprecated", async () => {
    const source = await readFile(new URL("../src/bot/bot.ts", import.meta.url), "utf8");
    expect(source).not.toMatch(/ephemeral\s*:/);
    expect(source).toContain("flags: MessageFlags.Ephemeral");
    expect(source).toContain("interaction.editReply({ content })");
  });
});
