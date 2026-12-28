import { act, cleanup, render } from '@testing-library/react';
import type { ReactNode } from 'react';
import type { PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { afterEach, describe, expect, it } from 'vitest';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { createTabsStore, type Route } from '../../../shell';
import { createTabContextStore } from '../../../shell/core/context';
import { boot } from '../../../shell/core/panel/testing';
import { DrawnPageContext, type DrawnPage } from '../../../shell/tabs/drawn';
import { acme } from '../../testing';
import {
  createPageContext,
  PageContextSourceContext,
  usePageContext,
  type PageContextSource,
  type UsePageContext,
} from '../context/context';
import type { PluginEntry } from '../../loader/pluginStore';

// What a page may write, through the hook and the place the page host draws it in (`DrawnPage`): the page the tab left is held on screen while the next one loads, and it must not write into the page the tab moved to.

const overview = (): PageV1 => ({ kind: 'overview' }) as unknown as PageV1;
const entry: PluginEntry = {
  id: 'acme',
  name: 'Acme',
  phase: 'ready',
  generation: 'first',
  contribution: acme({
    pages: {
      ...acme().pages,
      board: { kind: 'custom', scope: 'connection', title: 'Board', icon: 'box', Body: () => null },
      summary: overview(),
    },
  }),
};
const plugins = {
  getSnapshot: () => [entry] as readonly PluginEntry[],
  subscribe: () => () => undefined,
};
const route = (contribution: string): Route => ({
  plugin: 'acme',
  contribution,
  params: { connection: 'north' },
});
const focus = (id: string): SubjectV1 => ({
  kind: 'resource',
  route: { connection: 'north' },
  reference: { address: { provider: 'acme', authority: 'native', type: 'widgets', scope: [], id } },
});

function scene() {
  const tabs = createTabsStore({
    contributions: {
      describe: (next) => ({ title: next.contribution }),
      availability: () => ({ state: 'available' }),
    },
  });
  const parts = createTabContextStore();
  parts.attach(tabs);
  const source: PageContextSource = createPageContext({
    tabs,
    plugins,
    connections: undefined,
    scopes: undefined,
    parts,
    panel: boot().store,
    actions: () => undefined,
  });
  const open = (contribution: string) => {
    tabs.open({ route: route(contribution) }, { how: 'new' });
    return tabs.getSnapshot().active ?? '';
  };

  /** A page drawn for the place the tab is at now, as the page host draws one. */
  const draw = (
    id: string,
    children: ReactNode,
    location = tabs.getSnapshot().tabs[id].location,
  ): DrawnPage => {
    const drawn: DrawnPage = {
      id,
      location,
      current: () => tabs.getSnapshot().tabs[id]?.location.key === location.key,
    };
    render(
      <PageContextSourceContext value={source}>
        <DrawnPageContext value={drawn}>{children}</DrawnPageContext>
      </PageContextSourceContext>,
    );
    return drawn;
  };

  return { tabs, parts, source, open, draw };
}

function Probe({ into }: { readonly into: { current: UsePageContext | undefined } }) {
  into.current = usePageContext();
  return null;
}

afterEach(cleanup);

describe('usePageContext', () => {
  it('writes the focus of the page it is drawn in, and the record says it', () => {
    const w = scene();
    const tab = w.open('board');
    const page: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={page} />);
    expect(page.current?.context?.focus).toBeUndefined();
    act(() => {
      page.current?.setFocus(focus('a'));
    });
    expect(w.parts.get(tab)?.focus).toMatchObject({ reference: { address: { id: 'a' } } });
    expect(page.current?.context?.focus).toMatchObject({ reference: { address: { id: 'a' } } });
    act(() => {
      page.current?.setFocus(undefined);
    });
    expect(page.current?.context?.focus).toBeUndefined();
  });

  it('refuses the write of the page the tab left, and takes the write of the page it moved to', () => {
    const w = scene();
    const tab = w.open('board');
    const left = w.tabs.getSnapshot().tabs[tab].location;
    const held: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={held} />, left);
    // The tab goes to another page; the page host keeps the old one on screen while the new one loads.
    w.tabs.navigate(tab, { route: route('summary') });
    const staged: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={staged} />);
    act(() => {
      held.current?.setFocus(focus('late'));
    });
    expect(w.parts.get(tab)).toBeUndefined();
    act(() => {
      staged.current?.setFocus(focus('next'));
    });
    expect(w.parts.get(tab)?.focus).toMatchObject({ reference: { address: { id: 'next' } } });
  });

  it('refuses a write that is the first one of a page the tab has left', () => {
    const w = scene();
    const tab = w.open('board');
    const page: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={page} />);
    w.tabs.navigate(tab, { route: route('summary') });
    act(() => {
      page.current?.setFocus(focus('first and late'));
    });
    expect(w.parts.get(tab)).toBeUndefined();
  });

  it('refuses the first write of a page after the tab went to another page and came back, and takes the page drawn for the place it is at now', () => {
    const w = scene();
    const tab = w.open('board');
    const old: { current: UsePageContext | undefined } = { current: undefined };
    const drawn = w.draw(tab, <Probe into={old} />);
    w.tabs.navigate(tab, { route: route('summary') });
    w.tabs.back(tab);
    // The place is the same by its key and its generation, and another place by what the tab holds: the page drawn for the first one is not the page.
    const now = w.tabs.getSnapshot().tabs[tab].location;
    expect(now.key).toBe(drawn.location.key);
    expect(now.generation).toBe(drawn.location.generation);
    act(() => {
      old.current?.setFocus(focus('late'));
    });
    expect(w.parts.get(tab)).toBeUndefined();
    const fresh: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={fresh} />);
    act(() => {
      fresh.current?.setFocus(focus('now'));
    });
    expect(w.parts.get(tab)?.focus).toMatchObject({ reference: { address: { id: 'now' } } });
  });

  it('refuses the first write of a page after its tab was closed and reopened', () => {
    const w = scene();
    const tab = w.open('board');
    const old: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={old} />);
    w.tabs.close(tab);
    w.tabs.reopen();
    expect(w.tabs.getSnapshot().tabs[tab]).toBeDefined();
    act(() => {
      old.current?.setFocus(focus('late'));
    });
    expect(w.parts.get(tab)).toBeUndefined();
    const fresh: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(tab, <Probe into={fresh} />);
    act(() => {
      fresh.current?.setFocus(focus('now'));
    });
    expect(w.parts.get(tab)?.focus).toMatchObject({ reference: { address: { id: 'now' } } });
  });

  it('writes the entry of its own tab when that tab is in the background', () => {
    const w = scene();
    const first = w.open('board');
    const page: { current: UsePageContext | undefined } = { current: undefined };
    w.draw(first, <Probe into={page} />);
    const second = w.open('summary');
    act(() => {
      page.current?.setFocus(focus('background'));
    });
    expect(w.parts.get(first)?.focus).toBeDefined();
    expect(w.parts.get(second)).toBeUndefined();
  });
});
