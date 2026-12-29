import { describe, expect, it } from 'vitest';
import { folded } from './folderNames';

// How the window compares names, as the host does (folderNames.ts).

describe('a name that is compared', () => {
  it('has one sigma, wherever the word ends, so that the start of a name finds it', () => {
    expect(folded('ΟΣΑ')).toContain(folded('ΟΣ'));
    expect(folded('Λόγος')).toBe(folded('ΛΌΓΟΣ'));
  });
});
