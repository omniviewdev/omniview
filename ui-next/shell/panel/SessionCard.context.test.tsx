import { ThemeProvider } from '@omniviewdev/kit';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { createPanelStore, type Route } from '../core/panel';
import type { TabLabels } from '../labels';
import { StaticShell } from '../testing';
import { PanelProvider } from './context';
import type { PanelCard } from './host';
import { SessionCard } from './SessionCard';
import { staticPanel } from './testing';

// Where a session belongs (`Session.context`, the descriptor the tabs of the top strip carry too) in what the bottom panel draws: the plugin and the connection are rows of the session's card, said once whoever says them, and the window's
// setting for the label of a tab (full, short, icon only) reaches the session tabs as it does the tabs of the strip.

const route: Route = { plugin: 'acme', contribution: 'item', params: { name: 'worker' } };
const CONTEXT = {
  plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'orange' as const } },
  connection: { id: 'north-57a082bd74', name: 'north', visual: 'conn:acme/north-57a082bd74' },
  resource: { kind: 'Item', name: 'worker' },
};

afterEach(cleanup);

function mountCard(card: PanelCard, context?: typeof CONTEXT) {
  const store = createPanelStore();
  store.registerTool({ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 });
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  store.openSession({
    id: 's1',
    tool: 'logs',
    plugin: 'acme',
    title: 'worker/app',
    state: 'running',
    route,
    ...(context === undefined ? {} : { context }),
  });
  render(
    <ThemeProvider>
      <PanelProvider panel={staticPanel({ store, cardOf: () => card })}>
        <SessionCard id="s1" />
      </PanelProvider>
    </ThemeProvider>,
  );
  const facts = () =>
    [...document.querySelectorAll('dt')].map((term) => [
      term.textContent,
      term.nextElementSibling?.textContent
        ?.replace(/\s+/g, ' ')
        .replace(/ · since .*$/, '')
        .trim(),
    ]);
  return { facts };
}

describe('the card of a session with a context', () => {
  it('has the plugin it is in, with its icon, and the connection by its name, before the facts its owner gives', () => {
    const { facts } = mountCard({ kind: 'Logs', facts: [['Group', 'checkout']] }, CONTEXT);
    expect(document.querySelector('[data-ov-part="plugin"]')?.textContent).toBe('Acme');
    expect(facts()).toEqual([
      ['Connection', 'north'],
      ['Group', 'checkout'],
      ['State', 'Running'],
    ]);
  });

  it("says the connection once: a fact of its owner under that label is the host's row, and every other fact stays", () => {
    const { facts } = mountCard(
      {
        kind: 'Logs',
        facts: [
          ['Connection', 'north (as the plugin says it)'],
          ['Group', 'checkout'],
        ],
      },
      CONTEXT,
    );
    expect(facts().map(([label]) => label)).toEqual(['Connection', 'Group', 'State']);
    expect(facts()[0]).toEqual(['Connection', 'north']);
  });

  it("is the card it was for a session the host says nothing of: no plugin line, and the owner's own connection fact", () => {
    const { facts } = mountCard({
      kind: 'Logs',
      facts: [
        ['Connection', 'north'],
        ['Group', 'checkout'],
      ],
    });
    expect(document.querySelector('[data-ov-part="plugin"]')).toBeNull();
    expect(facts()).toEqual([
      ['Connection', 'north'],
      ['Group', 'checkout'],
      ['State', 'Running'],
    ]);
  });

  it('draws no row for a connection whose name the window does not know: a key is never drawn', () => {
    const { facts } = mountCard(
      { kind: 'Logs' },
      {
        ...CONTEXT,
        connection: { id: 'north-57a082bd74', name: '', visual: 'conn:acme/north-57a082bd74' },
      },
    );
    expect(facts().map(([label]) => label)).toEqual(['State']);
    expect(document.body.textContent).not.toContain('57a082bd74');
  });
});

describe("the label of a session tab, by the window's setting", () => {
  const tabs = (labels?: TabLabels) => {
    const panel = staticPanel({
      tools: [{ id: 'terminal', label: 'Terminal', icon: 'terminal' }],
      sessions: [
        { tool: 'terminal', title: 'zsh', scope: 'north' },
        { tool: 'terminal', title: 'zsh', scope: 'south' },
      ],
      open: true,
    });
    render(
      <StaticShell registration={{ plugin: { name: 'Acme' } }} panel={panel} tabLabels={labels} />,
    );
    return screen
      .getAllByRole('tab')
      .filter((tab) => tab.closest('[data-shell-part="sessionTab"]') !== null);
  };

  it('is the name and the muted scope in full and in short, for where a session is never goes with its words, and the glyph alone for icon only', () => {
    expect(tabs().map((tab) => tab.textContent)).toEqual(['zsh north', 'zsh south']);
    cleanup();
    expect(tabs('short').map((tab) => tab.textContent)).toEqual(['zsh north', 'zsh south']);
    cleanup();
    const icons = tabs('icon');
    expect(icons.map((tab) => tab.textContent)).toEqual(['', '']);
    expect(icons.every((tab) => tab.querySelector('[data-ov-glyph]') !== null)).toBe(true);
    expect(
      icons.every(
        (tab) =>
          tab.closest('[data-shell-part="sessionTab"]')?.getAttribute('data-labels') === 'icon',
      ),
    ).toBe(true);
  });

  it('never changes what a session tab is named: the accessible name is the full one in every setting', () => {
    const names = (labels?: TabLabels) => {
      const found = tabs(labels).map((tab) => tab.getAttribute('aria-label'));
      cleanup();
      return found;
    };

    const full = names();
    expect(names('short')).toEqual(full);
    expect(names('icon')).toEqual(full);
    expect(full.every((name) => name?.startsWith('zsh'))).toBe(true);
  });
});
