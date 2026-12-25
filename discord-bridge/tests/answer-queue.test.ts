import { describe, expect, test } from "bun:test";

import { LatestAnswerQueue, type AnswerJob } from "../src/voice/answer-queue.ts";

interface Deferred {
  promise: Promise<void>;
  resolve: () => void;
}

function deferred(): Deferred {
  let resolve: () => void = () => undefined;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
}

describe("LatestAnswerQueue", () => {
  test("runs one turn at a time and keeps only the latest pending turn", async () => {
    const dropped: string[] = [];
    const started: string[] = [];
    const queue = new LatestAnswerQueue({
      onDrop: (job, reason) => dropped.push(`${job.label}:${reason}`),
    });
    const first = deferred();
    const third = deferred();
    const jobs: Record<string, AnswerJob> = {
      first: {
        epoch: 0,
        captureEpoch: 1,
        label: "pertama",
        run: async () => {
          started.push("first");
          await first.promise;
        },
      },
      second: {
        epoch: 0,
        captureEpoch: 2,
        label: "kedua",
        run: async () => {
          started.push("second");
        },
      },
      third: {
        epoch: 0,
        captureEpoch: 3,
        label: "ketiga",
        run: async () => {
          started.push("third");
          await third.promise;
        },
      },
    };

    expect(queue.submit(jobs.first)).toBe("started");
    await flushMicrotasks();
    expect(started).toEqual(["first"]);
    expect(queue.submit(jobs.second)).toBe("pending");
    expect(queue.submit(jobs.third)).toBe("pending");
    expect(queue.pending?.label).toBe("ketiga");
    expect(dropped).toEqual(["kedua:digantikan giliran terbaru"]);

    first.resolve();
    await flushMicrotasks();
    expect(started).toEqual(["first", "third"]);
    expect(queue.busy).toBe(true);

    third.resolve();
    await queue.whenIdle();
    await flushMicrotasks();
    expect(started).toEqual(["first", "third"]);
    expect(queue.busy).toBe(false);
    expect(queue.active).toBe(false);
    expect(queue.pending).toBeNull();
  });

  test("drops pending turns older than a newer capture epoch", async () => {
    const dropped: string[] = [];
    const queue = new LatestAnswerQueue({
      onDrop: (job) => dropped.push(job.label),
    });
    const release = deferred();
    const running = async (): Promise<void> => {
      await release.promise;
    };
    queue.submit({ epoch: 0, captureEpoch: 1, label: "aktif", run: running });
    await flushMicrotasks();
    queue.submit({ epoch: 0, captureEpoch: 2, label: "lama", run: async () => undefined });
    expect(queue.dropPendingBefore(2)).toBe(false);
    expect(queue.dropPendingBefore(3)).toBe(true);
    expect(dropped).toEqual(["lama"]);
    expect(queue.pending).toBeNull();
    release.resolve();
    await queue.whenIdle();
  });

  test("cancelActive calls the active job cancel hook and logs current job", async () => {
    const reasons: string[] = [];
    const hold = deferred();
    const queue = new LatestAnswerQueue();
    queue.submit({
      epoch: 0,
      captureEpoch: 1,
      label: "aktif",
      cancel: (reason) => {
        reasons.push(reason);
        hold.resolve();
      },
      run: async () => {
        await hold.promise;
      },
    });
    await flushMicrotasks();
    expect(queue.currentJob?.label).toBe("aktif");
    expect(queue.cancelActive("ucapan Owner baru")).toBe(true);
    expect(reasons).toEqual(["ucapan Owner baru"]);
    await queue.whenIdle();
    expect(queue.currentJob).toBeNull();
    expect(queue.cancelActive("tidak ada")).toBe(false);
  });

  test("continues draining after a turn throws and clears pending on cancel", async () => {
    const errors: string[] = [];
    const queue = new LatestAnswerQueue({
      onError: (error, job) => errors.push(`${job.label}:${String(error)}`),
    });
    const gate = deferred();
    queue.submit({
      epoch: 0,
      captureEpoch: 1,
      label: "gagal",
      run: async () => {
        await gate.promise;
        throw new Error("rusak");
      },
    });
    await flushMicrotasks();
    queue.submit({ epoch: 0, captureEpoch: 2, label: "lanjut", run: async () => undefined });
    gate.resolve();
    await queue.whenIdle();
    expect(errors).toEqual(["gagal:Error: rusak"]);
    expect(queue.busy).toBe(false);

    const hold = deferred();
    queue.submit({
      epoch: 0,
      captureEpoch: 3,
      label: "aktif",
      run: async () => {
        await hold.promise;
      },
    });
    await flushMicrotasks();
    queue.submit({ epoch: 0, captureEpoch: 4, label: "batal", run: async () => undefined });
    expect(queue.clearPending("barge-in")).toBe(true);
    expect(queue.pending).toBeNull();
    hold.resolve();
    await queue.whenIdle();
    expect(queue.busy).toBe(false);
  });
});
