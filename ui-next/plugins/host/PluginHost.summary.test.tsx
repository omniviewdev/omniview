import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContextV1, ListPageViewV1, ListSummaryV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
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

// The figures of a list through the real chain (pages-summary): a plugin's list hook answers a summary of its rows beside its source, and the host draws it on the list page. The plugin is invented (Acme).

const SUMMARY: ListSummaryV1 = {
  stats: [{ label: 'Widgets', value: WIDGETS.length }],
  bar: {
    label: 'Widgets by kind',
    parts: [
      { label: 'alpha', value: 1, tone: 'blue' },
      { label: 'beta', value: 1, tone: 'purple' },
    ],
  },
};

/** A hook that answers the rows as a finished read, or as one still arriving, with the summary of them. */
const summed =
  (complete: boolean) =>
  (context: ContextV1): ListPageViewV1<Widget> => {
    const view = answering(WIDGETS)(context);
    return { ...view, source: { ...view.source, complete }, summary: SUMMARY };
  };

function mount(entry: PluginEntry) {
  const entries = [entry];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: startedOn(entries),
  };
  return render(<PluginHost {...props} />);
}

const plugin = (use: (context: ContextV1) => ListPageViewV1<Widget>): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({ pages: { widgets: widgetPage('Widgets', use) } }),
});

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the summary a list hook answers', () => {
  it("is drawn on the plugin's list page, under its header, with the bar and its key", async () => {
    mount(plugin(summed(true)));

    const values = await screen.findByRole('group', { name: 'Widgets summary' });
    expect(values.querySelector('[data-ov-part="stat"]')).toHaveTextContent('Widgets2');
    expect(
      screen.getByRole('img', { name: 'Widgets by kind: alpha 1 (50%); beta 1 (50%)' }),
    ).toBeInTheDocument();
    expect(document.querySelector('[data-list-part="summary-coverage"]')).toBeNull();
    expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(WIDGETS.length + 1);
  });

  it('says it is of the rows loaded so far while the plugin is still listing them', async () => {
    mount(plugin(summed(false)));

    await screen.findByRole('group', { name: 'Widgets summary' });
    expect(document.querySelector('[data-list-part="summary-coverage"]')).toHaveTextContent(
      'Of the 2 Widgets loaded so far',
    );
  });

  it('is absent from a list whose hook answers none, as before', async () => {
    mount(plugin(answering(WIDGETS)));

    await screen.findByRole('table');
    expect(document.querySelector('[data-list-part="summary"]')).toBeNull();
  });
});
