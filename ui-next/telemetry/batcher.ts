// Bounded in-memory queue between the page's collectors and the one Wails ingest binding.
//
// - bounded by count and bytes; over either cap the *oldest* records go and `dropped` counts them (reported in the next
//   envelope and as `omniview.telemetry.dropped`);
// - flushes on an interval, on size, and when the page is hidden or unloads;
// - one `ingest(payload)` call per batch, one batch in flight at a time; a failed batch is dropped, not retried (the
//   ingest is local IPC: a failure means the host is overloaded or shutting down, and retrying grows the problem). The one
//   exception is a retained record (`pushRetained`, the window's startup record): it stays out of the overflow eviction and,
//   if its batch fails, goes once more with the next flush;
// - lazy timer: nothing scheduled while nothing is queued, so an idle window costs no wake-ups;
// - level `off`: `push` returns before doing any work and the queue is emptied.
//
// Records are serialized once, at push; a flush only joins strings. Sizes are UTF-8 bytes: the host caps the envelope's bytes.

import type { PageEnv } from './env';
import type { Clock, ConsentLevel, QueuedRecord, Timers } from './types';

/** A record serialized at push. */
type Queued = { readonly s: string; readonly size: number };

export type IngestFn = (payload: string) => PromiseLike<unknown>;

export type FlushReason = 'interval' | 'size' | 'hidden' | 'pagehide' | 'manual' | 'level';

export type BatcherOptions = {
  readonly ingest: IngestFn;
  readonly level: () => ConsentLevel;
  readonly clock: Clock;
  readonly timers: Timers;
  readonly maxQueueCount?: number;
  readonly maxQueueBytes?: number;
  readonly flushIntervalMs?: number;
  readonly flushAtCount?: number;
  readonly flushAtBytes?: number;
  /** Upper bound of one envelope (Go side rejects above its own cap). */
  readonly maxBatchBytes?: number;
  /** Called at the start of each flush: collectors drain their aggregates into `push`. */
  readonly beforeFlush?: () => void;
};

export type BatcherStats = {
  queued: number;
  bytes: number;
  dropped: number;
  sentRecords: number;
  sentBatches: number;
  failedBatches: number;
  failedRecords: number;
};

export const ENVELOPE_VERSION = 1;

/** Room kept in every envelope for its wrapper (`{"v":…,"seq":…,"sentAtMs":…,"dropped":…,"records":[…]}`, < 110 bytes at any counter value). */
const ENVELOPE_RESERVE = 128;

/** UTF-8 byte length of a string, without allocating (`JSON.stringify` output: lone surrogates are already escaped). */
export function utf8Length(s: string): number {
  let n = s.length;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x80) {
      continue;
    }

    if (c < 0x800) {
      n += 1;
    } else if (
      c >= 0xd800 &&
      c <= 0xdbff &&
      i + 1 < s.length &&
      (s.charCodeAt(i + 1) & 0xfc00) === 0xdc00
    ) {
      n += 2; // a surrogate pair: two code units, four bytes
      i++;
    } else {
      n += 2;
    }
  }

  return n;
}

export class Batcher {
  readonly #o: Required<Omit<BatcherOptions, 'beforeFlush'>> & Pick<BatcherOptions, 'beforeFlush'>;
  #items: string[] = [];
  #sizes: number[] = [];
  #head = 0;
  #bytes = 0;
  #droppedPending = 0;
  #seq = 0;
  #timer: unknown;
  #soon: unknown;
  #inFlight: Promise<void> | undefined;
  #again = false;
  #failures = 0;
  #draining = false;
  /** The retained record waiting for a flush, and whether it has already failed once. */
  #retained: (Queued & { readonly retried: boolean }) | undefined;
  readonly #st: BatcherStats = {
    queued: 0,
    bytes: 0,
    dropped: 0,
    sentRecords: 0,
    sentBatches: 0,
    failedBatches: 0,
    failedRecords: 0,
  };

  constructor(opts: BatcherOptions) {
    this.#o = {
      maxQueueCount: 2000,
      maxQueueBytes: 512 * 1024,
      flushIntervalMs: 5000,
      flushAtCount: 200,
      flushAtBytes: 64 * 1024,
      maxBatchBytes: 128 * 1024,
      ...opts,
    };
  }

  get length(): number {
    return this.#items.length - this.#head;
  }

  push(record: QueuedRecord): void {
    const q = this.#serialize(record);
    if (q === undefined) {
      return;
    }

    const { s, size } = q;
    this.#items.push(s);
    this.#sizes.push(size);
    this.#bytes += size;
    while (this.length > this.#o.maxQueueCount || this.#bytes > this.#o.maxQueueBytes) {
      this.#dropOldest();
    }

    if (this.#draining) {
      return;
    } // pushed from beforeFlush: this flush takes it

    if (this.length >= this.#o.flushAtCount || this.#bytes >= this.#o.flushAtBytes) {
      this.#flushSoon();
    } else {
      this.markDirty();
    }
  }

  /**
   * Queues a record that one bad moment must not lose (the window's startup record): it is never evicted when the queue
   * overflows, it goes first in the next envelope, and if that envelope fails it goes once more with the flush after. One at
   * a time: a second call while one waits does nothing. Nothing at `off`.
   */
  pushRetained(record: QueuedRecord): void {
    if (this.#retained !== undefined) {
      return;
    }

    const q = this.#serialize(record);
    if (q === undefined) {
      return;
    }

    this.#retained = { ...q, retried: false };
    if (!this.#draining) {
      this.markDirty();
    }
  }

  /** Something (an aggregate) will need flushing: make sure the interval timer runs. Cheap when it already does. */
  markDirty(): void {
    if (this.#timer !== undefined || this.#o.level() === 'off') {
      return;
    }

    const delay = Math.min(this.#o.flushIntervalMs * 2 ** this.#failures, 60_000);
    this.#timer = this.#o.timers.setTimeout(() => {
      this.#timer = undefined;
      void this.flush('interval');
    }, delay);
  }

  /** Call when the effective level changes. Going `off` empties everything and cancels timers. */
  levelChanged(): void {
    if (this.#o.level() !== 'off') {
      return;
    }

    this.#droppedPending = 0;
    this.#items = [];
    this.#sizes = [];
    this.#head = 0;
    this.#bytes = 0;
    this.#again = false;
    this.#retained = undefined;
    this.#cancelTimers();
  }

  // oxlint-disable-next-line typescript/promise-function-async -- a flush asked for while one is in flight gets that batch's own promise, which an async function would wrap
  flush(_reason: FlushReason): Promise<void> {
    if (this.#inFlight) {
      this.#again = true;
      return this.#inFlight;
    }

    if (this.#o.level() === 'off') {
      return Promise.resolve();
    }

    this.#cancelTimers();
    this.#draining = true;
    try {
      this.#o.beforeFlush?.();
    } catch {
      /* a collector's drain must not stop the flush */
    } finally {
      this.#draining = false;
    }

    if (this.length === 0 && this.#droppedPending === 0 && this.#retained === undefined) {
      return Promise.resolve();
    }

    const parts: string[] = [];
    let bytes = 0; // records plus one separator each: at least the joined length
    // The retained record goes first; `pushRetained` admits only one that fits an empty envelope.
    const retained = this.#retained;
    this.#retained = undefined;
    if (retained !== undefined) {
      parts.push(retained.s);
      bytes += retained.size + 1;
    }

    while (this.length > 0) {
      const size = this.#sizes[this.#head];
      // `push` admits only records that fit an empty envelope, so the first one always goes.
      if (parts.length > 0 && bytes + size + 1 > this.#o.maxBatchBytes - ENVELOPE_RESERVE) {
        break;
      }

      parts.push(this.#items[this.#head]);
      bytes += size + 1;
      this.#bytes -= size;
      this.#head++;
    }

    const truncated = this.length > 0; // more than one envelope's worth: keep draining, one batch in flight at a time
    this.#compact();
    const dropped = this.#droppedPending;
    this.#droppedPending = 0;
    const payload = `{"v":${ENVELOPE_VERSION},"seq":${++this.#seq},"sentAtMs":${Math.round(this.#o.clock.now())},"dropped":${dropped},"records":[${parts.join(',')}]}`;

    const done = (ok: boolean) => {
      if (ok) {
        this.#failures = 0;
        this.#st.sentBatches++;
        this.#st.sentRecords += parts.length;
      } else {
        this.#failures = Math.min(this.#failures + 1, 4);
        this.#st.failedBatches++;
        // A retained record that has not failed before waits for the next flush; the rest of the batch is dropped.
        const retry =
          retained !== undefined &&
          !retained.retried &&
          this.#retained === undefined &&
          this.#o.level() !== 'off';
        if (retry) {
          this.#retained = { ...retained, retried: true };
        }

        this.#st.failedRecords += parts.length - (retry ? 1 : 0);
      }
    };

    let p: PromiseLike<unknown>;
    try {
      p = this.#o.ingest(payload);
    } catch {
      // One failure, through the same path as a rejection (backoff applies); what was thrown is not read.
      p = Promise.reject(new Error('ingest threw'));
    }

    this.#inFlight = Promise.resolve(p)
      .then(
        () => {
          done(true);
        },
        () => {
          done(false);
        },
      )
      .finally(() => {
        this.#inFlight = undefined;
        const again = this.#again;
        this.#again = false;
        if (this.#o.level() === 'off') {
          return; // switched off while in flight: no follow-up work
        }

        if (this.#failures === 0) {
          if (again || truncated || this.length >= this.#o.flushAtCount) {
            this.#flushSoon();
          } else if (this.length > 0 || this.#retained !== undefined) {
            this.markDirty();
          }

          return;
        }

        // After a failure, wait for the backed-off interval instead of firing the rest of the queue at a struggling host. A
        // size flush or an interval armed while the batch was in flight used the old delay: re-arm at the backed-off one.
        // `again` alone (an aggregate's interval fell due in flight, nothing queued) still needs that interval.
        const armed = this.#timer !== undefined || this.#soon !== undefined;
        this.#cancelTimers();
        if (again || armed || this.length > 0 || this.#retained !== undefined) {
          this.markDirty();
        }
      });
    return this.#inFlight;
  }

  /** Flush when the page is hidden or unloads (best effort: a pagehide flush may not complete). */
  attach(env: PageEnv): () => void {
    const offVis = env.on('document', 'visibilitychange', () => {
      if (!env.visible()) {
        void this.flush('hidden');
      }
    });
    const offHide = env.on('window', 'pagehide', () => {
      void this.flush('pagehide');
    });
    return () => {
      offVis();
      offHide();
    };
  }

  stats(): Readonly<BatcherStats> {
    const retained = this.#retained === undefined ? 0 : 1;
    return {
      ...this.#st,
      queued: this.length + retained,
      bytes: this.#bytes + (this.#retained?.size ?? 0),
    };
  }

  /**
   * Sends everything queued, one batch at a time, and settles once the batch in flight and every follow-up batch have
   * finished (a failed batch is dropped, as always; the rest still goes). For a final flush before `dispose`.
   */
  async drain(reason: FlushReason = 'manual'): Promise<void> {
    // Bounded: every flush takes at least one record off the bounded queue, and every other pass awaits one.
    let flushed = false; // at least one flush of our own, so `beforeFlush` drains the aggregates
    for (let i = 0; i < 2 * (this.#o.maxQueueCount + 2); i++) {
      if (this.#inFlight) {
        await this.#inFlight;
        continue;
      }

      if (
        this.#o.level() === 'off' ||
        (flushed && this.length === 0 && this.#droppedPending === 0 && this.#retained === undefined)
      ) {
        return;
      }

      flushed = true;
      await this.flush(reason);
    }
  }

  dispose(): void {
    this.#again = false;
    this.#cancelTimers();
  }

  /** The record serialized, or `undefined` (counted as dropped when it cannot fit an envelope) and nothing at `off`. */
  #serialize(record: QueuedRecord): Queued | undefined {
    if (this.#o.level() === 'off') {
      return undefined;
    }

    let s: string;
    try {
      s = JSON.stringify(record);
    } catch {
      return undefined;
    }

    const size = utf8Length(s);
    if (size > this.#o.maxBatchBytes - ENVELOPE_RESERVE) {
      // Cannot fit even an otherwise empty envelope.
      this.#drop(1);
      return undefined;
    }

    return { s, size };
  }

  #flushSoon(): void {
    if (this.#failures > 0) {
      this.markDirty(); // the last batch failed: a size flush waits for the backed-off interval too
      return;
    }

    if (this.#soon !== undefined) {
      return;
    }

    this.#soon = this.#o.timers.setTimeout(() => {
      this.#soon = undefined;
      void this.flush('size');
    }, 0);
  }

  #cancelTimers(): void {
    if (this.#timer !== undefined) {
      this.#o.timers.clearTimeout(this.#timer);
    }

    if (this.#soon !== undefined) {
      this.#o.timers.clearTimeout(this.#soon);
    }

    this.#timer = undefined;
    this.#soon = undefined;
  }

  #dropOldest(): void {
    this.#bytes -= this.#sizes[this.#head];
    this.#head++;
    this.#drop(1);
    this.#compact();
  }

  #drop(n: number): void {
    this.#droppedPending += n;
    this.#st.dropped += n;
  }

  #compact(): void {
    if (this.#head > 1024 && this.#head * 2 > this.#items.length) {
      this.#items = this.#items.slice(this.#head);
      this.#sizes = this.#sizes.slice(this.#head);
      this.#head = 0;
    } else if (this.#head === this.#items.length) {
      this.#items = [];
      this.#sizes = [];
      this.#head = 0;
    }
  }
}
