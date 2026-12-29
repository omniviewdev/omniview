import { act, cleanup, render } from '@testing-library/react';
import { useLayoutEffect } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageV1, ListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../../shell';
import type { PageContextV1 } from '../../shell/core/context';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { usePageContext, type UsePageContext } from './context/context';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// The window's page context through the real host: a plugin's pages draw inside the window's provider, ask for the record and say what they are focused on, and the window keeps what a page of a tab that is not on screen says in that tab's own entry. The plugin is invented (Acme).

/** What each draw of the list page was given. */
const seenByList: Array<PageContextV1 | undefined> = [];
const board: { current: UsePageContext | undefined } = { current: undefined };

function Board() {
  board.current = usePageContext();
  return <section aria-label="Board" />;
}

const boardPage: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Board',
  icon: 'box',
  Body: Board,
};

const focused: SubjectV1 = {
  kind: 'resource',
  route: { connection: 'north' },
  reference: {
    address: { provider: 'acme', authority: 'native', type: 'widgets', scope: [], id: 'w' },
  },
};
const eager: { current: UsePageContext | undefined } = { current: undefined };

/** A page that says what it is focused on as soon as it is drawn, in its first layout effect: before the window's own effects have run. */
function Eager() {
  const page = usePageContext();
  eager.current = page;
  const { setFocus } = page;
  useLayoutEffect(() => {
    setFocus(focused);
  }, [setFocus]);
  return <section aria-label="Eager" />;
}

const eagerPage: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Eager',
  icon: 'box',
  Body: Eager,
};

const listPage = (): ListPageV1<Widget> => {
  const base = widgetPage('Widgets', answering(WIDGETS));
  return {
    ...base,
    usePage: (context) => {
      seenByList.push(usePageContext().context);
      return base.usePage(context);
    },
  };
};

const entry: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    pages: { ...acme().pages, widgets: listPage(), board: boardPage, eager: eagerPage },
    home: 'widgets',
  }),
};
const entries: readonly PluginEntry[] = [entry];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
// One snapshot for every read, as a store gives: a new array on each read would never settle.
const noShells = Object.freeze([]);

function mount(extra: Partial<PluginHostProps> = {}) {
  let tabs: TabsStore | undefined;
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
    ...extra,
  };
  render(<PluginHost {...props} />);
  if (tabs === undefined) {
    throw new Error('Expected the tabs');
  }

  const store = tabs;
  const open = (contribution: string): string => {
    act(() => {
      store.open(
        { route: { plugin: 'acme', contribution, params: { connection: 'north' } } },
        { how: 'new' },
      );
    });
    return store.getSnapshot().active ?? '';
  };

  return { tabs: store, open };
}

/** The window as a previous run left it: one tab, at the eager page of the connection `north`. It is drawn in the first commit. */
function restored(): LoadedSession | undefined {
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin: 'acme', contribution: 'eager', params: { connection: 'north' } },
          key: 'acme:north:eager',
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  return openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
}

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  seenByList.length = 0;
  board.current = undefined;
  vi.restoreAllMocks();
});

describe('the page context through the host', () => {
  it('gives a page the record of itself, the same object while nothing it says changes', () => {
    const { open } = mount();
    open('widgets');
    const last = seenByList.at(-1);
    expect(last).toMatchObject({
      v: 1,
      page: { plugin: 'acme', contribution: 'widgets', kind: 'list' },
      connection: 'north',
      unsaved: false,
    });
    // Every draw of the page on screen was given the one record.
    expect(new Set(seenByList.filter((held) => held?.connection === 'north')).size).toBe(1);
  });

  it('takes the focus a restored page writes in its first layout effect, before the window has finished mounting', () => {
    const props: PluginHostProps = {
      plugins,
      inventory: 'ready',
      link: NO_ROUTE,
      onRetry: vi.fn(),
      onRetryInventory: vi.fn(),
      terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
      session: restored(),
    };
    render(<PluginHost {...props} />);
    expect(eager.current?.context?.page).toMatchObject({
      plugin: 'acme',
      contribution: 'eager',
      kind: 'custom',
    });
    expect(eager.current?.context?.focus).toMatchObject({
      kind: 'resource',
      reference: { address: { id: 'w' } },
    });
  });

  it("keeps what a page of a background tab says in that tab's entry: the record of the tab on screen is the same object", () => {
    const { tabs, open } = mount();
    const first = open('board');
    expect(board.current?.context?.page.kind).toBe('custom');
    open('widgets');
    const shown = seenByList.at(-1);
    const write = board.current?.setFocus;
    expect(write).toBeDefined();
    act(() => {
      write?.(focused);
    });
    // The list on screen was told nothing, and its record has no focus the board said.
    expect(seenByList.at(-1)).toBe(shown);
    expect(shown?.focus).toBeUndefined();
    act(() => {
      tabs.activate(first);
    });
    expect(board.current?.context?.focus).toMatchObject({
      kind: 'resource',
      reference: { address: { id: 'w' } },
    });
  });

  it('sends the record of the page on screen to the host, and listens to nothing once the window is gone', async () => {
    // The window fetches this part when it draws. Read here, a busy machine's time for it is not taken from the wait below.
    await import('./context/PageSharing');
    const publish = vi.fn(async (_document: string, _record: string) => undefined);
    let listening = 0;
    const { open } = mount({
      pageSharing: {
        host: {
          wants: async () => 'page',
          publish,
          onWants: () => {
            listening += 1;
            return () => {
              listening -= 1;
            };
          },
        },
        server: {
          read: async () => ({ contextUnanswered: false, running: true }),
          setContextSharing: async () => undefined,
          onChanged: () => () => undefined,
        },
      },
    });
    open('widgets');
    await vi.waitFor(() => {
      expect(JSON.parse(publish.mock.lastCall?.[1] ?? '{}')).toMatchObject({
        page: { plugin: 'acme', contribution: 'widgets' },
        connection: 'north',
      });
    });
    cleanup();
    expect(listening).toBe(0);
  });

  it('draws a page that asks for the record outside a window with none, and writes nothing', () => {
    function Probe() {
      const { context, setFocus } = usePageContext();
      setFocus(focused);
      return <output>{context === undefined ? 'none' : 'some'}</output>;
    }

    const { container } = render(<Probe />);
    expect(container.textContent).toBe('none');
  });
});
