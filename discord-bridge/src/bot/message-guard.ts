const defaultDedupTtlMs = 5 * 60_000;
const defaultMaxDedupEntries = 2000;

export interface MessageDiagnostic {
  messageId: string;
  replyToBot: boolean;
  mentioned: boolean;
  rawLength: number;
  cleanLength: number;
  attachmentCount: number;
}

export type EmptyMessageReason = "api_empty" | "mention_only";

export class MessageIdDeduplicator {
  private readonly seen = new Map<string, number>();

  constructor(
    private readonly ttlMs = defaultDedupTtlMs,
    private readonly maxEntries = defaultMaxDedupEntries,
  ) {}

  isDuplicate(messageId: string, now = Date.now()): boolean {
    const id = messageId.trim();
    if (id === "") {
      return false;
    }
    this.prune(now);
    const expiresAt = this.seen.get(id);
    if (expiresAt !== undefined && expiresAt > now) {
      return true;
    }
    this.seen.set(id, now + this.ttlMs);
    while (this.seen.size > this.maxEntries) {
      const oldest = this.seen.keys().next().value;
      if (oldest === undefined) {
        break;
      }
      this.seen.delete(oldest);
    }
    return false;
  }

  private prune(now: number): void {
    for (const [id, expiresAt] of this.seen) {
      if (expiresAt <= now) {
        this.seen.delete(id);
      } else {
        break;
      }
    }
  }
}

export function formatMessageDiagnostic(input: MessageDiagnostic): string {
  return [
    `pesan=${input.messageId}`,
    `reply=${input.replyToBot}`,
    `mention=${input.mentioned}`,
    `raw_len=${input.rawLength}`,
    `clean_len=${input.cleanLength}`,
    `attachments=${input.attachmentCount}`,
  ].join(" ");
}

const mentionOnlyReplies = [
  "Iya, kenapa?",
  "Hadir, ada apa?",
  "Hmm? Mau bahas apa?",
  "Ada apa nih?",
] as const;

export function pickMentionOnlyReply(random: () => number = Math.random): string {
  const value = random();
  const normalized = Number.isFinite(value) ? Math.min(Math.max(value, 0), 0.999999999) : 0;
  return mentionOnlyReplies[Math.floor(normalized * mentionOnlyReplies.length)] ?? mentionOnlyReplies[0];
}

export function classifyEmptyMessage(input: {
  rawContent: string;
  cleanContent: string;
  attachmentCount: number;
  addressed: boolean;
}): EmptyMessageReason | null {
  if (!input.addressed || input.attachmentCount > 0 || input.cleanContent.trim() !== "") {
    return null;
  }
  return input.rawContent.trim() === "" ? "api_empty" : "mention_only";
}

export function stripBotMention(content: string, botId: string | undefined): string {
  const trimmed = content.trim();
  if (botId === undefined || botId.trim() === "") {
    return trimmed;
  }
  const mention = new RegExp(`<@!?${botId.trim()}>`, "g");
  return trimmed.replace(mention, " ").replace(/\s+/g, " ").trim();
}
