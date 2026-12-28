import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { leavingWords } from '../cells';
import { CORPUS, derivedSections } from './derived.corpus';
import drawnBefore from './derived.golden.json';

describe('the host’s own view of an object', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-20T00:00:00Z'));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(CORPUS)(
    'draws the sections that the page drew before views: $name',
    ({ name, address, displayName, body, presentation }) => {
      // The tip of an object that is leaving says its time in the words of this machine.
      const leaving = leavingWords(Date.parse('2026-11-18T00:00:00Z'));
      expect(
        JSON.parse(
          JSON.stringify(derivedSections(address, displayName, body, presentation)).replaceAll(
            leaving,
            'Deleting since *',
          ),
        ),
      ).toEqual(drawnBefore[name as keyof typeof drawnBefore]);
    },
  );
});
