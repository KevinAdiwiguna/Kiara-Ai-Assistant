import { describe, expect, test } from "bun:test";

import { textSessionId, voiceGuestSessionId, voiceSessionId } from "../src/bot/session-keys.ts";
import { formatReplyReference } from "../src/shared/util.ts";

describe("reply reference context", () => {
  test("formats replied message with author and bounded content", () => {
    const text = formatReplyReference("Kiara", "  baris satu\n\nbaris   dua  ");
    expect(text).toBe('[Membalas pesan dari Kiara: "baris satu baris dua"]');
  });

  test("truncates long reference content to 300 characters", () => {
    const long = "a".repeat(500);
    const text = formatReplyReference("Kevin", long);
    expect(text).toContain("[Membalas pesan dari Kevin: \"");
    expect(text.length).toBeLessThanOrEqual("[Membalas pesan dari Kevin: \"\"]".length + 300);
  });

  test("handles empty reference content", () => {
    expect(formatReplyReference("", "   ")).toBe('[Membalas pesan dari User: "[pesan tanpa teks]"]');
  });
});

describe("session keys", () => {
  test("separates text channel and voice channel sessions", () => {
    expect(textSessionId("123456789012345679")).toBe("text:123456789012345679");
    expect(voiceSessionId("123456789012345678")).toBe("voice:123456789012345678");
    expect(voiceGuestSessionId("123456789012345678", "234567890123456789"))
      .toBe("voice-guest:123456789012345678:234567890123456789");
  });
});
