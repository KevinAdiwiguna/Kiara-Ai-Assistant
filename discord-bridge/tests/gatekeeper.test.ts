import { describe, expect, test } from "bun:test";

import {
  evaluateVoiceTranscript,
  shouldProcessTextMessage,
  voiceContinuationWindowMs,
  voiceHotWindowMs,
} from "../src/bot/gatekeeper.ts";
import { isSilentResponse } from "../src/shared/util.ts";

describe("text gatekeeper", () => {
  test("DM only passes for owner and non-empty messages", () => {
    expect(
      shouldProcessTextMessage({ isDM: true, isOwner: true, mentioned: false, replyToBot: false, content: "halo" }),
    ).toBe(true);
    expect(
      shouldProcessTextMessage({ isDM: true, isOwner: false, mentioned: true, replyToBot: true, content: "halo" }),
    ).toBe(false);
    expect(
      shouldProcessTextMessage({ isDM: true, isOwner: true, mentioned: false, replyToBot: false, content: "   " }),
    ).toBe(false);
  });

  test("server channel requires mention or reply, not wake word", () => {
    expect(
      shouldProcessTextMessage({ isDM: false, isOwner: true, mentioned: true, replyToBot: false, content: "halo" }),
    ).toBe(true);
    expect(
      shouldProcessTextMessage({ isDM: false, isOwner: true, mentioned: false, replyToBot: true, content: "halo" }),
    ).toBe(true);
    expect(
      shouldProcessTextMessage({ isDM: false, isOwner: true, mentioned: false, replyToBot: false, content: "Kiara halo" }),
    ).toBe(false);
    expect(
      shouldProcessTextMessage({ isDM: false, isOwner: true, mentioned: false, replyToBot: false, content: "eh kia" }),
    ).toBe(false);
    expect(
      shouldProcessTextMessage({
        isDM: false,
        isOwner: true,
        mentioned: false,
        replyToBot: false,
        content: "",
        hasAttachments: true,
      }),
    ).toBe(false);
  });
});

describe("voice gatekeeper", () => {
  test("cold state requires wake word including STT variants", () => {
    const now = 100_000;
    expect(evaluateVoiceTranscript({ transcript: "Chiara ada di sini?", lastBotSpokeAt: 0, now }).allowed).toBe(true);
    expect(evaluateVoiceTranscript({ transcript: "eh tiara", lastBotSpokeAt: 0, now }).isDirectMention).toBe(true);
    expect(evaluateVoiceTranscript({ transcript: "eh rom lu udah makan?", lastBotSpokeAt: 0, now }).allowed).toBe(false);
    expect(
      evaluateVoiceTranscript({ transcript: "eh rom lu udah makan?", lastBotSpokeAt: now - voiceHotWindowMs - 1, now }).allowed,
    ).toBe(false);
  });

  test("hot window passes without name as indirect mention", () => {
    const now = 100_000;
    const result = evaluateVoiceTranscript({
      transcript: "terus yang tadi gimana?",
      lastBotSpokeAt: now - voiceHotWindowMs,
      now,
    });
    expect(result.allowed).toBe(true);
    expect(result.hotWindow).toBe(true);
    expect(result.isDirectMention).toBe(false);
    expect(result.reason).toBe("hot_window");
  });

  test("common STT variant Yara is recognized as wake word", () => {
    const now = 100_000;
    const result = evaluateVoiceTranscript({ transcript: "Yara, masih di sana.", lastBotSpokeAt: 0, now });
    expect(result.allowed).toBe(true);
    expect(result.isDirectMention).toBe(true);
    expect(result.reason).toBe("wake_word");
  });

  test("barge-in speech and following utterance are direct even in cold state", () => {
    const now = 100_000;
    const direct = evaluateVoiceTranscript({
      transcript: "Coba...",
      lastBotSpokeAt: 0,
      bargeIn: true,
      now,
    });
    expect(direct.allowed).toBe(true);
    expect(direct.isDirectMention).toBe(true);
    expect(direct.reason).toBe("barge_in");
    const followup = evaluateVoiceTranscript({
      transcript: "Main rocket lagu.",
      lastBotSpokeAt: 0,
      lastBargeInAt: now - 1000,
      now,
    });
    expect(followup.allowed).toBe(true);
    expect(followup.isDirectMention).toBe(true);
    expect(followup.reason).toBe("barge_in");
    const expired = evaluateVoiceTranscript({
      transcript: "eh rom lu udah makan?",
      lastBotSpokeAt: 0,
      lastBargeInAt: now - voiceHotWindowMs - 1,
      now,
    });
    expect(expired.allowed).toBe(false);
  });

  test("hot window marks same speaker as continuation and other speaker as not continuation", () => {
    const now = 100_000;
    const same = evaluateVoiceTranscript({
      transcript: "lanjut dong",
      lastBotSpokeAt: now - 5000,
      speakerUserId: "111",
      lastInteractedUserId: "111",
      now,
    });
    expect(same.allowed).toBe(true);
    expect(same.hotWindow).toBe(true);
    expect(same.isContinuation).toBe(true);
    const other = evaluateVoiceTranscript({
      transcript: "eh rom udah makan?",
      lastBotSpokeAt: now - 5000,
      speakerUserId: "222",
      lastInteractedUserId: "111",
      now,
    });
    expect(other.allowed).toBe(true);
    expect(other.hotWindow).toBe(true);
    expect(other.isContinuation).toBe(false);
  });

  test("same speaker gets the longer continuation window, other speakers do not", () => {
    const now = 200_000;
    const afterHot = now - voiceHotWindowMs - 1000;
    const same = evaluateVoiceTranscript({
      transcript: "maksud aku tadi gitu",
      lastBotSpokeAt: now - (voiceHotWindowMs + 5000),
      speakerUserId: "111",
      lastInteractedUserId: "111",
      now,
    });
    expect(same.allowed).toBe(true);
    expect(same.hotWindow).toBe(true);
    expect(same.isContinuation).toBe(true);
    expect(same.reason).toBe("continuation");
    const other = evaluateVoiceTranscript({
      transcript: "eh rom udah makan?",
      lastBotSpokeAt: now - (voiceHotWindowMs + 5000),
      speakerUserId: "222",
      lastInteractedUserId: "111",
      now,
    });
    expect(other.allowed).toBe(false);
    const expired = evaluateVoiceTranscript({
      transcript: "lanjut dong",
      lastBotSpokeAt: now - voiceContinuationWindowMs - 1,
      speakerUserId: "111",
      lastInteractedUserId: "111",
      now,
    });
    expect(expired.allowed).toBe(false);
  });

  test("wake word inside hot window stays direct mention", () => {
    const now = 100_000;
    const result = evaluateVoiceTranscript({
      transcript: "Kiara lanjut ya",
      lastBotSpokeAt: now - 1000,
      now,
    });
    expect(result.allowed).toBe(true);
    expect(result.hotWindow).toBe(true);
    expect(result.isDirectMention).toBe(true);
  });
});

describe("silent response detection", () => {
  test("detects standalone silent marker", () => {
    for (const value of ["[SILENT]", "  [silent] ", "`[SILENT]`", "[SILENT]."]) {
      expect(isSilentResponse(value)).toBe(true);
    }
    for (const value of ["", "halo", "Maaf [SILENT]", "[SILENT] tapi aku di sini"]) {
      expect(isSilentResponse(value)).toBe(false);
    }
  });
});
