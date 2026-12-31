import { Link } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within, waitFor } from '@testing-library/react';
import { addListener, tellAll } from '../../listen';
import { watchedRun } from '../loader/pageApplyGate';
import userEvent from '@testing-library/user-event';
import { useEffect, useState, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../shell';
import { agreeDrafts } from '../../shell/core/drafts';
import { installDialog } from '../../shell/palette/testing';
import type {
  ContextV1,
  DetailPageV1,
  DetailSource,
  DetailView,
  ListPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import type { ConnectionsApi } from './connections';
import { describeDetail } from './context/contributions';
import { PluginHost, type PluginHostProps } from './PluginHost';
import { pluginSource, readyEntry, unusedVerbs } from './home/homeTesting';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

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

// The detail page through the host, against an invented plugin (Acme): widgets listed, each opening a sprocket's page. What is under test is what the host does with a detail contribution: the tab
// it opens (its title from the route, smart open, the dispositions of a click), the page it draws in every state of the data, and the face it describes before a hook has run.

const retry = vi.fn<() => void>();
const scale = vi.fn<() => void>();

const view = (): DetailView => ({
  state: { role: 'running', label: 'Running' },
  facts: [{ text: 'Sprocket' }, { text: 'east' }],
  commands: { primary: { id: 'scale', label: 'Scale', onSelect: scale } },
  counts: { notes: 2 },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Bay', cell: { kind: 'text', text: 'east' } }],
        },
        { id: 'empty', kind: 'kv', title: 'Nothing here', rows: [] },
        {
          id: 'labels',
          kind: 'tags',
          title: 'Labels',
          placement: 'aside',
          items: [{ key: 'app', value: 'sprocket' }],
        },
      ],
    },
    notes: { kind: 'custom', content: 'the notes' },
  },
});

const sourceOf = (name: string): DetailSource => {
  const base = { refreshing: false, refresh: async () => undefined };
  switch (name) {
    case 'gone':
      return { ...base, state: { kind: 'not-found' }, view: undefined };
    case 'removed':
      return {
        ...base,
        state: {
          kind: 'not-found',
          title: 'removed was deleted',
          message: 'It no longer exists in north.',
        },
        view: undefined,
      };
    case 'locked':
      return { ...base, state: { kind: 'denied' }, view: undefined };
    case 'broken':
      return {
        ...base,
        state: { kind: 'failed', message: 'The read timed out.', retry },
        view: undefined,
      };
    case 'slow':
      return { ...base, state: { kind: 'loading' }, view: undefined };
    default:
      return { ...base, state: { kind: 'ready' }, view: view() };
  }
};

const sprocketPage: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/sprockets',
  definition: {
    kind: 'Sprocket',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: ['bay'] },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [
      { id: 'overview', label: 'Overview' },
      { id: 'notes', label: 'Notes' },
    ],
  },
  usePage: (context: ContextV1) => ({
    scope: [{ label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' }],
    source: sourceOf(context.route.params.name ?? ''),
  }),
};

/** The widgets list with the name cell a link to the widget's sprocket, as a plugin writes it. */
const listed = (): ListPageV1<Widget> => {
  const base = widgetPage('Widgets', answering(WIDGETS));
  return {
    ...base,
    definition: {
      ...base.definition,
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'flex',
          width: 160,
          text: (row) => row.name,
          cell: (row) => (
            <Link to={{ page: 'sprocket', params: { name: row.name, bay: 'east' } }}>
              {row.name}
            </Link>
          ),
        },
      ],
    },
  };
};

const ready = (detail = sprocketPage): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({ pages: { ...acme().pages, widgets: listed(), sprocket: detail } }),
});
const deep = (name: string, bay = 'east'): HostRoute => ({
  plugin: 'acme',
  page: 'sprocket',
  connection: 'north',
  params: { name, bay },
});

// One snapshot for every read, as a store gives: a new array on each read would never settle.
const entries: readonly PluginEntry[] = [ready()];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const noShells = Object.freeze([]);

function mount(over: Partial<PluginHostProps> = {}) {
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    session: over.link === undefined ? startedOn(entries) : undefined,
    ...over,
  };
  return { ...render(<PluginHost {...props} />), user: userEvent.setup() };
}

const tabs = () =>
  screen
    .queryAllByRole('tab', { name: /./ })
    .filter((tab) => tab.closest('[aria-label="Open tabs"]') !== null);
const selectedTab = () => tabs().find((tab) => tab.getAttribute('aria-selected') === 'true');
const labels = () => tabs().map((tab) => tab.textContent);

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe('a link of a list row to a detail page', () => {
  it("is a real anchor that carries the destination's address", () => {
    mount();

    expect(screen.getByRole('link', { name: 'alpha' })).toHaveAttribute(
      'href',
      '#/acme/sprocket?name=alpha&bay=east',
    );
  });

  it('opens the object in the tab on screen on a plain click (smart open), titled {name} · {Kind}, with the list still current in the sidebar', async () => {
    const { user } = mount();
    await user.click(screen.getByRole('link', { name: 'alpha' }));

    expect(labels()).toHaveLength(1);
    expect(selectedTab()).toHaveAccessibleName(/alpha · Sprocket/);
    expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeInTheDocument();
    expect(screen.getByRole('tablist', { name: 'Sprocket sections' })).toBeInTheDocument();
    expect(screen.getByRole('treeitem', { name: 'Widgets', selected: true })).toBeInTheDocument();
  });

  it('opens it in a background tab on Control-click and on a middle click, and the tab on screen stays the list', () => {
    mount();
    fireEvent.click(screen.getByRole('link', { name: 'alpha' }), { ctrlKey: true });
    fireEvent(
      screen.getByRole('link', { name: 'beta' }),
      new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }),
    );

    expect(labels()).toHaveLength(3);
    expect(selectedTab()).toHaveAccessibleName(/Widgets/);
    expect(labels().join(' | ')).toMatch(/alpha · Sprocket/);
    expect(labels().join(' | ')).toMatch(/beta · Sprocket/);
  });

  it('opens it on Enter from the focused link', async () => {
    const { user } = mount();
    screen.getByRole('link', { name: 'beta' }).focus();
    await user.keyboard('{Enter}');

    expect(selectedTab()).toHaveAccessibleName(/beta · Sprocket/);
  });

  it('shows the tab that already shows the object when the same link is chosen again: smart open re-activates, it never makes a twin', () => {
    mount();
    fireEvent.click(screen.getByRole('link', { name: 'alpha' }), { ctrlKey: true });
    expect(labels()).toHaveLength(2);
    expect(selectedTab()).toHaveAccessibleName(/Widgets/);

    fireEvent.click(screen.getByRole('link', { name: 'alpha' }));

    expect(labels()).toHaveLength(2);
    expect(selectedTab()).toHaveAccessibleName(/alpha · Sprocket/);
  });
});

describe('the detail page of a route', () => {
  it('draws the header, the strip and the Overview from the object: the state, the facts, the commands, the sections with something to say, the aside and the tab count', () => {
    mount({ link: deep('alpha') });

    expect(selectedTab()).toHaveAccessibleName(/alpha · Sprocket/);
    expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Scale' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: 'Details' })).toBeInTheDocument();
    // The first section is the first thing under the strip: no line comes with the data and moves it.
    expect(
      document.querySelector('[data-detail-part="main"] [data-ov-section]')?.firstElementChild,
    ).toHaveAttribute('data-detail-section', 'details');
    expect(screen.queryByRole('heading', { name: 'Nothing here' })).toBeNull();
    expect(
      within(screen.getByRole('group', { name: 'Labels' })).getByText('app'),
    ).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /Notes\s*2/ })).toBeInTheDocument();
    // A pane: the header and the strip are the frame's chrome, and the tab's panel is the one scroll region.
    expect(document.querySelector('[data-page-slot]')).toHaveAttribute('data-layout', 'frame');
    const panel = document.querySelector<HTMLElement>('[data-ov-part="tab-panel"]')!;
    expect(panel.parentElement?.getAttribute('data-ov-part')).toBe('view-frame-body');
    expect(
      panel.parentElement?.contains(document.querySelector('[data-ov-part="view-frame-tabs"]')),
    ).toBe(false);
    expect(panel.parentElement?.contains(screen.getByRole('heading', { level: 1 }))).toBe(false);
  });

  it("reports a command to the plugin's callback", async () => {
    const { user } = mount({ link: deep('alpha') });
    await user.click(screen.getByRole('button', { name: 'Scale' }));

    expect(scale).toHaveBeenCalledTimes(1);
  });

  it("switches the in-page tab with the arrow keys and shows the plugin's own content", async () => {
    const { user } = mount({ link: deep('alpha') });
    screen.getByRole('tab', { name: 'Overview' }).focus();
    await user.keyboard('{ArrowRight}');

    expect(screen.getByRole('tab', { name: /Notes/ })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tabpanel', { name: /Notes/ })).toHaveTextContent('the notes');
  });

  it.each([
    ['slow', /Loading slow/],
    ['gone', /slow|gone was not found/],
    ['locked', /Access to locked is denied/],
    ['broken', /Couldn't load broken/],
  ])('says %s in its own words, with the header and the strip where they were', (name, words) => {
    mount({ link: deep(name) });

    expect(screen.getByRole('heading', { level: 1, name })).toBeInTheDocument();
    expect(screen.getByRole('tablist', { name: 'Sprocket sections' })).toBeInTheDocument();
    expect(document.body).toHaveTextContent(name === 'slow' ? /Loading/ : words);
  });

  it("says what the plugin titles a deleted object, over its message, with the name still the heading (K2c-2); a plugin that gives no title keeps the page's own", () => {
    mount({ link: deep('removed') });

    expect(screen.getByRole('heading', { level: 1, name: 'removed' })).toBeInTheDocument();
    expect(screen.getByText('removed was deleted')).toBeInTheDocument();
    expect(screen.getByText('It no longer exists in north.')).toBeInTheDocument();
    expect(screen.queryByText('removed was not found')).toBeNull();
    cleanup();
    mount({ link: deep('gone') });
    expect(screen.getByText('gone was not found')).toBeInTheDocument();
  });

  it('says the name the page gives its object in the heading and the tab alike, and in neither once it may not be read', () => {
    const answers: Record<string, Pick<DetailSource, 'state' | 'view'>> = {
      ready: { state: { kind: 'ready' }, view: { ...view(), name: 'Alpha one' } },
      renamed: { state: { kind: 'failed' }, view: { ...view(), name: 'Alpha two' } },
      silent: { state: { kind: 'failed' }, view: undefined },
      loading: { state: { kind: 'loading' }, view: undefined },
      denied: { state: { kind: 'denied' }, view: undefined },
    };
    let turn: (answer: string) => void = () => undefined;
    const page: DetailPageV1 = {
      ...sprocketPage,
      usePage: () => {
        const [answer, setAnswer] = useState('ready');
        turn = setAnswer;
        return {
          source: { refreshing: false, refresh: async () => undefined, ...answers[answer] },
        };
      },
    };
    const named = [ready(page)];
    mount({
      link: deep('alpha'),
      plugins: { getSnapshot: () => named, subscribe: () => () => undefined },
    });
    const said = () => [
      screen.getByRole('heading', { level: 1 }).textContent,
      selectedTab()?.getAttribute('aria-label') ?? selectedTab()?.textContent,
    ];

    expect(said()).toEqual(['Alpha one', expect.stringContaining('Alpha one')]);
    act(() => {
      turn('renamed');
    });
    expect(said()).toEqual(['Alpha two', expect.stringContaining('Alpha two')]);
    act(() => {
      turn('silent');
    });
    expect(said()).toEqual(['Alpha two', expect.stringContaining('Alpha two')]);
    act(() => {
      turn('ready');
    });
    act(() => {
      turn('loading');
    });
    expect(said()).toEqual(['alpha', expect.stringContaining('alpha')]);
    act(() => {
      turn('silent');
    });
    expect(said()).toEqual(['Alpha one', expect.stringContaining('Alpha one')]);
    act(() => {
      turn('denied');
    });
    expect(said()).toEqual(['alpha', expect.stringContaining('alpha')]);
    expect(document.body.textContent).not.toContain('Alpha');
  });

  it("offers the plugin's Retry for a failed read, and no Retry for a denied one", async () => {
    const { user } = mount({ link: deep('broken') });
    await user.click(screen.getByRole('button', { name: 'Retry' }));

    expect(retry).toHaveBeenCalledTimes(1);
    cleanup();
    mount({ link: deep('locked') });
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });

  it('shows one path in the footer and opens the declared parent page in the same connection, not a page guessed from the label', async () => {
    const catalog = [
      ready({
        ...sprocketPage,
        definition: { ...sprocketPage.definition, list: { page: 'gadgets', label: 'Catalog' } },
      }),
    ];
    const { user } = mount({
      link: deep('alpha'),
      plugins: { ...plugins, getSnapshot: () => catalog },
    });
    const footer = within(screen.getByRole('contentinfo', { name: 'Status bar' }));
    const path = within(footer.getByRole('navigation', { name: 'Current resource' }));

    expect(
      screen
        .getByRole('heading', { level: 1, name: 'alpha' })
        .closest('header')
        ?.querySelector('nav'),
    ).toBeNull();
    expect(path.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Acme',
      'north',
      'Catalog',
      'alpha',
    ]);
    expect(path.getByText('alpha').closest('li')).toHaveAttribute('aria-current', 'page');
    const parent = path.getByRole('button', { name: 'Catalog' });
    expect(path.getAllByRole('button')).toEqual([parent]);
    await user.click(parent);

    expect(screen.getByRole('heading', { level: 1, name: 'Gadgets' })).toBeInTheDocument();
    expect(selectedTab()).toHaveAccessibleName('Gadgets, north');
    expect(labels()).toHaveLength(1);
  });

  it.each(['Control-click', 'middle click'])(
    'opens the footer parent in the background on %s; Enter on the same crumb reuses that tab',
    async (gesture) => {
      const { user } = mount({ link: deep('alpha') });
      const path = within(screen.getByRole('navigation', { name: 'Current resource' }));
      const parent = path.getByRole('button', { name: 'Widgets' });
      if (gesture === 'Control-click') {
        fireEvent.click(parent, { ctrlKey: true });
      } else {
        fireEvent(
          parent,
          new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }),
        );
      }

      expect(labels()).toHaveLength(2);
      expect(selectedTab()).toHaveAccessibleName(/alpha · Sprocket/);
      parent.focus();
      await user.keyboard('{Enter}');
      expect(selectedTab()).toHaveAccessibleName('Widgets, north');
      expect(labels()).toHaveLength(2);
    },
  );
});

describe('a detail page local draft', () => {
  const draftPage: DetailPageV1 = {
    ...sprocketPage,
    usePage: (context) => {
      const [draft, setDraft] = useState('');
      const original = sprocketPage.usePage(context);
      const detail = view();
      return {
        ...original,
        unsaved: draft !== '',
        scope: [
          {
            label: 'Connection',
            icon: 'server',
            text: context.route.connection ?? 'none',
            role: 'connection',
          },
        ],
        source: {
          ...original.source,
          view: {
            ...detail,
            tabs: {
              ...detail.tabs,
              notes: {
                kind: 'custom',
                fill: true,
                content: (
                  <textarea
                    aria-label="Local draft"
                    value={draft}
                    onChange={(event) => {
                      setDraft(event.currentTarget.value);
                    }}
                  />
                ),
              },
            },
          },
        },
      };
    },
  };
  const catalog = [ready(draftPage)];
  const installed = { ...plugins, getSnapshot: () => catalog };

  it('keeps the local draft over Back, which opens the page before beside it', async () => {
    const { user } = mount({ plugins: installed });
    await user.click(screen.getByRole('link', { name: 'alpha' }));
    await user.click(screen.getByRole('tab', { name: /Notes/ }));
    await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('heading', { name: 'Widgets' })).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();

    await user.click(screen.getByRole('tab', { name: /unsaved changes/ }));
    expect(screen.getByRole('heading', { name: 'alpha' })).toBeVisible();
    expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('edited');
    expect(screen.getByRole('button', { name: 'Forward' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it.each([
    ['nothing was typed since', '', false],
    ['text was typed since', 'more', true],
  ])(
    'takes the mark off behind another tab once a save is answered: %s',
    async (_when, since, marked) => {
      const listeners = new Set<() => void>();
      let text = '';
      const write = (next: string) => {
        text = next;
        tellAll(listeners);
      };
      const answer = Promise.withResolvers<void>();
      const save = async () => {
        await watchedRun('acme', '', async () => answer.promise);
        if (text === 'edited') {
          write('');
        }
      };
      const page: DetailPageV1 = {
        ...draftPage,
        usePage: (context) => {
          const unsaved = useSyncExternalStore(
            (listener) => addListener(listeners, listener),
            () => text !== '',
          );
          return { ...draftPage.usePage(context), unsaved };
        },
      };
      const entries = [ready(page)];
      const { user } = mount({ plugins: { ...plugins, getSnapshot: () => entries } });
      await user.click(screen.getByRole('link', { name: 'alpha' }));
      act(() => {
        write('edited');
      });
      const saved = save();
      if (since !== '') {
        act(() => {
          write(since);
        });
      }

      await user.click(screen.getByRole('treeitem', { name: 'Widgets' }));
      expect(screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ })).toBeVisible();
      await act(async () => {
        answer.resolve();
        await saved;
      });
      await waitFor(() => {
        expect(screen.queryByRole('tab', { name: /unsaved changes/ }) !== null).toBe(marked);
      });
    },
  );

  it('retains the draft under keep-alive pressure and closes only after Discard', async () => {
    let store: TabsStore | undefined;
    const session = startedOn(catalog)!;
    const { user } = mount({
      link: deep('alpha'),
      plugins: installed,
      session: {
        ...session,
        attach: (parts) => {
          store = parts.tabs as TabsStore;
          return session.attach(parts);
        },
      },
    });
    await user.click(screen.getByRole('tab', { name: /Notes/ }));
    await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'keep me');
    for (let index = 0; index < 6; index++) {
      await user.click(screen.getByRole('button', { name: 'New tab' }));
    }

    const dirty = screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ });
    await user.click(dirty);
    expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('keep me');
    const saved = JSON.stringify(store!.serialise());
    expect(saved).not.toContain('keep me');
    expect(saved).not.toContain('"unsaved"');
    const close = () =>
      fireEvent(dirty, new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }));
    close();
    await user.click(await screen.findByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('keep me');

    close();
    const originallyAsked = await screen.findByRole('button', { name: 'Discard' });
    act(() => {
      const id = store!.getSnapshot().active!;
      store!.setUnsaved(id, false);
      store!.setUnsaved(id, true);
    });
    await user.click(originallyAsked);
    expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('keep me');

    close();
    await user.click(await screen.findByRole('button', { name: 'Discard' }));
    expect(screen.queryByRole('tab', { name: /alpha · Sprocket/ })).toBeNull();
  });

  it('closes a hidden draft without a question after its owner unloads', async () => {
    const source = pluginSource([...catalog, readyEntry('neighbor', 'Neighbor')]);
    const { user } = mount({ link: deep('alpha'), plugins: source });
    await user.click(screen.getByRole('tab', { name: /Notes/ }));
    await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
    const draft = screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ });
    await user.click(screen.getByRole('button', { name: 'New tab' }));
    expect(draft).toHaveAccessibleName(/unsaved changes/);

    act(() => {
      source.set(catalog);
    });
    expect(draft).toHaveAccessibleName(/unsaved changes/);

    act(() => {
      source.set([]);
    });
    expect(draft).not.toHaveAccessibleName(/unsaved changes/);
    fireEvent(draft, new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }));
    expect(draft).not.toBeInTheDocument();
    expect(
      screen.queryByRole('dialog', { name: 'Discard unsaved changes?' }),
    ).not.toBeInTheDocument();
  });

  it.each([
    ['a linked plugin', true],
    ['an installed plugin', false],
  ] as const)(
    'says that typed text was lost when %s loads again under a page that holds some: %s',
    async (_which, dev) => {
      const source = pluginSource([{ ...ready(draftPage), dev }]);
      const { user } = mount({ link: deep('alpha'), plugins: source });
      await user.click(screen.getByRole('tab', { name: /Notes/ }));
      await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');

      await act(async () => {
        source.set([{ ...ready(draftPage), dev }]);
      });

      if (dev) {
        expect(await screen.findByText('Typed text was lost')).toBeInTheDocument();
        expect(screen.getByText('Acme plugin')).toBeInTheDocument();
      } else {
        expect(screen.queryByText('Typed text was lost')).toBeNull();
      }
    },
  );

  it("takes a yes to losing a tab's text for one load: the next one that drops typed text is told", async () => {
    let store: TabsStore | undefined;
    const loaded: PluginEntry[] = [{ ...ready(draftPage), dev: true }];
    const source = pluginSource(loaded);
    const session = startedOn(catalog)!;
    const { user } = mount({
      link: deep('alpha'),
      plugins: source,
      session: {
        ...session,
        attach: (parts) => {
          store = parts.tabs as TabsStore;
          return session.attach(parts);
        },
      },
    });
    const typeAndReload = async () => {
      await user.click(screen.getByRole('tab', { name: /Notes/ }));
      await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
      // As the store goes through a reload: the plugin is gone for a moment, so its page is drawn anew.
      await act(async () => {
        source.set([{ id: 'acme', name: 'Acme plugin', dev: true, phase: 'loading' }]);
      });
      await act(async () => {
        source.set(loaded);
      });
    };

    await user.click(screen.getByRole('tab', { name: /Notes/ }));
    act(() => {
      agreeDrafts([store!.getSnapshot().active!]);
    });

    await typeAndReload();
    expect(screen.queryByText('Typed text was lost')).toBeNull();
    await typeAndReload();
    expect(await screen.findByText('Typed text was lost')).toBeInTheDocument();
  });

  it('keeps a hidden draft when its owner is only put elsewhere on the rail, and closes it without a question when the owner loads again', async () => {
    const source = pluginSource([...catalog, readyEntry('neighbor', 'Neighbor')]);
    const { user } = mount({ link: deep('alpha'), plugins: source });
    await user.click(screen.getByRole('tab', { name: /Notes/ }));
    await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
    const draft = screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ });
    await user.click(screen.getByRole('button', { name: 'New tab' }));
    expect(draft).toHaveAccessibleName(/unsaved changes/);

    // The host's rail puts the owner in another place: the store has another entry for the same load, and the draft is still there to lose.
    const put = (entries: readonly PluginEntry[], place: number): PluginEntry[] =>
      entries.map((one) => ({ ...one, place }));
    act(() => {
      source.set([...put(catalog, 1), ...put([readyEntry('neighbor', 'Neighbor')], 0)]);
    });
    expect(draft).toHaveAccessibleName(/unsaved changes/);

    // A plugin that loaded again is another load: the page that held the draft is not the page of the new one.
    act(() => {
      source.set([ready(draftPage), readyEntry('neighbor', 'Neighbor')]);
    });
    expect(draft).not.toHaveAccessibleName(/unsaved changes/);
  });

  it.each(['foreground', 'hidden'] as const)(
    'closes a %s page without a question after a crash destroys its draft',
    async (visibility) => {
      const mounted = Promise.withResolvers<() => void>();
      const crashing: DetailPageV1 = {
        ...draftPage,
        usePage: (context) => {
          const page = draftPage.usePage(context);
          const [shouldCrash, setShouldCrash] = useState(false);
          useEffect(() => {
            mounted.resolve(() => {
              setShouldCrash(true);
            });
          }, []);
          if (shouldCrash) {
            throw new Error('The editor failed to render.');
          }

          return page;
        },
      };
      const entries = [ready(crashing)];
      const { user } = mount({
        link: deep('alpha'),
        plugins: { ...plugins, getSnapshot: () => entries },
      });
      await user.click(screen.getByRole('tab', { name: /Notes/ }));
      await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
      const draft = screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ });
      if (visibility === 'hidden') {
        await user.click(screen.getByRole('button', { name: 'New tab' }));
        expect(draft).toHaveAccessibleName(/unsaved changes/);
      }

      const crash = await mounted.promise;
      await act(async () => {
        crash();
      });
      expect(await screen.findByText('This page failed to display.')).toBeInTheDocument();
      expect(draft).not.toHaveAccessibleName(/unsaved changes/);
      fireEvent(draft, new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }));
      expect(draft).not.toBeInTheDocument();
      expect(
        screen.queryByRole('dialog', { name: 'Discard unsaved changes?' }),
      ).not.toBeInTheDocument();
    },
  );

  it('keeps the draft in its tab when another connection is chosen, and asks nothing', async () => {
    const read = (id: string) => ({ connection: { id, name: id }, readiness: 'CONNECTED' });
    const connections: ConnectionsApi = {
      ...unusedVerbs,
      states: async () => ({ acme: [read('north'), read('south')] }),
      start: async () => ({ status: 'CONNECTED' }),
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    };
    const showPopover = document.createElement('style');
    showPopover.textContent = '[popover] { display: block !important; }';
    document.head.append(showPopover);
    try {
      const { user } = mount({ plugins: installed, link: deep('alpha'), connections });
      await user.click(screen.getByRole('tab', { name: /Notes/ }));
      await user.type(screen.getByRole('textbox', { name: 'Local draft' }), 'edited');
      const switchToSouth = async () => {
        await user.click(await screen.findByRole('button', { name: 'Connection: north' }));
        await user.click(await screen.findByRole('option', { name: /south/ }));
      };

      await switchToSouth();
      expect(await screen.findByRole('heading', { name: 'Widgets' })).toBeVisible();
      expect(selectedTab()).toHaveAccessibleName('Widgets, south');
      expect(screen.queryByRole('dialog', { name: 'Discard unsaved changes?' })).toBeNull();
      await user.click(screen.getByRole('tab', { name: /alpha · Sprocket.*unsaved changes/ }));
      expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('edited');
    } finally {
      showPopover.remove();
    }
  });
});

describe("describeDetail: the face of a detail route is the route's, the definition's and the connection's name alone", () => {
  const route = {
    plugin: 'acme',
    contribution: 'sprocket',
    params: { connection: 'north-0123456789', name: 'alpha', bay: 'east' },
  };
  const list = {
    label: 'Widgets',
    route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north-0123456789' } },
  };

  it("is the title, the glyph, the path with its list crumb, the scope and the qualifiers (group first, then the connection), the connection by its name and the key only as the scope's id and in the list crumb's route", () => {
    expect(describeDetail('Acme', route, sprocketPage.definition, 'north')).toEqual({
      title: 'alpha · Sprocket',
      icon: 'box',
      pluginName: 'Acme',
      path: ['Acme', 'north', list, 'alpha'],
      scope: { id: 'north-0123456789', label: 'north' },
      facets: ['east', 'north'],
    });
  });

  it('says the name the page gave the object, and tells it from another of that name by the route', () => {
    expect(
      describeDetail('Acme', route, sprocketPage.definition, 'north', undefined, 'Alpha one'),
    ).toMatchObject({
      title: 'Alpha one · Sprocket',
      path: ['Acme', 'north', list, 'Alpha one'],
      facets: ['alpha', 'east', 'north'],
    });
  });

  it('says no connection when no name is known: no crumb and no facet, and the scope has no label', () => {
    expect(describeDetail('Acme', route, sprocketPage.definition)).toEqual({
      title: 'alpha · Sprocket',
      icon: 'box',
      pluginName: 'Acme',
      path: ['Acme', list, 'alpha'],
      scope: { id: 'north-0123456789', label: '' },
      facets: ['east'],
    });
  });

  it('is the kind alone, with no connection and no list, for a route that names nothing', () => {
    const face = describeDetail(
      'Acme',
      { plugin: 'acme', contribution: 'sprocket', params: {} },
      { ...sprocketPage.definition, list: undefined },
    );

    expect(face.title).toBe('Sprocket');
    expect(face.path).toEqual(['Acme', 'Sprocket']);
    expect(face.scope).toBeUndefined();
    expect(face.facets).toEqual([]);
  });
});

describe("the settings of a plugin's connections (LH5)", () => {
  it('are in the context of a detail page and of a list page, as the four verbs', () => {
    const detail = vi.fn(sprocketPage.usePage);
    const list = vi.fn(answering(WIDGETS));
    const held = [
      {
        ...ready(),
        contribution: acme({
          pages: {
            ...acme().pages,
            widgets: widgetPage('Widgets', list),
            sprocket: { ...sprocketPage, usePage: detail },
          },
        }),
      },
    ];
    const over = { plugins: { getSnapshot: () => held, subscribe: () => () => undefined } };

    mount({ ...over, link: deep('alpha') });
    cleanup();
    mount({ ...over, link: { plugin: 'acme', page: 'widgets', connection: 'north', params: {} } });

    expect(Object.keys(detail.mock.calls[0]?.[0].settings?.connection ?? {}).sort()).toEqual([
      'read',
      'resetAll',
      'subscribe',
      'write',
    ]);
    expect(Object.keys(list.mock.calls[0]?.[0].settings?.connection ?? {}).sort()).toEqual([
      'read',
      'resetAll',
      'subscribe',
      'write',
    ]);
  });
});
