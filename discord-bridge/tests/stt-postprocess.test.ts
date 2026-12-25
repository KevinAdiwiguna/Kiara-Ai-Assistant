import { describe, expect, test } from "bun:test";

import { correctTranscript } from "../src/voice/stt-postprocess.ts";

describe("STT transcript post-correction", () => {
  test("corrects recurring code-switched names and Indonesian homophones", () => {
    expect(correctTranscript("Ini dari Elvin Lopes. Mungkin...")).toBe("Ini dari ElevenLabs. Mungkin...");
    expect(correctTranscript("Dari Alson Labs itu, eh...")).toBe("Dari ElevenLabs itu, eh...");
    expect(correctTranscript("Coba cek kodemu apakah sudah seperti caranya si Vidal.")).toBe(
      "Coba cek kodemu apakah sudah seperti caranya si Vedal.",
    );
    expect(correctTranscript("Kan sebelumnya kita bahas caranya si Videl.")).toBe(
      "Kan sebelumnya kita bahas caranya si Vedal.",
    );
    expect(correctTranscript("Ciara, can you hear me?")).toBe("Kiara, can you hear me?");
    expect(correctTranscript("Hai Kiara, coba tas suara kamu dong.")).toBe(
      "Hai Kiara, coba tes suara kamu dong.",
    );
  });

  test("corrects observed Kiara wake-word variants without touching kira-kira or ordinary kira", () => {
    expect(correctTranscript("Kira, coba perkenalkan diri kamu.")).toBe("Kiara, coba perkenalkan diri kamu.");
    expect(correctTranscript("Hai, Kira.")).toBe("Hai, Kiara.");
    expect(correctTranscript("Thank you, Kira.")).toBe("Thank you, Kiara.");
    expect(correctTranscript("Kekara.")).toBe("Kiara.");
    expect(correctTranscript("Saya kira itu benar dan kira-kira begitu.")).toBe(
      "Saya kira itu benar dan kira-kira begitu.",
    );
  });

  test("normalizes project terms and punctuation spacing without touching ordinary words", () => {
    expect(correctTranscript("  pakai deep gram , word craft , dan sound board  ")).toBe(
      "pakai Deepgram, WordCraft, dan soundboard",
    );
    expect(correctTranscript("API grok dan api unggun tetap apa adanya")).toBe(
      "API grok dan api unggun tetap apa adanya",
    );
    expect(correctTranscript("")).toBe("");
  });

  test("is idempotent", () => {
    const once = correctTranscript("Ini dari Elvin Lopes dan si Videl pakai deep gram.");
    expect(correctTranscript(once)).toBe(once);
  });
});
