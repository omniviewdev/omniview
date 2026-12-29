import { describe, expect, it } from 'vitest';
import { shownLinks } from './fold';

describe('shownLinks', () => {
  it('shows every linked fact while the line holds them all, or has no width', () => {
    expect(shownLinks([60], [60, 60], 180)).toBe(2);
    expect(shownLinks([60], [60, 60], 0)).toBe(2);
  });

  it('cuts the facts that only say before it folds a link', () => {
    expect(shownLinks([200], [60, 60], 170)).toBe(2);
  });

  it('shows every link where they fit once the plain facts give way, with no room held for +n', () => {
    expect(shownLinks([200], [40, 40, 40], 170)).toBe(3);
  });

  it('folds from the last, holding the room of the +n button', () => {
    expect(shownLinks([40], [60, 60, 60], 200)).toBe(1);
  });
});
