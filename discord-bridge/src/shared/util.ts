export function isSilentResponse(text: string): boolean {
  const cleaned = sanitizeDSML(text)
    .replace(/^[`"'*_~\s]+/, "")
    .replace(/[`"'*_~\s.!?]+$/, "");
  if (cleaned === "") {
    return false;
  }
  const upper = cleaned.toUpperCase();
  if (upper === "[SILENT]") {
    return true;
  }
  if (!upper.includes("[SILENT]")) {
    return false;
  }
  const remainder = upper.replaceAll("[SILENT]", "").replace(/[\s.,!?:;`"'*_~-]+/g, "");
  return remainder === "";
}

export function formatReplyReference(authorName: string, content: string): string {
  const name = authorName.trim() === "" ? "User" : authorName.trim();
  const normalized = content.trim().replace(/\s+/g, " ");
  const snippet = normalized === "" ? "[pesan tanpa teks]" : truncate(normalized, 300);
  return `[Membalas pesan dari ${name}: "${snippet}"]`;
}

export function splitMessage(text: string, limit: number): string[] {
  const chunks: string[] = [];
  let remaining = text.trim();
  if (remaining === "") {
    return chunks;
  }
  while (remaining.length > limit) {
    let cut = remaining.lastIndexOf("\n", limit);
    if (cut < Math.floor(limit * 0.6)) {
      cut = remaining.lastIndexOf(" ", limit);
    }
    if (cut < Math.floor(limit * 0.6)) {
      cut = limit;
    }
    const chunk = remaining.slice(0, cut).trimEnd();
    if (chunk !== "") {
      chunks.push(chunk);
    }
    remaining = remaining.slice(cut).trimStart();
  }
  if (remaining !== "") {
    chunks.push(remaining);
  }
  return chunks;
}

export function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

const dsmlBlockPattern = /<\s*[|｜]?\s*DSML[^>]*>[\s\S]*?<\s*\/\s*[|｜]?\s*DSML[^>]*>/gi;
const dsmlTagPattern = /<\s*\/?\s*[|｜]?\s*DSML[^>]*>/gi;

export function sanitizeDSML(text: string): string {
  if (!text.toUpperCase().includes("DSML")) {
    return text.trim();
  }
  const cleaned = text
    .replace(dsmlBlockPattern, " ")
    .replace(dsmlTagPattern, " ")
    .replace(/[ \t]{2,}/g, " ")
    .replace(/\n{3,}/g, "\n\n");
  return cleaned.trim();
}

const minimumSentenceWords = 4;

export function splitSentences(text: string): string[] {
  const trimmed = text.trim();
  if (trimmed === "") {
    return [];
  }

  const characters = Array.from(trimmed);
  const raw: string[] = [];
  let current = "";
  const flush = (): void => {
    const value = current.replace(/\s+/g, " ").trim();
    current = "";
    if (value !== "") {
      raw.push(value);
    }
  };

  for (let index = 0; index < characters.length; index += 1) {
    const character = characters[index] ?? "";
    if (character === "\n" || character === "\r") {
      flush();
      continue;
    }
    current += character;
    if (character !== "." && character !== "?" && character !== "!") {
      continue;
    }
    if (
      character === "." &&
      index > 0 &&
      index + 1 < characters.length &&
      /\d/.test(characters[index - 1] ?? "") &&
      /\d/.test(characters[index + 1] ?? "")
    ) {
      continue;
    }
    while (index + 1 < characters.length) {
      const next = characters[index + 1] ?? "";
      if (
        next === "." ||
        next === "?" ||
        next === "!" ||
        next === '"' ||
        next === "'" ||
        next === ")" ||
        next === "]" ||
        next === "”" ||
        next === "’"
      ) {
        index += 1;
        current += next;
        continue;
      }
      break;
    }
    flush();
  }
  flush();

  if (raw.length === 0) {
    return [];
  }

  const merged: string[] = [];
  let pending = "";
  for (let index = 0; index < raw.length; index += 1) {
    let part = raw[index] ?? "";
    if (pending !== "") {
      part = `${pending} ${part}`;
      pending = "";
    }
    if (wordCount(part) < minimumSentenceWords && index < raw.length - 1) {
      pending = part;
      continue;
    }
    if (wordCount(part) < minimumSentenceWords && merged.length > 0) {
      merged[merged.length - 1] = `${merged[merged.length - 1] ?? ""} ${part}`;
      continue;
    }
    merged.push(part);
  }
  if (pending !== "") {
    if (merged.length > 0) {
      merged[merged.length - 1] = `${merged[merged.length - 1] ?? ""} ${pending}`;
    } else {
      merged.push(pending);
    }
  }
  return merged;
}

function wordCount(text: string): number {
  return text.trim().split(/\s+/).filter((part) => part !== "").length;
}

export function truncate(text: string, limit: number): string {
  if (text.length <= limit) {
    return text;
  }
  return `${text.slice(0, Math.max(0, limit - 1))}…`;
}

export const textOnlyMarker = "[TEXT_ONLY]";

export interface ParsedTextOnlyResponse {
  textOnly: boolean;
  text: string;
}

export function parseTextOnlyResponse(text: string): ParsedTextOnlyResponse {
  const trimmed = text.trimStart();
  if (trimmed.length < textOnlyMarker.length) {
    return { textOnly: false, text };
  }
  if (trimmed.slice(0, textOnlyMarker.length).toUpperCase() !== textOnlyMarker) {
    return { textOnly: false, text };
  }
  return { textOnly: true, text: trimmed.slice(textOnlyMarker.length).trimStart() };
}

// Menahan karakter awal sampai pasangan [TEXT_ONLY] bisa dipastikan, supaya tag
// tidak sempat bocor ke TTS streaming saat markernya terpecah di beberapa delta.
export class LeadingTextOnlyFilter {
  private buffer = "";
  private resolved = false;
  private detected = false;

  get textOnly(): boolean {
    return this.detected;
  }

  push(delta: string): string {
    if (this.detected) {
      return "";
    }
    if (this.resolved) {
      return delta;
    }
    this.buffer += delta;
    const trimmed = this.buffer.replace(/^\s+/, "");
    if (trimmed === "") {
      return "";
    }
    const upper = trimmed.toUpperCase();
    if (upper.length < textOnlyMarker.length && textOnlyMarker.startsWith(upper)) {
      return "";
    }
    if (upper.startsWith(textOnlyMarker)) {
      this.detected = true;
      this.resolved = true;
      this.buffer = "";
      return "";
    }
    this.resolved = true;
    const out = this.buffer;
    this.buffer = "";
    return out;
  }

  flush(): string {
    if (this.detected || this.resolved) {
      return "";
    }
    this.resolved = true;
    const out = this.buffer;
    this.buffer = "";
    return out;
  }
}
