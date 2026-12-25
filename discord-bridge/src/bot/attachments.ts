import { mkdir, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { randomUUID } from "node:crypto";
import type { Attachment } from "discord.js";

import { describeError, type Logger } from "../shared/logger.ts";

const maxAttachmentBytes = 50 * 1024 * 1024;

export interface SavedAttachment {
  name: string;
  path: string;
  contentType: string;
  size: number;
}

export interface AttachmentDownloadResult {
  saved: SavedAttachment[];
  failed: string[];
}

function attachmentRoot(): string {
  return process.env.KIARA_ATTACHMENTS_DIR ?? join(homedir(), ".local", "share", "kiara-agent", "attachments");
}

function safeSegment(value: string, fallback: string): string {
  const cleaned = value.replace(/[^a-zA-Z0-9._-]+/g, "_").replace(/^_+|_+$/g, "");
  return cleaned === "" ? fallback : cleaned.slice(0, 80);
}

function safeFilename(name: string): string {
  const base = name.replace(/[\\/]/g, "_").replace(/[\u0000-\u001f\u007f]+/g, "_").trim();
  const fallback = base === "" || base === "." || base === ".." ? "lampiran" : base;
  return fallback.slice(0, 160);
}

export async function downloadDiscordAttachments(
  attachments: Iterable<Attachment>,
  sessionId: string,
  logger: Logger,
): Promise<AttachmentDownloadResult> {
  const result: AttachmentDownloadResult = { saved: [], failed: [] };
  const items = [...attachments];
  if (items.length === 0) {
    return result;
  }

  const directory = join(attachmentRoot(), safeSegment(sessionId, "discord"));
  await mkdir(directory, { recursive: true, mode: 0o700 });

  for (const item of items) {
    const originalName = safeFilename(item.name ?? "lampiran");
    if (item.size > maxAttachmentBytes) {
      result.failed.push(originalName);
      logger.warn(`lampiran ${originalName} terlalu besar (${item.size} bytes)`);
      continue;
    }
    try {
      const response = await fetch(item.url);
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const buffer = Buffer.from(await response.arrayBuffer());
      if (buffer.length > maxAttachmentBytes) {
        throw new Error("ukuran lampiran melebihi batas");
      }
      const prefix = `${Date.now()}-${randomUUID().slice(0, 8)}-`;
      const path = join(directory, prefix + originalName);
      await writeFile(path, buffer, { mode: 0o600 });
      result.saved.push({
        name: originalName,
        path,
        contentType: item.contentType ?? "",
        size: buffer.length,
      });
    } catch (error) {
      result.failed.push(originalName);
      logger.warn(`gagal mengunduh lampiran ${originalName}: ${describeError(error)}`);
    }
  }
  return result;
}

export function formatAttachmentMessage(text: string, downloads: AttachmentDownloadResult): string {
  const lines: string[] = [];
  const trimmed = text.trim();
  if (trimmed !== "") {
    lines.push(trimmed);
  }
  if (downloads.saved.length > 0) {
    if (lines.length > 0) {
      lines.push("");
    }
    lines.push("[Lampiran Discord - baca isinya dengan tool fs_manage action read pada path berikut]");
    for (const attachment of downloads.saved) {
      const type = attachment.contentType === "" ? "unknown" : attachment.contentType;
      lines.push(`- ${attachment.name} (${type}, ${attachment.size} bytes): ${attachment.path}`);
    }
  }
  for (const name of downloads.failed) {
    lines.push(`[Lampiran gagal diunduh: ${name}]`);
  }
  return lines.join("\n");
}
