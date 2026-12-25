import { describe, expect, it } from 'vitest';
import { standingOf } from './model';

describe('what is said of a source', () => {
  // Neutral: a source that was not read since Omniview started has nothing to tell a person.
  it('marks a source that was not read yet as neutral', () => {
    expect(standingOf({ health: undefined, signsIn: true, tested: undefined, savedUntested: false, signInMissing: false })).toEqual({ role: 'stopped', word: 'Not read yet' });
  });
});
