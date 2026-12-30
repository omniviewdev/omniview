import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../shell';
import { activePageIn } from '../../shell/core/context';
import type * as Active from '../../shell/core/context/active';
import { activePageOf } from '../../shell/core/context/active';
import { installDialog } from '../../shell/palette/testing';
import { acme, startedOn } from '../testing';
import * as context from './context/context';
import * as palette from './palette/palette';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';
// Parts the window reads for later, which no test here waits for. Read first, so that the file does not end in the middle of one.
import './pages/Held';
import './schemaPages/list';
import '../../shell/stripLists';

// The readers of the page on screen, through the real window: the palette, the notices, the warm-up, the window's own frame, the filter button and the window's page context all ask the tab model's store for the page on screen, so that one switch of
// tab works it out once for the window, however many of them are attached. The plugin is invented (Acme).

// The reader's own computation, counted: the real function, called through a spy.
vi.mock('../../shell/core/context/active', async (importOriginal) => {
  const real = await importOriginal<typeof Active>();
  return { ...real, activePageOf: vi.fn(real.activePageOf) };
});

installDialog();

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const noShells = Object.freeze([]);

function mount() {
  let tabs: TabsStore | undefined;
  let source: context.PageContextSource | undefined;
  const made = context.createPageContext;
  vi.spyOn(context, 'createPageContext').mockImplementation((deps) => {
    source = made(deps);
    return source;
  });
  const session = startedOn(entries);
  if (session === undefined) {
    throw new Error('Expected a session');
  }

  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    session: {
      ...session,
      attach: (parts) => {
        tabs = parts.tabs as TabsStore;
        return session.attach(parts);
      },
    },
  };
  render(<PluginHost {...props} />);
  if (tabs === undefined || source === undefined) {
    throw new Error('Expected the tabs and the page context');
  }

  return { tabs, source };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("the window's readers of the page on screen", () => {
  it('work it out once for each state of the tab model, however many readers are attached', () => {
    const { tabs, source } = mount();
    const first = tabs.getSnapshot().active ?? '';
    act(() => {
      tabs.open({ route: { plugin: 'acme', contribution: 'gadgets', params: {} } }, { how: 'new' });
    });
    // Somebody listens to the record, as the window's pages and its agent surface do: its facts are worked out for every state.
    const stop = source.subscribe(() => undefined);

    vi.mocked(activePageOf).mockClear();
    let states = 0;
    const stopCounting = tabs.subscribe(() => {
      states += 1;
    });
    act(() => {
      tabs.activate(first);
    });
    act(() => {
      tabs.activate(tabs.getSnapshot().order[1] ?? '');
    });

    stopCounting();
    stop();
    expect(states).toBeGreaterThanOrEqual(2);
    expect(vi.mocked(activePageOf)).toHaveBeenCalledTimes(states);
  });

  it("give the window's page context the object every other reader has", () => {
    const { tabs, source } = mount();
    const first = tabs.getSnapshot().active ?? '';
    act(() => {
      tabs.open({ route: { plugin: 'acme', contribution: 'gadgets', params: {} } }, { how: 'new' });
    });
    act(() => {
      tabs.activate(first);
    });

    expect(source.facts()?.active).toBe(activePageIn(tabs));
    expect(source.facts()?.active.tabId).toBe(first);
  });
});
