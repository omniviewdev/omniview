import type { ContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Route, TabId } from '../../shell';
import { acme, answering, startedOn, widgetPage } from '../testing';
import { routeKey } from './context/contributions';
import * as palette from './palette/palette';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// The frames the window's pages published (what a tab and the palette say of a page), through the real window: a frame stays only while a tab is open at its route. What a person reads of a connection must survive its frame, because
// the window learned the connection's name from the lane the frame held.

type Made = Parameters<typeof palette.createHostPalette>[0];

/** What the window handed its palette: the tab model, the frames its pages published, and the contributions that describe a route. The palette is given all three by the host. */
type Palette = Made & { readonly frames: NonNullable<Made['frames']> };

const KEY = 'north-57a082bd74';
const NAME = 'north';

/** A list page whose lane names the connection `north`, with the connection key the route carries or without one. */
const named = (crumb: string) => (context: ContextV1) => {
  const view = answering([], crumb)(context);
  return {
    ...view,
    frame: { ...view.frame, scope: [{ label: 'Connection', icon: 'server' as const, text: NAME }] },
  };
};

const widgets = (): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    sidebar: {
      label: 'Acme navigation',
      title: 'Acme',
      nodes: [
        {
          id: 'group',
          label: 'Group',
          icon: 'layers',
          children: [
            { id: 'widgets', label: 'Widgets', icon: 'box' },
            { id: 'gadgets', label: 'Gadgets', icon: 'box' },
          ],
        },
      ],
    },
    pages: {
      ...acme().pages,
      widgets: widgetPage('Widgets', named('Widgets')),
      gadgets: widgetPage('Gadgets', named('Gadgets')),
    },
  }),
});

const gizmos = (): PluginEntry => ({
  id: 'gizmo',
  name: 'Gizmo plugin',
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'Gizmo', accent: 'blue' },
    pages: { widgets: widgetPage('Gizmos', answering([], 'Gizmos')) },
  }),
});

function open(entries: readonly PluginEntry[]) {
  const create = palette.createHostPalette;
  const made: Made[] = [];
  vi.spyOn(palette, 'createHostPalette').mockImplementation((deps) => {
    made.push(deps);
    return create(deps);
  });
  const source = { getSnapshot: () => entries, subscribe: () => () => undefined };
  render(
    <PluginHost
      plugins={source}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      session={startedOn(entries)}
    />,
  );
  const deps = made[0];
  if (deps?.frames === undefined) {
    throw new Error('the window made no palette of frames');
  }

  return { ...deps, frames: deps.frames };
}

const at = (contribution: string, connection?: string): Route => ({
  plugin: 'acme',
  contribution,
  params: connection === undefined ? {} : { connection },
});

/** The tab the call opened, in the tab model the shell draws. */
function openTab(deps: Palette, route: Route, how: 'new' | 'background' = 'new'): TabId {
  let id: TabId | undefined;
  act(() => {
    const result = deps.tabs.open({ route }, { how });
    if (result.status === 'done') {
      id = result.id;
    }
  });
  if (id === undefined) {
    throw new Error('the tab did not open');
  }

  return id;
}

const frameAt = (deps: Palette, route: Route) => deps.frames.get(routeKey(route));

/** Resolves once the page at `route` has published its frame. */
const published = async (deps: Palette, route: Route): Promise<void> => {
  await waitFor(() => {
    expect(frameAt(deps, route)).toBeDefined();
  });
};

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (what a modal does in a real engine is the shell's probes').
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("the frames of the window's pages", () => {
  it('drops the frame of a route when the only tab at it closes', async () => {
    const deps = open([widgets()]);
    const route = at('gadgets', KEY);
    const id = openTab(deps, route);
    await published(deps, route);

    act(() => {
      deps.tabs.close(id);
    });

    expect(frameAt(deps, route)).toBeUndefined();
  });

  it('keeps the frame of a route while another tab is at it, and drops it with the last', async () => {
    const deps = open([widgets()]);
    const route = at('gadgets', KEY);
    const first = openTab(deps, route);
    const second = openTab(deps, route);
    expect(second).not.toBe(first);
    await published(deps, route);

    act(() => {
      deps.tabs.close(first);
    });
    expect(frameAt(deps, route)).toBeDefined();

    act(() => {
      deps.tabs.close(second);
    });
    expect(frameAt(deps, route)).toBeUndefined();
  });

  it('drops the frame of the route a tab left, and keeps the one it went to', async () => {
    const deps = open([widgets()]);
    const from = at('gadgets', KEY);
    const to = at('widgets', KEY);
    const id = openTab(deps, from);
    await published(deps, from);

    act(() => {
      deps.tabs.navigate(id, { route: to });
    });

    expect(frameAt(deps, from)).toBeUndefined();
    await published(deps, to);
  });

  it('drops the frame of the route of a background tab that closes, and keeps the one of the tab on screen', async () => {
    const deps = open([widgets()]);
    const shown = at('gadgets', KEY);
    const behind = at('widgets', KEY);
    const original = openTab(deps, shown);
    const hidden = openTab(deps, behind, 'background');
    await published(deps, shown);
    act(() => {
      deps.tabs.activate(hidden);
    });
    await published(deps, behind);
    // The tab that was on screen is on screen again, and the one that closes is a background tab.
    act(() => {
      deps.tabs.activate(original);
    });
    expect(deps.tabs.getSnapshot().active).toBe(original);
    act(() => {
      deps.tabs.close(hidden);
    });

    expect(frameAt(deps, behind)).toBeUndefined();
    expect(frameAt(deps, shown)).toBeDefined();
  });

  it('publishes the frame again when a closed tab is reopened', async () => {
    const deps = open([widgets()]);
    const route = at('gadgets', KEY);
    const id = openTab(deps, route);
    await published(deps, route);
    act(() => {
      deps.tabs.close(id);
    });
    expect(frameAt(deps, route)).toBeUndefined();

    act(() => {
      deps.tabs.reopen();
    });
    await published(deps, route);
  });

  it('tells the listeners of the frames once for a close that drops one, and not at all for a change of the strip that drops none', async () => {
    const deps = open([widgets()]);
    const route = at('gadgets', KEY);
    const id = openTab(deps, route);
    await published(deps, route);
    const told = vi.fn();
    const stop = deps.frames.subscribe(told);

    act(() => {
      deps.tabs.pin(id, true);
    });
    expect(told).not.toHaveBeenCalled();

    act(() => {
      deps.tabs.close(id);
    });
    expect(told).toHaveBeenCalledTimes(1);
    stop();
  });
});

describe('what a person reads of a connection once its frame went', () => {
  it('says the name of a route no tab is at: the tab model describes it as it did, and the key is nowhere', async () => {
    const deps = open([widgets()]);
    const route = at('gadgets', KEY);
    const id = openTab(deps, route);
    await published(deps, route);
    expect(deps.contributions.describe(route)?.scope).toEqual({ id: KEY, label: NAME });

    act(() => {
      deps.tabs.close(id);
    });

    expect(frameAt(deps, route)).toBeUndefined();
    expect(deps.contributions.describe(route)?.scope).toEqual({ id: KEY, label: NAME });
  });

  /** The window with a tab of `gizmo` on screen, none of `acme`, and the palette open on `gadgets`, a page of `acme`. */
  async function searched(route: Route) {
    const user = userEvent.setup();
    const deps = open([widgets(), gizmos()]);
    const id = openTab(deps, route);
    await published(deps, route);
    act(() => {
      deps.tabs.open(
        { route: { plugin: 'gizmo', contribution: 'widgets', params: {} } },
        { how: 'new' },
      );
      deps.tabs.close(id);
      deps.tabs.close('started');
    });
    expect(frameAt(deps, route)).toBeUndefined();
    await user.click(screen.getByRole('button', { name: /^Search/ }));
    await user.keyboard('{Backspace}gadgets');
    return deps;
  }

  it("says no connection in the palette's row for a page of a plugin whose last tab is closed: where it was is not remembered", async () => {
    await searched(at('gadgets', KEY));
    await screen.findByRole('option', { name: 'Page: Gadgets, Group' });
    expect(screen.getByRole('dialog').textContent).not.toContain(NAME);
  });

  it("says no connection for a route that carries no key: a row says where it goes, the plugin's connection then, and the lane of a page that left does not say which that is", async () => {
    await searched(at('gadgets'));

    await screen.findByRole('option', { name: 'Page: Gadgets, Group' });
    expect(screen.getByRole('dialog').textContent).not.toContain(NAME);
  });
});
