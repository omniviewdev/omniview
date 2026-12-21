import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../shell';
import { activePageIn, type ActivePage } from '../../shell/core/context';
import { installDialog } from '../../shell/palette/testing';
import { acme, startedOn } from '../testing';
import * as context from './context';
import * as palette from './palette';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

// The readers of the page on screen, through the real window: the palette, the notices, the warm-up, the window's own frame, the filter button and the window's page context all ask the tab model's store for the page on screen, so that one switch of
// tab works it out once for the window, however many of them are attached. The plugin is invented (Acme).

installDialog();

const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() }];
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
    plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    session: { ...session, attach: (parts) => {
      tabs = parts.tabs as TabsStore;
      return session.attach(parts);
    } },
  };
  render(<PluginHost {...props} />);
  if (tabs === undefined || source === undefined) {
    throw new Error('Expected the tabs and the page context');
  }

  return { tabs, source };
}

/** What the model hands out as the page on screen: a frozen object of exactly these members. */
const isActivePage = (value: unknown): value is ActivePage =>
  typeof value === 'object' && value !== null && Object.keys(value).sort().join() === 'location,tab,tabId,visit';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the window\'s readers of the page on screen', () => {
  it('work it out once for a state of the tab model, and give the window\'s page context the object every other reader has', () => {
    const { tabs, source } = mount();
    const first = tabs.getSnapshot().active ?? '';
    act(() => {
      tabs.open({ route: { plugin: 'acme', contribution: 'gadgets', params: {} } }, { how: 'new' });
    });
    // Somebody listens to the record, as the window's pages and its agent surface do: its facts are worked out for every state.
    const stop = source.subscribe(() => undefined);

    const made: ActivePage[] = [];
    const freeze = Object.freeze;
    vi.spyOn(Object, 'freeze').mockImplementation(<T,>(value: T): Readonly<T> => {
      if (isActivePage(value)) {
        made.push(value);
      }

      return freeze(value);
    });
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
    expect(states).toBeGreaterThanOrEqual(2);
    // One answer for each state the model went through, however many readers there are, and the same object for all of them.
    expect(made).toHaveLength(states);
    expect(source.facts()?.active).toBe(activePageIn(tabs));
    expect(source.facts()?.active.tabId).toBe(tabs.getSnapshot().active);
    stop();
  });
});
