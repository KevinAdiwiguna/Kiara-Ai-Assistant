import { describe, expect, test } from "bun:test";

import type { LatestAnswerQueue } from "../src/voice/answer-queue.ts";
import type { DaemonClient } from "../src/daemon/daemon-client.ts";
import type { Logger } from "../src/shared/logger.ts";
import { VoiceController } from "../src/voice/voice.ts";

interface TestableVoice {
  answerQueue: LatestAnswerQueue;
  shouldCancelThinkingTurn(): boolean;
  cancelThinkingTurn(reason: string): void;
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
}

describe("VoiceController thinking cancellation", () => {
  test("cancels the active answer job before audio when a new Owner utterance arrives", async () => {
    const logs: string[] = [];
    const logger: Logger = {
      info: (message) => logs.push(message),
      warn: (message) => logs.push(message),
      error: (message) => logs.push(message),
    };
    const controller = new VoiceController({
      daemon: {} as unknown as DaemonClient,
      access: { userIds: [] },
      logger,
    });
    const testable = controller as unknown as TestableVoice;
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const reasons: string[] = [];
    testable.answerQueue.submit({
      epoch: 0,
      captureEpoch: 1,
      label: "suara Kevin",
      cancel: (reason) => {
        reasons.push(reason);
        release();
      },
      run: async () => {
        await gate;
      },
    });
    await flushMicrotasks();
    expect(testable.shouldCancelThinkingTurn()).toBe(true);
    testable.cancelThinkingTurn("ucapan Owner baru saat request lama masih menunggu/reasoning/tool");
    expect(reasons).toEqual(["ucapan Owner baru saat request lama masih menunggu/reasoning/tool"]);
    await testable.answerQueue.whenIdle();
    expect(testable.answerQueue.active).toBe(false);
    expect(logs.some((line) => line.includes("request lama dibatalkan sebelum audio"))).toBe(true);
    expect(logs.some((line) => line.includes("epoch 0 -> 1"))).toBe(true);
  });
});
