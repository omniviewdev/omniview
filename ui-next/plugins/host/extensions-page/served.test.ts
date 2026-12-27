import { describe, expect, it } from 'vitest';
import { selectorKey } from './model';
import { servedWords } from './served';

const cog = { provider: 'acme', type: 'acme:cogs/cog' };
const all = { provider: 'acme', type: 'acme:cogs/*' };
const acme = (types: readonly string[], unread: readonly string[] = []) => ({ provider: 'acme', types, unread });
const said = (selector: typeof cog, ...catalogs: Parameters<typeof servedWords>[1]) => servedWords([selector], catalogs).get(selectorKey(selector));

describe('what open connections say of a type', () => {
  it('counts the connections of its provider alone', () => {
    const other = { provider: 'other', types: ['acme:cogs/cog'], unread: [] };
    expect(said(cog, acme(['acme:cogs/cogs']), acme([]), other)).toEqual({ none: true, words: 'In none of 2 open connections: acme:cogs/cog' });
    expect(said(cog, acme(['acme:cogs/cog']), acme([]), other)).toEqual({ none: false, words: 'In 1 of 2 open connections: acme:cogs/cog' });
    expect(said(all, acme(['acme:cogs/cogs']))).toEqual({ none: false, words: 'In 1 of 1 open connection: acme:cogs/*' });
  });

  it('names a provider that no open connection has', () => {
    expect(said({ ...cog, provider: 'acne' }, acme(['acme:cogs/cog']))).toEqual({ none: true, words: 'No open connection of acne: acme:cogs/cog' });
  });

  it('never says none of what is not known', () => {
    expect(said(cog)).toEqual({ none: false, words: 'No connection is open: acme:cogs/cog' });
    // On its way, or failed.
    expect(said(cog, acme([]), undefined)).toEqual({ none: false, words: 'Not known: acme:cogs/cog' });
    // The group of the type could not be read.
    expect(said(cog, acme([], ['acme:cogs/*']))).toEqual({ none: false, words: 'Not known: acme:cogs/cog' });
    expect(said(cog, acme([], ['acme:wheels/*']))?.none).toBe(true);
  });
});
