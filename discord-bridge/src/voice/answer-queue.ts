export interface AnswerJob {
  readonly epoch: number;
  readonly captureEpoch: number;
  readonly label: string;
  run(): Promise<void>;
  cancel?(reason: string): void;
}

export interface AnswerQueueHooks {
  onDrop?: (job: AnswerJob, reason: string) => void;
  onError?: (error: unknown, job: AnswerJob) => void;
  onIdle?: () => void;
}

/**
 * Serial antrean jawaban dengan kapasitas tepat satu giliran pending.
 * Giliran yang sedang berjalan tidak dibatalkan oleh giliran baru; hanya
 * pending lama yang diganti. Pembatalan giliran aktif diurus lewat epoch
 * interrupt/abort di VoiceController.
 */
export class LatestAnswerQueue {
  private running: Promise<void> | null = null;
  private activeJob: AnswerJob | null = null;
  private pendingJob: AnswerJob | null = null;

  constructor(private readonly hooks: AnswerQueueHooks = {}) {}

  get busy(): boolean {
    return this.running !== null || this.pendingJob !== null;
  }

  get active(): boolean {
    return this.running !== null;
  }

  get currentJob(): AnswerJob | null {
    return this.activeJob;
  }

  get pending(): AnswerJob | null {
    return this.pendingJob;
  }

  cancelActive(reason = "dibatalkan"): boolean {
    const job = this.activeJob;
    if (job === null) {
      return false;
    }
    job.cancel?.(reason);
    return true;
  }

  submit(job: AnswerJob): "started" | "pending" {
    if (this.running !== null) {
      if (this.pendingJob !== null) {
        this.hooks.onDrop?.(this.pendingJob, "digantikan giliran terbaru");
      }
      this.pendingJob = job;
      return "pending";
    }
    this.startDrain(job);
    return "started";
  }

  dropPendingBefore(captureEpoch: number, reason = "digantikan capture terbaru"): boolean {
    const pending = this.pendingJob;
    if (pending === null || pending.captureEpoch >= captureEpoch) {
      return false;
    }
    this.pendingJob = null;
    this.hooks.onDrop?.(pending, reason);
    return true;
  }

  clearPending(reason = "dibatalkan"): boolean {
    const pending = this.pendingJob;
    if (pending === null) {
      return false;
    }
    this.pendingJob = null;
    this.hooks.onDrop?.(pending, reason);
    return true;
  }

  whenIdle(): Promise<void> {
    return this.running ?? Promise.resolve();
  }

  private startDrain(first: AnswerJob): void {
    const task = (async () => {
      // Beri kesempatan pemanggil submit menyelesaikan assignment running.
      await Promise.resolve();
      let current: AnswerJob | null = first;
      while (current !== null) {
        this.activeJob = current;
        try {
          await current.run();
        } catch (error) {
          this.hooks.onError?.(error, current);
        } finally {
          if (this.activeJob === current) {
            this.activeJob = null;
          }
        }
        current = this.pendingJob;
        this.pendingJob = null;
      }
      this.running = null;
      this.hooks.onIdle?.();
    })();
    this.running = task;
  }
}
