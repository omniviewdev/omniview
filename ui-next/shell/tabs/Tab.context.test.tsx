import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { TabContext } from '../core/tabs';
import { StaticShell, staticTabs, type StaticPage } from '../testing';
import type { TabLabels } from '../labels';

// What a tab of the strip carries of where it belongs, and how much of its name it draws: the window's setting (full, short, icon only) changes the label and nothing else. The name, the card and the close control are the same in all
// three: a tab whose label is its glyph alone is still named, and a person can still close it.

const CONTEXT: TabContext = {
  plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'orange' } },
  connection: { id: 'north-57a082bd74', name: 'north', visual: 'conn:acme/north-57a082bd74' },
  resource: { kind: 'Worker', name: 'orders-api' },
};

const PAGES: readonly StaticPage[] = [
  {
    title: 'orders-api · Worker',
    icon: 'box',
    path: ['Acme', 'north', 'Workers', 'orders-api'],
    scope: 'north',
    context: CONTEXT,
  },
  {
    title: 'Workers',
    icon: 'layers',
    path: ['Acme', 'north', 'Workers'],
    scope: 'north',
    context: { plugin: CONTEXT.plugin, connection: CONTEXT.connection },
  },
];

afterEach(cleanup);

function mount(tabLabels?: TabLabels) {
  render(
    <StaticShell
      registration={{ plugin: { name: 'Acme' } }}
      tabs={staticTabs(PAGES)}
      tabLabels={tabLabels}
    />,
  );
  return screen.getAllByRole('tab');
}

describe("the label of a tab, by the window's setting", () => {
  it('is the title in full, and the name of the resource without its kind in short: a tab about no resource says its title in both', () => {
    expect(mount().map((tab) => tab.textContent)).toEqual(['orders-api · Worker', 'Workers']);
    cleanup();
    expect(mount('full').map((tab) => tab.textContent)).toEqual(['orders-api · Worker', 'Workers']);
    cleanup();
    expect(mount('short').map((tab) => tab.textContent)).toEqual(['orders-api', 'Workers']);
  });

  it('is the glyph alone for icon only: no text, no qualifier, and the tab keeps its glyph, its name and its close control', () => {
    const tabs = mount('icon');
    expect(tabs.map((tab) => tab.textContent)).toEqual(['', '']);
    for (const tab of tabs) {
      expect(tab.querySelector('[data-ov-glyph]')).not.toBeNull();
      expect(tab.closest('[data-shell-part="tab"]')).toHaveAttribute('data-labels', 'icon');
      expect(tab.parentElement?.querySelector('button[aria-hidden="true"]')).not.toBeNull();
    }
  });

  it('never changes what a tab is named: the accessible name is the full one in every setting', () => {
    const names = (labels?: TabLabels) => {
      const found = mount(labels).map((tab) => tab.getAttribute('aria-label'));
      cleanup();
      return found;
    };

    const full = names();
    expect(full).toEqual(['orders-api · Worker, north', 'Workers, north']);
    expect(names('short')).toEqual(full);
    expect(names('icon')).toEqual(full);
  });
});

describe('the card of a tab', () => {
  it('is the one rich card of the window and not a plain tip: the tab names its card by its id, and carries no tip of its own', () => {
    const tabs = mount();
    const ids = tabs.map((tab) => tab.getAttribute('data-tab-id'));
    expect(tabs.map((tab) => tab.getAttribute('data-ov-card'))).toEqual(
      ids.map((id) => `tab:${String(id)}`),
    );
    for (const tab of tabs) {
      expect(tab).not.toHaveAttribute('data-ov-tip');
      // The card is placed below the whole face, so it never covers the close control.
      expect(tab.closest('[data-shell-part="tab"]')).toHaveAttribute('data-ov-card-anchor');
    }
  });
});

// A narrow face cuts the title: the end of the NAME is what tells siblings apart, and the kind, which the glyph says too, is what gives way first.
describe('the title of a tab about a resource', () => {
  it('keeps the end of the name in its own part, ahead of the kind, and still reads whole', () => {
    const name = 'orders-worker-7d9f8b6c5-x2kqp';
    render(
      <StaticShell
        registration={{ plugin: { name: 'Acme' } }}
        tabs={staticTabs([
          {
            title: `${name} · Worker`,
            icon: 'box',
            path: ['Acme', name],
            context: { ...CONTEXT, resource: { kind: 'Worker', name } },
          },
        ])}
      />,
    );
    const tab = screen.getByRole('tab');
    expect(tab.textContent).toBe(`${name} · Worker`);
    const [ofName, ofKind] = tab.querySelectorAll('[dir="auto"] > *');
    expect(ofName?.textContent).toBe('orders-worker-7d9f8b6c5-x2kqp');
    expect(
      Array.from(ofName?.querySelectorAll('[data-ov-text]') ?? [], (part) =>
        part.getAttribute('data-ov-text'),
      ),
    ).toEqual(['orders-worker-7d9f8b6c5-x', '2kqp']);
    expect(ofKind?.textContent).toBe(' · Worker');
  });

  // A page may publish the whole `{name} · {Kind}` as its title and name no resource (a schema page, a saved tab): the same rule, split where the title says.
  it('splits a title that says its kind where the tab names no resource', () => {
    render(
      <StaticShell
        registration={{ plugin: { name: 'Acme' } }}
        tabs={staticTabs([
          {
            title: 'orders-worker-7d9f8b6c5-x2kqp · Worker',
            icon: 'box',
            path: ['Acme', 'orders'],
          },
        ])}
      />,
    );
    const [ofName, ofKind] = screen.getByRole('tab').querySelectorAll('[dir="auto"] > *');
    expect(ofName?.textContent).toBe('orders-worker-7d9f8b6c5-x2kqp');
    expect(
      Array.from(ofName?.querySelectorAll('[data-ov-text]') ?? [], (part) =>
        part.getAttribute('data-ov-text'),
      ),
    ).toEqual(['orders-worker-7d9f8b6c5-x', '2kqp']);
    expect(ofKind?.textContent).toBe(' · Worker');
  });

  it("draws a twin's short name as one part, without its kind, before the qualifier", () => {
    render(
      <StaticShell
        registration={{ plugin: { name: 'Acme' } }}
        tabs={staticTabs(
          ['north', 'south'].map((scope) => ({
            title: 'web-0 · Worker',
            icon: 'box' as const,
            path: ['Acme', 'web-0'],
            scope,
          })),
        )}
      />,
    );
    const title = screen.getAllByRole('tab')[0].querySelector('[dir="auto"]');
    expect(title).toHaveAttribute('data-whole');
    expect(title).toHaveTextContent(/^web-0$/);
    expect(screen.getAllByRole('tab')[0]).toHaveTextContent('north');
  });
});
