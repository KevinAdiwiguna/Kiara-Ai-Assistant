import { describe, expect, test } from "bun:test";

import {
  MessageIdDeduplicator,
  classifyEmptyMessage,
  formatMessageDiagnostic,
  pickMentionOnlyReply,
  stripBotMention,
} from "../src/bot/message-guard.ts";

describe("MessageIdDeduplicator", () => {
  test("drops duplicate event within ttl and accepts new ids", () => {
    const dedupe = new MessageIdDeduplicator(1000);
    expect(dedupe.isDuplicate("msg-1", 100)).toBe(false);
    expect(dedupe.isDuplicate("msg-1", 150)).toBe(true);
    expect(dedupe.isDuplicate("msg-2", 200)).toBe(false);
    expect(dedupe.isDuplicate("msg-1", 1200)).toBe(false);
  });

  test("ignores empty ids", () => {
    const dedupe = new MessageIdDeduplicator(1000);
    expect(dedupe.isDuplicate("", 100)).toBe(false);
    expect(dedupe.isDuplicate("", 100)).toBe(false);
  });
});

describe("message diagnostics and mention stripping", () => {
  test("formats safe fields without message content", () => {
    const line = formatMessageDiagnostic({
      messageId: "123",
      replyToBot: true,
      mentioned: false,
      rawLength: 20,
      cleanLength: 18,
      attachmentCount: 1,
    });
    expect(line).toBe("pesan=123 reply=true mention=false raw_len=20 clean_len=18 attachments=1");
  });

  test("strips only explicit bot mentions and preserves text", () => {
    expect(stripBotMention("<@111111111111111111> halo Kiara", "111111111111111111")).toBe("halo Kiara");
    expect(stripBotMention("<@!111111111111111111> cek ini", "111111111111111111")).toBe("cek ini");
    expect(stripBotMention("halo <@222222222222222222>", "111111111111111111")).toBe("halo <@222222222222222222>");
    expect(stripBotMention("<@111111111111111111>", "111111111111111111")).toBe("");
  });

  test("picks varied natural replies for mention-only messages", () => {
    const replies = new Set([
      pickMentionOnlyReply(() => 0),
      pickMentionOnlyReply(() => 0.25),
      pickMentionOnlyReply(() => 0.5),
      pickMentionOnlyReply(() => 0.75),
    ]);
    expect(replies.size).toBe(4);
    expect([...replies]).toContain("Iya, kenapa?");
    expect([...replies]).toContain("Hadir, ada apa?");
    expect([...replies]).toContain("Hmm? Mau bahas apa?");
    expect([...replies]).toContain("Ada apa nih?");
    for (const reply of replies) {
      expect(reply.toLowerCase()).not.toContain("kosong");
    }
    expect(pickMentionOnlyReply(() => Number.NaN)).toBe("Iya, kenapa?");
  });

  test("classifies empty addressed messages without affecting attachments or valid text", () => {
    expect(classifyEmptyMessage({
      rawContent: "",
      cleanContent: "",
      attachmentCount: 0,
      addressed: true,
    })).toBe("api_empty");
    expect(classifyEmptyMessage({
      rawContent: "<@111111111111111111>",
      cleanContent: "",
      attachmentCount: 0,
      addressed: true,
    })).toBe("mention_only");
    expect(classifyEmptyMessage({
      rawContent: "",
      cleanContent: "",
      attachmentCount: 0,
      addressed: false,
    })).toBeNull();
    expect(classifyEmptyMessage({
      rawContent: "",
      cleanContent: "",
      attachmentCount: 1,
      addressed: true,
    })).toBeNull();
    expect(classifyEmptyMessage({
      rawContent: "halo",
      cleanContent: "halo",
      attachmentCount: 0,
      addressed: true,
    })).toBeNull();
  });
});
