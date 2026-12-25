import { spawn } from "node:child_process";
import type { ChildProcess } from "node:child_process";
import { randomUUID } from "node:crypto";
import { closeSync, openSync } from "node:fs";
import { mkdir, readFile, readdir, rm, stat, unlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

const receiveRate = 48_000;
const receiveChannels = 2;
const receiveBytesPerSample = 2;
const receiveBytesPerSecond = receiveRate * receiveChannels * receiveBytesPerSample;

export interface PcmStats {
  durationMs: number;
  peak: number;
  rms: number;
}

export function analyzePcm(pcm: Buffer): PcmStats {
  const durationMs = Math.round((pcm.length / receiveBytesPerSecond) * 1000);
  let peak = 0;
  let sumSquares = 0;
  let samples = 0;
  for (let offset = 0; offset + 1 < pcm.length; offset += 2) {
    const value = pcm.readInt16LE(offset);
    const magnitude = Math.abs(value);
    if (magnitude > peak) {
      peak = magnitude;
    }
    sumSquares += value * value;
    samples += 1;
  }
  const rms = samples === 0 ? 0 : Math.sqrt(sumSquares / samples);
  return { durationMs, peak, rms };
}

export function createTempWav(prefix: string): string {
  const path = join(tmpdir(), `kiara-discord-${prefix}-${randomUUID()}.wav`);
  const handle = openSync(path, "w", 0o600);
  closeSync(handle);
  return path;
}

function waitForProcess(child: ChildProcess, label: string): Promise<void> {
  return new Promise((resolve, reject) => {
    let stderr = "";
    child.stderr?.setEncoding("utf8");
    child.stderr?.on("data", (chunk: Buffer | string) => {
      if (stderr.length >= 2000) {
        return;
      }
      stderr += typeof chunk === "string" ? chunk : chunk.toString("utf8");
    });
    child.once("error", (error: Error) => {
      reject(new Error(`${label}: ${error.message}`));
    });
    child.once("close", (code) => {
      if (code === 0) {
        resolve();
        return;
      }
      const detail = stderr.trim() === "" ? `exit ${code ?? "?"}` : stderr.trim();
      reject(new Error(`${label} gagal: ${detail}`));
    });
  });
}

export async function convertPcmToWav(pcm: Buffer, outputPath: string): Promise<void> {
  const args = [
    "-hide_banner",
    "-loglevel",
    "error",
    "-f",
    "s16le",
    "-ar",
    String(receiveRate),
    "-ac",
    String(receiveChannels),
    "-i",
    "pipe:0",
    "-af",
    "highpass=f=80,lowpass=f=7800",
    "-ac",
    "1",
    "-ar",
    "16000",
    "-c:a",
    "pcm_s16le",
    "-y",
    outputPath,
  ];
  const child = spawn("ffmpeg", args, { stdio: ["pipe", "ignore", "pipe"] });
  const finished = waitForProcess(child, "ffmpeg");
  child.stdin?.on("error", () => undefined);
  child.stdin?.end(pcm);
  await finished;
}

export async function removeFile(path: string): Promise<void> {
  try {
    await rm(path, { force: true });
  } catch {
    return;
  }
}
export function resolveSttDebugDir(env: NodeJS.ProcessEnv = process.env): string {
  return (env.KIARA_STT_DEBUG_DIR ?? "").trim();
}

function debugEnvPositiveInt(env: NodeJS.ProcessEnv, name: string, fallback: number): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export interface SttDebugRetentionOptions {
  maxAgeDays: number;
  maxBytes: number;
}

export interface SttDebugCleanupResult {
  removedFiles: number;
  removedGroups: number;
  remainingBytes: number;
}

export function resolveSttDebugRetention(env: NodeJS.ProcessEnv = process.env): SttDebugRetentionOptions {
  const maxAgeDays = debugEnvPositiveInt(env, "KIARA_STT_DEBUG_MAX_AGE_DAYS", 7);
  const maxMb = debugEnvPositiveInt(env, "KIARA_STT_DEBUG_MAX_MB", 250);
  return { maxAgeDays, maxBytes: maxMb * 1024 * 1024 };
}

function sttDebugGroupPrefix(name: string): string | null {
  if (!name.startsWith("stt-")) {
    return null;
  }
  for (const suffix of ["-raw48k.wav", "-filtered16k.wav", ".txt"]) {
    if (name.endsWith(suffix)) {
      return name.slice(0, -suffix.length);
    }
  }
  return null;
}

export async function cleanupSttDebugDir(
  rootDir: string,
  options: SttDebugRetentionOptions = resolveSttDebugRetention(),
  nowMs = Date.now(),
): Promise<SttDebugCleanupResult> {
  const directory = rootDir.trim();
  const empty = { removedFiles: 0, removedGroups: 0, remainingBytes: 0 };
  if (directory === "") {
    return empty;
  }
  let entries;
  try {
    entries = await readdir(directory, { withFileTypes: true });
  } catch {
    return empty;
  }
  const groups = new Map<string, { files: string[]; bytes: number; newestMs: number }>();
  for (const entry of entries) {
    if (!entry.isFile()) {
      continue;
    }
    const prefix = sttDebugGroupPrefix(entry.name);
    if (prefix === null) {
      continue;
    }
    const fullPath = join(directory, entry.name);
    let info;
    try {
      info = await stat(fullPath);
      if (!info.isFile()) {
        continue;
      }
    } catch {
      continue;
    }
    const group = groups.get(prefix) ?? { files: [], bytes: 0, newestMs: 0 };
    group.files.push(fullPath);
    group.bytes += info.size;
    group.newestMs = Math.max(group.newestMs, info.mtimeMs);
    groups.set(prefix, group);
  }
  let remainingBytes = 0;
  for (const group of groups.values()) {
    remainingBytes += group.bytes;
  }
  let removedFiles = 0;
  let removedGroups = 0;
  const removeGroup = async (group: { files: string[]; bytes: number }): Promise<void> => {
    for (const file of group.files) {
      try {
        await unlink(file);
        removedFiles += 1;
      } catch {
        // Abaikan file yang sudah hilang/berubah.
      }
    }
    remainingBytes = Math.max(0, remainingBytes - group.bytes);
    removedGroups += 1;
  };
  const cutoffMs = nowMs - Math.max(1, options.maxAgeDays) * 24 * 60 * 60 * 1000;
  for (const [prefix, group] of [...groups.entries()]) {
    if (group.newestMs < cutoffMs) {
      await removeGroup(group);
      groups.delete(prefix);
    }
  }
  if (options.maxBytes > 0 && remainingBytes > options.maxBytes) {
    const oldestFirst = [...groups.entries()].sort((left, right) => left[1].newestMs - right[1].newestMs);
    for (const [prefix, group] of oldestFirst) {
      if (remainingBytes <= options.maxBytes) {
        break;
      }
      await removeGroup(group);
      groups.delete(prefix);
    }
  }
  return { removedFiles, removedGroups, remainingBytes };
}

export function encodePcm48kStereoWav(pcm: Buffer): Buffer {
  const header = Buffer.alloc(44);
  header.write("RIFF", 0, 4);
  header.writeUInt32LE(36 + pcm.length, 4);
  header.write("WAVE", 8, 4);
  header.write("fmt ", 12, 4);
  header.writeUInt32LE(16, 16);
  header.writeUInt16LE(1, 20);
  header.writeUInt16LE(2, 22);
  header.writeUInt32LE(receiveRate, 24);
  header.writeUInt32LE(receiveRate * 2 * 2, 28);
  header.writeUInt16LE(4, 32);
  header.writeUInt16LE(16, 34);
  header.write("data", 36, 4);
  header.writeUInt32LE(pcm.length, 40);
  return Buffer.concat([header, pcm]);
}

export async function saveSttDebugCapture(
  pcm: Buffer,
  filteredWavPath: string,
  rootDir = resolveSttDebugDir(),
): Promise<string | null> {
  const directory = rootDir.trim();
  if (directory === "") {
    return null;
  }
  try {
    await mkdir(directory, { recursive: true, mode: 0o700 });
    const stamp = new Date().toISOString().replace(/[-:.TZ]/g, "").slice(0, 17);
    const prefix = join(directory, `stt-${stamp}-${randomUUID().slice(0, 8)}`);
    const filtered = await readFile(filteredWavPath);
    await Promise.all([
      writeFile(`${prefix}-raw48k.wav`, encodePcm48kStereoWav(pcm), { mode: 0o600 }),
      writeFile(`${prefix}-filtered16k.wav`, filtered, { mode: 0o600 }),
    ]);
    await cleanupSttDebugDir(directory).catch(() => undefined);
    return prefix;
  } catch {
    return null;
  }
}

export async function writeSttDebugResult(prefix: string, transcript: string, error: string): Promise<void> {
  try {
    await writeFile(
      `${prefix}.txt`,
      `transcript: ${transcript}\nerror: ${error}\n`,
      { mode: 0o600 },
    );
  } catch {
    return;
  }
}
