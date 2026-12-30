import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';

/** How long each asking waits again for a connection that runs another operation, or a host that was asked too much. */
export const DELAYS: readonly number[] = [200, 600, 1800];

/** `call`, asked again while the host is busy: it runs one operation of a connection at a time, and another window may be at it. So is one whose answer is not the `final` one yet. */
export async function patient<T>(
  delays: readonly number[],
  call: () => Promise<T>,
  final: (answer: T) => boolean = () => true,
): Promise<T> {
  for (const delay of delays) {
    try {
      const answer = await call();
      if (final(answer)) {
        return answer;
      }
    } catch (error) {
      const { status } = parseAppError(error);
      if (status !== 503 && status !== 429) {
        throw error;
      }
    }

    await new Promise((resolve) => {
      setTimeout(resolve, delay);
    });
  }

  return call();
}
