import { PassThrough, type Readable } from "node:stream";

export class PcmPlaybackQueue {
  private readonly stream = new PassThrough();
  private ended = false;
  private aborted = false;
  private bufferedBytes = 0;
  private readonly maxBufferedBytes: number;

  constructor(maxBufferedBytes = 2 * 1024 * 1024) {
    this.maxBufferedBytes = Math.max(maxBufferedBytes, 64 * 1024);
    // An aborted queue may not have a consumer attached yet (for example when a TTS
    // WebSocket fails before the first audio chunk). Consume the stream error so it
    // cannot crash Bun as an unhandled EventEmitter "error"; consumers still receive it.
    this.stream.on("error", () => undefined);
  }

  get readable(): Readable {
    return this.stream;
  }

  get closed(): boolean {
    return this.aborted || this.ended || this.stream.destroyed;
  }

  push(chunk: Buffer): boolean {
    if (this.closed || chunk.length === 0) {
      return false;
    }
    if (this.bufferedBytes + chunk.length > this.maxBufferedBytes) {
      return false;
    }
    this.bufferedBytes += chunk.length;
    this.stream.write(chunk, () => {
      this.bufferedBytes = Math.max(0, this.bufferedBytes - chunk.length);
    });
    return true;
  }

  end(): void {
    if (this.ended || this.aborted) {
      return;
    }
    this.ended = true;
    if (!this.stream.destroyed) {
      this.stream.end();
    }
  }

  abort(reason?: Error): void {
    if (this.aborted) {
      return;
    }
    this.aborted = true;
    this.bufferedBytes = 0;
    if (!this.stream.destroyed) {
      if (reason === undefined) {
        this.stream.destroy();
      } else {
        this.stream.destroy(reason);
      }
    }
  }
}
