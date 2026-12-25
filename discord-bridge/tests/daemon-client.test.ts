import { describe, expect, test } from "bun:test";
import { mkdtemp, rm } from "node:fs/promises";
import { createServer, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { DaemonClient } from "../src/daemon/daemon-client.ts";
import type { Logger } from "../src/shared/logger.ts";
import type { ChatProgress } from "../src/daemon/protocol.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

describe("DaemonClient character wrappers", () => {
  test("calls character_get/set/reset IPC and parses state", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-daemon-character-"));
    const socketPath = join(dir, "agent.sock");
    const requests: Array<{ type: string; payload?: unknown }> = [];
    const server = createServer((socket: Socket) => {
      let buffer = "";
      socket.on("data", (chunk) => {
        buffer += chunk.toString("utf8");
        for (;;) {
          const newline = buffer.indexOf("\n");
          if (newline < 0) {
            break;
          }
          const line = buffer.slice(0, newline).trim();
          buffer = buffer.slice(newline + 1);
          if (line === "") {
            continue;
          }
          const request = JSON.parse(line) as { id: string; type: string; payload?: Record<string, unknown> };
          requests.push({ type: request.type, payload: request.payload });
          const mood = typeof request.payload?.mood === "string" ? request.payload.mood : "santai";
          socket.write(`${JSON.stringify({
            id: request.id,
            type: "result",
            payload: {
              scope: "owner",
              mood,
              mood_reason: String(request.payload?.mood_reason ?? "ngobrol santai"),
              closeness: 64,
              running_jokes: ["deploy Jumat"],
              learned_style: ["jawab singkat"],
              mood_updated_at: "2026-12-20T02:00:00Z",
              updated_at: "2026-12-20T02:00:00Z",
            },
          })}\n`);
        }
      });
    });
    await new Promise<void>((resolve) => server.listen(socketPath, () => resolve()));
    const client = new DaemonClient(socketPath, silentLogger);
    try {
      const state = await client.getCharacterState();
      expect(state).toEqual({
        scope: "owner",
        mood: "santai",
        moodReason: "ngobrol santai",
        closeness: 64,
        runningJokes: ["deploy Jumat"],
        learnedStyle: ["jawab singkat"],
        moodUpdatedAt: "2026-12-20T02:00:00Z",
        updatedAt: "2026-12-20T02:00:00Z",
      });
      const changed = await client.setCharacterMood("fokus", "debugging");
      expect(changed.mood).toBe("fokus");
      expect(changed.moodReason).toBe("debugging");
      await client.resetCharacterState();
      expect(requests.map((item) => item.type)).toEqual([
        "character_get",
        "character_set_mood",
        "character_reset",
      ]);
      expect(requests[1]?.payload).toEqual({ mood: "fokus", mood_reason: "debugging" });
    } finally {
      client.close();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(dir, { recursive: true, force: true });
    }
  });
});

describe("DaemonClient chat streaming", () => {
  test("delivers progress events and resets idle timeout on each frame", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-daemon-client-"));
    const socketPath = join(dir, "agent.sock");
    const server = createServer((socket: Socket) => {
      let buffer = "";
      socket.on("data", (chunk) => {
        buffer += chunk.toString("utf8");
        const newline = buffer.indexOf("\n");
        if (newline < 0) {
          return;
        }
        const request = JSON.parse(buffer.slice(0, newline)) as { id: string };
        buffer = buffer.slice(newline + 1);
        const send = (type: string, payload: unknown): void => {
          socket.write(`${JSON.stringify({ id: request.id, type, payload })}\n`);
        };
        setTimeout(() => send("chat_progress", { step: 1, message: "Mengecek konfigurasi sistem..." }), 35);
        setTimeout(() => send("chat_delta", { content: "Halo" }), 85);
        setTimeout(() => send("chat_progress", { step: 2, message: "Menjalankan perintah terminal..." }), 135);
        setTimeout(() => send("result", {
          session_id: "discord-stream",
          message_id: 1,
          content: "Halo",
          notice: false,
          silent: false,
        }), 185);
      });
    });
    await new Promise<void>((resolve) => server.listen(socketPath, () => resolve()));

    const client = new DaemonClient(socketPath, silentLogger);
    try {
      const progress: ChatProgress[] = [];
      const deltas: string[] = [];
      const result = await client.call(
        "chat",
        { session_id: "discord-stream", content: "halo" },
        {
          idleTimeoutMs: 90,
          onDelta: (text) => deltas.push(text),
          onProgress: (item) => progress.push(item),
        },
      );
      expect(result.type).toBe("result");
      expect(progress).toEqual([
        { step: 1, message: "Mengecek konfigurasi sistem..." },
        { step: 2, message: "Menjalankan perintah terminal..." },
      ]);
      expect(deltas).toEqual(["Halo"]);
    } finally {
      client.close();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("forwards background_task event frames without request id", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-daemon-bg-"));
    const socketPath = join(dir, "agent.sock");
    const server = createServer((socket: Socket) => {
      socket.write(`${JSON.stringify({
        type: "background_task",
        payload: {
          job_id: "bg-event-1",
          session_id: "text:123",
          status: "completed",
          tool: "shell_exec",
          output: "selesai",
        },
      })}\n`);
    });
    await new Promise<void>((resolve) => server.listen(socketPath, () => resolve()));
    const client = new DaemonClient(socketPath, silentLogger);
    try {
      const received = new Promise<unknown>((resolve) => {
        const off = client.onEvent((message) => {
          if (message.type === "background_task") {
            off();
            resolve(message.payload);
          }
        });
      });
      await client.connect();
      const payload = await received;
      expect(payload).toMatchObject({
        job_id: "bg-event-1",
        session_id: "text:123",
        status: "completed",
      });
    } finally {
      client.close();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("times out after idle interval without new frames", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-daemon-idle-"));
    const socketPath = join(dir, "agent.sock");
    const server = createServer((socket: Socket) => {
      socket.on("data", (chunk) => {
        const request = JSON.parse(chunk.toString("utf8").trim()) as { id: string };
        socket.write(`${JSON.stringify({ id: request.id, type: "chat_progress", payload: { step: 1, message: "Mulai..." } })}\n`);
      });
    });
    await new Promise<void>((resolve) => server.listen(socketPath, () => resolve()));
    const client = new DaemonClient(socketPath, silentLogger);
    try {
      await expect(
        client.call("chat", { session_id: "discord-idle", content: "halo" }, { idleTimeoutMs: 80 }),
      ).rejects.toThrow("timeout idle");
    } finally {
      client.close();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(dir, { recursive: true, force: true });
    }
  });
});
