import { describe, expect, test } from "bun:test";

import { ClauseBuffer } from "../src/voice/clause-buffer.ts";

describe("ClauseBuffer", () => {
  test("flushes first clause on punctuation before final text arrives", () => {
    const clauses: string[] = [];
    const buffer = new ClauseBuffer({ minClauseChars: 4, onClause: (clause) => clauses.push(clause) });
    buffer.push("Halo, aku ");
    expect(clauses).toEqual(["Halo,"]);
    expect(clauses).not.toContain("aku");
    buffer.push("lagi di sini. Ada apa?");
    expect(clauses).toEqual(["Halo,", "aku lagi di sini.", "Ada apa?"]);
  });

  test("holds back very short fragments until there is enough content", () => {
    const clauses: string[] = [];
    const buffer = new ClauseBuffer({ minClauseChars: 4, onClause: (clause) => clauses.push(clause) });
    buffer.push("Oh,");
    expect(clauses).toEqual([]);
    buffer.push(" iya.");
    expect(clauses).toEqual(["Oh, iya."]);
  });

  test("supports em dash, ellipsis, and question marks", () => {
    const clauses: string[] = [];
    const buffer = new ClauseBuffer({ minClauseChars: 4, onClause: (clause) => clauses.push(clause) });
    buffer.push("Tunggu—aku cek dulu...");
    expect(clauses).toEqual(["Tunggu—", "aku cek dulu..."]);
    buffer.push(" Sudah?");
    expect(clauses).toEqual(["Tunggu—", "aku cek dulu...", "Sudah?"]);
  });

  test("does not split decimal numbers and caps overly long clauses", () => {
    const clauses: string[] = [];
    const buffer = new ClauseBuffer({ minClauseChars: 3, maxClauseChars: 24, onClause: (clause) => clauses.push(clause) });
    buffer.push("Nilainya 3.14 ");
    expect(clauses).toEqual([]);
    buffer.push("lalu " + "a".repeat(40));
    expect(clauses.length).toBeGreaterThanOrEqual(1);
    expect(clauses[0]?.startsWith("Nilainya 3.14")).toBe(true);
    buffer.flush();
    expect(clauses.join(" ")).toContain("a".repeat(10));
  });
});
