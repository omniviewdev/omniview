import { describe, expect, it } from 'vitest';
import { isChipTone } from './tones';

describe('isChipTone', () => {
  it('knows the six tones and nothing a plugin could name that an object has as its own', () => {
    for (const tone of ['success', 'warning', 'error', 'info', 'muted', 'neutral']) {
      expect(isChipTone(tone), tone).toBe(true);
    }

    for (const name of [
      '',
      'Success',
      'danger',
      'purple',
      'constructor',
      'toString',
      '__proto__',
      'hasOwnProperty',
    ]) {
      expect(isChipTone(name), name).toBe(false);
    }
  });
});
