import { classOf } from '../errors/failureClass';
import { parseAppError } from '../errors/parseAppError';
import { openSourceDenial } from './failure';

/** The views whose own open again was given up, with why: the registry asks for them later. An open that was never answered is its attempt's. */
export const lostOpens = new WeakMap<object, unknown>();

const WAITS = [100, 200, 400, 800, 1600, 3200, 5000, 5000];
/** A source that cannot be reached is asked for about 3 s, and a host that is busy for about 16 s: a place comes free by itself. */
const UNREACHED = 5;

/** The wait before asking the host again, longer for each time in a row that it could not answer: `failures` counts those before this one. */
export const backoff = (failures: number): number => WAITS[Math.min(failures, UNREACHED - 1)]!;

/** Whether the host may answer the same request later: it is busy, or cannot reach what was asked for now. Any other refusal is its verdict on the request. */
export function mayPass(error: unknown): boolean {
  const { code, class: kind } = parseAppError(error);
  return kind === 'busy' || code === 'UNAVAILABLE';
}

/** The wait before asking a busy host again, the `attempt`th time in a row from 0: up to a quarter less at random, so that what was refused together is not asked together. Nothing when it has been busy for long enough to tell the reader. */
export const busyWait = (attempt: number): number | undefined => {
  const wait = WAITS[attempt];
  return wait && wait * (1 - Math.random() / 4);
};

/**
 * Whether a read that was refused may be answered later, when nobody has asked for anything else: it is no denial, and no request that can never be answered. The class is the one that the reader is told: a refusal that
 * names none has that of its code.
 */
export function mayAnswerLater(error: unknown): boolean {
  const problem = parseAppError(error);
  const kind = problem.class ?? classOf(problem.code ?? '');
  return !openSourceDenial(error) && kind !== 'denied' && kind !== 'invalid';
}

/**
 * The wait before such a read is asked for again, after `asks` of them: 5, 10, 20, 40 and then 60 s, each up to a quarter longer at random, which are the host's own for a source that it opens again. `returned`: the
 * server has just answered again, and the wait is 1 to 2 s, so that the reads of a window do not all ask at once.
 */
export const askWait = (asks: number, returned?: boolean): number =>
  Math.min(returned ? 1000 : 5000 * 2 ** asks, 60_000) * (1 + Math.random() / (returned ? 1 : 4));

/**
 * How long a view waits before it asks the host to open it again by itself, after the refusal that `error` is, the `attempt`th in a row from 0. Nothing when asking again does not help, or has not helped for long enough: the
 * reader is told then. `gone` says that the host lost the view it had just opened. It is the one rule for every view: the first open, and an open again after a reconnect.
 */
export function retryWait(error: unknown, attempt: number, gone = false): number | undefined {
  if (parseAppError(error).class === 'busy') return busyWait(attempt);
  return attempt < UNREACHED && (gone || mayPass(error)) ? WAITS[attempt] : undefined;
}

/** Opens a view, and asks again while the host is busy, until `signal` says that nobody wants the view. */
export async function openWhenFree<T>(open: () => Promise<T>, signal: AbortSignal): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      return await open();
    } catch (error) {
      const wait = parseAppError(error).class === 'busy' ? busyWait(attempt) : undefined;
      if (wait === undefined || signal.aborted) throw error;
      // The runtime targets ES2020, which does not have Promise.withResolvers.
      await new Promise<void>((resolve) => {
        setTimeout(resolve, wait);
      });
      if (signal.aborted) throw error;
    }
  }
}
