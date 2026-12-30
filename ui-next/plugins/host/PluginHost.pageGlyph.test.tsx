import { PageHeader, VisualSourceProvider } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ContextV1,
  ContributionV1,
  CustomPageContextV1,
  ListPageV1,
  ListPageViewV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { fakeVisuals } from '../../shell/testingVisuals';
import { installDialog } from '../../shell/palette/testing';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { allHostPages, registerHostPage } from '../../shell/hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// Every page header has its glyph beside the name: a list that names no tile takes its tab's, and so does any other header of a page that names none. The plugin is invented (Acme).

const visuals = fakeVisuals({
  'type:acme/widget': { icon: 'rocket', identity: 'Widget type' },
  'type:acme/opened': { icon: 'server' },
});

const tabbed =
  (icon: string) =>
  (context: ContextV1): ListPageViewV1<Widget> => {
    const view = answering(WIDGETS)(context);
    return { ...view, frame: { ...view.frame, tab: { title: 'Widgets', icon: icon as 'box' } } };
  };

const listOf = (
  icon: string,
  patch: Partial<ListPageV1<Widget>> = {},
  tile?: ListPageV1<Widget>['definition']['tile'],
): ListPageV1<Widget> => {
  const page = widgetPage('Widgets', tabbed(icon));
  return {
    ...page,
    ...patch,
    definition: { ...page.definition, ...(tile === undefined ? {} : { tile }) },
  };
};

const ready = (patch: Partial<ContributionV1>): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme(patch),
});

const NO_PLUGINS: readonly PluginEntry[] = [];

function mount(entries: readonly PluginEntry[], link: PluginHostProps['link'] = NO_ROUTE) {
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: link === NO_ROUTE ? startedOn(entries) : undefined,
  };
  return render(
    <VisualSourceProvider source={visuals.source}>
      <PluginHost {...props} />
    </VisualSourceProvider>,
  );
}

/** The glyph in the tile of the header of the page's one heading; `undefined` where it has none. */
async function headerGlyph(name: string): Promise<string | undefined> {
  const heading = await screen.findByRole('heading', { level: 1, name });
  const tile = heading.closest('header')?.querySelector('[data-ov-header-tile]');
  expect(tile?.getAttribute('aria-hidden') ?? 'true').toBe('true');
  return tile?.querySelector('svg')?.getAttribute('data-ov-glyph') ?? undefined;
}

// The host's own pages that are chunks of their own are read before the cases: a case waits for a page to be drawn, not for the runner to load its code.
beforeAll(async () => {
  await Promise.all([
    import('../../shell/data-sources-page/windowPage'),
    import('./resource-visuals-page/windowPage'),
    import('../../shell/activity/page/OperationsPage'),
  ]);
}, 30_000);

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe("the glyph of a plugin's page header", () => {
  it("is its tab's on a list that names no tile", async () => {
    mount([ready({ pages: { widgets: listOf('layers') } })]);
    expect(await headerGlyph('Widgets')).toBe('layers');
  });

  it("is the list's own tile where it names one", async () => {
    mount([ready({ pages: { widgets: listOf('layers', {}, { icon: 'database' }) } })]);
    expect(await headerGlyph('Widgets')).toBe('database');
  });

  it("is the visual of the type the list is of over the tab's glyph, said by nothing", async () => {
    mount([ready({ pages: { widgets: listOf('layers', { resourceType: 'type:acme/widget' }) } })]);
    expect(await headerGlyph('Widgets')).toBe('rocket');
    expect(screen.getByRole('heading', { level: 1 }).closest('header')).not.toHaveTextContent(
      'Widget type',
    );
  });

  it('is the visual of the sidebar entry that opens the list, as its tab draws it', async () => {
    const sidebar = {
      label: 'Acme navigation',
      title: 'Acme',
      nodes: [
        { id: 'widgets', label: 'Widgets', icon: 'box' as const, visual: 'type:acme/opened' },
      ],
    };
    mount([ready({ sidebar, pages: { widgets: listOf('box') } })]);
    expect(await headerGlyph('Widgets')).toBe('server');

    // The list of pages on a new tab draws the entry as the sidebar does.
    fireEvent.click(screen.getByRole('button', { name: 'New tab' }));
    const pages = await screen.findByRole('list', { name: /^Pages of/ });
    expect(pages.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('server');
  });

  it('is the generic one for a glyph the kit does not have, never an empty tile', async () => {
    mount([ready({ pages: { widgets: listOf('no-such-glyph') } })]);
    expect(await headerGlyph('Widgets')).toBe('box');
  });

  it('stays the one of its tab once the plugin of the tab is turned off', async () => {
    let entries: readonly PluginEntry[] = [ready({ pages: { widgets: listOf('layers') } })];
    const told = new Set<() => void>();
    const plugins = {
      getSnapshot: () => entries,
      subscribe: (listener: () => void) => {
        told.add(listener);
        return () => told.delete(listener);
      },
    };
    render(
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
        session={startedOn(entries)}
      />,
    );
    await screen.findByRole('table');
    act(() => {
      entries = [];
      told.forEach((listener) => {
        listener();
      });
    });
    await screen.findByText('This plugin is not installed, or is turned off.');
    expect(screen.getByRole('tab').querySelector('svg')?.getAttribute('data-ov-glyph')).toBe(
      'layers',
    );
    expect(
      screen
        .getByRole('heading', { level: 1 })
        .closest('header')
        ?.querySelector('[data-ov-header-tile] svg')
        ?.getAttribute('data-ov-glyph'),
    ).toBe('layers');
  });

  it("is the page's on a custom page that draws its own header with no tile", async () => {
    mount([
      ready({
        pages: {
          widgets: {
            kind: 'custom',
            title: 'Fleet',
            icon: 'cloud',
            scope: 'plugin',
            Body: () => <PageHeader title="Fleet" />,
          },
        },
      }),
    ]);
    expect(await headerGlyph('Fleet')).toBe('cloud');
  });

  it.each(['plugin', 'connection'] as const)(
    'gives the tab of a custom page of scope %s the visual that its own header names, with no mark, and takes it back with the header',
    async (scope) => {
      let named = true;
      const told = new Set<() => void>();
      const Body = () => {
        const has = useSyncExternalStore(
          (listener) => {
            told.add(listener);
            return () => told.delete(listener);
          },
          () => named,
        );
        return (
          <PageHeader
            title="Chart"
            tile={{ icon: 'cloud', marked: true, visual: has ? 'type:acme/widget' : undefined }}
          />
        );
      };

      mount(
        [
          ready({
            pages: { widgets: { kind: 'custom', title: 'Chart', icon: 'cloud', scope, Body } },
          }),
        ],
        {
          plugin: 'acme',
          page: 'widgets',
          connection: scope === 'plugin' ? undefined : 'one',
          params: {},
        },
      );
      await screen.findByRole('heading', { level: 1, name: 'Chart' });
      const glyphs = () =>
        [...screen.getByRole('tab', { name: /Chart/ }).querySelectorAll('svg')].map((svg) =>
          svg.getAttribute('data-ov-glyph'),
        );
      await waitFor(() => {
        expect(glyphs()).toEqual(['rocket']);
      });
      act(() => {
        named = false;
        told.forEach((listener) => {
          listener();
        });
      });
      await waitFor(() => {
        expect(glyphs()).toEqual(['cloud']);
      });
    },
  );

  /** The glyphs of the tab of this name. */
  const tabGlyphs = (name: RegExp) =>
    [...screen.getByRole('tab', { name }).querySelectorAll('svg')].map((svg) =>
      svg.getAttribute('data-ov-glyph'),
    );

  it.each([undefined, { icon: 'cloud' as const }])(
    'leaves a list the visual that it gives its tab, with the tile %o',
    async (tile) => {
      const useView = (context: ContextV1): ListPageViewV1<Widget> => {
        const view = tabbed('layers')(context);
        return {
          ...view,
          frame: {
            ...view.frame,
            tab: { ...view.frame.tab, title: 'All widgets', visual: 'type:acme/opened' },
          },
        };
      };

      const page = widgetPage('Widgets', useView);
      mount([
        ready({
          pages: {
            widgets: {
              ...page,
              definition: { ...page.definition, ...(tile === undefined ? {} : { tile }) },
            },
          },
        }),
      ]);
      await screen.findByRole('table');
      expect(tabGlyphs(/All widgets/)).toEqual(['server']);
      expect(await headerGlyph('Widgets')).toBe(tile?.icon ?? 'server');
    },
  );

  it('tells two pages of one name apart by the words of their headers, cleaned, and by the address where a header says none', async () => {
    const wordsOf: Readonly<Record<string, string | undefined>> = {
      'repo:one': '\u202eBit\nnami ',
      'repo:two': 'Mine',
    };
    let quiet = false;
    const told = new Set<() => void>();
    const Body = ({ context }: { readonly context: CustomPageContextV1 }) => {
      const silent = useSyncExternalStore(
        (listener) => {
          told.add(listener);
          return () => told.delete(listener);
        },
        () => quiet,
      );
      const from = context.route.params.from ?? '';
      return (
        <>
          <PageHeader title="redis" qualifier={silent ? undefined : wordsOf[from]} />
          <PageHeader title="Part" level={2} qualifier="Not the page's" />
          <button
            type="button"
            onClick={() => {
              context.openPage?.(
                { page: 'widgets', params: { from: 'repo:two', name: 'redis' } },
                { newTab: true },
              );
            }}
          >
            Other
          </button>
        </>
      );
    };

    const definition = {
      kind: 'Chart',
      tile: { icon: 'cloud' as const },
      identity: { name: 'name', facets: ['from'] },
    };
    mount(
      [
        ready({
          pages: {
            widgets: {
              kind: 'custom',
              title: 'Chart',
              icon: 'cloud',
              scope: 'plugin',
              definition,
              Body,
            },
          },
        }),
      ],
      {
        plugin: 'acme',
        page: 'widgets',
        connection: undefined,
        params: { from: 'repo:one', name: 'redis' },
      },
    );
    await screen.findByRole('heading', { level: 1, name: 'redis' });
    const names = () =>
      screen.getAllByRole('tab').map((tab) => tab.getAttribute('aria-label') ?? tab.textContent);
    expect(names().join()).not.toMatch(/nami/);
    fireEvent.click(screen.getByRole('button', { name: 'Other' }));
    await waitFor(() => {
      expect(names()).toEqual([
        expect.stringContaining('Bit nami'),
        expect.stringContaining('Mine'),
      ]);
    });
    expect(names().join()).not.toMatch(/repo:|\u202e|Not the page/);
    act(() => {
      quiet = true;
      told.forEach((listener) => {
        listener();
      });
    });
    await waitFor(() => {
      expect(names()[1]).toContain('repo:two');
    });
  });

  it('hears nothing from a header inside the page', async () => {
    const Body = () => (
      <>
        <PageHeader title="Chart" tile={{ icon: 'cloud', visual: 'type:acme/widget' }} />
        <PageHeader title="Part" level={2} />
        <PageHeader
          title="Other part"
          level={2}
          tile={{ icon: 'cloud', visual: 'type:acme/opened' }}
        />
      </>
    );
    mount(
      [
        ready({
          pages: {
            widgets: { kind: 'custom', title: 'Chart', icon: 'cloud', scope: 'plugin', Body },
          },
        }),
      ],
      { plugin: 'acme', page: 'widgets', connection: undefined, params: {} },
    );
    await screen.findByRole('heading', { level: 1, name: 'Chart' });
    expect(tabGlyphs(/Chart/)).toEqual(['rocket']);
  });

  it('gives each tab its own, keeps it while another tab is on screen, and changes it with the page of the tab', async () => {
    const visualOf: Readonly<Record<string, string | undefined>> = {
      one: 'type:acme/widget',
      two: 'type:acme/opened',
    };
    const Body = ({ context }: { readonly context: CustomPageContextV1 }) => {
      const name = context.route.params.name ?? 'none';
      return (
        <>
          <PageHeader title={`Chart ${name}`} tile={{ icon: 'cloud', visual: visualOf[name] }} />
          {['one', 'two', 'none'].map((to) => (
            <button
              key={to}
              type="button"
              onClick={() => {
                context.setParams({ name: to });
              }}
            >{`Go to ${to}`}</button>
          ))}
        </>
      );
    };

    const page = {
      kind: 'custom' as const,
      title: 'Chart',
      icon: 'cloud' as const,
      scope: 'plugin' as const,
      Body,
    };
    mount([ready({ pages: { widgets: page } })], {
      plugin: 'acme',
      page: 'widgets',
      connection: undefined,
      params: { name: 'one' },
    });
    await screen.findByRole('heading', { level: 1, name: 'Chart one' });
    const all = () =>
      screen
        .getAllByRole('tab')
        .map((tab) =>
          [...tab.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-ov-glyph')).join(),
        );
    expect(all()).toEqual(['rocket']);

    fireEvent.click(screen.getByRole('treeitem', { name: 'Widgets' }), {
      ctrlKey: true,
      shiftKey: true,
    });
    await screen.findByRole('heading', { level: 1, name: 'Chart none' });
    fireEvent.click(screen.getByRole('button', { name: 'Go to two' }));
    await screen.findByRole('heading', { level: 1, name: 'Chart two' });
    expect(all()).toEqual(['rocket', 'server']);

    // The page of this tab changes, and the other tab keeps its own.
    fireEvent.click(screen.getByRole('button', { name: 'Go to none' }));
    await screen.findByRole('heading', { level: 1, name: 'Chart none' });
    expect(all()).toEqual(['rocket', 'cloud']);
    fireEvent.click(screen.getByRole('button', { name: 'Go to two' }));
    await waitFor(() => {
      expect(all()).toEqual(['rocket', 'server']);
    });
  });

  it.each([
    { accent: 'orange', tone: 'orange' },
    { accent: undefined, tone: 'neutral' },
  ] as const)(
    'is $tone for a plugin whose accent is $accent, as its sidebar is',
    async ({ accent, tone }) => {
      mount([
        ready({
          plugin: { name: 'Acme', ...(accent === undefined ? {} : { accent }) },
          pages: { widgets: listOf('layers') },
        }),
      ]);
      await screen.findByRole('table');
      expect(
        screen
          .getByRole('heading', { level: 1 })
          .closest('header')
          ?.querySelector('[data-ov-header-tile]')
          ?.getAttribute('data-ov-tone'),
      ).toBe(tone);
    },
  );

  it.each([
    { categoryGlyph: 'database', glyph: 'database' },
    { categoryGlyph: undefined, glyph: 'box' },
  ] as const)(
    'is $glyph beside the name of a plugin that a new window still loads',
    async ({ categoryGlyph, glyph }) => {
      const entries: readonly PluginEntry[] = [
        {
          id: 'acme',
          name: 'Acme plugin',
          phase: 'loading',
          ...(categoryGlyph === undefined ? {} : { categoryGlyph }),
        },
      ];
      const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
      render(
        <PluginHost
          plugins={plugins}
          inventory="ready"
          link={NO_ROUTE}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
        />,
      );
      expect(await headerGlyph('Acme plugin')).toBe(glyph);
    },
  );

  it('is the puzzle on the first start, with no plugin installed', async () => {
    render(
      <PluginHost
        plugins={{ getSnapshot: () => NO_PLUGINS, subscribe: () => () => undefined }}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
      />,
    );
    await screen.findByRole('button', { name: 'Browse plugins' });
    expect(await headerGlyph('Plugins')).toBe('puzzle');
  });
});

/** The glyph of each of the host's pages that has a header; `undefined`: the page draws no title here (the Extensions page's header needs the window's extension system, and its own tests hold it). A page that is added says here which it is. */
const HOST_GLYPHS: Readonly<
  Record<string, { readonly name: string; readonly glyph: string } | undefined>
> = {
  home: { name: 'Home', glyph: 'house' },
  'new-tab': { name: 'New tab', glyph: 'grid-2x2' },
  extensions: undefined,
  credentials: { name: 'Credentials', glyph: 'key-round' },
  'data-sources': { name: 'Data sources', glyph: 'cable' },
  'dev-plugins': { name: 'Dev plugins', glyph: 'wrench' },
  'resource-visuals': { name: 'Resource Visuals', glyph: 'paintbrush' },
  plugins: undefined,
  graph: undefined,
  operations: undefined,
  'whats-new': undefined,
};

describe("the glyph of a header of the host's own pages", () => {
  it('is said for every registered page', () => {
    expect(
      allHostPages()
        .map(({ id }) => id)
        .sort(),
    ).toEqual(Object.keys(HOST_GLYPHS).sort());
  });

  it.each(
    Object.entries(HOST_GLYPHS).flatMap(([id, header]) =>
      header === undefined ? [] : [{ id, ...header }],
    ),
  )(
    'is $glyph on the page $id, whose name is all its heading says',
    async ({ id, name, glyph }) => {
      mount([], { plugin: 'host', page: id, connection: undefined, params: {} });
      expect(await headerGlyph(name)).toBe(glyph);
    },
  );

  it("is its tab's on a header that names no tile", async () => {
    registerHostPage({
      id: 'untiled',
      title: 'Untiled',
      icon: 'network',
      singleton: false,
      Page: () => <PageHeader title="Untiled" />,
    });
    mount([], { plugin: 'host', page: 'untiled', connection: undefined, params: {} });
    expect(await headerGlyph('Untiled')).toBe('network');
  });
});
