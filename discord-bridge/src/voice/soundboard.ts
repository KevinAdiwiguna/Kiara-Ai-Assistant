import { existsSync, readdirSync, statSync } from "node:fs";
import { basename, extname, resolve } from "node:path";

import type { Logger } from "../shared/logger.ts";

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export const soundboardCooldownMs = envInt("SOUNDBOARD_COOLDOWN_MS", 45_000);
const supportedExtensions = [".mp3", ".wav", ".ogg"];

export interface FillerClip {
  name: string;
  path: string;
}

export function isFillerCooldownActive(lastPlayedAt: number, now: number, cooldownMs: number): boolean {
  return lastPlayedAt > 0 && cooldownMs > 0 && now - lastPlayedAt < cooldownMs;
}

export interface FillerSchedulerOptions {
  enabled: boolean;
  delayMs: number;
  pickClip: () => FillerClip | null;
  onPlay: (clip: FillerClip, waitedMs: number) => void | Promise<void>;
  now?: () => number;
  /** Maksimum klip per giliran; default 1 (tanpa chaining). */
  maxPlays?: number;
  /** Jeda antar klip saat chaining; default 350 ms. */
  gapMs?: number;
}

export class FillerScheduler {
  private timer: ReturnType<typeof setTimeout> | null = null;
  private cancelled = false;
  private firedFlag = false;
  private playedCount = 0;
  private startedAt = 0;

  constructor(private readonly options: FillerSchedulerOptions) {}

  get fired(): boolean {
    return this.firedFlag;
  }

  get plays(): number {
    return this.playedCount;
  }

  get pending(): boolean {
    return this.timer !== null;
  }

  schedule(): void {
    if (
      !this.options.enabled
      || this.options.delayMs <= 0
      || this.timer !== null
      || this.cancelled
      || this.firedFlag
    ) {
      return;
    }
    const now = this.options.now ?? Date.now;
    this.startedAt = now();
    this.scheduleAfter(this.options.delayMs);
  }

  private scheduleAfter(delayMs: number): void {
    if (this.cancelled || this.timer !== null) {
      return;
    }
    const now = this.options.now ?? Date.now;
    this.timer = setTimeout(() => {
      this.timer = null;
      if (this.cancelled) {
        return;
      }
      const clip = this.options.pickClip();
      if (clip === null) {
        return;
      }
      this.firedFlag = true;
      this.playedCount += 1;
      const waited = Math.max(0, Math.round(now() - this.startedAt));
      let result: void | Promise<void>;
      try {
        result = this.options.onPlay(clip, waited);
      } catch {
        result = undefined;
      }
      const scheduleNext = (): void => {
        if (this.cancelled) {
          return;
        }
        const maxPlays = Math.max(1, this.options.maxPlays ?? 1);
        if (this.playedCount < maxPlays) {
          this.scheduleAfter(Math.max(0, this.options.gapMs ?? 350));
        }
      };
      if (result !== undefined && typeof result.then === "function") {
        void result.catch(() => undefined).then(scheduleNext);
      } else {
        scheduleNext();
      }
    }, Math.max(0, delayMs));
  }

  cancel(): void {
    this.cancelled = true;
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }
}

const triggerRules: Array<{ clip: string; matches: (text: string) => boolean }> = [
  { clip: "bruh", matches: (text) => /\bbruh\b/i.test(text) },
  { clip: "bonk", matches: (text) => /\bbonk\b/i.test(text) },
  {
    clip: "among-us",
    matches: (text) => /\bsus\b/i.test(text) || /\bimpostor\b/i.test(text) || /\bmencurigakan\b/i.test(text),
  },
  { clip: "rizz", matches: (text) => /\brizz\b/i.test(text) || /\bgombal\b/i.test(text) },
  { clip: "vine-boom", matches: (text) => /\bboom\b/i.test(text) || /\bplot\s+twist\b/i.test(text) },
  { clip: "hidup-jokowi", matches: (text) => /\bhidup\s+jokowi\b/i.test(text) },
];

export function resolveSoundboardDir(): string {
  const configured = (process.env.SOUNDBOARD_DIR ?? "").trim() || "./soundboard";
  if (configured.startsWith("~/")) {
    const home = process.env.HOME ?? "";
    return resolve(home, configured.slice(2));
  }
  return resolve(configured);
}

export function detectSoundboardTrigger(transcript: string): string | null {
  const normalized = transcript.trim().toLowerCase();
  if (normalized === "") {
    return null;
  }
  const words = normalized.split(/\s+/).filter((word) => word !== "");
  if (words.length > 4) {
    return null;
  }
  for (const rule of triggerRules) {
    if (rule.matches(normalized)) {
      return rule.clip;
    }
  }
  return null;
}

const sfxTagPattern = /\[SFX:\s*([a-zA-Z0-9_-]+)\s*\]/gi;

export function extractSfxTags(text: string): { text: string; names: string[] } {
  const names: string[] = [];
  const cleaned = text.replace(sfxTagPattern, (_full, name: string) => {
    const normalized = name.trim().toLowerCase();
    if (normalized !== "") {
      names.push(normalized);
    }
    return " ";
  });
  return {
    text: cleaned
      .replace(/[ \t]{2,}/g, " ")
      .replace(/ +([.,!?;:])/g, "$1")
      .replace(/\n{3,}/g, "\n\n")
      .trim(),
    names,
  };
}

export class SoundboardLoader {
  private clips = new Map<string, string>();
  private fillers: FillerClip[] = [];

  constructor(
    readonly directory: string,
    private readonly logger: Logger,
  ) {}

  private scan(): { clips: Map<string, string>; error: string } {
    const clips = new Map<string, string>();
    let entries: string[] = [];
    try {
      if (!existsSync(this.directory) || !statSync(this.directory).isDirectory()) {
        return { clips, error: `folder ${this.directory} tidak ditemukan` };
      }
      entries = readdirSync(this.directory).sort();
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      return { clips, error: `gagal membaca folder ${this.directory}: ${message}` };
    }
    for (const entry of entries) {
      const extension = extname(entry).toLowerCase();
      if (!supportedExtensions.includes(extension)) {
        continue;
      }
      const fullPath = resolve(this.directory, entry);
      try {
        if (!statSync(fullPath).isFile()) {
          continue;
        }
      } catch {
        continue;
      }
      const name = basename(entry, extname(entry)).toLowerCase();
      if (!clips.has(name)) {
        clips.set(name, fullPath);
      }
    }
    return { clips, error: "" };
  }

  private scanFillers(): FillerClip[] {
    const fillersDirectory = resolve(this.directory, "fillers");
    try {
      if (!existsSync(fillersDirectory) || !statSync(fillersDirectory).isDirectory()) {
        return [];
      }
      const entries = readdirSync(fillersDirectory).sort();
      const clips: FillerClip[] = [];
      const seen = new Set<string>();
      for (const entry of entries) {
        const extension = extname(entry).toLowerCase();
        if (!supportedExtensions.includes(extension)) {
          continue;
        }
        const fullPath = resolve(fillersDirectory, entry);
        try {
          if (!statSync(fullPath).isFile()) {
            continue;
          }
        } catch {
          continue;
        }
        const name = basename(entry).toLowerCase();
        if (seen.has(name)) {
          continue;
        }
        seen.add(name);
        clips.push({ name, path: fullPath });
      }
      return clips;
    } catch {
      return [];
    }
  }

  load(): void {
    const result = this.scan();
    this.clips = result.clips;
    this.fillers = this.scanFillers();
    if (this.fillers.length > 0) {
      this.logger.info(
        `soundboard: ${this.fillers.length} filler dimuat dari ${resolve(this.directory, "fillers")}: ${this.fillers.map((clip) => clip.name).join(", ")}`,
      );
    }
    if (result.error !== "") {
      this.logger.warn(`soundboard: ${result.error}; klip SFX belum tersedia`);
      return;
    }
    if (this.clips.size === 0) {
      this.logger.warn(`soundboard: folder ${this.directory} belum berisi klip .mp3/.wav/.ogg; SFX nonaktif sampai file ditambahkan`);
      return;
    }
    this.logger.info(`soundboard: ${this.clips.size} klip dimuat dari ${this.directory}: ${this.listNames().join(", ")}`);
  }

  refresh(): string[] {
    const previous = this.listNames().join(",");
    const result = this.scan();
    this.clips = result.clips;
    this.fillers = this.scanFillers();
    const next = this.listNames().join(",");
    if (result.error !== "") {
      if (previous !== "") {
        this.logger.warn(`soundboard: ${result.error}; daftar SFX dikosongkan`);
      }
      return this.listNames();
    }
    if (next !== previous) {
      if (this.clips.size === 0) {
        this.logger.warn(`soundboard: folder ${this.directory} tidak lagi berisi klip .mp3/.wav/.ogg`);
      } else {
        this.logger.info(`soundboard: katalog diperbarui (${this.clips.size} klip): ${this.listNames().join(", ")}`);
      }
    }
    return this.listNames();
  }

  listNames(): string[] {
    return [...this.clips.keys()];
  }

  listFillers(): FillerClip[] {
    return [...this.fillers];
  }

  pickFiller(avoidPath = "", random: () => number = Math.random): FillerClip | null {
    if (this.fillers.length === 0) {
      return null;
    }
    let candidates = avoidPath === "" ? this.fillers : this.fillers.filter((clip) => clip.path !== avoidPath);
    if (candidates.length === 0) {
      candidates = this.fillers;
    }
    const value = random();
    const normalized = Number.isFinite(value) ? Math.min(Math.max(value, 0), 0.999999) : 0;
    const index = Math.floor(normalized * candidates.length);
    return candidates[index] ?? null;
  }

  resolve(rawName: string): string | null {
    const name = rawName.trim().toLowerCase().replace(/^\[sfx:\s*/, "").replace(/\]$/, "").trim();
    if (name === "") {
      return null;
    }
    const path = this.clips.get(name);
    if (path === undefined) {
      this.logger.warn(`soundboard: klip "${name}" tidak ditemukan di ${this.directory}`);
      return null;
    }
    if (!existsSync(path)) {
      this.clips.delete(name);
      this.logger.warn(`soundboard: file klip "${name}" tidak lagi ada di ${this.directory}`);
      return null;
    }
    return path;
  }
}
