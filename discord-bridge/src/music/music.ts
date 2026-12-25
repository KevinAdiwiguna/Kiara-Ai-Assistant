import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdir, readFile, rename, readdir, stat, unlink, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import path from "node:path";

export const ytDlpPath = "/usr/bin/yt-dlp";
export const ffmpegPath = "/usr/bin/ffmpeg";

const cacheIndexFileName = "index.json";
const cacheVersion = 1;
const defaultCacheMaxTracks = 100;
const defaultCacheMaxBytes = 512 * 1024 * 1024;
const defaultDownloadTimeoutMs = 120_000;
const maxYtDlpBufferBytes = 4 * 1024 * 1024;

export type MusicAction = "play" | "pause" | "resume" | "skip" | "stop" | "queue" | "volume";

export interface MusicTrack {
  title: string;
  filePath: string;
}

export interface MusicControlResult {
  ok: boolean;
  message: string;
  playing?: string;
  paused?: boolean;
  volume?: number;
  queue?: string[];
}

export interface MusicControlOptions {
  guildId: string;
  query?: string;
  level?: number;
}

export interface MusicCacheLogger {
  info(message: string): void;
  warn(message: string): void;
}

export interface MusicCacheOptions {
  directory?: string;
  maxTracks?: number;
  maxBytes?: number;
  downloadTimeoutMs?: number;
  logger?: MusicCacheLogger;
}

export interface DownloadedMusic {
  title: string;
  filePath: string;
}

export type MusicDownloadFunc = (
  query: string,
  outputTemplate: string,
  timeoutMs: number,
) => Promise<DownloadedMusic>;

interface CachedMusicEntry {
  key: string;
  title: string;
  filePath: string;
  aliases: string[];
  sizeBytes: number;
  createdAt: number;
  lastUsedAt: number;
}

export function isMusicAction(value: string): value is MusicAction {
  return (
    value === "play" ||
    value === "pause" ||
    value === "resume" ||
    value === "skip" ||
    value === "stop" ||
    value === "queue" ||
    value === "volume"
  );
}

export function musicSearchTarget(query: string): string {
  const trimmed = query.trim();
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed;
  }
  return `ytsearch1:${trimmed}`;
}

export function buildYtDlpDownloadArgs(
  target: string,
  outputTemplate: string,
  fallbackClient = false,
): string[] {
  const args = [
    "-4",
    "--no-playlist",
    "--no-progress",
    "-f",
    "bestaudio/best",
    "-o",
    outputTemplate,
    "--print",
    "before_dl:%(title)s",
    "--print",
    "after_move:%(filepath)s",
  ];
  if (fallbackClient) {
    args.push("--extractor-args", "youtube:player_client=web_safari");
  }
  args.push(target);
  return args;
}

// Pemutaran sekarang memakai berkas lokal hasil unduhan yt-dlp, jadi ffmpeg tidak
// perlu opsi reconnect jaringan dan seek offset bekerja akurat.
export function buildMusicFfmpegArgs(filePath: string, offsetMs: number): string[] {
  const args = ["-hide_banner", "-loglevel", "error", "-nostdin"];
  if (offsetMs >= 1000) {
    args.push("-ss", (offsetMs / 1000).toFixed(3));
  }
  args.push("-i", filePath, "-vn", "-f", "s16le", "-ar", "48000", "-ac", "2", "pipe:1");
  return args;
}

export function parseYtDlpDownloadOutput(stdout: string): DownloadedMusic {
  const lines = stdout
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== "");
  let pathIndex = -1;
  for (let index = lines.length - 1; index >= 0; index -= 1) {
    const line = lines[index] ?? "";
    if (path.isAbsolute(line)) {
      pathIndex = index;
      break;
    }
  }
  if (pathIndex < 0) {
    throw new Error("yt-dlp tidak mengembalikan path berkas audio");
  }
  const filePath = lines[pathIndex] ?? "";
  const title = lines.slice(0, pathIndex).join(" ").trim() || "YouTube audio";
  return { title, filePath };
}

export function normalizeMusicAlias(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[‘’`]/g, "'")
    .replace(/[“”]/g, "\"")
    .replace(/\s+/g, " ");
}

function titleAliases(title: string): string[] {
  const primary = normalizeMusicAlias(title);
  if (primary === "") {
    return [];
  }
  const aliases = [primary];
  const stripped = primary
    .replace(/\([^)]*\)|\[[^\]]*\]/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (stripped !== "" && stripped !== primary) {
    aliases.push(stripped);
  }
  return aliases;
}

export function defaultMusicCacheDir(env: NodeJS.ProcessEnv = process.env): string {
  const raw = (env.KIARA_MUSIC_CACHE_DIR ?? "").trim();
  if (raw !== "") {
    return raw.startsWith("~/") ? path.join(homedir(), raw.slice(2)) : path.resolve(raw);
  }
  return path.join(homedir(), ".cache", "kiara-agent", "music");
}

function envPositiveInt(name: string, fallback: number, env: NodeJS.ProcessEnv = process.env): number {
  const raw = (env[name] ?? "").trim();
  if (raw === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readString(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? value : "";
}

function readNumber(record: Record<string, unknown>, key: string): number {
  const value = record[key];
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function readStringArray(record: Record<string, unknown>, key: string): string[] {
  const value = record[key];
  if (!Array.isArray(value)) {
    return [];
  }
  return value.filter((item): item is string => typeof item === "string" && item.trim() !== "");
}

function parseCachedEntries(raw: unknown): CachedMusicEntry[] {
  if (!isRecord(raw) || raw.version !== cacheVersion || !Array.isArray(raw.entries)) {
    return [];
  }
  const entries: CachedMusicEntry[] = [];
  for (const item of raw.entries) {
    if (!isRecord(item)) {
      continue;
    }
    const key = readString(item, "key");
    const title = readString(item, "title");
    const filePath = readString(item, "filePath");
    const aliases = readStringArray(item, "aliases");
    if (key === "" || title === "" || filePath === "" || aliases.length === 0) {
      continue;
    }
    entries.push({
      key,
      title,
      filePath,
      aliases,
      sizeBytes: readNumber(item, "sizeBytes"),
      createdAt: readNumber(item, "createdAt"),
      lastUsedAt: readNumber(item, "lastUsedAt"),
    });
  }
  return entries;
}

function execYtDlpDownload(args: string[], timeoutMs: number): Promise<DownloadedMusic> {
  return new Promise<DownloadedMusic>((resolve, reject) => {
    execFile(
      ytDlpPath,
      args,
      { timeout: timeoutMs, maxBuffer: maxYtDlpBufferBytes },
      (error, stdout, stderr) => {
        if (error !== null) {
          const detail = stderr.trim().split(/\r?\n/).slice(-1)[0] ?? error.message;
          reject(new Error(`yt-dlp gagal: ${detail}`));
          return;
        }
        try {
          resolve(parseYtDlpDownloadOutput(stdout));
        } catch (parseError) {
          reject(parseError instanceof Error ? parseError : new Error(String(parseError)));
        }
      },
    );
  });
}

async function runYtDlpDownload(
  query: string,
  outputTemplate: string,
  timeoutMs: number,
): Promise<DownloadedMusic> {
  const target = musicSearchTarget(query);
  try {
    return await execYtDlpDownload(buildYtDlpDownloadArgs(target, outputTemplate, false), timeoutMs);
  } catch (firstError) {
    // Coba sekali lagi dengan player client alternatif untuk 403/format YouTube yang flaky.
    try {
      return await execYtDlpDownload(buildYtDlpDownloadArgs(target, outputTemplate, true), timeoutMs);
    } catch {
      throw firstError;
    }
  }
}

export class MusicCache {
  private readonly directory: string;
  private readonly maxTracks: number;
  private readonly maxBytes: number;
  private readonly downloadTimeoutMs: number;
  private readonly logger: MusicCacheLogger | undefined;
  private readonly downloadImpl: MusicDownloadFunc;
  private entries: CachedMusicEntry[] | null = null;
  private loading: Promise<CachedMusicEntry[]> | null = null;

  constructor(options: MusicCacheOptions & { download?: MusicDownloadFunc } = {}) {
    this.directory = path.resolve(options.directory ?? defaultMusicCacheDir());
    this.maxTracks = options.maxTracks ?? defaultCacheMaxTracks;
    this.maxBytes = options.maxBytes ?? defaultCacheMaxBytes;
    this.downloadTimeoutMs = options.downloadTimeoutMs ?? defaultDownloadTimeoutMs;
    this.logger = options.logger;
    this.downloadImpl = options.download ?? runYtDlpDownload;
  }

  async resolve(query: string): Promise<MusicTrack> {
    const trimmed = query.trim();
    if (trimmed === "") {
      throw new Error("query lagu wajib diisi");
    }
    const cached = await this.lookup(trimmed);
    if (cached !== null) {
      return cached;
    }
    return await this.downloadAndStore(trimmed);
  }

  private async lookup(query: string): Promise<MusicTrack | null> {
    const entries = await this.load();
    const alias = normalizeMusicAlias(query);
    const entry = entries.find((item) => item.aliases.includes(alias));
    if (entry === undefined) {
      return null;
    }
    try {
      const info = await stat(entry.filePath);
      if (!info.isFile() || info.size <= 0) {
        throw new Error("empty");
      }
    } catch {
      this.removeNames(entries, entry.key);
      await this.save().catch(() => undefined);
      return null;
    }
    entry.lastUsedAt = Date.now();
    await this.save().catch(() => undefined);
    this.logger?.info(`musik dari cache: ${entry.title}`);
    return { title: entry.title, filePath: entry.filePath };
  }

  private async load(): Promise<CachedMusicEntry[]> {
    if (this.entries !== null) {
      return this.entries;
    }
    if (this.loading !== null) {
      return await this.loading;
    }
    this.loading = (async () => {
      try {
        const raw = await readFile(path.join(this.directory, cacheIndexFileName), "utf8");
        this.entries = parseCachedEntries(JSON.parse(raw) as unknown);
      } catch {
        this.entries = [];
      } finally {
        this.loading = null;
      }
      return this.entries;
    })();
    return await this.loading;
  }

  private async save(): Promise<void> {
    if (this.entries === null) {
      return;
    }
    await mkdir(this.directory, { recursive: true, mode: 0o700 });
    const payload = JSON.stringify({ version: cacheVersion, entries: this.entries }, null, 2);
    const tempPath = path.join(this.directory, `.index-${Date.now()}-${Math.random().toString(36).slice(2)}.tmp`);
    await writeFile(tempPath, payload, { encoding: "utf8", mode: 0o600 });
    await rename(tempPath, path.join(this.directory, cacheIndexFileName));
  }

  private removeNames(entries: CachedMusicEntry[], key: string): void {
    const index = entries.findIndex((item) => item.key === key);
    if (index >= 0) {
      entries.splice(index, 1);
    }
  }

  private async cleanupPrefix(prefix: string): Promise<void> {
    try {
      const names = await readdir(this.directory);
      await Promise.all(names
        .filter((name) => name.startsWith(prefix))
        .map((name) => unlink(path.join(this.directory, name)).catch(() => undefined)));
    } catch {
      // abaikan pembersihan berkas sementara
    }
  }

  private async downloadAndStore(query: string): Promise<MusicTrack> {
    const entries = await this.load();
    await mkdir(this.directory, { recursive: true, mode: 0o700 });
    const hash = createHash("sha256").update(normalizeMusicAlias(query)).digest("hex").slice(0, 20);
    const tempKey = `${hash}-${Date.now().toString(36)}`;
    const outputTemplate = path.join(this.directory, `dl-${tempKey}-%(id)s.%(ext)s`);
    let downloaded: DownloadedMusic;
    try {
      downloaded = await this.downloadImpl(query, outputTemplate, this.downloadTimeoutMs);
    } catch (error) {
      await this.cleanupPrefix(`dl-${tempKey}-`);
      throw error;
    }
    const resolvedPath = path.resolve(downloaded.filePath);
    const cacheRoot = `${path.resolve(this.directory)}${path.sep}`;
    if (!resolvedPath.startsWith(cacheRoot)) {
      await unlink(resolvedPath).catch(() => undefined);
      throw new Error("path hasil unduhan berada di luar cache musik");
    }
    try {
      const info = await stat(resolvedPath);
      if (!info.isFile() || info.size <= 251) {
        throw new Error("berkas audio hasil unduhan kosong");
      }
      const finalPath = path.join(this.directory, `${hash}${path.extname(resolvedPath) || ".audio"}`);
      if (finalPath !== resolvedPath) {
        await rename(resolvedPath, finalPath);
      }
      const finalInfo = await stat(finalPath);
      const now = Date.now();
      const aliases = Array.from(new Set([
        normalizeMusicAlias(query),
        ...titleAliases(downloaded.title),
      ]));
      const entry: CachedMusicEntry = {
        key: hash,
        title: downloaded.title,
        filePath: finalPath,
        aliases,
        sizeBytes: finalInfo.size,
        createdAt: now,
        lastUsedAt: now,
      };
      const nextEntries = entries.filter((item) => item.key !== hash && item.filePath !== finalPath);
      nextEntries.push(entry);
      this.entries = await this.prune(nextEntries);
      await this.save();
      this.logger?.info(`musik diunduh ke cache: ${downloaded.title}`);
      return { title: downloaded.title, filePath: finalPath };
    } catch (error) {
      await unlink(resolvedPath).catch(() => undefined);
      await this.cleanupPrefix(`dl-${tempKey}-`);
      throw error;
    }
  }

  private async prune(entries: CachedMusicEntry[]): Promise<CachedMusicEntry[]> {
    const sorted = [...entries].sort((left, right) => right.lastUsedAt - left.lastUsedAt);
    const kept: CachedMusicEntry[] = [];
    let totalBytes = 0;
    for (const entry of sorted) {
      if (kept.length >= this.maxTracks) {
        await unlink(entry.filePath).catch(() => undefined);
        continue;
      }
      totalBytes += entry.sizeBytes;
      if (totalBytes > this.maxBytes && kept.length > 0) {
        await unlink(entry.filePath).catch(() => undefined);
        continue;
      }
      kept.push(entry);
    }
    return kept;
  }
}

export function createMusicCache(options: MusicCacheOptions = {}): MusicCache {
  return new MusicCache({
    directory: options.directory ?? defaultMusicCacheDir(),
    maxTracks: options.maxTracks ?? envPositiveInt("KIARA_MUSIC_CACHE_MAX_TRACKS", defaultCacheMaxTracks),
    maxBytes: options.maxBytes ?? Math.round(
      envPositiveInt("KIARA_MUSIC_CACHE_MAX_MB", Math.round(defaultCacheMaxBytes / (1024 * 1024))) * 1024 * 1024,
    ),
    downloadTimeoutMs: options.downloadTimeoutMs
      ?? envPositiveInt("KIARA_MUSIC_DOWNLOAD_TIMEOUT_MS", defaultDownloadTimeoutMs),
    logger: options.logger,
  });
}
