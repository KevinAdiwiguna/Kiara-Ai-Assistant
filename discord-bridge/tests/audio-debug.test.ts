import { describe, expect, test } from "bun:test";
import { mkdtemp, readFile, readdir, rm, utimes, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import {
  cleanupSttDebugDir,
  encodePcm48kStereoWav,
  resolveSttDebugDir,
  resolveSttDebugRetention,
  saveSttDebugCapture,
  writeSttDebugResult,
} from "../src/voice/audio.ts";

describe("STT debug capture", () => {
  test("resolves optional debug directory and encodes raw 48k stereo WAV", () => {
    expect(resolveSttDebugDir({} as NodeJS.ProcessEnv)).toBe("");
    expect(resolveSttDebugDir({ KIARA_STT_DEBUG_DIR: " /tmp/stt-debug " } as NodeJS.ProcessEnv)).toBe("/tmp/stt-debug");
    const pcm = Buffer.alloc(48000 * 2 * 2);
    const wav = encodePcm48kStereoWav(pcm);
    expect(wav.length).toBe(44 + pcm.length);
    expect(wav.toString("ascii", 0, 4)).toBe("RIFF");
    expect(wav.toString("ascii", 8, 12)).toBe("WAVE");
    expect(wav.readUInt16LE(22)).toBe(2);
    expect(wav.readUInt32LE(24)).toBe(48000);
    expect(wav.toString("ascii", 36, 40)).toBe("data");
  });

  test("saves raw + filtered WAV and transcript only when configured", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-stt-debug-test-"));
    try {
      const filteredPath = join(dir, "filtered.wav");
      await writeFile(filteredPath, Buffer.from("filtered-wav"));
      expect(await saveSttDebugCapture(Buffer.alloc(16), filteredPath, "")).toBeNull();
      const prefix = await saveSttDebugCapture(Buffer.alloc(16), filteredPath, dir);
      expect(prefix).not.toBeNull();
      if (prefix === null) {
        return;
      }
      expect(await readFile(`${prefix}-raw48k.wav`)).toBeInstanceOf(Buffer);
      expect((await readFile(`${prefix}-filtered16k.wav`)).toString()).toBe("filtered-wav");
      await writeSttDebugResult(prefix, "Cuma tes doang.", "");
      const metadata = await readFile(`${prefix}.txt`, "utf8");
      expect(metadata).toContain("transcript: Cuma tes doang.");
      expect(metadata).toContain("error:");
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("resolves retention limits from env", () => {
    expect(resolveSttDebugRetention({} as NodeJS.ProcessEnv)).toEqual({
      maxAgeDays: 7,
      maxBytes: 250 * 1024 * 1024,
    });
    expect(
      resolveSttDebugRetention({
        KIARA_STT_DEBUG_MAX_AGE_DAYS: "3",
        KIARA_STT_DEBUG_MAX_MB: "12",
      } as NodeJS.ProcessEnv),
    ).toEqual({ maxAgeDays: 3, maxBytes: 12 * 1024 * 1024 });
    expect(
      resolveSttDebugRetention({
        KIARA_STT_DEBUG_MAX_AGE_DAYS: "0",
        KIARA_STT_DEBUG_MAX_MB: "invalid",
      } as NodeJS.ProcessEnv),
    ).toEqual({ maxAgeDays: 7, maxBytes: 250 * 1024 * 1024 });
  });

  test("removes expired debug capture groups and enforces max size", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-stt-retention-"));
    try {
      await writeFile(join(dir, "catatan.txt"), "bukan dump");

      const firstGroup = "stt-20261223T010000000-bbbbbbbb";
      const secondGroup = "stt-20261223T010001000-cccccccc";
      for (const [group, size] of [[firstGroup, 800], [secondGroup, 800]] as const) {
        const path = join(dir, `${group}-raw48k.wav`);
        await writeFile(path, Buffer.alloc(size, 1));
        const baseSeconds = group === firstGroup ? Date.now() / 1000 - 20 : Date.now() / 1000 - 10;
        await utimes(path, baseSeconds, baseSeconds);
      }

      const bySize = await cleanupSttDebugDir(dir, { maxAgeDays: 30, maxBytes: 1000 });
      expect(bySize.removedGroups).toBe(1);
      expect(bySize.remainingBytes).toBe(800);
      const afterSize = await readdir(dir);
      expect(afterSize).not.toContain(`${firstGroup}-raw48k.wav`);
      expect(afterSize).toContain(`${secondGroup}-raw48k.wav`);
      expect(afterSize).toContain("catatan.txt");

      const oldGroup = "stt-20260101T000000000-aaaaaaaa";
      const oldFiles = [`${oldGroup}-raw48k.wav`, `${oldGroup}-filtered16k.wav`, `${oldGroup}.txt`];
      for (const name of oldFiles) {
        const path = join(dir, name);
        await writeFile(path, "old");
        const seconds = (Date.now() - 10 * 24 * 60 * 60 * 1000) / 1000;
        await utimes(path, seconds, seconds);
      }

      const byAge = await cleanupSttDebugDir(dir, { maxAgeDays: 7, maxBytes: 1024 * 1024 });
      expect(byAge.removedGroups).toBe(1);
      const afterAge = await readdir(dir);
      for (const name of oldFiles) {
        expect(afterAge).not.toContain(name);
      }
      expect(afterAge).toContain(`${secondGroup}-raw48k.wav`);
      expect(afterAge).toContain("catatan.txt");
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });
});
