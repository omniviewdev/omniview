// Minimal W3C Trace Context (https://www.w3.org/TR/trace-context/) without OpenTelemetry, plus an active-context stack.
//
// Why no OTel JS: ui-next needs traceparent generation, a parent for binding calls and nothing else in the page; the OTel
// SDK (legacy ui/) costs ~60 KB min and a SimpleSpanProcessor per span. Spans are plain records handed to the host hub,
// which owns OTLP conversion (contract principle 1).

export type TraceContext = {
  readonly traceId: string; // 32 lowercase hex, not all zero
  readonly spanId: string; // 16 lowercase hex, not all zero
  readonly sampled: boolean;
};

export type RandomBytes = (out: Uint8Array) => void;

const defaultRandom: RandomBytes = (out) => {
  const c = (globalThis as { crypto?: { getRandomValues?: (a: Uint8Array) => void } }).crypto;
  if (c?.getRandomValues) {
    c.getRandomValues(out);
    return;
  }

  for (let i = 0; i < out.length; i++) {
    out[i] = (Math.random() * 256) | 0;
  }
};

const HEX: string[] = [];
for (let i = 0; i < 256; i++) {
  HEX.push(i.toString(16).padStart(2, '0'));
}

export class IdGenerator {
  readonly #random: RandomBytes;
  // crypto.getRandomValues costs ~1.5-2 us per call in V8 whatever the size, so draw 4 KiB at a time (256 trace ids).
  readonly #pool = new Uint8Array(4096);
  #pos = 4096;

  constructor(random: RandomBytes = defaultRandom) {
    this.#random = random;
  }

  traceId(): string {
    return this.#hex(16);
  }

  spanId(): string {
    return this.#hex(8);
  }

  #hex(n: number): string {
    for (;;) {
      if (this.#pos + n > this.#pool.length) {
        this.#random(this.#pool);
        this.#pos = 0;
      }

      const start = this.#pos;
      this.#pos += n;
      let s = '';
      let zero = true;
      for (let i = start; i < start + n; i++) {
        const b = this.#pool[i];
        if (b !== 0) {
          zero = false;
        }

        s += HEX[b];
      }

      if (!zero) {
        return s;
      }
    }
  }
}

export function formatTraceparent(ctx: TraceContext): string {
  return `00-${ctx.traceId}-${ctx.spanId}-${ctx.sampled ? '01' : '00'}`;
}

const HEX_RE = /^[0-9a-f]+$/;
const ZERO_TRACE = '0'.repeat(32);
const ZERO_SPAN = '0'.repeat(16);

/** Parses a traceparent header. Returns undefined for anything the spec says to ignore. */
export function parseTraceparent(header: unknown): TraceContext | undefined {
  if (typeof header !== 'string') {
    return undefined;
  }

  const value = header.trim();
  if (value.length < 55) {
    return undefined;
  }

  const parts = value.split('-');
  if (parts.length < 4) {
    return undefined;
  }

  const [version, traceId, spanId, flags] = parts;
  if (version.length !== 2 || !HEX_RE.test(version) || version === 'ff') {
    return undefined;
  }

  // Version 00 has exactly four fields; a higher version may append fields (spec 3.2.4), which we ignore.
  if (version === '00' && parts.length !== 4) {
    return undefined;
  }

  if (traceId.length !== 32 || !HEX_RE.test(traceId) || traceId === ZERO_TRACE) {
    return undefined;
  }

  if (spanId.length !== 16 || !HEX_RE.test(spanId) || spanId === ZERO_SPAN) {
    return undefined;
  }

  if (flags.length !== 2 || !HEX_RE.test(flags)) {
    return undefined;
  }

  return { traceId, spanId, sampled: (parseInt(flags, 16) & 1) === 1 };
}

/**
 * The active context of the page. Two layers:
 *  - an explicit stack (`with`) for code that runs synchronously inside a span;
 *  - an *ambient* context with a deadline, set by an input event. React runs the effects an interaction causes after the
 *    event handler has returned (setState → commit → effect → binding call), so a synchronous stack alone would never
 *    parent those calls. While the ambient window is open, calls with no explicit parent join the interaction's trace.
 *    A background poll that happens to fire inside the window is mis-parented; we accept that (it is marked
 *    `omniview.trace.propagation=ambient` so analysis can discount it).
 */
export class ContextManager {
  readonly #stack: TraceContext[] = [];
  #ambient: TraceContext | undefined;
  #ambientUntil = 0;
  readonly #now: () => number;

  constructor(now: () => number) {
    this.#now = now;
  }

  /** The innermost explicit context, else the ambient one while it lasts. */
  active(): { ctx: TraceContext; via: 'stack' | 'ambient' } | undefined {
    const top = this.#stack[this.#stack.length - 1];
    if (top) {
      return { ctx: top, via: 'stack' };
    }

    if (this.#ambient && this.#now() < this.#ambientUntil) {
      return { ctx: this.#ambient, via: 'ambient' };
    }

    this.#ambient = undefined;
    return undefined;
  }

  with<R>(ctx: TraceContext, fn: () => R): R {
    this.#stack.push(ctx);
    try {
      return fn();
    } finally {
      this.#stack.pop();
    }
  }

  /** Returns a function that runs `fn` with the context active now (for callbacks crossing an async gap). */
  bind<A extends unknown[], R>(fn: (...args: A) => R): (...args: A) => R {
    const captured = this.active()?.ctx;
    if (!captured) {
      return fn;
    }

    return (...args: A) => this.with(captured, () => fn(...args));
  }

  setAmbient(ctx: TraceContext, forMs: number): void {
    this.#ambient = ctx;
    this.#ambientUntil = this.#now() + forMs;
  }

  clearAmbient(ctx?: TraceContext): void {
    if (!ctx || this.#ambient === ctx) {
      this.#ambient = undefined;
    }
  }

  depth(): number {
    return this.#stack.length;
  }
}

/** Head sampler for new roots. `ratio` 1 keeps every trace locally; the relay's tail sampler decides what is uploaded. */
export function ratioSampler(ratio: number, random: () => number = Math.random): () => boolean {
  if (ratio >= 1) {
    return () => true;
  }

  if (ratio <= 0) {
    return () => false;
  }

  return () => random() < ratio;
}
