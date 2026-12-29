import { describe, expect, it } from 'vitest';
import { nameEms } from './nameWidth';

describe('the cautious width of a name', () => {
  it('weighs upper-case and wide characters more, and marks that take no room nothing', () => {
    expect(nameEms('W'.repeat(20))).toBeGreaterThan(nameEms('i'.repeat(34)));
    expect(nameEms('漢字')).toBeGreaterThanOrEqual(2 * nameEms('ab') * 0.9);
    expect(nameEms('🚀')).toBeGreaterThanOrEqual(1.2);
    expect(nameEms('e\u0301')).toBe(nameEms('e'));
  });

  it('gives every ASCII character of a code face the width of the code face', () => {
    expect(nameEms('il.', true)).toBeCloseTo(3 * 0.62);
  });
});
