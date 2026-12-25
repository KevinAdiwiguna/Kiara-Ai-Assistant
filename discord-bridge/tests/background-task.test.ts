import { describe, expect, test } from "bun:test";

import {
  formatBackgroundFollowUp,
  isBackgroundCancelCommand,
  isReportableBackgroundStatus,
  isTerminalBackgroundStatus,
} from "../src/daemon/background-task.ts";
import { parseBackgroundAckResult, parseBackgroundCancelResult, parseBackgroundTaskEvent, parseBackgroundTaskList } from "../src/daemon/protocol.ts";

describe("background task protocol", () => {
  test("parses complete background_task payload", () => {
    const event = parseBackgroundTaskEvent({
      job_id: "bg-1",
      session_id: "voice:guild-1",
      status: "completed",
      tool: "shell_exec",
      arguments: '{"command":"echo hi"}',
      output: "hi",
      error: "",
      user_id: "111",
      user_name: "Kevin",
      is_owner: true,
      guild_id: "guild-1",
      text_channel_id: "text-1",
      voice_channel_id: "voice-1",
      started_at: "2026-12-18T12:00:00Z",
      finished_at: "2026-12-18T12:00:01Z",
      origin: "voice",
    });
    expect(event).toEqual({
      jobId: "bg-1",
      sessionId: "voice:guild-1",
      status: "completed",
      tool: "shell_exec",
      arguments: '{"command":"echo hi"}',
      output: "hi",
      error: "",
      userId: "111",
      userName: "Kevin",
      isOwner: true,
      guildId: "guild-1",
      textChannelId: "text-1",
      voiceChannelId: "voice-1",
      startedAt: "2026-12-18T12:00:00Z",
      finishedAt: "2026-12-18T12:00:01Z",
      origin: "voice",
    });
  });

  test("parses background list and ack result defensively", () => {
    const jobs = parseBackgroundTaskList({
      jobs: [
        { job_id: "bg-1", session_id: "text:1", status: "completed", origin: "text" },
        { job_id: "", session_id: "text:1", status: "completed" },
        { job_id: "bg-2", session_id: "text:1", status: "unknown" },
      ],
    });
    expect(jobs.map((job) => job.jobId)).toEqual(["bg-1"]);
    expect(jobs[0]?.origin).toBe("text");
    expect(parseBackgroundTaskList(null)).toEqual([]);
    expect(parseBackgroundAckResult({ acknowledged: 2.9 })).toEqual({ acknowledged: 2 });
    expect(parseBackgroundAckResult("invalid")).toEqual({ acknowledged: 0 });
  });

  test("rejects payload without job_id, session_id, or known status", () => {
    expect(parseBackgroundTaskEvent(null)).toBeNull();
    expect(parseBackgroundTaskEvent({ session_id: "s", status: "completed" })).toBeNull();
    expect(parseBackgroundTaskEvent({ job_id: "j", status: "completed" })).toBeNull();
    expect(parseBackgroundTaskEvent({ job_id: "j", session_id: "s", status: "done" })).toBeNull();
  });

  test("parses background_cancel result defensively", () => {
    expect(parseBackgroundCancelResult({ cancelled: 2, job_ids: ["a", "", 3, "b"] })).toEqual({
      cancelled: 2,
      jobIds: ["a", "b"],
    });
    expect(parseBackgroundCancelResult("invalid")).toEqual({ cancelled: 0, jobIds: [] });
    expect(parseBackgroundCancelResult({ cancelled: -3 })).toEqual({ cancelled: 0, jobIds: [] });
  });

  test("classifies statuses for reporting", () => {
    expect(isTerminalBackgroundStatus("completed")).toBe(true);
    expect(isTerminalBackgroundStatus("failed")).toBe(true);
    expect(isTerminalBackgroundStatus("cancelled")).toBe(true);
    expect(isTerminalBackgroundStatus("queued")).toBe(false);
    expect(isTerminalBackgroundStatus("running")).toBe(false);
    expect(isReportableBackgroundStatus("completed")).toBe(true);
    expect(isReportableBackgroundStatus("failed")).toBe(true);
    expect(isReportableBackgroundStatus("cancelled")).toBe(false);
  });
});

describe("background follow-up formatting", () => {
  test("includes command output and follow-up instruction for completed jobs", () => {
    const text = formatBackgroundFollowUp({
      jobId: "bg-9",
      sessionId: "text:1",
      status: "completed",
      tool: "shell_exec",
      arguments: '{"command":"echo halo"}',
      output: "halo\n",
      error: "",
      userId: "111",
      userName: "Kevin",
      isOwner: true,
      guildId: "guild-1",
      textChannelId: "text-1",
      voiceChannelId: "",
      startedAt: "",
      finishedAt: "",
    });
    expect(text).toContain("[Laporan otomatis tugas background: bg-9]");
    expect(text).toContain("Status: selesai.");
    expect(text).toContain("Tool: shell_exec");
    expect(text).toContain("Output:\nhalo");
    expect(text).toContain("Jika tujuan awal masih perlu langkah lanjutan");
    expect(text).toContain("Jangan mengulang ack 'bentar ya'");
  });

  test("includes error and truncates long output", () => {
    const text = formatBackgroundFollowUp({
      jobId: "bg-10",
      sessionId: "text:1",
      status: "failed",
      tool: "shell_exec",
      arguments: "",
      output: "",
      error: `timeout: ${"x".repeat(3000)}`,
      userId: "111",
      userName: "Kevin",
      isOwner: true,
      guildId: "",
      textChannelId: "",
      voiceChannelId: "",
      startedAt: "",
      finishedAt: "",
    });
    expect(text).toContain("Status: gagal.");
    expect(text).toContain("Error:\ntimeout:");
    expect(text).toContain("output dipotong");
  });
});

describe("background cancel voice command", () => {
  test("matches explicit stop/cancel phrases", () => {
    expect(isBackgroundCancelCommand("stop")).toBe(true);
    expect(isBackgroundCancelCommand("Kiara, stop dong!")).toBe(true);
    expect(isBackgroundCancelCommand("eh batalkan semua tugas background")).toBe(true);
    expect(isBackgroundCancelCommand("toleong cancelin job itu")).toBe(false);
    expect(isBackgroundCancelCommand("tolong cancel tugasnya")).toBe(true);
    expect(isBackgroundCancelCommand("stop musik")).toBe(false);
    expect(isBackgroundCancelCommand("jangan berhenti")).toBe(false);
    expect(isBackgroundCancelCommand("")).toBe(false);
  });
});
