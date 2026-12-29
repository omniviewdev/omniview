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
