import { PageHeader, VisualSourceProvider } from '@omniviewdev/kit';
import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContextV1, ContributionV1, ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { fakeVisuals } from '../../shell/testingVisuals';
import { installDialog } from '../../shell/palette/testing';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { allHostPages, registerHostPage } from './hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

// Every page header has its glyph beside the name: a list that names no tile takes its tab's, and so does any other header of a page that names none. The plugin is invented (Acme).

const visuals = fakeVisuals({ 'type:acme/widget': { icon: 'rocket', identity: 'Widget type' }, 'type:acme/opened': { icon: 'server' } });

const tabbed = (icon: string) => (context: ContextV1): ListPageViewV1<Widget> => {
  const view = answering(WIDGETS)(context);
  return { ...view, frame: { ...view.frame, tab: { title: 'Widgets', icon: icon as 'box' } } };
};

const listOf = (icon: string, patch: Partial<ListPageV1<Widget>> = {}, tile?: ListPageV1<Widget>['definition']['tile']): ListPageV1<Widget> => {
  const page = widgetPage('Widgets', tabbed(icon));
  return { ...page, ...patch, definition: { ...page.definition, ...(tile === undefined ? {} : { tile }) } };
};

const ready = (patch: Partial<ContributionV1>): PluginEntry => ({ id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme(patch) });

const NO_PLUGINS: readonly PluginEntry[] = [];

function mount(entries: readonly PluginEntry[], link: PluginHostProps['link'] = NO_ROUTE) {
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = { plugins, inventory: 'ready', link, onRetry: vi.fn(), onRetryInventory: vi.fn(), session: link === NO_ROUTE ? startedOn(entries) : undefined };
  return render(<VisualSourceProvider source={visuals.source}><PluginHost {...props} /></VisualSourceProvider>);
}

/** The glyph in the tile of the header of the page's one heading; `undefined` where it has none. */
async function headerGlyph(name: string): Promise<string | undefined> {
  const heading = await screen.findByRole('heading', { level: 1, name });
  const tile = heading.closest('header')?.querySelector('[data-ov-header-tile]');
  expect(tile?.getAttribute('aria-hidden') ?? 'true').toBe('true');
  return tile?.querySelector('svg')?.getAttribute('data-ov-glyph') ?? undefined;
}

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

describe('the glyph of a plugin\'s page header', () => {
  it('is its tab\'s on a list that names no tile', async () => {
    mount([ready({ pages: { widgets: listOf('layers') } })]);
    expect(await headerGlyph('Widgets')).toBe('layers');
  });

  it('is the list\'s own tile where it names one', async () => {
    mount([ready({ pages: { widgets: listOf('layers', {}, { icon: 'database' }) } })]);
    expect(await headerGlyph('Widgets')).toBe('database');
  });

  it('is the visual of the type the list is of over the tab\'s glyph, said by nothing', async () => {
    mount([ready({ pages: { widgets: listOf('layers', { resourceType: 'type:acme/widget' }) } })]);
    expect(await headerGlyph('Widgets')).toBe('rocket');
    expect(screen.getByRole('heading', { level: 1 }).closest('header')).not.toHaveTextContent('Widget type');
  });

  it('is the visual of the sidebar entry that opens the list, as its tab draws it', async () => {
    const sidebar = { label: 'Acme navigation', title: 'Acme', nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' as const, visual: 'type:acme/opened' }] };
    mount([ready({ sidebar, pages: { widgets: listOf('box') } })]);
    expect(await headerGlyph('Widgets')).toBe('server');
  });

  it('is the generic one for a glyph the kit does not have, never an empty tile', async () => {
    mount([ready({ pages: { widgets: listOf('no-such-glyph') } })]);
    expect(await headerGlyph('Widgets')).toBe('box');
  });

  it('stays the one of its tab once the plugin of the tab is turned off', async () => {
    let entries: readonly PluginEntry[] = [ready({ pages: { widgets: listOf('layers') } })];
    const told = new Set<() => void>();
    const plugins = { getSnapshot: () => entries, subscribe: (listener: () => void) => {
      told.add(listener);
      return () => told.delete(listener);
    } };
    render(<PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()} session={startedOn(entries)} />);
    await screen.findByRole('table');
    act(() => {
      entries = [];
      told.forEach((listener) => {
        listener();
      });
    });
    await screen.findByText('This plugin is not installed, or is turned off.');
    expect(screen.getByRole('tab').querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('layers');
    expect(screen.getByRole('heading', { level: 1 }).closest('header')?.querySelector('[data-ov-header-tile] svg')?.getAttribute('data-ov-glyph')).toBe('layers');
  });

  it('is the page\'s on a custom page that draws its own header with no tile', async () => {
    mount([ready({ pages: { widgets: { kind: 'custom', title: 'Fleet', icon: 'cloud', scope: 'plugin', Body: () => <PageHeader title="Fleet" /> } } })]);
    expect(await headerGlyph('Fleet')).toBe('cloud');
  });

  it.each([{ accent: 'orange', tone: 'orange' }, { accent: undefined, tone: 'neutral' }] as const)('is $tone for a plugin whose accent is $accent, as its sidebar is', async ({ accent, tone }) => {
    mount([ready({ plugin: { name: 'Acme', ...(accent === undefined ? {} : { accent }) }, pages: { widgets: listOf('layers') } })]);
    await screen.findByRole('table');
    expect(screen.getByRole('heading', { level: 1 }).closest('header')?.querySelector('[data-ov-header-tile]')?.getAttribute('data-ov-tone')).toBe(tone);
  });

  it.each([{ categoryGlyph: 'database', glyph: 'database' }, { categoryGlyph: undefined, glyph: 'box' }] as const)('is $glyph beside the name of a plugin that a new window still loads', async ({ categoryGlyph, glyph }) => {
    const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'loading', ...(categoryGlyph === undefined ? {} : { categoryGlyph }) }];
    const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(<PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()} />);
    expect(await headerGlyph('Acme plugin')).toBe(glyph);
  });

  it('is the puzzle on the first start, with no plugin installed', async () => {
    render(<PluginHost plugins={{ getSnapshot: () => NO_PLUGINS, subscribe: () => () => undefined }} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()} />);
    await screen.findByRole('button', { name: 'Browse plugins' });
    expect(await headerGlyph('Plugins')).toBe('puzzle');
  });
});

/** The glyph of each of the host's pages that has a header; `undefined`: the page draws no title here (the Extensions page's header needs the window's extension system, and its own tests hold it). A page that is added says here which it is. */
const HOST_GLYPHS: Readonly<Record<string, { readonly name: string; readonly glyph: string } | undefined>> = {
  home: { name: 'Home', glyph: 'house' },
  extensions: undefined,
  credentials: { name: 'Credentials', glyph: 'key-round' },
  'data-sources': { name: 'Data sources', glyph: 'cable' },
  'dev-plugins': { name: 'Dev plugins', glyph: 'wrench' },
  plugins: undefined,
  graph: undefined,
  operations: undefined,
};

describe('the glyph of a header of the host\'s own pages', () => {
  it('is said for every registered page', () => {
    expect(allHostPages().map(({ id }) => id).sort()).toEqual(Object.keys(HOST_GLYPHS).sort());
  });

  it.each(Object.entries(HOST_GLYPHS).flatMap(([id, header]) => (header === undefined ? [] : [{ id, ...header }])))('is $glyph on the page $id, whose name is all its heading says', async ({ id, name, glyph }) => {
    mount([], { plugin: 'host', page: id, connection: undefined, params: {} });
    expect(await headerGlyph(name)).toBe(glyph);
  });

  it('is its tab\'s on a header that names no tile', async () => {
    registerHostPage({ id: 'untiled', title: 'Untiled', icon: 'network', singleton: false, Page: () => <PageHeader title="Untiled" /> });
    mount([], { plugin: 'host', page: 'untiled', connection: undefined, params: {} });
    expect(await headerGlyph('Untiled')).toBe('network');
  });
});
