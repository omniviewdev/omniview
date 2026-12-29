/** How long a call may be out: a call that never answers must not stop every later one. */
export const READ_LIMIT_MS = 30_000;

/** `call`, given up as failed when the host does not answer it in time. */
export async function withLimit(call: PromiseLike<unknown>): Promise<void> {
  const { promise, resolve, reject } = Promise.withResolvers<void>();
  const timer = setTimeout(() => {
    reject(new Error('The host did not answer.'));
  }, READ_LIMIT_MS);
  call.then(
    () => {
      clearTimeout(timer);
      resolve();
    },
    (error: unknown) => {
      clearTimeout(timer);
      reject(error);
    },
  );
  await promise;
}

/**
 * Reads until what is shown is of the latest change: one read at a time, however many changes arrive while it is out. A read that fails, or takes too long, is given to `failed`; `read` says by `current` whether its
 * answer is still wanted.
 */
export function reading(
  read: (current: () => boolean) => Promise<void>,
  failed: (error: unknown) => void = () => undefined,
): () => Promise<void> {
  let busy = false;
  let again = false;
  let turn = 0;
  const currentAt = (mine: number) => (): boolean => mine === turn;
  return async () => {
    again = true;
    if (busy) {
      return;
    }

    busy = true;
    while (again) {
      again = false;
      turn += 1;
      try {
        await withLimit(read(currentAt(turn)));
      } catch (error) {
        // An answer that comes after all is of a turn that is over.
        turn += 1;
        failed(error);
      }
    }

    busy = false;
  };
}
