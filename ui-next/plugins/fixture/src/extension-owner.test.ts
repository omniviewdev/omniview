import { describe, expect, it } from 'vitest';
import { admit } from '@omniviewdev/runtime/ui/testing';
import { contributionV1 } from './entry-extension-owner';

// What the seam's extension pair relies on is that the host admits the owner's bundle; the pages it names are read by the seam's own steps, which fail by name when one is missing.
describe('the extension owner fixture\'s bundle', () => {
  it('is admitted by the host', () => {
    expect(admit({ contributionV1 })).toMatchObject({ ok: true });
  });
});
