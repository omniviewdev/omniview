import { timeText } from '@omniviewdev/kit';
import { expect, it } from 'vitest';
import { sinceText } from './silentSentence';

it('says a near time as every other time in the window', () => {
  const now = Date.now();
  for (const days of [0, 1, 3, 6, 7, 40, 500]) {
    const at = now - days * 86_400_000;
    expect(sinceText(at)).toBe(timeText(at, 'near', { now }));
  }
});
