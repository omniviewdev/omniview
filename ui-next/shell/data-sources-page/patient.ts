import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';

/** How long each asking waits again for a connection that runs another operation, or a host that was asked too much. */
export const DELAYS: readonly number[] = [200, 600, 1800];

/** `call`, asked again while the host is busy: it runs one operation of a connection at a time, and another window may be at it. */
export async function patient<T>(delays: readonly number[], call: () => Promise<T>): Promise<T> {
  for (const delay of delays) {
    try {
      return await call();
    } catch (error) {
      const { status } = parseAppError(error);
      if (status !== 503 && status !== 429) {
        throw error;
      }

      await new Promise((resolve) => {
        setTimeout(resolve, delay);
      });
    }
  }

  return call();
}
