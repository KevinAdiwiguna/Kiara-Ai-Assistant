const defaultSampleRate = 48_000;
const defaultChannels = 2;

export const defaultEndpointSilenceMs = 700;
export const defaultMaxUtteranceMs = 15_000;

function envPositiveInt(env: NodeJS.ProcessEnv, name: string, fallback: number): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export function resolveEndpointSilenceMs(env: NodeJS.ProcessEnv = process.env): number {
  const primary = envPositiveInt(env, "VOICE_ENDPOINT_SILENCE_MS", 0);
  if (primary > 0) {
    return primary;
  }
  const legacy = envPositiveInt(env, "SILENCE_TIMEOUT_MS", 0);
  if (legacy > 0) {
    return legacy;
  }
  return defaultEndpointSilenceMs;
}

export function resolveMaxUtteranceMs(env: NodeJS.ProcessEnv = process.env): number {
  return envPositiveInt(env, "VOICE_MAX_UTTERANCE_MS", defaultMaxUtteranceMs);
}

export type SegmentCutReason = "silence" | "max_duration" | "manual";

export interface SegmentCutInput {
  speechMs: number;
  silenceMs: number;
  silenceThresholdMs: number;
  maxUtteranceMs: number;
}

export function evaluateSegmentCut(input: SegmentCutInput): SegmentCutReason | null {
  if (input.maxUtteranceMs > 0 && input.speechMs >= input.maxUtteranceMs) {
    return "max_duration";
  }
  if (input.silenceThresholdMs > 0 && input.silenceMs >= input.silenceThresholdMs) {
    return "silence";
  }
  return null;
}

interface BiquadCoefficients {
  b0: number;
  b1: number;
  b2: number;
  a1: number;
  a2: number;
}

class BiquadFilter {
  private z1 = 0;
  private z2 = 0;

  constructor(private readonly coefficients: BiquadCoefficients) {}

  process(sample: number): number {
    const { b0, b1, b2, a1, a2 } = this.coefficients;
    const output = b0 * sample + this.z1;
    this.z1 = b1 * sample - a1 * output + this.z2;
    this.z2 = b2 * sample - a2 * output;
    return output;
  }

  reset(): void {
    this.z1 = 0;
    this.z2 = 0;
  }
}

function highpassCoefficients(frequency: number, sampleRate: number): BiquadCoefficients {
  const omega = (2 * Math.PI * frequency) / sampleRate;
  const alpha = Math.sin(omega) / (2 * Math.SQRT1_2);
  const cosine = Math.cos(omega);
  const a0 = 1 + alpha;
  return {
    b0: ((1 + cosine) / 2) / a0,
    b1: (-(1 + cosine)) / a0,
    b2: ((1 + cosine) / 2) / a0,
    a1: (-2 * cosine) / a0,
    a2: (1 - alpha) / a0,
  };
}

function lowpassCoefficients(frequency: number, sampleRate: number): BiquadCoefficients {
  const omega = (2 * Math.PI * frequency) / sampleRate;
  const alpha = Math.sin(omega) / (2 * Math.SQRT1_2);
  const cosine = Math.cos(omega);
  const a0 = 1 + alpha;
  return {
    b0: ((1 - cosine) / 2) / a0,
    b1: (1 - cosine) / a0,
    b2: ((1 - cosine) / 2) / a0,
    a1: (-2 * cosine) / a0,
    a2: (1 - alpha) / a0,
  };
}

export interface VoiceActivityDetectorOptions {
  sampleRate?: number;
  channels?: number;
  minimumThreshold?: number;
  noiseMultiplier?: number;
}

export interface VoiceActivityResult {
  active: boolean;
  consecutiveActiveMs: number;
  filteredRms: number;
  threshold: number;
}

export class VoiceActivityDetector {
  private readonly sampleRate: number;
  private readonly channels: number;
  private readonly minimumThreshold: number;
  private readonly noiseMultiplier: number;
  private readonly highpass: BiquadFilter;
  private readonly lowpass: BiquadFilter;
  private noiseFloor = 120;
  private consecutiveActiveMs = 0;

  constructor(options: VoiceActivityDetectorOptions = {}) {
    this.sampleRate = options.sampleRate ?? defaultSampleRate;
    this.channels = options.channels ?? defaultChannels;
    this.minimumThreshold = options.minimumThreshold ?? 160;
    this.noiseMultiplier = options.noiseMultiplier ?? 2.2;
    this.highpass = new BiquadFilter(highpassCoefficients(300, this.sampleRate));
    this.lowpass = new BiquadFilter(lowpassCoefficients(3400, this.sampleRate));
  }

  process(chunk: Buffer): VoiceActivityResult {
    const bytesPerFrame = 2 * this.channels;
    let sumSquares = 0;
    let frames = 0;
    for (let offset = 0; offset + bytesPerFrame <= chunk.length; offset += bytesPerFrame) {
      let mono = 0;
      for (let channel = 0; channel < this.channels; channel += 1) {
        mono += chunk.readInt16LE(offset + channel * 2) / 32768;
      }
      mono /= this.channels;
      const filtered = this.lowpass.process(this.highpass.process(mono));
      sumSquares += filtered * filtered;
      frames += 1;
    }

    const filteredRms = frames === 0 ? 0 : Math.sqrt(sumSquares / frames) * 32768;
    const threshold = Math.max(this.minimumThreshold, this.noiseFloor * this.noiseMultiplier);
    const durationMs = frames === 0 ? 0 : (frames / this.sampleRate) * 1000;
    const active = frames > 0 && filteredRms >= threshold;

    if (active) {
      this.consecutiveActiveMs += durationMs;
    } else {
      this.consecutiveActiveMs = 0;
      const bounded = Math.min(filteredRms, this.noiseFloor * 1.1);
      this.noiseFloor = this.noiseFloor * 0.98 + bounded * 0.02;
    }

    return { active, consecutiveActiveMs: this.consecutiveActiveMs, filteredRms, threshold };
  }

  getNoiseFloor(): number {
    return this.noiseFloor;
  }

  reset(): void {
    this.highpass.reset();
    this.lowpass.reset();
    this.noiseFloor = 120;
    this.consecutiveActiveMs = 0;
  }
}
