import { describe, expect, test } from "bun:test";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { SoundboardLoader, detectSoundboardTrigger, extractSfxTags } from "../src/voice/soundboard.ts";
import type { Logger } from "../src/shared/logger.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

describe("soundboard trigger detection", () => {
  test("maps short hot-window transcripts to clips", () => {
    expect(detectSoundboardTrigger("bruh")).toBe("bruh");
    expect(detectSoundboardTrigger("eh, bruh")).toBe("bruh");
    expect(detectSoundboardTrigger("bonk")).toBe("bonk");
    expect(detectSoundboardTrigger("sus")).toBe("among-us");
    expect(detectSoundboardTrigger("impostor")).toBe("among-us");
    expect(detectSoundboardTrigger("mencurigakan banget")).toBe("among-us");
    expect(detectSoundboardTrigger("rizz")).toBe("rizz");
    expect(detectSoundboardTrigger("gombal lu")).toBe("rizz");
    expect(detectSoundboardTrigger("boom")).toBe("vine-boom");
    expect(detectSoundboardTrigger("plot twist")).toBe("vine-boom");
    expect(detectSoundboardTrigger("hidup jokowi")).toBe("hidup-jokowi");
  });

  test("ignores transcripts longer than four words or unrelated text", () => {
    expect(detectSoundboardTrigger("bruh banget sih ini gila")).toBeNull();
    expect(detectSoundboardTrigger("lagu baru aja")).toBeNull();
    expect(detectSoundboardTrigger("")).toBeNull();
  });
});

describe("SFX tag extraction", () => {
  test("extracts tags and removes them from spoken text", () => {
    const result = extractSfxTags("[SFX:vine-boom] Seriusan lu nge-push langsung ke main?");
    expect(result.names).toEqual(["vine-boom"]);
    expect(result.text).toBe("Seriusan lu nge-push langsung ke main?");
  });

  test("handles SFX-only and multiple tags", () => {
    const only = extractSfxTags("[SFX:cricket]");
    expect(only.names).toEqual(["cricket"]);
    expect(only.text).toBe("");
    const multiple = extractSfxTags("A [SFX:bruh] B [sfx:Laugh]");
    expect(multiple.names).toEqual(["bruh", "laugh"]);
    expect(multiple.text).toBe("A B");
  });
});

describe("SoundboardLoader", () => {
  test("loads supported files and resolves missing ones without crashing", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-soundboard-"));
    try {
      await writeFile(join(dir, "bruh.mp3"), "dummy");
      await writeFile(join(dir, "huh.wav"), "dummy");
      await writeFile(join(dir, "laugh.ogg"), "dummy");
      await writeFile(join(dir, "catatan.txt"), "bukan audio");
      const loader = new SoundboardLoader(dir, silentLogger);
      loader.load();
      expect(loader.listNames().sort()).toEqual(["bruh", "huh", "laugh"]);
      expect(loader.resolve("bruh")?.endsWith("bruh.mp3")).toBe(true);
      expect(loader.resolve("Huh")).toBeTruthy();
      expect(loader.resolve("vine-boom")).toBeNull();
      await writeFile(join(dir, "among-us.mp3"), "dummy");
      expect(loader.refresh()).toContain("among-us");
      expect(loader.resolve("among-us")?.endsWith("among-us.mp3")).toBe(true);
      const missing = new SoundboardLoader(join(dir, "tidak-ada"), silentLogger);
      missing.load();
      expect(missing.listNames()).toEqual([]);
      expect(missing.resolve("cricket")).toBeNull();
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });
});
