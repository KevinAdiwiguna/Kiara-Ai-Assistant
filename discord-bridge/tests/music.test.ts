import { describe, expect, test } from "bun:test";

import { mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";

import {
  buildMusicFfmpegArgs,
  buildYtDlpDownloadArgs,
  createMusicCache,
  defaultMusicCacheDir,
  MusicCache,
  musicSearchTarget,
  parseYtDlpDownloadOutput,
} from "../src/music/music.ts";

describe("music helpers", () => {
  test("adds ytsearch1 prefix only for non-URL queries", () => {
    expect(musicSearchTarget("lofi hip hop")).toBe("ytsearch1:lofi hip hop");
    expect(musicSearchTarget("https://www.youtube.com/watch?v=abc")).toBe("https://www.youtube.com/watch?v=abc");
  });

  test("parses title and downloaded file path from yt-dlp output", () => {
    const output = "Judul Lagu\n/tmp/cache/dl-abc.webm\n";
    expect(parseYtDlpDownloadOutput(output)).toEqual({
      title: "Judul Lagu",
      filePath: "/tmp/cache/dl-abc.webm",
    });
  });

  test("builds yt-dlp download args with IPv4 force and optional fallback client", () => {
    const args = buildYtDlpDownloadArgs("ytsearch1:lofi hip hop", "/cache/out.%(ext)s");
    expect(args[0]).toBe("-4");
    expect(args).toContain("--no-playlist");
    expect(args).toContain("--no-progress");
    expect(args).toContain("bestaudio/best");
    expect(args).toContain("before_dl:%(title)s");
    expect(args).toContain("after_move:%(filepath)s");
    expect(args[args.length - 1]).toBe("ytsearch1:lofi hip hop");
    const fallback = buildYtDlpDownloadArgs("ytsearch1:lofi hip hop", "/cache/out.%(ext)s", true);
    expect(fallback).toContain("--extractor-args");
    expect(fallback).toContain("youtube:player_client=web_safari");
  });

  test("builds local ffmpeg args with optional seek offset", () => {
    const base = buildMusicFfmpegArgs("/cache/song.webm", 0);
    expect(base).not.toContain("-reconnect");
    expect(base).not.toContain("-reconnect_streamed");
    expect(base).not.toContain("-ss");
    expect(base).toContain("/cache/song.webm");
    expect(base.slice(-7)).toEqual(["-f", "s16le", "-ar", "48000", "-ac", "2", "pipe:1"]);
    const seek = buildMusicFfmpegArgs("/cache/song.webm", 12500);
    expect(seek).toContain("-ss");
    expect(seek[seek.indexOf("-ss") + 1]).toBe("12.500");
  });

  test("uses env cache directory with tilde expansion fallback", () => {
    expect(defaultMusicCacheDir({ KIARA_MUSIC_CACHE_DIR: "/tmp/kiara-musik" })).toBe("/tmp/kiara-musik");
    const homeBased = defaultMusicCacheDir({});
    expect(homeBased).toContain("kiara-agent");
  });

  test("downloads once, caches aliases, and reuses file across instances", async () => {
    const dir = await mkdtemp(path.join(tmpdir(), "kiara-music-test-"));
    try {
      let downloads = 0;
      const download = async (query: string, outputTemplate: string) => {
        downloads += 1;
        const filePath = path.join(path.dirname(outputTemplate), `download-${downloads}.webm`);
        await writeFile(filePath, Buffer.alloc(2048, 1));
        return { title: "sombr - undressed (official lyric video)", filePath };
      };
      const cache = new MusicCache({ directory: dir, download });
      const first = await cache.resolve("  Andres by Sober ");
      expect(downloads).toBe(1);
      expect(first.title).toBe("sombr - undressed (official lyric video)");
      expect(first.filePath.startsWith(dir)).toBe(true);

      const byTitle = await cache.resolve("SOMBR - Undressed");
      expect(downloads).toBe(1);
      expect(byTitle.filePath).toBe(first.filePath);

      const reloaded = new MusicCache({
        directory: dir,
        download: async () => {
          throw new Error("tidak boleh download ulang");
        },
      });
      const cachedAgain = await reloaded.resolve("sombr - undressed");
      expect(cachedAgain.filePath).toBe(first.filePath);
      const indexRaw = await readFile(path.join(dir, "index.json"), "utf8");
      expect(indexRaw).toContain("sombr - undressed (official lyric video)");
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("redownloads when cached file disappears and evicts old entries", async () => {
    const dir = await mkdtemp(path.join(tmpdir(), "kiara-music-test-"));
    try {
      let downloads = 0;
      const cache = new MusicCache({
        directory: dir,
        maxTracks: 1,
        download: async (query: string, outputTemplate: string) => {
          downloads += 1;
          const filePath = path.join(path.dirname(outputTemplate), `download-${downloads}.webm`);
          await writeFile(filePath, Buffer.alloc(2048, downloads));
          return { title: query, filePath };
        },
      });
      const first = await cache.resolve("lagu satu");
      await rm(first.filePath);
      const again = await cache.resolve("lagu satu");
      expect(downloads).toBe(2);
      expect(again.filePath).toBe(first.filePath);
      await expect(stat(again.filePath)).resolves.toBeTruthy();

      await new Promise<void>((resolve) => setTimeout(resolve, 5));
      const second = await cache.resolve("lagu dua");
      expect(downloads).toBe(3);
      await expect(stat(again.filePath)).rejects.toThrow();
      await expect(stat(second.filePath)).resolves.toBeTruthy();
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("rejects a download path outside the cache directory", async () => {
    const dir = await mkdtemp(path.join(tmpdir(), "kiara-music-test-"));
    const outsideDir = await mkdtemp(path.join(tmpdir(), "kiara-music-outside-"));
    try {
      const outsideFile = path.join(outsideDir, "evil.webm");
      await writeFile(outsideFile, Buffer.alloc(2048, 1));
      const cache = createMusicCache({
        directory: dir,
        maxTracks: 2,
        maxBytes: 1024 * 1024,
        downloadTimeoutMs: 1000,
      });
      expect(cache).toBeInstanceOf(MusicCache);
      const bad = new MusicCache({
        directory: dir,
        download: async () => ({ title: "evil", filePath: outsideFile }),
      });
      await expect(bad.resolve("evil")).rejects.toThrow("di luar cache musik");
    } finally {
      await rm(dir, { recursive: true, force: true });
      await rm(outsideDir, { recursive: true, force: true });
    }
  });
});
