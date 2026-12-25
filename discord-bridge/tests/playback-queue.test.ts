import { describe, expect, test } from "bun:test";

import { PcmPlaybackQueue } from "../src/voice/playback-queue.ts";

function collect(readable: NodeJS.ReadableStream): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    readable.on("data", (chunk: Buffer) => chunks.push(chunk));
    readable.once("end", () => resolve(Buffer.concat(chunks)));
    readable.once("error", reject);
  });
}

describe("PcmPlaybackQueue", () => {
  test("streams FIFO chunks immediately and ends cleanly", async () => {
    const queue = new PcmPlaybackQueue();
    const finished = collect(queue.readable);
    queue.push(Buffer.from([1, 2]));
    queue.push(Buffer.from([3, 4]));
    queue.end();
    const output = await finished;
    expect([...output]).toEqual([1, 2, 3, 4]);
  });

  test("abort destroys the stream and rejects buffered consumer", async () => {
    const queue = new PcmPlaybackQueue();
    const finished = collect(queue.readable);
    queue.push(Buffer.from([1, 2]));
    queue.abort(new Error("barge-in"));
    await expect(finished).rejects.toThrow("barge-in");
    expect(queue.closed).toBe(true);
  });
});
