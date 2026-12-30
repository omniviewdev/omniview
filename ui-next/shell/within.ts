import { errorMessage } from './core/values';

/** How long the host may take over a call: as long as the kit waits for a read before it says that nothing is known. */
export const PATIENCE_MS = 5_000;

/** What `within` fails with where the answer is late, unless it is given a failure of its own. */
export class Late extends Error {}

/** `call`, or `late` as a failure once it took too long. What comes of it later is not waited for. */
export async function within<T>(
  call: Promise<T>,
  late: string | Error = 'The host did not answer.',
  limit = PATIENCE_MS,
): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const over = new Promise<never>((_, fail) => {
    timer = setTimeout(() => {
      fail(typeof late === 'string' ? new Late(late) : late);
    }, limit);
  });
  try {
    return await Promise.race([call, over]);
  } finally {
    clearTimeout(timer);
  }
}

/** What `work` answers, or `undefined` where it has not after `limit` ms. A failure within the limit is thrown; what comes after it is not taken. */
export async function atMost<T>(work: PromiseLike<T>, limit: number): Promise<T | undefined> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<undefined>((resolve) => {
    timer = setTimeout(resolve, limit, undefined);
  });
  try {
    return await Promise.race([work, late]);
  } finally {
    clearTimeout(timer);
  }
}

/** A stored document as its place answered, or why it did not. */
export type StoredText =
  | { readonly ok: true; readonly text: string | undefined }
  | { readonly ok: false; readonly why: string };

/** The place's answer, or why there is none within the deadline. A place that throws, rejects or never answers is the same to the window. */
export async function readWithin(
  storage: { readonly read: () => Promise<string | undefined> },
  deadline: number,
): Promise<StoredText> {
  try {
    const answer = await atMost(
      Promise.resolve()
        .then(storage.read)
        .then((text): StoredText => ({ ok: true, text })),
      deadline,
    );
    return answer ?? { ok: false, why: `it did not answer in ${String(deadline)} ms` };
  } catch (error) {
    return { ok: false, why: errorMessage(error) };
  }
}
