import { describe, expect, test } from "bun:test";

import { parseChatResult } from "../src/daemon/protocol.ts";
import { LeadingTextOnlyFilter, parseTextOnlyResponse } from "../src/shared/util.ts";

describe("text-only response helpers", () => {
  test("parseTextOnlyResponse detects leading marker case-insensitively", () => {
    expect(parseTextOnlyResponse("[TEXT_ONLY]\nIni untuk dibaca sendiri")).toEqual({
      textOnly: true,
      text: "Ini untuk dibaca sendiri",
    });
    expect(parseTextOnlyResponse("  [text_only] Halo")).toEqual({ textOnly: true, text: "Halo" });
    expect(parseTextOnlyResponse("Jawaban biasa")).toEqual({
      textOnly: false,
      text: "Jawaban biasa",
    });
    expect(parseTextOnlyResponse("[TEXT_ONLY]")).toEqual({ textOnly: true, text: "" });
  });

  test("parseChatResult reads text_only flag", () => {
    const parsed = parseChatResult({
      session_id: "s1",
      message_id: 9,
      content: "Isi",
      notice: false,
      silent: false,
      text_only: true,
      tool_total_ms: 123,
    });
    expect(parsed.textOnly).toBe(true);
    expect(parsed.content).toBe("Isi");
    expect(parsed.toolTotalMs).toBe(123);
  });

  test("LeadingTextOnlyFilter hides marker split across deltas", () => {
    const filter = new LeadingTextOnlyFilter();
    expect(filter.push("  [TEX")).toBe("");
    expect(filter.textOnly).toBe(false);
    expect(filter.push("T_ONLY]\nIsi teks")).toBe("");
    expect(filter.textOnly).toBe(true);
    expect(filter.push(" lanjutan")).toBe("");
    expect(filter.flush()).toBe("");
  });

  test("LeadingTextOnlyFilter passes normal text through after prefix is resolved", () => {
    const filter = new LeadingTextOnlyFilter();
    expect(filter.push("Halo,")).toBe("Halo,");
    expect(filter.textOnly).toBe(false);
    expect(filter.push(" apa kabar?")).toBe(" apa kabar?");
    expect(filter.flush()).toBe("");
  });

  test("LeadingTextOnlyFilter flushes short partial non-marker prefix", () => {
    const filter = new LeadingTextOnlyFilter();
    expect(filter.push("[TE")).toBe("");
    expect(filter.flush()).toBe("[TE");
    expect(filter.textOnly).toBe(false);
  });
});
