import { describe, expect, it } from 'vitest';
import { failureText, isRefused } from './failureText';

describe('a change whose question could not be shown', () => {
  const unshown = new Error('the question could not be shown');

  it('says so in a sentence, and is no refusal of the person', () => {
    expect(failureText('Couldn’t copy', unshown, 'Not copied')).toBe(
      'Couldn’t copy: the question could not be shown.',
    );
    expect(isRefused(unshown)).toBe(false);
  });
});
