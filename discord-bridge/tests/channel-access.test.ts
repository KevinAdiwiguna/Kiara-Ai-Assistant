import { describe, expect, test } from "bun:test";

import {
  applyGuildAllowedChannelUpdate,
  isChannelAllowed,
} from "../src/bot/access.ts";
import { DiscordBot } from "../src/bot/bot.ts";
import {
  fetchDiscordConfig,
  parseAllowedChannelIds,
  updateDiscordAllowedChannelIds,
} from "../src/config/config.ts";
import { configFields } from "../src/config/config-schema.ts";
import type { DaemonClient } from "../src/daemon/daemon-client.ts";
import type { Logger } from "../src/shared/logger.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

function makeChannel(id: string): { id: string; isSendable: () => boolean } {
  return { id, isSendable: () => true };
}

function makeGuild(options: {
  id?: string;
  systemChannelId: string | null;
  cached: string[];
  fetched?: string[];
}): unknown {
  const cache = new Map(options.cached.map((id) => [id, makeChannel(id)]));
  const fetched = new Map((options.fetched ?? []).map((id) => [id, makeChannel(id)]));
  const channels = {
    cache,
    fetch: async (id?: string) => {
      if (id !== undefined) {
        return cache.get(id) ?? null;
      }
      return fetched;
    },
  };
  return {
    id: options.id ?? "guild-1",
    systemChannelId: options.systemChannelId,
    channels,
  };
}

function makeBot(allowedChannelIds: string[]): DiscordBot {
  const bot = Object.create(DiscordBot.prototype) as DiscordBot;
  const deps = {
    access: { userIds: [], allowedChannelIds: [...allowedChannelIds] },
    logger: silentLogger,
    daemon: {},
  };
  Object.defineProperty(bot, "deps", { value: deps, enumerable: true });
  return bot;
}

async function findAutoJoinTextChannel(bot: DiscordBot, guild: unknown): Promise<{ id: string } | null> {
  const method = (bot as unknown as Record<string, (value: unknown) => Promise<{ id: string } | null>>)[
    "findAutoJoinTextChannel"
  ];
  return method.call(bot, guild);
}

describe("discord_allowed_channel_ids parsing", () => {
  test("splits comma, whitespace, and newline, then trims and deduplicates", () => {
    expect(parseAllowedChannelIds("  111, 222\n333\t111 ,,  \n")).toEqual(["111", "222", "333"]);
    expect(parseAllowedChannelIds("")).toEqual([]);
    expect(parseAllowedChannelIds("  ,\n  ")).toEqual([]);
  });

  test("fetchDiscordConfig requests and parses the channel allowlist key", async () => {
    const calls: { type: string; payload: unknown }[] = [];
    const client = {
      call: async (type: string, payload: unknown) => {
        calls.push({ type, payload });
        return {
          id: "1",
          type: "result",
          payload: {
            entries: [
              { key: "discord_token", value: " token-value ", sensitive: true },
              { key: "discord_allowed_user_ids", value: "111, 222", sensitive: false },
              { key: "discord_allowed_channel_ids", value: "333, 444\n333", sensitive: false },
            ],
          },
        };
      },
    } as unknown as DaemonClient;
    const config = await fetchDiscordConfig(client);
    expect(config.token).toBe("token-value");
    expect(config.allowedUserIds).toEqual(["111", "222"]);
    expect(config.allowedChannelIds).toEqual(["333", "444"]);
    expect(calls[0]?.type).toBe("config_get");
    const payload = calls[0]?.payload as { keys?: string[] };
    expect(payload.keys).toContain("discord_allowed_channel_ids");
  });

  test("web UI schema exposes the channel allowlist list field", () => {
    const field = configFields.find((item) => item.key === "discord_allowed_channel_ids");
    expect(field?.group).toBe("discord");
    expect(field?.kind).toBe("list");
    expect(field?.sensitive).toBe(false);
  });

  test("updateDiscordAllowedChannelIds writes normalized comma-separated config", async () => {
    const calls: { type: string; payload: unknown }[] = [];
    const client = {
      call: async (type: string, payload: unknown) => {
        calls.push({ type, payload });
        return { id: "1", type: "result", payload: { ok: true } };
      },
    } as unknown as DaemonClient;
    await updateDiscordAllowedChannelIds(client, [" 111 ", "222", "111", ""]);
    expect(calls).toEqual([
      {
        type: "config_set",
        payload: { key: "discord_allowed_channel_ids", value: "111, 222" },
      },
    ]);
  });
});

describe("isChannelAllowed", () => {
  test("DMs always pass", () => {
    expect(isChannelAllowed(["111"], "222", true)).toBe(true);
    expect(isChannelAllowed([], "222", true)).toBe(true);
  });

  test("empty allowlist preserves legacy behavior for all server channels", () => {
    expect(isChannelAllowed([], "any-channel", false)).toBe(true);
    expect(isChannelAllowed(undefined, "any-channel", false)).toBe(true);
  });

  test("non-empty allowlist only permits listed channel IDs", () => {
    expect(isChannelAllowed([" 111 ", "222"], "111", false)).toBe(true);
    expect(isChannelAllowed([" 111 ", "222"], "222", false)).toBe(true);
    expect(isChannelAllowed(["111", "222"], "333", false)).toBe(false);
  });
});

describe("applyGuildAllowedChannelUpdate per guild", () => {
  const inGuild = (...ids: string[]) => (channelId: string) => ids.includes(channelId);

  test("replaces old channel from the same guild and preserves other guilds", async () => {
    const result = await applyGuildAllowedChannelUpdate(
      ["111111111111111111", "222222222222222222", "333333333333333333"],
      "999999999999999999",
      inGuild("222222222222222222"),
    );
    expect(result.next).toEqual([
      "111111111111111111",
      "999999999999999999",
      "333333333333333333",
    ]);
    expect(result.replaced).toEqual(["222222222222222222"]);
    expect(result.alreadyAllowed).toBe(false);
  });

  test("appends target when the guild has no allowed channel yet", async () => {
    const result = await applyGuildAllowedChannelUpdate(
      ["111111111111111111", "333333333333333333"],
      "999999999999999999",
      inGuild(),
    );
    expect(result.next).toEqual([
      "111111111111111111",
      "333333333333333333",
      "999999999999999999",
    ]);
    expect(result.replaced).toEqual([]);
    expect(result.alreadyAllowed).toBe(false);
  });

  test("collapses multiple old channels from the same guild into one target", async () => {
    const result = await applyGuildAllowedChannelUpdate(
      ["222222222222222222", "111111111111111111", "333333333333333333", "444444444444444444"],
      "999999999999999999",
      inGuild("222222222222222222", "444444444444444444"),
    );
    expect(result.next).toEqual([
      "999999999999999999",
      "111111111111111111",
      "333333333333333333",
    ]);
    expect(result.replaced).toEqual(["222222222222222222", "444444444444444444"]);
    expect(result.alreadyAllowed).toBe(false);
  });

  test("keeps target once and removes old same-guild channels when target already exists", async () => {
    const result = await applyGuildAllowedChannelUpdate(
      ["111111111111111111", "999999999999999999", "222222222222222222"],
      "999999999999999999",
      inGuild("222222222222222222"),
    );
    expect(result.next).toEqual(["111111111111111111", "999999999999999999"]);
    expect(result.replaced).toEqual(["222222222222222222"]);
    expect(result.alreadyAllowed).toBe(true);
  });

  test("is idempotent when target is already the only channel from this guild", async () => {
    const result = await applyGuildAllowedChannelUpdate(
      ["111111111111111111", "999999999999999999"],
      "999999999999999999",
      inGuild(),
    );
    expect(result.next).toEqual(["111111111111111111", "999999999999999999"]);
    expect(result.replaced).toEqual([]);
    expect(result.alreadyAllowed).toBe(true);
  });
});

describe("guildChannelExists membership lookup", () => {
  test("uses cache first, then fetch, and treats missing or failed fetch as other guild", async () => {
    const bot = makeBot([]);
    const fetched: string[] = [];
    const guild = {
      channels: {
        cache: new Map([["111111111111111111", makeChannel("111111111111111111")]]),
        fetch: async (id: string) => {
          fetched.push(id);
          if (id === "222222222222222222") {
            return makeChannel(id);
          }
          if (id === "333333333333333333") {
            return null;
          }
          throw new Error("Unknown Channel");
        },
      },
    };
    const method = (bot as unknown as Record<string, (value: unknown, id: string) => Promise<boolean>>)[
      "guildChannelExists"
    ];
    expect(await method.call(bot, guild, "111111111111111111")).toBe(true);
    expect(fetched).toEqual([]);
    expect(await method.call(bot, guild, "222222222222222222")).toBe(true);
    expect(await method.call(bot, guild, "333333333333333333")).toBe(false);
    expect(await method.call(bot, guild, "444444444444444444")).toBe(false);
  });
});

describe("findAutoJoinTextChannel allowlist filter", () => {
  test("skips disallowed preferred, system, and cache channels", async () => {
    const bot = makeBot(["444444444444444444"]);
    const guild = makeGuild({
      systemChannelId: "222222222222222222",
      cached: ["333333333333333333", "444444444444444444"],
    });
    const channel = await findAutoJoinTextChannel(bot, guild);
    expect(channel?.id).toBe("444444444444444444");
  });

  test("uses fetched sendable allowed channel when cache has none", async () => {
    const bot = makeBot(["555555555555555555"]);
    const guild = makeGuild({
      systemChannelId: null,
      cached: ["333333333333333333"],
      fetched: ["666666666666666666", "555555555555555555"],
    });
    const channel = await findAutoJoinTextChannel(bot, guild);
    expect(channel?.id).toBe("555555555555555555");
  });

  test("returns null instead of falling back to a random disallowed channel", async () => {
    const bot = makeBot(["777777777777777777"]);
    const guild = makeGuild({
      systemChannelId: "222222222222222222",
      cached: ["333333333333333333"],
      fetched: ["666666666666666666"],
    });
    const channel = await findAutoJoinTextChannel(bot, guild);
    expect(channel).toBeNull();
  });

  test("empty allowlist keeps legacy auto-join selection", async () => {
    const bot = makeBot([]);
    const guild = makeGuild({
      systemChannelId: "222222222222222222",
      cached: ["333333333333333333", "222222222222222222"],
      fetched: [],
    });
    const channel = await findAutoJoinTextChannel(bot, guild);
    expect(channel?.id).toBe("222222222222222222");
  });
});
