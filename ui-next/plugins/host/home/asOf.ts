import { timeText } from '@omniviewdev/kit';

/** When something was last so, as a person says it in a sentence: "today 6:04 PM", else the near time with its day. */
export function asOfWords(at: string | undefined, now: Date): string | undefined {
  const then = Date.parse(at ?? '');
  if (Number.isNaN(then)) {
    return undefined;
  }

  const words = timeText(then, 'near', { now: now.getTime() });
  return new Date(then).toDateString() === now.toDateString() ? `today ${words}` : words;
}
