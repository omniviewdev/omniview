import { describe, expect, it } from 'vitest';
import { admit } from '../../contract/admit';
import { contributionV1 } from './entry-extension-owner';

describe('the extension owner fixture\'s bundle', () => {
  it('is admitted by the host: a list of things, the detail page of one, the overview of a connection, two custom pages (the board, read in a connection, and the lobby, read in none), the list of tasks the commands are for, and the local ID of its sidebar outlet', () => {
    expect(admit({ contributionV1 })).toMatchObject({ ok: true });
    expect(contributionV1.home).toBe('things');
    expect(Object.entries(contributionV1.pages).map(([id, page]) => [id, page.kind])).toEqual([
      ['things', 'list'],
      ['thing', 'detail'],
      ['overview', 'overview'],
      ['board', 'custom'],
      ['lobby', 'custom'],
      ['tasks', 'list'],
    ]);
    expect(contributionV1.sidebar.outlet).toBe('sidebar');
  });
});
