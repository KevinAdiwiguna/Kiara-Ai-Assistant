import { describe, expect, test } from "bun:test";
import { mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { DaemonClient } from "../src/daemon/daemon-client.ts";
import type { Logger } from "../src/shared/logger.ts";
import {
  FillerScheduler,
  SoundboardLoader,
  isFillerCooldownActive,
  type FillerClip,
} from "../src/voice/soundboard.ts";
import {
  VoiceActivityDetector,
  defaultEndpointSilenceMs,
  defaultMaxUtteranceMs,
  evaluateSegmentCut,
  resolveEndpointSilenceMs,
  resolveMaxUtteranceMs,
} from "../src/voice/vad.ts";
import { VoiceController } from "../src/voice/voice.ts";

const silentLogger: Logger = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

describe("VAD endpointing and segment cut", () => {
  test("defaults endpoint silence to 700ms and supports env override", () => {
    expect(defaultEndpointSilenceMs).toBe(700);
    expect(resolveEndpointSilenceMs({})).toBe(700);
    expect(resolveEndpointSilenceMs({ VOICE_ENDPOINT_SILENCE_MS: "320" })).toBe(320);
    expect(resolveEndpointSilenceMs({ SILENCE_TIMEOUT_MS: "350" })).toBe(350);
    expect(resolveEndpointSilenceMs({ VOICE_ENDPOINT_SILENCE_MS: "invalid", SILENCE_TIMEOUT_MS: "350" })).toBe(350);
  });

  test("defaults max utterance to 15000ms and supports env override", () => {
    expect(defaultMaxUtteranceMs).toBe(15_000);
    expect(resolveMaxUtteranceMs({})).toBe(15_000);
    expect(resolveMaxUtteranceMs({ VOICE_MAX_UTTERANCE_MS: "8000" })).toBe(8000);
    expect(resolveMaxUtteranceMs({ VOICE_MAX_UTTERANCE_MS: "0" })).toBe(15_000);
  });

  test("cuts segments on silence or max_duration", () => {
    expect(evaluateSegmentCut({ speechMs: 1000, silenceMs: 400, silenceThresholdMs: 400, maxUtteranceMs: 15_000 })).toBe("silence");
    expect(evaluateSegmentCut({ speechMs: 15_000, silenceMs: 0, silenceThresholdMs: 400, maxUtteranceMs: 15_000 })).toBe("max_duration");
    expect(evaluateSegmentCut({ speechMs: 1000, silenceMs: 399, silenceThresholdMs: 400, maxUtteranceMs: 15_000 })).toBeNull();
    expect(evaluateSegmentCut({ speechMs: 15_000, silenceMs: 500, silenceThresholdMs: 400, maxUtteranceMs: 15_000 })).toBe("max_duration");
  });

  test("VAD exposes current noise floor without logging audio", () => {
    const vad = new VoiceActivityDetector();
    expect(vad.getNoiseFloor()).toBe(120);
    const silence = Buffer.alloc(1920);
    const result = vad.process(silence);
    expect(result.active).toBe(false);
    expect(vad.getNoiseFloor()).toBeLessThanOrEqual(120);
  });
});

describe("Soundboard fillers and FillerScheduler", () => {
  test("loads soundboard/fillers and avoids repeating the same clip when >1", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-fillers-"));
    try {
      await mkdir(join(dir, "fillers"));
      await writeFile(join(dir, "fillers", "hmm.wav"), "dummy");
      await writeFile(join(dir, "fillers", "oke.ogg"), "dummy");
      await writeFile(join(dir, "fillers", "catatan.txt"), "bukan audio");
      const loader = new SoundboardLoader(dir, silentLogger);
      loader.load();
      const fillers = loader.listFillers();
      expect(fillers.map((clip) => clip.name)).toEqual(["hmm.wav", "oke.ogg"]);
      const first = fillers[0];
      if (first === undefined) {
        throw new Error("missing first filler");
      }
      const next = loader.pickFiller(first.path, () => 0);
      expect(next?.name).toBe("oke.ogg");
      const one = await mkdtemp(join(tmpdir(), "kiara-filler-single-"));
      try {
        await mkdir(join(one, "fillers"));
        await writeFile(join(one, "fillers", "hmm.wav"), "dummy");
        const single = new SoundboardLoader(one, silentLogger);
        single.load();
        const only = single.listFillers()[0];
        expect(single.pickFiller(only?.path, () => 0)?.name).toBe("hmm.wav");
      } finally {
        await rm(one, { recursive: true, force: true });
      }
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("missing or empty fillers folder is a safe no-op", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-fillers-empty-"));
    try {
      const loader = new SoundboardLoader(dir, silentLogger);
      loader.load();
      expect(loader.listFillers()).toEqual([]);
      expect(loader.pickFiller()).toBeNull();
      let played = false;
      const scheduler = new FillerScheduler({
        enabled: true,
        delayMs: 5,
        pickClip: () => loader.pickFiller(),
        onPlay: () => {
          played = true;
        },
      });
      scheduler.schedule();
      await wait(20);
      expect(played).toBe(false);
      expect(scheduler.fired).toBe(false);
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("plays filler when LLM is slow and includes wait duration", async () => {
    const clip: FillerClip = { name: "hmm.wav", path: "/tmp/hmm.wav" };
    const played: Array<{ clip: FillerClip; waitedMs: number }> = [];
    const now = () => 1000;
    const scheduler = new FillerScheduler({
      enabled: true,
      delayMs: 10,
      pickClip: () => clip,
      now,
      onPlay: (picked, waitedMs) => played.push({ clip: picked, waitedMs }),
    });
    scheduler.schedule();
    await wait(30);
    expect(played).toHaveLength(1);
    expect(played[0]?.clip.name).toBe("hmm.wav");
    expect(played[0]?.waitedMs).toBe(0);
    expect(scheduler.fired).toBe(true);
  });

  test("chains filler clips up to maxPlays and stops when cancelled during playback", async () => {
    const clip: FillerClip = { name: "hmm.wav", path: "/tmp/hmm.wav" };
    const played: string[] = [];
    const scheduler = new FillerScheduler({
      enabled: true,
      delayMs: 5,
      gapMs: 5,
      maxPlays: 2,
      pickClip: () => clip,
      onPlay: async (picked) => {
        played.push(picked.name);
        await wait(2);
      },
    });
    scheduler.schedule();
    await wait(60);
    expect(played).toHaveLength(2);
    expect(scheduler.plays).toBe(2);
    expect(scheduler.fired).toBe(true);

    let picks = 0;
    let release: (() => void) | null = null;
    const cancelledScheduler = new FillerScheduler({
      enabled: true,
      delayMs: 5,
      gapMs: 5,
      maxPlays: 3,
      pickClip: () => {
        picks += 1;
        return clip;
      },
      onPlay: () => new Promise<void>((resolve) => {
        release = resolve;
      }),
    });
    cancelledScheduler.schedule();
    await wait(15);
    expect(picks).toBe(1);
    cancelledScheduler.cancel();
    release?.();
    await wait(30);
    expect(picks).toBe(1);
    expect(cancelledScheduler.plays).toBe(1);
  });

  test("cancels filler timer when first TTS audio arrives fast", async () => {
    let played = false;
    const scheduler = new FillerScheduler({
      enabled: false,
      delayMs: 10,
      pickClip: () => ({ name: "hmm.wav", path: "/tmp/hmm.wav" }),
      onPlay: () => {
        played = true;
      },
    });
    scheduler.schedule();
    scheduler.cancel();
    await wait(25);
    expect(played).toBe(false);

    let playedEnabled = false;
    const enabledScheduler = new FillerScheduler({
      enabled: true,
      delayMs: 10,
      pickClip: () => ({ name: "hmm.wav", path: "/tmp/hmm.wav" }),
      onPlay: () => {
        playedEnabled = true;
      },
    });
    enabledScheduler.schedule();
    enabledScheduler.cancel();
    await wait(25);
    expect(playedEnabled).toBe(false);
    expect(enabledScheduler.pending).toBe(false);
  });

  test("suppresses filler during cooldown window", () => {
    expect(isFillerCooldownActive(0, 100_000, 60_000)).toBe(false);
    expect(isFillerCooldownActive(100_000, 130_000, 60_000)).toBe(true);
    expect(isFillerCooldownActive(100_000, 160_000, 60_000)).toBe(false);
    expect(isFillerCooldownActive(100_000, 100_001, 0)).toBe(false);
  });

  test("stops active filler cleanly on abort/barge-in", () => {
    const controller = new VoiceController({
      daemon: {} as unknown as DaemonClient,
      access: { userIds: [] },
      logger: silentLogger,
    });
    let aborted = false;
    const testable = controller as unknown as {
      activeFillerAbort: (() => void) | null;
      stopFillerClip(): void;
    };
    testable.activeFillerAbort = () => {
      aborted = true;
    };
    testable.stopFillerClip();
    expect(aborted).toBe(true);
    expect(testable.activeFillerAbort).toBeNull();
  });
});


test("telemetry measures tts_first_audio_ms from first TTS request, excluding tool rounds", () => {
  const logs: string[] = [];
  const controller = new VoiceController({
    daemon: {} as unknown as DaemonClient,
    access: { userIds: [] },
    logger: {
      info: (message) => logs.push(message),
      warn: (message) => logs.push(message),
      error: (message) => logs.push(message),
    },
  });
  const testable = controller as unknown as {
    emitLatency(telemetry: Record<string, unknown>): void;
  };
  testable.emitLatency({
    captureStartedAt: 0,
    vadEndAt: 1000,
    sttFinalAt: 1200,
    llmRequestStartedAt: 1300,
    llmFirstContentAt: 1500,
    toolTotalMs: 8000,
    ttsRequestStartedAt: 9500,
    ttsFirstAudioAt: 9800,
    firstAudioPlayedAt: 9900,
    emitted: false,
  });
  const line = logs.find((entry) => entry.includes("voice latency"));
  expect(line).toContain("tts_first_audio_ms=300");
  expect(line).toContain("total_e2e_ms=8900");

  const observability = controller.getVoiceObservability();
  expect(observability.ok).toBe(true);
  expect(observability.totalSamples).toBe(1);
  expect(observability.metrics.sttFinal?.avgMs).toBe(200);
  expect(observability.metrics.llmFirstContent?.avgMs).toBe(200);
  expect(observability.metrics.toolTotal?.avgMs).toBe(8000);
  expect(observability.metrics.ttsFirstAudio?.avgMs).toBe(300);
  expect(observability.metrics.totalE2e?.avgMs).toBe(8900);
  expect(observability.recent).toHaveLength(1);
  expect(observability.recent[0]?.capturedAt).toBeTruthy();
  expect(observability.recent[0]?.queueWaitMs).toBe(100);
});

test("summarizes observability percentiles and keeps newest samples first", () => {
  const controller = new VoiceController({
    daemon: {} as unknown as DaemonClient,
    access: { userIds: [] },
    logger: silentLogger,
  });
  const testable = controller as unknown as {
    emitLatency(telemetry: Record<string, unknown>): void;
  };
  for (const totalOffset of [100, 300, 500, 700]) {
    testable.emitLatency({
      captureStartedAt: 0,
      vadEndAt: 100,
      sttFinalAt: 200,
      llmRequestStartedAt: 250,
      llmFirstContentAt: 400,
      ttsRequestStartedAt: 400,
      ttsFirstAudioAt: 600,
      firstAudioPlayedAt: 1000 + totalOffset,
      emitted: false,
    });
  }
  const observability = controller.getVoiceObservability();
  expect(observability.totalSamples).toBe(4);
  const total = observability.metrics.totalE2e;
  expect(total).not.toBeNull();
  expect(total?.count).toBe(4);
  expect(total?.avgMs).toBe(1300);
  expect(total?.p50Ms).toBe(1200);
  expect(total?.p95Ms).toBe(1600);
  expect(total?.maxMs).toBe(1600);
});
