import { useEffect } from 'react';

/** The pauses between one read and the next while something is missing: each twice the one before. */
const FIRST_MS = 2000;
const LONGEST_MS = 60_000;

/**
 * Reads again for as long as an answer is missing, while the page is drawn and the window is on screen. The caller's effect ends it as soon as nothing is missing, so that nothing runs then.
 * Answers the end of it.
 */
export function keepReading(
  read: () => Promise<unknown>,
  page: Pick<Document, 'hidden' | 'addEventListener' | 'removeEventListener'> = document,
): () => void {
  let pause = FIRST_MS;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let ended = false;
  const wait = (): void => {
    if (!ended && !page.hidden && timer === undefined) {
      timer = setTimeout(() => {
        pause = Math.min(pause * 2, LONGEST_MS);
        read()
          .catch(() => undefined)
          .finally(() => {
            timer = undefined;
            wait();
          });
      }, pause);
    }
  };

  page.addEventListener('visibilitychange', wait);
  wait();
  return () => {
    ended = true;
    clearTimeout(timer);
    page.removeEventListener('visibilitychange', wait);
  };
}

/** `keepReading` while `missing`. */
export function useReadAgain(missing: boolean, read: (() => Promise<unknown>) | undefined): void {
  useEffect(() => (missing && read !== undefined ? keepReading(read) : undefined), [missing, read]);
}
