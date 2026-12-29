import { describe, expect, test } from "bun:test";

import { resolveMinecraftConfig } from "../src/minecraft/minecraft.ts";

describe("Minecraft bridge config", () => {
  test("disabled unless explicitly enabled", () => {
    expect(resolveMinecraftConfig({} as NodeJS.ProcessEnv)).toBeNull();
    expect(resolveMinecraftConfig({ MINECRAFT_ENABLED: "false" } as NodeJS.ProcessEnv)).toBeNull();
  });

  test("resolves defaults and owner list", () => {
    const defaults = resolveMinecraftConfig({ MINECRAFT_ENABLED: "true" } as NodeJS.ProcessEnv);
    expect(defaults).not.toBeNull();
    expect(defaults?.host).toBe("127.0.0.1");
    expect(defaults?.port).toBe(25565);
    expect(defaults?.username).toBe("Kiara");
    expect(defaults?.version).toBe("26.1");
    expect(defaults?.sessionId).toBe("minecraft:main");
    expect(defaults?.allPlayersOwner).toBe(true);
    expect(defaults?.autonomyEnabled).toBe(false);
    expect(defaults?.autonomyIntervalMs).toBe(20000);

    const restricted = resolveMinecraftConfig({
      MINECRAFT_ENABLED: "true",
      MINECRAFT_HOST: "127.0.0.1",
      MINECRAFT_PORT: "25566",
      MINECRAFT_USERNAME: "BotUji",
      MINECRAFT_VERSION: "1.21.4",
      MINECRAFT_SESSION: "minecraft:uji",
      MINECRAFT_HOT_WINDOW_MS: "45000",
      MINECRAFT_OWNER_NAMES: "Kevin, Budi",
      MINECRAFT_AUTONOMY_ENABLED: "true",
      MINECRAFT_AUTONOMY_INTERVAL_MS: "15000",
    } as NodeJS.ProcessEnv);
    expect(restricted).toEqual({
      host: "127.0.0.1",
      port: 25566,
      username: "BotUji",
      version: "1.21.4",
      sessionId: "minecraft:uji",
      hotWindowMs: 45000,
      ownerNames: new Set(["kevin", "budi"]),
      allPlayersOwner: false,
      autonomyEnabled: true,
      autonomyIntervalMs: 15000,
    });
  });
});
