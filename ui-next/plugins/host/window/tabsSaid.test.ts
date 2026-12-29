import { describe, expect, it } from 'vitest';
import { boot, stackPage } from '../../../shell/core/tabs/testing';
import { sayNewTabs } from './tabsSaid';

const on = (page: string, name?: string) =>
  stackPage(page, { connection: 'one', ...(name === undefined ? {} : { name }) });

describe('what is said of a new tab', () => {
  it('says once why a page opened beside a pin or an edit, and not again while that tab is used', () => {
    const h = boot({ home: false });
    const first = h.open(on('service', 'checkout'));
    const said: string[] = [];
    sayNewTabs(h.store, (words) => said.push(words));

    h.store.pin(first);
    const beside = h.open(on('nodes'));
    h.store.activate(first);
    h.open(on('jobs'));
    expect(said).toEqual(['checkout is pinned. Nodes opened beside it']);

    h.store.setUnsaved(beside, true);
    h.open(on('routes'));
    expect(said.slice(1)).toEqual(['Your edit to Jobs stays in its tab. Routes opened beside it']);
  });

  it('says a tab that opens behind, and nothing of one that is shown', () => {
    const h = boot({ home: false });
    h.open(on('nodes'));
    const said: string[] = [];
    sayNewTabs(h.store, (words) => said.push(words));
    h.open(on('jobs'), { how: 'new' });
    h.open(on('routes'), { how: 'background' });
    expect(said).toEqual(['Routes opened in a new tab']);
  });
});
