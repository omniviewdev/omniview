import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, isInaccessible, render, screen, within } from '@testing-library/react';
import type { ComponentType } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import type { IconName } from '../Icon';
import { LinkProvider } from '../Link';
import { MenuHost, type MenuAction, type MenuItem } from '../Menu';
import type { TileVisual } from '../KindTile';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { STALE_GRACE_MS } from '../StaleIndicator';
import {
  PageHeader,
  PageLiveProvider,
  PageTileProvider,
  type PageHeaderCommand,
  type PageHeaderCommands,
  type PageHeaderProps,
} from './PageHeader';
import * as examples from './PageHeader.examples';

const header = (props: Partial<PageHeaderProps> = {}) => (
  <MenuHost>
    <PageHeader title="orders-api" {...props} />
  </MenuHost>
);
const noop = () => undefined;
const command = (id: string, label: string, rest: Record<string, unknown> = {}) => ({
  id,
  label,
  onSelect: noop,
  ...rest,
});
const root = (container: HTMLElement) => container.firstElementChild as HTMLElement;
const nameOf = (element: Element) => element.getAttribute('aria-label') ?? element.textContent;

// The targets of a command that acts on one of several, invented: two replicas that run, and a worker that does not yet. `Drawn` changes what one of them draws.
type Targets = { readonly a: () => void; readonly b: () => void; readonly w: () => void };
type Drawn = {
  readonly label?: string;
  readonly metadata?: string;
  readonly icon?: IconName;
  readonly disabled?: boolean | string;
  readonly extra?: true;
  readonly fewer?: true;
};
const chosen = () => ({ a: vi.fn(), b: vi.fn(), w: vi.fn() });
const replica = (
  id: string,
  label: string,
  onSelect: () => void,
  rest: Partial<MenuAction> = {},
): MenuAction => ({
  kind: 'action',
  id,
  label,
  icon: 'server',
  metadata: 'Running',
  onSelect,
  ...rest,
});
const targetsOf = (on: Targets, over: Drawn = {}): readonly MenuItem[] => [
  {
    kind: 'group',
    id: 'replicas',
    label: 'Replicas',
    items: [
      replica('a', over.label ?? 'replica a', on.a, {
        metadata: over.metadata ?? 'Running',
        icon: over.icon ?? 'server',
        disabled: over.disabled ?? false,
      }),
      ...(over.fewer === true ? [] : [replica('b', 'replica b', on.b)]),
      ...(over.extra === true ? [replica('c', 'replica c', on.b)] : []),
    ],
  },
  {
    kind: 'group',
    id: 'workers',
    label: 'Workers',
    items: [
      replica('w1', 'worker 1', on.w, {
        metadata: 'Waiting',
        disabled: 'worker 1 is not running yet',
      }),
    ],
  },
];
const menuCommand = (
  on: Targets,
  onSelect: () => void,
  rest: Partial<PageHeaderCommand> = {},
): PageHeaderCommand => ({
  id: 'open',
  label: 'Open',
  icon: 'box',
  onSelect,
  menu: targetsOf(on),
  ...rest,
});

describe('PageHeader, the title (design 12 PH1)', () => {
  it('is a header whose one h1 is the title, a tab target for a script and not a tab stop', () => {
    const { container } = render(header());
    expect(root(container).tagName).toBe('HEADER');
    const title = screen.getByRole('heading', { level: 1, name: 'orders-api' });
    expect(title.getAttribute('tabindex')).toBe('-1');
    expect(title.hasAttribute('data-ov-clip')).toBe(true);
  });

  it('puts the secondary run in the same heading, muted, after a space', () => {
    render(header({ subtitle: 'checkout' }));
    const title = screen.getByRole('heading', { level: 1 });
    expect(title.textContent).toBe('orders-api checkout');
    expect(title.querySelector('span')?.textContent).toBe('checkout');
  });

  it('is a lower level for a specimen, with no tab target: a page has exactly one h1', () => {
    for (const level of [2, 3, 4] as const) {
      const { unmount } = render(header({ level }));
      expect(screen.getByRole('heading', { level }).hasAttribute('tabindex')).toBe(false);
      expect(screen.queryByRole('heading', { level: 1 })).toBeNull();
      unmount();
    }
  });

  it('refuses a header with no title: a header with no h1 is a defect', () => {
    expect(() => render(header({ title: '   ' }))).toThrow(TypeError);
  });
});

describe('PageHeader, the breadcrumb (design 12 PH3)', () => {
  it('is a named navigation holding the path, whose last part is the page', () => {
    const select = vi.fn();
    render(
      header({
        path: [
          { label: 'Acme', onSelect: select },
          { label: 'Items', onSelect: noop },
          { label: 'orders-api' },
        ],
      }),
    );
    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    const crumbs = within(nav).getAllByRole('listitem');
    expect(crumbs.map((crumb) => crumb.textContent)).toEqual(['Acme', 'Items', 'orders-api']);
    expect(within(nav).getByText('orders-api').getAttribute('aria-current')).toBe('page');
    fireEvent.click(within(nav).getByRole('button', { name: 'Acme' }));
    expect(select).toHaveBeenCalledTimes(1);
  });

  it('draws a link only for a part that has somewhere to go, and a chevron only between parts, hidden from assistive technology', () => {
    render(
      header({
        path: [{ label: 'Acme', onSelect: noop }, { label: 'Items' }, { label: 'orders-api' }],
      }),
    );
    const nav = screen.getByRole('navigation');
    expect(
      within(nav)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Acme']);
    const glyphs = nav.querySelectorAll('svg');
    expect(glyphs).toHaveLength(2);
    for (const glyph of glyphs) {
      expect(glyph.getAttribute('aria-hidden')).toBe('true');
      expect(glyph.getAttribute('data-ov-glyph')).toBe('chevron-right');
      expect(glyph.getAttribute('data-ov-size')).toBe('12');
    }
  });

  it('is not there without a path', () => {
    const { rerender } = render(header());
    expect(screen.queryByRole('navigation')).toBeNull();
    rerender(header({ path: [] }));
    expect(screen.queryByRole('navigation')).toBeNull();
  });
});

describe('PageHeader, the kind tile (design 13 GL1)', () => {
  it('draws the tile of the kind before the title, decorative, 20 px', () => {
    const { container } = render(header({ tile: { icon: 'box', tone: 'blue' } }));
    const tile = container.querySelector('[data-ov-header-tile]');
    expect(tile).not.toBeNull();
    expect(tile?.getAttribute('aria-hidden')).toBe('true');
    expect(tile?.getAttribute('data-ov-tone')).toBe('blue');
    expect(tile?.getAttribute('data-ov-size')).toBe('20');
    expect(tile?.compareDocumentPosition(screen.getByRole('heading')) ?? 0).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(root(container).querySelector('[data-ov-tile]')).not.toBeNull();
  });

  it("draws the object's resolved visual over the kind's glyph, and speaks its identity only when the title and facts do not say it", () => {
    const visuals: Readonly<Record<string, TileVisual>> = {
      'res:monitor': { icon: 'layers', identity: 'Monitor' },
    };
    const source: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
    const props: Partial<PageHeaderProps> = {
      tile: { icon: 'box', visual: 'res:monitor', type: 'type:monitors' },
    };
    const drawn = (more: Partial<PageHeaderProps> = {}) => (
      <VisualSourceProvider source={source}>{header({ ...props, ...more })}</VisualSourceProvider>
    );
    const { container, rerender } = render(drawn());
    expect(
      container.querySelector('[data-ov-header-tile] svg')?.getAttribute('data-ov-glyph'),
    ).toBe('layers');
    expect(isInaccessible(screen.getByText('Monitor'))).toBe(false);
    expect(screen.getByRole('heading', { name: 'orders-api' })).toBeDefined();

    rerender(drawn({ title: 'monitor' }));
    expect(screen.getAllByText(/^monitor$/iu)).toHaveLength(1);

    rerender(drawn({ facts: [{ text: 'Monitor' }] }));
    expect(screen.getAllByText('Monitor')).toHaveLength(1);
  });

  it('is not there without one', () => {
    const { container } = render(header());
    expect(container.querySelector('[data-ov-header-tile]')).toBeNull();
  });

  it('stands beside both lines, 32 px, when the header has an identity line: a state, a fact, a reason or a note', () => {
    const lines: ReadonlyArray<readonly [string, Partial<PageHeaderProps>]> = [
      ['a state', { state: { role: 'running', label: 'Running' } }],
      ['a fact', { facts: [{ text: 'Deployment' }] }],
      ['a note', { note: 'Name and group · step 1 of 3' }],
      [
        'a reason',
        {
          commands: {
            primary: command('create', 'Create', { disabledReason: 'Another change is running' }),
          },
        },
      ],
    ];
    for (const [what, props] of lines) {
      const { container, unmount } = render(
        header({ tile: { icon: 'box', tone: 'blue' }, ...props }),
      );
      expect(
        container.querySelector('[data-ov-header-tile]')?.getAttribute('data-ov-size'),
        what,
      ).toBe('32');
      expect(container.querySelector('[data-ov-row]')?.getAttribute('data-ov-tile'), what).toBe(
        'tall',
      );
      unmount();
    }
  });

  it('stays the 20 px glyph on the title row when there is nothing under the title to stand beside', () => {
    const { container } = render(
      header({
        tile: { icon: 'box', tone: 'blue' },
        operation: null,
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    expect(container.querySelector('[data-ov-header-tile]')?.getAttribute('data-ov-size')).toBe(
      '20',
    );
    expect(container.querySelector('[data-ov-row]')?.getAttribute('data-ov-tile')).toBe('');
  });
});

describe('PageHeader, the tile of the page it is on', () => {
  const visuals: Readonly<Record<string, TileVisual>> = {
    'type:monitors': { icon: 'layers', identity: 'Monitor kind' },
  };
  const source: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
  const on = (props: Partial<PageHeaderProps> = {}) =>
    render(
      <VisualSourceProvider source={source}>
        <PageTileProvider tile={{ icon: 'box', type: 'type:monitors' }}>
          {header(props)}
        </PageTileProvider>
      </VisualSourceProvider>,
    ).container;
  const glyph = (container: HTMLElement) =>
    container.querySelector('[data-ov-header-tile] svg')?.getAttribute('data-ov-glyph');

  it("is drawn by a page's header that names none, and announces nothing beside the title", () => {
    expect(glyph(on())).toBe('layers');
    expect(screen.queryByText('Monitor kind')).toBeNull();
  });

  it("gives way to the header's own", () => {
    expect(glyph(on({ tile: { icon: 'database' } }))).toBe('database');
  });

  it("is not drawn by a header that is not the page's", () => {
    expect(on({ level: 2 }).querySelector('[data-ov-header-tile]')).toBeNull();
  });
});

describe('PageHeader, the identity line (design 12 PH3, FS1)', () => {
  it('is not drawn when there is no state, no fact, no reason and no note: no empty band', () => {
    const { container } = render(
      header({ commands: { utility: command('refresh', 'Refresh items') } }),
    );
    expect(container.querySelector('[data-ov-meta]')).toBeNull();
  });

  it('starts with the state: the glyph and the word of its role, in a chip', () => {
    const { container } = render(
      header({ state: { role: 'running', label: 'Running' }, facts: [{ text: 'Deployment' }] }),
    );
    const meta = container.querySelector<HTMLElement>('[data-ov-meta]')!;
    expect(meta.firstElementChild?.getAttribute('data-ov-state-chip')).toBe('');
    expect(
      within(meta).getByText('Running').closest('[data-ov-role]')?.getAttribute('data-ov-role'),
    ).toBe('running');
  });

  it('draws the tile of the connection that a fact names in place of its glyph, also where the fact is a link', () => {
    const identity = { visual: 'conn:acme/north', name: 'north' };
    const { container } = render(
      <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
        {header({
          facts: [
            { text: 'north', icon: 'server', identity },
            { text: '3 in north', identity, to: { page: 'items' } },
          ],
        })}
      </LinkProvider>,
    );
    const facts = [...container.querySelectorAll('[data-ov-fact]')];
    expect(facts).toHaveLength(2);
    for (const fact of facts) {
      expect(fact.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters')).toBe('N');
      expect(fact.querySelector('svg')).toBeNull();
    }
  });

  it('stops the progress glyph when a live page becomes a snapshot', () => {
    const { container, rerender } = render(
      header({ state: { role: 'progress', label: 'Copying' } }),
    );
    const motion = () =>
      container.querySelector('[data-ov-state-chip] svg')?.getAttribute('data-ov-icon-motion');
    expect(motion()).toBe('spin');
    rerender(header({ state: { role: 'progress', label: 'Copying', motion: 'still' } }));
    expect(motion()).toBeNull();
  });

  it('keeps a progress state that waits to start as the clock, not the loader', () => {
    const { container } = render(
      header({ state: { role: 'progress', label: 'Pending', queued: true } }),
    );
    expect(container.querySelector('[data-ov-glyph="clock"]')).not.toBeNull();
  });

  it('lists the facts in order, at most four, the text of each cut by an ellipsis when it does not fit', () => {
    const facts = ['a', 'b', 'c', 'd', 'e'].map((text) => ({ text }));
    const { container } = render(header({ facts }));
    const drawn = [...container.querySelectorAll('[data-ov-fact]')];
    expect(drawn.map((fact) => fact.textContent)).toEqual(['a', 'b', 'c', 'd']);
    for (const fact of drawn) {
      expect(fact.querySelector('[data-ov-clip]')).not.toBeNull();
    }
  });

  it('draws a mono fact in the code face, and a glyph before it', () => {
    const { container } = render(
      header({ facts: [{ text: 'i-0a1b2c3d', mono: true, icon: 'server' }] }),
    );
    const fact = container.querySelector<HTMLElement>('[data-ov-fact]')!;
    expect(fact.getAttribute('data-ov-mono')).toBe('');
    expect(fact.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('server');
  });

  it('gives a fact a Copy button, named for what it copies, that calls onCopy and stays whole when the text is cut', () => {
    const onCopy = vi.fn();
    render(header({ facts: [{ text: 'i-0a1b2c3d', copy: { label: 'id', onCopy } }] }));
    const copy = screen.getByRole('button', { name: 'Copy id' });
    fireEvent.click(copy);
    expect(onCopy).toHaveBeenCalledTimes(1);
  });

  it('is one plain note instead of facts when it is given a note, 16 px and not 28', () => {
    const { container } = render(header({ note: 'Name and group · step 1 of 3' }));
    const meta = container.querySelector<HTMLElement>('[data-ov-meta]')!;
    expect(meta.textContent).toBe('Name and group · step 1 of 3');
    expect(meta.getAttribute('data-ov-line')).toBe('plain');
  });

  it('is the 28 px line, never plain, as soon as it holds a state or a fact', () => {
    const { container } = render(header({ state: { role: 'healthy', label: 'Ready' } }));
    expect(
      container.querySelector<HTMLElement>('[data-ov-meta]')!.hasAttribute('data-ov-line'),
    ).toBe(false);
  });
});

describe('PageHeader, the commands (design 12 PH2)', () => {
  let popoverRule: HTMLStyleElement;

  beforeEach(() => {
    // jsdom's default stylesheet hides every popover that is not `:popover-open`, a state it cannot match, so nothing in the overflow menu could be
    // found by role. A browser shows the popover once showPopover has run.
    popoverRule = document.createElement('style');
    popoverRule.textContent = '[popover] { display: block; }';
    document.head.append(popoverRule);
  });

  afterEach(() => {
    popoverRule.remove();
  });

  const full: PageHeaderProps['commands'] = {
    primary: command('scale', 'Scale', { icon: 'box' }),
    secondary: [command('edit', 'Edit'), command('restart', 'Restart')],
    danger: command('delete', 'Delete'),
    utility: command('refresh', 'Refresh items'),
    menu: [{ id: 'labels', label: 'Edit labels', onSelect: noop }],
  };

  it('is one named group, "<title> commands" unless it is given a name', () => {
    const { rerender } = render(header({ commands: full }));
    expect(screen.getByRole('group', { name: 'orders-api commands' })).toBeTruthy();
    rerender(header({ commands: full, label: 'Deployment commands' }));
    expect(screen.getByRole('group', { name: 'Deployment commands' })).toBeTruthy();
  });

  it('is not drawn when there is no command at all', () => {
    render(header());
    expect(screen.queryByRole('group')).toBeNull();
  });

  it('draws the commands in the one fixed order: primary, secondaries, danger, utility, overflow last', () => {
    render(header({ commands: full }));
    const lane = screen.getByRole('group', { name: 'orders-api commands' });
    expect(within(lane).getAllByRole('button').map(nameOf)).toEqual([
      'Scale',
      'Edit',
      'Restart',
      'Delete',
      'Refresh items',
      'More actions for orders-api',
    ]);
  });

  it.each([
    { trigger: 'Open', item: 'replica a' },
    { trigger: 'More actions for orders-api', item: 'Edit labels' },
  ])(
    'retires an open $trigger menu on a scope change without remounting Refresh',
    ({ trigger, item }) => {
      const previous = vi.fn();
      const current = vi.fn();
      const refresh = vi.fn();
      const scopedHeader = (menuRevision: string, onSelect: () => void) =>
        header({
          menuRevision,
          commands: {
            primary: menuCommand({ a: onSelect, b: noop, w: noop }, noop),
            menu: [{ id: 'labels', label: 'Edit labels', onSelect }],
            utility: { id: 'refresh', label: 'Refresh items', onSelect: refresh },
          },
        });
      const { rerender } = render(scopedHeader('previous-scope', previous));
      const refreshButton = screen.getByRole('button', { name: 'Refresh items' });
      const triggerButton = screen.getByRole('button', { name: trigger });
      fireEvent.click(triggerButton);
      expect(screen.getByRole('menuitem', { name: item })).toBeTruthy();

      rerender(scopedHeader('current-scope', current));
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(triggerButton);
      expect(screen.getByRole('button', { name: 'Refresh items' })).toBe(refreshButton);
      fireEvent.click(refreshButton);
      expect(refresh).toHaveBeenCalledOnce();

      fireEvent.click(triggerButton);
      fireEvent.click(screen.getByRole('menuitem', { name: item }));
      expect(previous).not.toHaveBeenCalled();
      expect(current).toHaveBeenCalledOnce();
    },
  );

  it('paints the primary filled, the secondaries bordered, the danger bordered with a red label and never filled', () => {
    render(header({ commands: full }));
    const attribute = (name: string, key: string) =>
      screen.getByRole('button', { name }).getAttribute(key);
    expect(attribute('Scale', 'data-ov-variant')).toBe('primary');
    expect(attribute('Edit', 'data-ov-variant')).toBe('secondary');
    expect(attribute('Restart', 'data-ov-variant')).toBe('secondary');
    expect(attribute('Delete', 'data-ov-variant')).toBe('secondary');
    expect(attribute('Delete', 'data-ov-tone')).toBe('danger');
    expect(attribute('Edit', 'data-ov-tone')).toBe('neutral');
  });

  it('draws at most two secondaries, and moves the rest into the overflow menu', () => {
    const select = vi.fn();
    render(
      header({
        commands: {
          secondary: [
            command('a', 'Alpha'),
            command('b', 'Beta'),
            { id: 'c', label: 'Gamma', onSelect: select },
          ],
        },
      }),
    );
    const lane = screen.getByRole('group', { name: 'orders-api commands' });
    expect(within(lane).getAllByRole('button').map(nameOf)).toEqual([
      'Alpha',
      'Beta',
      'More actions for orders-api',
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Gamma' }));
    expect(select).toHaveBeenCalledTimes(1);
  });

  it('calls the command that was chosen', () => {
    const select = vi.fn();
    render(header({ commands: { primary: { id: 'scale', label: 'Scale', onSelect: select } } }));
    fireEvent.click(screen.getByRole('button', { name: 'Scale' }));
    expect(select).toHaveBeenCalledTimes(1);
  });

  it("draws a primary's glyph before its label, and the label names it", () => {
    render(header({ commands: { primary: command('scale', 'Scale', { icon: 'box' }) } }));
    const button = screen.getByRole('button', { name: 'Scale' });
    expect(button.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('box');
  });

  describe('the utility', () => {
    it('is one icon-only command named by its own label, with the refresh glyph unless it has another', () => {
      const { rerender } = render(
        header({ commands: { utility: command('refresh', 'Refresh items') } }),
      );
      const button = screen.getByRole('button', { name: 'Refresh items' });
      expect(button.textContent).toBe('');
      expect(button.getAttribute('data-ov-shape')).toBe('icon');
      expect(button.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('refresh');
      expect(button.getAttribute('data-ov-tip')).toBe('Refresh items');
      rerender(header({ commands: { utility: command('copy', 'Copy list', { icon: 'copy' }) } }));
      expect(
        screen
          .getByRole('button', { name: 'Copy list' })
          .querySelector('svg')
          ?.getAttribute('data-ov-glyph'),
      ).toBe('copy');
    });

    it('stays focusable while it cannot be used, and does nothing, with its reason described (design 14 P2)', () => {
      const select = vi.fn();
      render(
        header({
          commands: {
            utility: {
              id: 'refresh',
              label: 'Refresh items',
              onSelect: select,
              disabledReason: 'Refreshing',
            },
          },
        }),
      );
      const button = screen.getByRole('button', { name: 'Refresh items' });
      expect(button.getAttribute('aria-disabled')).toBe('true');
      expect(button.hasAttribute('disabled')).toBe(false);
      expect(button.getAttribute('aria-describedby')).toBeTruthy();
      fireEvent.click(button);
      expect(select).not.toHaveBeenCalled();
    });

    it('does not make an identity line of its reason: it would move the page below when the reason comes and goes', () => {
      const { container } = render(
        header({
          commands: {
            utility: {
              id: 'refresh',
              label: 'Refresh items',
              onSelect: noop,
              disabledReason: 'Refreshing',
            },
          },
        }),
      );
      expect(container.querySelector('[data-ov-meta]')).toBeNull();
    });

    it('says it is busy at once', () => {
      render(
        header({
          commands: {
            utility: { id: 'refresh', label: 'Refresh items', onSelect: noop, busy: true },
          },
        }),
      );
      expect(screen.getByRole('button', { name: 'Refresh items' }).getAttribute('aria-busy')).toBe(
        'true',
      );
    });
  });

  describe('a command that cannot be used (design 14 P2, 04 DR1)', () => {
    it('keeps its button and writes the first reason in the identity line as muted text, where it is read', () => {
      const { container } = render(
        header({
          commands: {
            primary: command('scale', 'Scale', { disabledReason: 'Another change is running' }),
            secondary: [command('edit', 'Edit', { disabledReason: 'Not allowed' })],
          },
        }),
      );
      expect(screen.getByRole('button', { name: 'Scale' }).getAttribute('aria-disabled')).toBe(
        'true',
      );
      expect(screen.getByRole('button', { name: 'Edit' }).getAttribute('aria-disabled')).toBe(
        'true',
      );
      const meta = container.querySelector<HTMLElement>('[data-ov-meta]')!;
      expect(meta.querySelector('[data-ov-reason]')?.textContent).toBe('Another change is running');
    });

    it('takes the reason of the danger command too, after the others', () => {
      const { container } = render(
        header({
          commands: { danger: command('delete', 'Delete', { disabledReason: 'Protected' }) },
        }),
      );
      expect(container.querySelector('[data-ov-reason]')?.textContent).toBe('Protected');
    });
  });

  describe('while the page is stale', () => {
    const STALE = 'Items may be out of date. Showing the last results received. Refresh to update.';
    const described = (button: HTMLElement) =>
      document.getElementById(button.getAttribute('aria-describedby') ?? '')?.textContent;
    const run = { scale: vi.fn(), edit: vi.fn(), labels: vi.fn(), refresh: vi.fn() };
    const commands = (): PageHeaderProps['commands'] => ({
      primary: command('scale', 'Scale', { onSelect: run.scale }),
      secondary: [command('edit', 'Edit', { onSelect: run.edit })],
      utility: command('refresh', 'Refresh items', { onSelect: run.refresh }),
      menu: [{ id: 'labels', label: 'Edit labels', onSelect: run.labels }],
    });
    // A command that is unavailable holds its reason in a hidden description inside its button: its name is the label it starts with.
    const names = () =>
      [...screen.getByRole('group', { name: 'orders-api commands' }).children].map(
        (child) => child.getAttribute('aria-label') ?? child.firstChild?.textContent,
      );

    afterEach(() => {
      for (const fn of Object.values(run)) {
        fn.mockClear();
      }
    });

    it("holds the labelled commands where they are, unavailable for the mark's label from the moment it is set, and Refresh as the page gave it", () => {
      const { rerender } = render(header({ commands: commands() }));
      const before = names();
      rerender(header({ commands: commands(), stale: { label: STALE } }));
      // The grace has not elapsed: the mark is not drawn, the commands are already unavailable and nothing moved.
      expect(screen.queryByRole('img', { name: STALE })).toBeNull();
      expect(names()).toEqual(before);
      for (const name of ['Scale', 'Edit']) {
        const button = screen.getByRole('button', { name });
        expect(button.getAttribute('aria-disabled'), name).toBe('true');
        expect(button.hasAttribute('disabled'), name).toBe(false);
        expect(described(button), name).toBe(STALE);
        fireEvent.click(button);
      }

      expect(run.scale).not.toHaveBeenCalled();
      expect(run.edit).not.toHaveBeenCalled();
      const refresh = screen.getByRole('button', { name: 'Refresh items' });
      expect(refresh.hasAttribute('aria-disabled')).toBe(false);
      fireEvent.click(refresh);
      expect(run.refresh).toHaveBeenCalledOnce();

      rerender(header({ commands: commands() }));
      for (const name of ['Scale', 'Edit']) {
        expect(screen.getByRole('button', { name }).hasAttribute('aria-disabled'), name).toBe(
          false,
        );
      }

      fireEvent.click(screen.getByRole('button', { name: 'Scale' }));
      expect(run.scale).toHaveBeenCalledOnce();
    });

    it("writes no reason in the identity line, where a line that came and went with the mark would move the page, and keeps a command's own reason", () => {
      const { container, rerender } = render(
        header({ commands: commands(), stale: { label: STALE } }),
      );
      expect(container.querySelector('[data-ov-meta]')).toBeNull();
      rerender(
        header({
          commands: {
            ...commands(),
            primary: command('scale', 'Scale', { disabledReason: 'Another change is running' }),
          },
          stale: { label: STALE },
        }),
      );
      expect(container.querySelector('[data-ov-reason]')?.textContent).toBe(
        'Another change is running',
      );
      expect(described(screen.getByRole('button', { name: 'Scale' }))).toBe(STALE);
    });

    it('holds the overflow entries too: the trigger stays, and an entry opens as unavailable and runs nothing', () => {
      const { rerender } = render(header({ commands: commands(), stale: { label: STALE } }));
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const entry = screen.getByRole('menuitem', { name: 'Edit labels' });
      expect(entry.getAttribute('aria-disabled')).toBe('true');
      fireEvent.click(entry);
      expect(run.labels).not.toHaveBeenCalled();

      fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
      rerender(header({ commands: commands() }));
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(
        screen.getByRole('menuitem', { name: 'Edit labels' }).hasAttribute('aria-disabled'),
      ).toBe(false);
    });

    it('keeps the chevron of a command that has targets and opens nothing', () => {
      const on = chosen();
      render(header({ commands: { primary: menuCommand(on, noop) }, stale: { label: STALE } }));
      const button = screen.getByRole('button', { name: 'Open' });
      expect(button.querySelector('svg[data-ov-chevron]')).not.toBeNull();
      fireEvent.click(button);
      expect(screen.queryByRole('menu')).toBeNull();
    });
  });

  describe('a command that acts on one of several targets', () => {
    const place = (on: Targets, run: () => void, rest: Partial<PageHeaderCommand> = {}) =>
      header({ commands: { primary: menuCommand(on, run, rest) } });
    const trigger = () => screen.getByRole('button', { name: 'Open' });
    const glyphs = (button: HTMLElement) =>
      [...button.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-ov-glyph'));

    it('is a menu button, with its label and a chevron after it, and its press opens the targets instead of running the command', () => {
      const run = vi.fn();
      render(place(chosen(), run));
      const button = trigger();
      expect(button.getAttribute('aria-haspopup')).toBe('menu');
      expect(button.textContent).toBe('Open');
      expect(glyphs(button)).toEqual(['box', 'chevron-down']);
      expect(button.querySelectorAll('svg')[1]?.getAttribute('data-ov-size')).toBe('12');
      expect(screen.queryByRole('menu')).toBeNull();
      fireEvent.click(button);
      expect(screen.getByRole('menu', { name: 'Open' })).toBeTruthy();
      expect(button.getAttribute('aria-expanded')).toBe('true');
      expect(run).not.toHaveBeenCalled();
    });

    it('offers the targets as a menu draws them: in groups under their label, each with its glyph and its state text, and one that cannot be used with its reason', () => {
      render(place(chosen(), noop));
      fireEvent.click(trigger());
      const menu = screen.getByRole('menu', { name: 'Open' });
      expect(
        within(menu)
          .getAllByRole('group')
          .map((group) => group.getAttribute('aria-label')),
      ).toEqual(['Replicas', 'Workers']);
      const items = within(menu).getAllByRole('menuitem');
      expect(
        items.map((item) => [
          item.getAttribute('aria-label'),
          item.querySelector('[data-ov-menu-metadata]')?.textContent,
        ]),
      ).toEqual([
        ['replica a', 'Running'],
        ['replica b', 'Running'],
        ['worker 1', 'Waiting'],
      ]);
      for (const item of items) {
        expect(item.querySelector('[data-ov-menu-icon]')).not.toBeNull();
      }

      const waiting = within(menu).getByRole('menuitem', { name: 'worker 1' });
      expect(waiting.getAttribute('aria-disabled')).toBe('true');
      expect(waiting.getAttribute('data-ov-tip')).toBe('worker 1 is not running yet');
      expect(waiting.getAttribute('aria-description')).toBe('worker 1 is not running yet; Waiting');
    });

    it("runs the target that is chosen, closes the menu with the focus back on the button, and never runs the command's own onSelect", () => {
      const on = chosen();
      const run = vi.fn();
      render(place(on, run));
      fireEvent.click(trigger());
      fireEvent.click(screen.getByRole('menuitem', { name: 'replica b' }));
      expect(on.b).toHaveBeenCalledOnce();
      expect(on.a).not.toHaveBeenCalled();
      expect(run).not.toHaveBeenCalled();
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(trigger());
    });

    it('does not run a target that cannot be used, and the menu stays open for another', () => {
      const on = chosen();
      render(place(on, noop));
      fireEvent.click(trigger());
      fireEvent.click(screen.getByRole('menuitem', { name: 'worker 1' }));
      expect(on.w).not.toHaveBeenCalled();
      expect(screen.getByRole('menu')).toBeTruthy();
    });

    it('opens from the keyboard as a dropdown does: ArrowDown at the first target that can be used, ArrowUp at the last, Enter and Space as the click they make, Escape back to the button', () => {
      render(place(chosen(), noop));
      const button = trigger();
      button.focus();
      fireEvent.keyDown(button, { key: 'ArrowDown' });
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'replica a' }));
      fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(button);

      // worker 1 cannot be used, so the last one that can is replica b
      fireEvent.keyDown(button, { key: 'ArrowUp' });
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'replica b' }));
      fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });

      // a native button turns Enter and Space into a click with no pointer
      fireEvent.click(button, { detail: 0 });
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'replica a' }));
    });

    it('does not open while it cannot be used, and keeps its chevron so the control keeps its shape', () => {
      const run = vi.fn();
      render(place(chosen(), run, { disabledReason: 'No replica is running' }));
      const button = screen.getByRole('button', {
        name: 'Open',
        description: 'No replica is running',
      });
      expect(button.getAttribute('aria-disabled')).toBe('true');
      expect(glyphs(button)).toEqual(['box', 'chevron-down']);
      expect(button.hasAttribute('aria-haspopup')).toBe(false);
      fireEvent.click(button);
      fireEvent.keyDown(button, { key: 'ArrowDown' });
      expect(screen.queryByRole('menu')).toBeNull();
      expect(run).not.toHaveBeenCalled();
    });

    it('is a menu button again when the reason goes away', () => {
      const on = chosen();
      const { rerender } = render(place(on, noop, { disabledReason: 'No replica is running' }));
      const button = trigger();
      rerender(place(on, noop));
      expect(trigger()).toBe(button);
      expect(button.getAttribute('aria-haspopup')).toBe('menu');
      fireEvent.click(button);
      expect(screen.getByRole('menu', { name: 'Open' })).toBeTruthy();
    });

    it.each([
      ['no targets', undefined],
      ['an empty list of them', []],
    ] as const)(
      'is the plain command it always was with %s: no chevron, no popup, and its press runs onSelect',
      (_what, menu) => {
        const run = vi.fn();
        render(place(chosen(), run, { menu }));
        const button = trigger();
        expect(glyphs(button)).toEqual(['box']);
        expect(button.hasAttribute('aria-haspopup')).toBe(false);
        expect(button.hasAttribute('data-ov-menu')).toBe(false);
        fireEvent.click(button);
        expect(run).toHaveBeenCalledOnce();
        expect(screen.queryByRole('menu')).toBeNull();
      },
    );

    it('keeps its button, and the focus on it, when its targets come and go', () => {
      const on = chosen();
      const run = vi.fn();
      const { rerender } = render(place(on, run, { menu: [] }));
      const button = trigger();
      button.focus();
      rerender(place(on, run));
      expect(trigger()).toBe(button);
      expect(document.activeElement).toBe(button);
      expect(glyphs(button)).toEqual(['box', 'chevron-down']);
      expect(button.getAttribute('aria-haspopup')).toBe('menu');
      rerender(place(on, run, { menu: [] }));
      expect(trigger()).toBe(button);
      expect(document.activeElement).toBe(button);
      expect(glyphs(button)).toEqual(['box']);
      fireEvent.click(button);
      expect(run).toHaveBeenCalledOnce();
    });

    it.each(['primary', 'secondary', 'danger'] as const)(
      'is the same on the %s command',
      (kind) => {
        const on = chosen();
        const given = menuCommand(on, noop);
        const commands: PageHeaderCommands =
          kind === 'primary'
            ? { primary: given }
            : kind === 'danger'
              ? { danger: given }
              : { secondary: [given] };
        render(header({ commands }));
        expect(trigger().getAttribute('aria-haspopup')).toBe('menu');
        fireEvent.click(trigger());
        fireEvent.click(screen.getByRole('menuitem', { name: 'replica a' }));
        expect(on.a).toHaveBeenCalledOnce();
      },
    );

    it.each([
      ["a target's label", { label: 'replica z' }, 'replica z', 'Running', false],
      ['its state text', { metadata: 'Restarting' }, 'replica a', 'Restarting', false],
      [
        'a mark that it cannot be used',
        { disabled: 'replica a is restarting' },
        'replica a',
        'Running',
        true,
      ],
    ] as const)(
      'redraws an open menu in place when a target changes: %s',
      (_what, over, name, state, disabled) => {
        const on = chosen();
        const { rerender } = render(place(on, noop));
        fireEvent.click(trigger());
        const menu = screen.getByRole('menu');
        const item = screen.getByRole('menuitem', { name: 'replica a' });
        item.focus();
        rerender(place(on, noop, { menu: targetsOf(on, over) }));
        expect(screen.getByRole('menu')).toBe(menu);
        expect(screen.getByRole('menuitem', { name })).toBe(item);
        expect(document.activeElement).toBe(item);
        expect(item.textContent).toContain(state);
        expect(item.getAttribute('aria-disabled')).toBe(disabled ? 'true' : null);
      },
    );

    it('runs the newest target that is chosen, and draws the targets of an open menu as they are now', () => {
      const old = chosen();
      const now = chosen();
      const at = (targets: readonly MenuItem[]) =>
        header({ commands: { primary: menuCommand(old, noop, { menu: targets }) } });
      const { rerender } = render(at(targetsOf(old)));
      fireEvent.click(trigger());
      rerender(at(targetsOf(now, { fewer: true })));
      expect(screen.queryByRole('menuitem', { name: 'replica b' })).toBeNull();
      fireEvent.click(screen.getByRole('menuitem', { name: 'replica a' }));
      expect([old.a.mock.calls.length, now.a.mock.calls.length]).toEqual([0, 1]);
    });

    it('keeps an open menu, with its targets unavailable for the reason, while the command cannot be used', () => {
      const on = chosen();
      const { rerender } = render(place(on, noop));
      fireEvent.click(trigger());
      const menu = screen.getByRole('menu');
      rerender(place(on, noop, { disabledReason: 'No replica is running' }));
      expect(screen.getByRole('menu')).toBe(menu);
      expect(screen.getByRole('menuitem', { name: 'replica a' }).getAttribute('data-ov-tip')).toBe(
        'No replica is running',
      );
      rerender(place(on, noop));
      expect(
        screen.getByRole('menuitem', { name: 'replica a' }).hasAttribute('aria-disabled'),
      ).toBe(false);
    });

    it('keeps an open menu across a redraw that changes nothing it draws', () => {
      const on = chosen();
      const { rerender } = render(place(on, noop));
      fireEvent.click(trigger());
      const menu = screen.getByRole('menu');
      rerender(header({ note: 'Read-only details', commands: { primary: menuCommand(on, noop) } }));
      expect(screen.getByRole('menu')).toBe(menu);
    });

    it("has examples that show what it documents: TargetMenu's menu buttons open their targets, TargetMenuDisabled keeps a chevron and opens nothing, OverflowSubmenu has a submenu row for each", () => {
      const { unmount } = render(
        <MenuHost>
          <examples.TargetMenu />
        </MenuHost>,
      );
      const popups = () =>
        screen
          .getAllByRole('button')
          .filter((button) => button.getAttribute('aria-haspopup') === 'menu')
          .map(nameOf);
      expect(popups()).toEqual(['Attach', 'Watch', 'More actions for orders-api']);
      fireEvent.click(screen.getByRole('button', { name: 'Attach' }));
      expect(
        within(screen.getByRole('menu', { name: 'Attach' }))
          .getAllByRole('menuitem')
          .map(nameOf),
      ).toEqual(['replica a', 'replica b', 'worker 1', 'worker 2']);
      expect(screen.getByRole('menuitem', { name: 'worker 1' }).getAttribute('aria-disabled')).toBe(
        'true',
      );
      unmount();

      const disabled = render(
        <MenuHost>
          <examples.TargetMenuDisabled />
        </MenuHost>,
      );
      const attach = screen.getByRole('button', { name: 'Attach' });
      expect(attach.getAttribute('aria-disabled')).toBe('true');
      expect(attach.querySelector('[data-ov-glyph="chevron-down"]')).not.toBeNull();
      fireEvent.click(attach);
      expect(screen.queryByRole('menu')).toBeNull();
      disabled.unmount();

      render(
        <MenuHost>
          <examples.OverflowSubmenu />
        </MenuHost>,
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for Items' }));
      const rows = screen.getAllByRole('menuitem');
      expect(rows.map((row) => [nameOf(row), row.getAttribute('aria-haspopup')])).toEqual([
        ['Attach', 'menu'],
        ['Copy list link', null],
        ['Send to', 'menu'],
      ]);
    });
  });

  describe('the overflow menu (design 14 PX1)', () => {
    it('is the last control, a button that names its page, says it opens a menu, and has the tip of its name', () => {
      render(header({ commands: full }));
      const trigger = screen.getByRole('button', { name: 'More actions for orders-api' });
      expect(trigger.getAttribute('aria-haspopup')).toBe('menu');
      expect(trigger.getAttribute('data-ov-tip')).toBe('More actions for orders-api');
      expect(trigger.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('ellipsis');
      const lane = screen.getByRole('group', { name: 'orders-api commands' });
      expect(within(lane).getAllByRole('button').at(-1)).toBe(trigger);
    });

    it('opens a menu named for the page, with its items, and calls the one that is chosen', () => {
      const select = vi.fn();
      render(
        header({
          commands: {
            menu: [
              { id: 'labels', label: 'Edit labels', onSelect: select },
              { id: 'copy', label: 'Copy name', onSelect: noop },
            ],
          },
        }),
      );
      expect(screen.queryByRole('menu')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const menu = screen.getByRole('menu', { name: 'Actions for orders-api' });
      expect(
        within(menu)
          .getAllByRole('menuitem')
          .map((item) => item.textContent),
      ).toEqual(['Edit labels', 'Copy name']);
      fireEvent.click(within(menu).getByRole('menuitem', { name: 'Edit labels' }));
      expect(select).toHaveBeenCalledTimes(1);
    });

    it('never repeats a command that is a button: an item with the id of a visible command is left out', () => {
      render(
        header({
          commands: {
            primary: command('scale', 'Scale'),
            menu: [
              { id: 'scale', label: 'Scale', onSelect: noop },
              { id: 'labels', label: 'Edit labels', onSelect: noop },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'Edit labels',
      ]);
    });

    it.each(['disabled', 'removed'] as const)(
      'does not run a destructive action that is %s while its menu is open',
      (change) => {
        const remove = vi.fn();
        const refused = vi.fn();
        const deletion = { id: 'delete', label: 'Delete', destructive: true, onSelect: remove };
        const copy = { id: 'copy', label: 'Copy name', onSelect: noop };
        const { rerender } = render(
          header({ onMenuRefused: refused, commands: { menu: [deletion, copy] } }),
        );
        fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
        const menu = screen.getByRole('menu');
        const item = screen.getByRole('menuitem', { name: 'Delete' });
        expect(item.hasAttribute('aria-disabled')).toBe(false);

        rerender(
          header({
            onMenuRefused: refused,
            commands: {
              menu: change === 'disabled' ? [{ ...deletion, disabled: true }, copy] : [copy],
            },
          }),
        );
        expect(screen.getByRole('menu')).toBe(menu);
        expect(item.getAttribute('aria-disabled')).toBe(change === 'disabled' ? 'true' : null);
        fireEvent.click(item);

        expect(remove).not.toHaveBeenCalled();
        expect(refused).toHaveBeenCalledTimes(change === 'disabled' ? 0 : 1);
      },
    );

    it('runs the item of its own submenu where another submenu has the same id, also through newer commands', () => {
      const run = vi.fn<(what: string) => void>();
      const at = (version: number) =>
        header({
          commands: {
            menu: ['Logs', 'Shell'].map((of) => ({
              id: of,
              label: of,
              items: [
                {
                  kind: 'action' as const,
                  id: 'app',
                  label: `${of} app ${String(version)}`,
                  onSelect: () => {
                    run(`${of} ${String(version)}`);
                  },
                },
              ],
            })),
          },
        });
      const { rerender } = render(at(1));
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const row = screen.getByRole('menuitem', { name: 'Shell' });
      row.focus();
      fireEvent.keyDown(row, { key: 'ArrowRight' });
      rerender(at(2));
      fireEvent.click(screen.getByRole('menuitem', { name: 'Shell app 2' }));
      expect(run.mock.calls).toEqual([['Shell 2']]);
    });

    it('keeps an open menu and its trigger while the newer commands have nothing for them', () => {
      const commands = { menu: [{ id: 'copy', label: 'Copy name', onSelect: noop }] };
      const { rerender } = render(header({ commands }));
      const trigger = screen.getByRole('button', { name: 'More actions for orders-api' });
      fireEvent.click(trigger);
      const menu = screen.getByRole('menu');
      rerender(header({ commands: {} }));
      expect(screen.getByRole('menu')).toBe(menu);
      expect(screen.getByRole('button', { name: 'More actions for orders-api' })).toBe(trigger);
      fireEvent.keyDown(screen.getByRole('menuitem', { name: 'Copy name' }), { key: 'Escape' });
      expect(screen.queryByRole('button', { name: /More actions/ })).toBeNull();
    });

    it('keeps an opening across an unrelated redraw and invokes the latest handler for that action', () => {
      const old = vi.fn();
      const current = vi.fn();
      const { rerender } = render(
        header({ commands: { menu: [{ id: 'copy', label: 'Copy name', onSelect: old }] } }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const menu = screen.getByRole('menu');

      rerender(
        header({
          note: 'Read-only details',
          commands: { menu: [{ id: 'copy', label: 'Copy name', onSelect: current }] },
        }),
      );
      expect(screen.getByRole('menu')).toBe(menu);
      fireEvent.click(within(menu).getByRole('menuitem', { name: 'Copy name' }));
      expect(old).not.toHaveBeenCalled();
      expect(current).toHaveBeenCalledOnce();
    });

    it('puts the destructive items last behind one separator', () => {
      render(
        header({
          commands: {
            menu: [
              { id: 'delete', label: 'Delete', destructive: true, onSelect: noop },
              { id: 'labels', label: 'Edit labels', onSelect: noop },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'Edit labels',
        'Delete',
      ]);
      expect(screen.getAllByRole('separator')).toHaveLength(1);
    });

    it("puts what the caller adds after every item of the header, the destructive ones too, behind one separator, and gives the caller the header's items to read", () => {
      const add = vi.fn();
      const seen: Array<readonly string[]> = [];
      const items = vi.fn((own: readonly MenuItem[]): readonly MenuItem[] => {
        seen.push(own.map((item) => item.id));
        return [{ kind: 'action', id: 'more', label: 'More from outside', onSelect: add }];
      });
      render(
        header({
          extendMenu: { present: true, items },
          commands: {
            menu: [
              { id: 'delete', label: 'Delete', destructive: true, onSelect: noop },
              { id: 'labels', label: 'Edit labels', onSelect: noop },
            ],
          },
        }),
      );
      expect(items).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(seen).toEqual([['action:labels', 'separator:delete', 'action:delete']]);
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'Edit labels',
        'Delete',
        'More from outside',
      ]);
      expect(screen.getAllByRole('separator')).toHaveLength(2);
      fireEvent.click(screen.getByRole('menuitem', { name: 'More from outside' }));
      expect(add).toHaveBeenCalledOnce();
    });

    it("gives the trigger the data attributes the caller names, and never lets them replace the trigger's own", () => {
      const items = (): readonly MenuItem[] => [
        { kind: 'action', id: 'more', label: 'More from outside', onSelect: noop },
      ];
      render(
        header({
          extendMenu: {
            present: true,
            items,
            'data-mark': 'place',
            'data-ov-tip': "caller's tip",
            'data-ov-menu-label': "caller's label",
          },
        }),
      );
      const trigger = screen.getByRole('button', { name: 'More actions for orders-api' });
      expect(trigger.getAttribute('data-mark')).toBe('place');
      expect(trigger.getAttribute('data-ov-tip')).toBe('More actions for orders-api');
      expect(trigger.getAttribute('data-ov-menu-label')).toBe('Actions for orders-api');
    });

    it('draws the trigger for items that only the caller has, with no separator before them, and none when it has none', () => {
      const items = vi.fn((): readonly MenuItem[] => [
        { kind: 'action', id: 'more', label: 'More from outside', onSelect: noop },
      ]);
      const { rerender } = render(header({ extendMenu: { present: true, items } }));
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'More from outside',
      ]);
      expect(screen.queryByRole('separator')).toBeNull();
      rerender(header({ extendMenu: { present: false, items } }));
      expect(screen.queryByRole('button', { name: /More actions/ })).toBeNull();
      expect(items).toHaveBeenCalledOnce();
    });

    it("dismisses an open menu when the caller withdraws what it added, keeps the header's own items for the next opening, and asks the caller for nothing while it has nothing to add", () => {
      const items = vi.fn((): readonly MenuItem[] => [
        { kind: 'action', id: 'more', label: 'More from outside', onSelect: noop },
      ]);
      const commands = { menu: [{ id: 'labels', label: 'Edit labels', onSelect: noop }] };
      const { rerender } = render(header({ extendMenu: { present: true, items }, commands }));
      const trigger = screen.getByRole('button', { name: 'More actions for orders-api' });
      fireEvent.click(trigger);
      expect(screen.getByRole('menuitem', { name: 'More from outside' })).toBeTruthy();
      rerender(header({ extendMenu: { present: false, items }, commands }));
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(trigger);
      fireEvent.click(trigger);
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'Edit labels',
      ]);
      expect(items).toHaveBeenCalledOnce();
    });

    it("draws an entry's icon, and a disabled entry with a reason keeps its focus, shows the reason and never activates", () => {
      const select = vi.fn();
      render(
        header({
          commands: {
            menu: [
              { id: 'add', label: 'Add folder', icon: 'plus', onSelect: noop },
              {
                id: 'order',
                label: 'Reorder sections',
                icon: 'layers',
                disabled: 'Create a folder first',
                onSelect: select,
              },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(
        screen.getByRole('menuitem', { name: 'Add folder' }).querySelector('[data-ov-menu-icon]'),
      ).not.toBeNull();
      const disabled = screen.getByRole('menuitem', { name: 'Reorder sections' });
      expect(disabled.getAttribute('aria-disabled')).toBe('true');
      expect(disabled.getAttribute('data-ov-tip')).toBe('Create a folder first');
      fireEvent.click(disabled);
      expect(select).not.toHaveBeenCalled();
    });

    it('keeps the icon and the reason of a secondary command that moved into the menu', () => {
      const select = vi.fn();
      render(
        header({
          commands: {
            secondary: [
              command('a', 'Alpha'),
              command('b', 'Beta'),
              command('c', 'Gamma', {
                icon: 'copy',
                disabledReason: 'Nothing to copy',
                onSelect: select,
              }),
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const moved = screen.getByRole('menuitem', { name: 'Gamma' });
      expect(moved.querySelector('[data-ov-menu-icon]')).not.toBeNull();
      expect(moved.getAttribute('data-ov-tip')).toBe('Nothing to copy');
      fireEvent.click(moved);
      expect(select).not.toHaveBeenCalled();
    });

    it('is not drawn when no item is left: a trigger that opens nothing is not a control', () => {
      render(
        header({
          commands: {
            primary: command('scale', 'Scale'),
            menu: [{ id: 'scale', label: 'Scale', onSelect: noop }],
          },
        }),
      );
      expect(screen.queryByRole('button', { name: /More actions/ })).toBeNull();
    });

    it('opens from the keyboard on ArrowDown and closes on Escape with the focus back on the trigger', () => {
      render(
        header({ commands: { menu: [{ id: 'labels', label: 'Edit labels', onSelect: noop }] } }),
      );
      const trigger = screen.getByRole('button', { name: 'More actions for orders-api' });
      trigger.focus();
      fireEvent.keyDown(trigger, { key: 'ArrowDown' });
      const menu = screen.getByRole('menu');
      fireEvent.keyDown(menu, { key: 'Escape' });
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(trigger);
    });

    it('draws a secondary command that moved into the menu and has targets as a submenu of them, and not as an action that runs', () => {
      const on = chosen();
      const run = vi.fn();
      render(
        header({
          commands: {
            secondary: [
              command('a', 'Alpha'),
              command('b', 'Beta'),
              menuCommand(on, run, { id: 'c', label: 'Gamma', icon: 'copy' }),
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const moved = screen.getByRole('menuitem', { name: 'Gamma' });
      expect(moved.getAttribute('aria-haspopup')).toBe('menu');
      expect(moved.querySelector('[data-ov-menu-icon]')).not.toBeNull();
      fireEvent.keyDown(moved, { key: 'ArrowRight' });
      expect(screen.getByRole('menu', { name: 'Gamma' })).toBeTruthy();
      expect(
        within(screen.getByRole('menu', { name: 'Gamma' }))
          .getAllByRole('menuitem')
          .map((item) => item.getAttribute('aria-label')),
      ).toEqual(['replica a', 'replica b', 'worker 1']);
      fireEvent.click(screen.getByRole('menuitem', { name: 'replica a' }));
      expect(on.a).toHaveBeenCalledOnce();
      expect(run).not.toHaveBeenCalled();
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('keeps the reason of a secondary command that moved into the menu with targets: its submenu cannot be opened', () => {
      const on = chosen();
      render(
        header({
          commands: {
            secondary: [
              command('a', 'Alpha'),
              command('b', 'Beta'),
              menuCommand(on, noop, {
                id: 'c',
                label: 'Gamma',
                disabledReason: 'No replica is running',
              }),
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const moved = screen.getByRole('menuitem', { name: 'Gamma' });
      expect(moved.getAttribute('aria-disabled')).toBe('true');
      expect(moved.getAttribute('data-ov-tip')).toBe('No replica is running');
      fireEvent.keyDown(moved, { key: 'ArrowRight' });
      expect(screen.getAllByRole('menu')).toHaveLength(1);
    });

    it("draws an entry with items as a submenu row whose items are the caller's own, and calls the one that is chosen", () => {
      const on = chosen();
      render(
        header({
          commands: {
            menu: [
              { id: 'labels', label: 'Edit labels', onSelect: noop },
              { id: 'send', label: 'Send to', icon: 'external-link', items: targetsOf(on) },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      expect(
        screen.getAllByRole('menuitem').map((item) => item.getAttribute('aria-label')),
      ).toEqual(['Edit labels', 'Send to']);
      const row = screen.getByRole('menuitem', { name: 'Send to' });
      expect(row.getAttribute('aria-haspopup')).toBe('menu');
      expect(row.querySelector('[data-ov-menu-icon]')).not.toBeNull();
      fireEvent.keyDown(row, { key: 'ArrowRight' });
      const submenu = screen.getByRole('menu', { name: 'Send to' });
      expect(
        within(submenu)
          .getAllByRole('group')
          .map((group) => group.getAttribute('aria-label')),
      ).toEqual(['Replicas', 'Workers']);
      fireEvent.click(within(submenu).getByRole('menuitem', { name: 'replica b' }));
      expect(on.b).toHaveBeenCalledOnce();
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('does not open a submenu entry that cannot be used, and shows its reason', () => {
      render(
        header({
          commands: {
            menu: [
              {
                id: 'send',
                label: 'Send to',
                items: targetsOf(chosen()),
                disabled: 'Nothing is running',
              },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const row = screen.getByRole('menuitem', { name: 'Send to' });
      expect(row.getAttribute('aria-disabled')).toBe('true');
      expect(row.getAttribute('data-ov-tip')).toBe('Nothing is running');
      fireEvent.click(row);
      fireEvent.keyDown(row, { key: 'ArrowRight' });
      expect(screen.getAllByRole('menu')).toHaveLength(1);
    });

    it('redraws an open submenu in place when what it holds changes', () => {
      const on = chosen();
      const entry = (items: readonly MenuItem[]) =>
        header({ commands: { menu: [{ id: 'send', label: 'Send to', items }] } });
      const { rerender } = render(entry(targetsOf(on)));
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const row = screen.getByRole('menuitem', { name: 'Send to' });
      row.focus();
      fireEvent.keyDown(row, { key: 'ArrowRight' });
      const item = screen.getByRole('menuitem', { name: 'replica a' });
      rerender(entry(targetsOf(on, { metadata: 'Restarting' })));
      expect(screen.getAllByRole('menu')).toHaveLength(2);
      expect(screen.getByRole('menuitem', { name: 'replica a' })).toBe(item);
      expect(item.textContent).toContain('Restarting');
    });

    it('keeps an open menu across a redraw that changes nothing a submenu holds', () => {
      const on = chosen();
      const entry = (note?: string) =>
        header({
          note,
          commands: { menu: [{ id: 'send', label: 'Send to', items: targetsOf(on) }] },
        });
      const { rerender } = render(entry());
      fireEvent.click(screen.getByRole('button', { name: 'More actions for orders-api' }));
      const menu = screen.getByRole('menu');
      rerender(entry('Read-only details'));
      expect(screen.getByRole('menu')).toBe(menu);
    });
  });

  it('is in the tab order exactly once for each control, in reading order', () => {
    const { container } = render(
      header({
        commands: full,
        facts: [{ text: 'i-0a1b', copy: { label: 'id', onCopy: noop } }],
        path: [{ label: 'Acme', onSelect: noop }, { label: 'orders-api' }],
      }),
    );
    const stops = [...container.querySelectorAll<HTMLElement>('button, [tabindex]')].filter(
      (element) => element.getAttribute('tabindex') !== '-1',
    );
    expect(stops.map(nameOf)).toEqual([
      'Acme',
      'Copy id',
      'Scale',
      'Edit',
      'Restart',
      'Delete',
      'Refresh items',
      'More actions for orders-api',
    ]);
  });
});

describe('PageHeader, the lane beside or under the title', () => {
  const lane = (props: Partial<PageHeaderProps>) => {
    const { container, unmount } = render(header(props));
    const mode = root(container).getAttribute('data-ov-lane');
    unmount();
    return mode;
  };

  it('is short for three controls or fewer, beside for a lane that fits one row, and default for a long one', () => {
    const many = {
      primary: command('scale', 'Scale'),
      secondary: [command('edit', 'Edit'), command('restart', 'Restart')],
      danger: command('delete', 'Delete'),
      utility: command('refresh', 'Refresh items'),
      menu: [{ id: 'x', label: 'X', onSelect: noop }],
    };
    expect(lane({ commands: many })).toBe('beside');
    expect(
      lane({
        title: 'a-deployment-name-that-is-much-too-long-for-the-room-its-commands-leave-it',
        commands: many,
      }),
    ).toBe('default');
  });

  it('counts the chevron of a menu button: a title that left the lane its room does not once a command has targets', () => {
    const title = 'x'.repeat(24);
    const commands = (menu?: readonly MenuItem[]) => ({
      primary: command('scale', 'Scale', { menu }),
      secondary: [command('edit', 'Edit'), command('restart', 'Restart')],
      danger: command('delete', 'Delete'),
      utility: command('refresh', 'Refresh items'),
      menu: [{ id: 'x', label: 'X', onSelect: noop }],
    });
    expect(lane({ title, commands: commands() })).toBe('beside');
    expect(lane({ title, commands: commands(targetsOf(chosen())) })).toBe('default');
    expect(
      lane({
        title,
        commands: {
          ...commands(targetsOf(chosen())),
          primary: command('scale', 'Scale', { menu: targetsOf(chosen()), disabledReason: 'Busy' }),
        },
      }),
    ).toBe('default');
  });
});

describe('PageHeader, the operation slot (design 05 OF2, 12 PH2)', () => {
  const operation = {
    title: 'Scale orders-api',
    state: 'running',
    text: 'Scaling orders-api',
    progress: 0.4,
  } as const;

  it('has no slot when it is not given an operation, so a header with none has no gap and no anchor', () => {
    const { container } = render(header({ state: { role: 'running', label: 'Running' } }));
    expect(container.querySelector('[data-ov-slot]')).toBeNull();
  });

  it('has the slot, with no content and no width, when it is given null: it is the anchor of the line, empty at rest', () => {
    const { container } = render(
      header({ state: { role: 'running', label: 'Running' }, operation: null }),
    );
    const slot = container.querySelector<HTMLElement>('[data-ov-slot]')!;
    expect(slot).not.toBeNull();
    expect(slot.children).toHaveLength(0);
    expect(slot.hasAttribute('data-ov-open')).toBe(false);
  });

  it('shows the presenter of a record in the slot, which is the last cell of the identity line', () => {
    const { container } = render(
      header({
        state: { role: 'running', label: 'Running' },
        facts: [{ text: 'Deployment' }],
        operation,
      }),
    );
    const meta = container.querySelector<HTMLElement>('[data-ov-meta]')!;
    const slot = meta.lastElementChild as HTMLElement;
    expect(slot.hasAttribute('data-ov-slot')).toBe(true);
    expect(slot.getAttribute('data-ov-open')).toBe('');
    expect(within(slot).getByRole('article', { name: 'Info: Scale orders-api' })).toBeTruthy();
    expect(meta.getAttribute('data-ov-op')).toBe('');
  });

  it('puts the slot in the title row, between the title and the commands, when there is no identity line', () => {
    const { container } = render(
      header({ commands: { utility: command('refresh', 'Refresh items') }, operation: null }),
    );
    const row = root(container).querySelector<HTMLElement>('[data-ov-row]')!;
    expect(row.hasAttribute('data-ov-slot-row')).toBe(true);
    const parts = [...row.children].map((child) =>
      child.getAttribute('data-ov-slot') === null ? child.tagName : 'slot',
    );
    expect(parts).toEqual(['H1', 'slot', 'DIV']);
  });

  it('keeps the slot after the reason in the identity line', () => {
    const { container } = render(
      header({
        commands: { primary: command('scale', 'Scale', { disabledReason: 'Busy' }) },
        state: { role: 'running', label: 'Running' },
        operation,
      }),
    );
    const meta = container.querySelector<HTMLElement>('[data-ov-meta]')!;
    expect(
      [...meta.children].map((child) =>
        child.getAttribute('data-ov-slot') === null
          ? child.hasAttribute('data-ov-reason')
            ? 'reason'
            : 'other'
          : 'slot',
      ),
    ).toEqual(['other', 'reason', 'slot']);
  });
});

describe('PageHeader, the stale mark', () => {
  const STALE = 'Items may be out of date. Showing the last results received. Refresh to update.';
  const advance = (ms: number) => {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  };

  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('draws nothing of it when the page is not stale, so a header is as it was', () => {
    const { container } = render(
      header({ commands: { utility: command('refresh', 'Refresh items') } }),
    );
    advance(STALE_GRACE_MS * 2);
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();
    // header, row, h1, group, button, svg, path
    expect(container.querySelectorAll('*')).toHaveLength(7);
  });

  it('draws the glyph in the lane once the page has stayed stale for the grace, and not before', () => {
    render(
      header({
        stale: { label: STALE },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    advance(STALE_GRACE_MS - 1);
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();
    advance(1);
    expect(
      within(screen.getByRole('group', { name: 'orders-api commands' })).getByRole('img', {
        name: STALE,
      }),
    ).toBeTruthy();
  });

  it('puts it first in the lane, where its coming moves no command, and the overflow menu stays last', () => {
    render(
      header({
        stale: { label: STALE, graceMs: 0 },
        commands: {
          primary: command('scale', 'Scale'),
          utility: command('refresh', 'Refresh items'),
          menu: [{ id: 'labels', label: 'Edit labels', onSelect: noop }],
        },
      }),
    );
    const lane = screen.getByRole('group', { name: 'orders-api commands' });
    // A command that is unavailable holds its reason in a hidden description inside its button: its name is the label it starts with.
    const names = [...lane.children].map(
      (child) => child.getAttribute('aria-label') ?? child.firstChild?.textContent,
    );
    expect(names).toEqual([STALE, 'Scale', 'Refresh items', 'More actions for orders-api']);
  });

  it('is gone as soon as the page is current again, and one that ends within the grace is never drawn', () => {
    const { rerender } = render(
      header({
        stale: { label: STALE },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    advance(STALE_GRACE_MS - 1);
    rerender(header({ commands: { utility: command('refresh', 'Refresh items') } }));
    advance(STALE_GRACE_MS * 2);
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();

    rerender(
      header({
        stale: { label: STALE },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    advance(STALE_GRACE_MS);
    expect(screen.getByRole('img', { name: STALE })).toBeTruthy();
    rerender(header({ commands: { utility: command('refresh', 'Refresh items') } }));
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();
  });

  it('takes the grace of the page that asks', () => {
    render(
      header({
        stale: { label: STALE, graceMs: 1500 },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    advance(1499);
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();
    advance(1);
    expect(screen.getByRole('img', { name: STALE })).toBeTruthy();
  });

  it('draws a lane that holds nothing, and so is not drawn at all, for a page with no command until the mark appears', () => {
    const { container } = render(header({ stale: { label: STALE } }));
    const lane = container.querySelector<HTMLElement>('[role="group"]')!;
    // The stylesheet takes an empty lane out of the page and the tree (`.commands:empty`); jsdom does not load it, so the emptiness is what is asserted.
    expect(lane.matches(':empty')).toBe(true);
    expect(root(container).getAttribute('data-ov-lane')).toBe('short');
    advance(STALE_GRACE_MS);
    expect(lane.matches(':empty')).toBe(false);
    expect(within(lane).getByRole('img', { name: STALE })).toBeTruthy();
    // The mark does not change the lane's mode when it appears.
    expect(root(container).getAttribute('data-ov-lane')).toBe('short');
  });

  it("decides the lane's mode without the mark, in its grace and after it, so that a Refresh does not move the header at a narrow width", () => {
    // Refresh alone is one icon control, which stays on the title row at any width; the mark beside it does not make it a lane that drops under the title.
    const refresh = { utility: command('refresh', 'Refresh items') };
    const alone = render(header({ commands: refresh }));
    expect(root(alone.container).getAttribute('data-ov-lane')).toBe('icon-only');
    alone.rerender(header({ commands: refresh, stale: { label: STALE } }));
    expect(root(alone.container).getAttribute('data-ov-lane')).toBe('icon-only');
    advance(STALE_GRACE_MS);
    expect(screen.getByRole('img', { name: STALE })).toBeTruthy();
    expect(root(alone.container).getAttribute('data-ov-lane')).toBe('icon-only');
    alone.unmount();

    // Two labelled commands, Refresh and the overflow trigger beside a title of 41 characters fit one row (beside); the mark is not one more control that makes the lane a default one.
    const title = 'x'.repeat(41);
    const commands = {
      primary: command('scale', 'Scale'),
      secondary: [command('restart', 'Restart')],
      utility: command('refresh', 'Refresh items'),
      menu: [{ id: 'labels', label: 'Edit labels', onSelect: noop }],
    };
    const full = render(header({ title, commands }));
    expect(root(full.container).getAttribute('data-ov-lane')).toBe('beside');
    full.rerender(header({ title, commands, stale: { label: STALE } }));
    expect(root(full.container).getAttribute('data-ov-lane')).toBe('beside');
    advance(STALE_GRACE_MS);
    expect(root(full.container).getAttribute('data-ov-lane')).toBe('beside');
    full.rerender(header({ title, commands }));
    expect(root(full.container).getAttribute('data-ov-lane')).toBe('beside');
  });

  it('hands the focus to Refresh when the mark goes while it holds the focus, and leaves any other focus where it is', () => {
    const { rerender } = render(
      header({
        stale: { label: STALE, graceMs: 0 },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    screen.getByRole('img', { name: STALE }).focus();
    expect(document.activeElement).toBe(screen.getByRole('img', { name: STALE }));
    rerender(header({ commands: { utility: command('refresh', 'Refresh items') } }));
    expect(screen.queryByRole('img', { name: STALE })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Refresh items' }));

    rerender(
      header({
        stale: { label: STALE, graceMs: 0 },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    screen.getByRole('heading', { level: 1 }).focus();
    rerender(header({ commands: { utility: command('refresh', 'Refresh items') } }));
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1 }));
  });

  it('keeps the title, the rows below and every command in place: the mark is one more icon at the end of the lane', () => {
    render(
      header({
        stale: { label: STALE, graceMs: 0 },
        commands: { utility: command('refresh', 'Refresh items') },
      }),
    );
    expect(screen.getByRole('heading', { level: 1, name: 'orders-api' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Refresh items' })).toBeTruthy();
    expect(screen.getAllByRole('img', { name: STALE })).toHaveLength(1);
  });
});

describe('PageHeader, props and counts', () => {
  it('passes data attributes to the header and nothing else, and carries no title or inline style', () => {
    const { container } = render(
      header({ 'data-testid': 'head', commands: { utility: command('refresh', 'Refresh items') } }),
    );
    expect(screen.getByTestId('head')).toBe(root(container));
    expect(container.querySelector('[title], [style]')).toBeNull();
  });

  it('is a handful of elements: the list header is the title and one command', () => {
    // header, row, h1, group, button, svg, path
    const { container } = render(
      header({ commands: { utility: command('refresh', 'Refresh items') } }),
    );
    expect(container.querySelectorAll('*')).toHaveLength(7);
  });
});

describe('the examples of PageHeader', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for each configuration the design names', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'Detail',
        'DetailLong',
        'DisabledReason',
        'LinkedFacts',
        'List',
        'ListWithCreate',
        'Note',
        'OperationFailed',
        'OperationLive',
        'OperationRest',
        'OperationRunning',
        'OperationSucceeded',
        'OverflowEntries',
        'OverflowExtended',
        'OverflowSubmenu',
        'Stale',
        'StaleLive',
        'TargetMenu',
        'TargetMenuDisabled',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} as a header with one h1 and no title attribute or inline style`, () => {
      const { container } = render(<Example />);
      expect(screen.getAllByRole('heading')).toHaveLength(1);
      expect(container.querySelector('[title]')).toBeNull();
      expect(container.querySelector('header')).not.toBeNull();
    });
  }
});

const css = await readFile(path.join(import.meta.dirname, 'PageHeader.module.css'), 'utf8');
// The rules that apply whatever the page's width: a rule inside a container query is read through `inContainer`.
const rule = (selector: string): Readonly<Record<string, string>> => {
  const matching = cssRules(css).filter(
    (entry) =>
      entry.selector.split(/\s*,\s*/).includes(selector) &&
      !entry.context.some((context) => context.startsWith('@container')),
  );
  if (matching.length === 0) {
    throw new Error(`no rule for the selector ${selector}`);
  }

  return Object.assign({}, ...matching.map((entry) => entry.declarations)) as Record<
    string,
    string
  >;
};

const inContainer = (selector: string, query: string) => declarationsOf(css, selector, query);

describe('the PageHeader stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("is its own container, so the page's width decides where the lane sits, not the window's", () => {
    const root = rule('.root');
    expect(root['container-type']).toBe('inline-size');
    expect(root.display).toBe('grid');
    expect(root.gap).toBe('var(--ov-spacing-8)');
    expect(root['min-width']).toBe('0');
    expect(root.margin).toBe('0');
  });

  it('lays the title row out on a grid: title and commands, and a tile before them, 12 px apart, with the identity line directly under the title', () => {
    expect(rule('.row')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'minmax(0, 1fr) auto',
      'align-items': 'start',
      'column-gap': 'var(--ov-spacing-12)',
      'row-gap': '0',
      'min-width': '0',
    });
    expect(rule('.row[data-ov-tile]')['grid-template-columns']).toBe('auto minmax(0, 1fr) auto');
    expect(rule('.row[data-ov-slot-row]')['grid-template-columns']).toBe(
      'minmax(0, 1fr) auto auto',
    );
    expect(rule('.row[data-ov-tile][data-ov-slot-row]')['grid-template-columns']).toBe(
      'auto minmax(0, 1fr) auto auto',
    );
  });

  it('is the 18/24 semibold title with 2 px of block padding, on one line with an ellipsis', () => {
    expect(rule('.title')).toMatchObject({
      'font-size': 'var(--ov-fs-18)',
      'line-height': 'var(--ov-lh-24)',
      'font-weight': '600',
      'padding-block': 'var(--ov-spacing-2)',
      'white-space': 'nowrap',
      'text-overflow': 'ellipsis',
      overflow: 'hidden',
      'min-width': '0',
      margin: '0',
      color: 'var(--ov-fg)',
    });
    expect(rule('.subtitle')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'font-weight': '400',
      'font-size': 'inherit',
    });
  });

  it('puts the 20 px tile 4 px down, at the start of the row, and the title beside it', () => {
    expect(rule('.row > [data-ov-header-tile]')).toMatchObject({
      'grid-column': '1',
      'grid-row': '1',
      'align-self': 'start',
      // 4 px at the text size 100, and the middle of the title's line at every other.
      'margin-block-start': 'calc(var(--ov-spacing-4) + (var(--ov-lh-24) - 24px) / 2)',
    });
    expect(rule('.row[data-ov-tile] .title')['grid-column']).toBe('2');
  });

  it('puts the 32 px tile beside the title and the identity line both, centred on the two', () => {
    expect(rule(".row[data-ov-tile='tall'] > [data-ov-header-tile]")).toMatchObject({
      'grid-row': '1 / span 2',
      'align-self': 'center',
      'margin-block-start': '0',
    });
  });

  it('is the identity line: ONE 28 px line that never wraps, 12/16 muted type, 8 px apart, whatever it holds', () => {
    expect(rule('.meta')).toMatchObject({
      display: 'flex',
      'flex-wrap': 'nowrap',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
      'min-height': 'var(--ov-control-height)',
      'grid-column': '1 / -1',
      'grid-row': '2',
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
    });
    expect(rule(".meta[data-ov-line='plain']")['min-height']).toBe('var(--ov-lh-16)');
    expect(rule('.row[data-ov-tile] .meta')['grid-column']).toBe('2 / -1');
  });

  it('is the state chip of the mock: 24 px, a 2 px and 6 px padding, a subtle border, the inline fill, never shrunk', () => {
    expect(rule('.state')).toMatchObject({
      display: 'inline-flex',
      flex: 'none',
      'align-items': 'center',
      'min-height': '24px',
      padding: 'var(--ov-spacing-2) var(--ov-spacing-6)',
      border: '1px solid var(--ov-border-subtle)',
      'border-radius': 'var(--ov-radius-control)',
      'background-color': 'var(--ov-bg-inline)',
    });
  });

  it('keeps the facts at their size, lets only the last give way, and draws the dot between them, so a fact never loses its separator', () => {
    expect(rule('.facts')).toMatchObject({
      display: 'flex',
      flex: '0 1 auto',
      'min-width': '0',
      overflow: 'clip',
    });
    expect(rule('.facts button:focus-visible')).toEqual({ 'outline-offset': '-2px' });
    expect(rule('.fact')).toMatchObject({
      display: 'inline-flex',
      flex: 'none',
      gap: 'var(--ov-spacing-4)',
      'min-width': '0',
    });
    expect(rule('.fact:last-child').flex).toBe('0 1 auto');
    expect(rule('.fact + .fact::before')).toMatchObject({
      'margin-inline': 'var(--ov-spacing-8) var(--ov-spacing-4)',
      color: 'var(--ov-fg-secondary)',
    });
    expect(rule('.factText')).toMatchObject({
      'min-width': '0',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'white-space': 'nowrap',
    });
  });

  it('puts the reason at the end of the line, shrinking before the facts do', () => {
    expect(rule('.reason')).toMatchObject({
      flex: '0 4 auto',
      'min-width': '0',
      'margin-inline-start': 'auto',
      'text-overflow': 'ellipsis',
      'white-space': 'nowrap',
    });
  });

  it('puts the lane at the end of the title row, 8 px apart, wrapping', () => {
    expect(rule('.commands')).toMatchObject({
      'grid-column': '-2 / -1',
      'grid-row': '1',
      display: 'flex',
      'flex-wrap': 'wrap',
      'align-items': 'center',
      'justify-content': 'flex-end',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
    });
  });

  it('draws no lane that holds nothing, so a group with no command in it is not left to be read out', () => {
    expect(rule('.commands:empty')).toMatchObject({ display: 'none' });
  });

  describe('the operation slot', () => {
    it('has no width at rest and no line of its own: it is a 28 px box of no width at the end of the line', () => {
      expect(rule('.slot')).toMatchObject({
        flex: '0 0 0px',
        'inline-size': '0',
        'min-inline-size': '0',
        'min-block-size': 'var(--ov-control-height)',
        'margin-inline-start': 'auto',
      });
    });

    it('is 360 px while an operation shows, and 480 px from 1000 px of page width', () => {
      expect(rule('.row')['--_op-size']).toBe('360px');
      expect(rule('.slot[data-ov-open]')).toMatchObject({
        flex: '0 1 var(--_op-size)',
        'inline-size': 'auto',
        'min-inline-size': 'min(240px, 100%)',
      });
      expect(inContainer('.row', '(width >= 1000px)')['--_op-size']).toBe('480px');
    });

    it('is the third cell of a row that has no identity line, between the title and the commands', () => {
      expect(rule('.row[data-ov-slot-row] > .slot')).toMatchObject({
        'grid-row': '1',
        'grid-column': '-3 / -2',
        'align-self': 'start',
        'justify-self': 'end',
      });
      expect(rule('.row[data-ov-slot-row] > .slot[data-ov-open]')).toMatchObject({
        'inline-size': 'min(var(--_op-size), 50cqi)',
        'min-inline-size': '0',
      });
    });

    it("takes no room beside the title at rest: the row has no column gap in this mode, and the 12 px are the slot's own margin (measured: a zero-width track still paid a gap to each neighbour, 12 px of the title)", () => {
      // 12 px between the title and the commands at rest, as a header with no slot has; 12 px on each side of the presenter while it shows.
      expect(rule('.row[data-ov-slot-row]')['column-gap']).toBe('0');
      expect(rule('.row[data-ov-slot-row] > .slot')['margin-inline']).toBe(
        'var(--ov-spacing-12) 0',
      );
      expect(rule('.row[data-ov-slot-row] > .slot[data-ov-open]')['margin-inline-end']).toBe(
        'var(--ov-spacing-12)',
      );
      // The tile keeps its own 12 px before the title: it was the row's column gap.
      expect(rule('.row[data-ov-slot-row] > [data-ov-header-tile]')['margin-inline-end']).toBe(
        'var(--ov-spacing-12)',
      );
    });

    it('takes the place of the facts that only say and of the reason below 1000 px of page width, while it shows, and fills the rest of the line', () => {
      expect(
        inContainer('.meta[data-ov-op] > .facts:not([data-ov-linked])', '(width < 1000px)').display,
      ).toBe('none');
      expect(inContainer('.meta[data-ov-op] > .reason', '(width < 1000px)').display).toBe('none');
      expect(inContainer('.meta > .slot[data-ov-open]', '(width < 1000px)')).toMatchObject({
        flex: '1 1 0px',
        'min-inline-size': '0',
        'margin-inline-start': '0',
      });
    });
  });

  describe("where the lane sits below its width, by the width of the page (the mock's container queries)", () => {
    const dropped = {
      'grid-column': '1 / -1',
      'grid-row': '3',
      'justify-content': 'flex-start',
      'margin-block-start': 'var(--ov-spacing-8)',
    };

    it('drops a long lane under the identity line below 800 px', () => {
      expect(
        inContainer(".root[data-ov-lane='default'] .commands", '(width < 800px)'),
      ).toMatchObject(dropped);
    });

    it('keeps a lane that fits one row beside the title down to 700 px', () => {
      expect(
        inContainer(".root[data-ov-lane='beside'] .commands", '(width < 700px)'),
      ).toMatchObject(dropped);
    });

    it('keeps a short lane on the title row down to 520 px', () => {
      expect(inContainer(".root[data-ov-lane='short'] .commands", '(width < 520px)')).toMatchObject(
        dropped,
      );
    });
  });

  it('draws the breadcrumb as the mock does: 12/16 muted text, 4 px apart, links in the link colour that underline on hover', () => {
    expect(rule('.crumbs')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
    });
    expect(rule('.crumbList')).toMatchObject({
      display: 'flex',
      'align-items': 'center',
      'flex-wrap': 'wrap',
      gap: 'var(--ov-spacing-4)',
      margin: '0',
      padding: '0',
      'list-style': 'none',
    });
    expect(rule('.crumbLink')).toMatchObject({
      color: 'var(--ov-link)',
      background: 'none',
      border: '0',
      padding: '0',
    });
    expect(rule('.crumbLink:hover')['text-decoration']).toBe('underline');
    expect(rule('.crumbLink:focus-visible').outline).toBe('2px solid var(--ov-focus-ring)');
  });
});

describe('the tile of a brand', () => {
  const tileOf = (tile: PageHeaderProps['tile'], note?: string) => {
    const { container, unmount } = render(<PageHeader title="Main" tile={tile} note={note} />);
    const found = container.querySelector('[data-ov-header-tile]')!;
    return { found, unmount };
  };

  it("draws the brand's mark in the tile's place, larger beside two lines than beside the title alone", () => {
    for (const [note, size] of [
      ['One of one', '24'],
      [undefined, '16'],
    ] as const) {
      const { found, unmount } = tileOf({ icon: 'cable', brand: 'postgresql' }, note);
      expect(found.querySelector('[data-ov-brand="postgresql"]')?.getAttribute('aria-hidden')).toBe(
        'true',
      );
      expect(found.getAttribute('data-ov-size')).toBe(size);
      unmount();
    }
  });

  it('draws the image of a mark the kit does not hold, and the glyph when the image cannot be loaded', () => {
    const { found, unmount } = tileOf({ icon: 'cable', image: '/assets/mark.svg' });
    const image = found.querySelector('img')!;
    expect(image.getAttribute('src')).toBe('/assets/mark.svg');
    fireEvent.error(image);
    expect(found.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('cable');
    unmount();
  });

  it('draws the glyph for a brand the kit has no mark of', () => {
    for (const brand of ['unlisted-brand', 'constructor', '__proto__', '']) {
      const { found, unmount } = tileOf({ icon: 'cable', brand });
      expect(found.querySelector('img'), brand).toBeNull();
      expect(found.querySelector('svg')?.getAttribute('data-ov-glyph'), brand).toBe('cable');
      // The plain tile, with its own box and glyph size.
      expect(found.getAttribute('data-ov-size'), brand).toBe('20');
      unmount();
    }
  });
});

// WebKit leaves a button with no tabindex out of the Tab order.
describe('the path in WebKit', () => {
  it('makes each part that goes somewhere a Tab stop', () => {
    render(
      <PageHeader
        title="Main"
        level={2}
        path={[{ label: 'Sources', onSelect: () => undefined }, { label: 'Main' }]}
      />,
    );
    expect(screen.getByRole('button', { name: 'Sources' }).getAttribute('tabindex')).toBe('0');
  });
});

describe('the choice of how live the page is', () => {
  const chosen = vi.fn();
  const choice = {
    label: 'Live metrics',
    value: 'normal',
    options: [
      { id: 'normal', label: 'Normal', face: 'Live' },
      { id: 'off', label: 'Off', face: 'Off' },
    ],
    onChange: chosen,
  };
  const withChoice = (props: Partial<PageHeaderProps> = {}) => (
    <PageLiveProvider choice={choice}>{header(props)}</PageLiveProvider>
  );
  const refresh: PageHeaderCommands = {
    utility: { id: 'refresh', label: 'Refresh machines', onSelect: () => undefined },
  };

  it('stands before Refresh, says what is chosen, and offers the others in a menu', async () => {
    render(withChoice({ commands: refresh }));
    const control = screen.getByRole('button', { name: 'Live' });

    expect(
      [
        ...screen.getByRole('group', { name: 'orders-api commands' }).querySelectorAll('button'),
      ].map((button) => button.getAttribute('aria-label') ?? button.textContent),
    ).toEqual(['Live', 'Refresh machines']);
    expect(control.getAttribute('data-ov-tip')).toBe('Live metrics: Normal');
    await act(async () => {
      fireEvent.click(control);
    });
    expect(screen.getByRole('menuitemradio', { name: 'Normal' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitemradio', { name: 'Off' }));
    });
    expect(chosen).toHaveBeenCalledWith('off');
  });

  it('hears of a press of Refresh, which the page reads again for as well', () => {
    const [pressed, again] = [vi.fn(), vi.fn()];
    render(
      <PageLiveProvider choice={{ ...choice, onRefresh: pressed }}>
        {header({ commands: { utility: { ...refresh.utility!, onSelect: again } } })}
      </PageLiveProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Refresh machines' }));
    expect(pressed).toHaveBeenCalledTimes(1);
    expect(again).toHaveBeenCalledTimes(1);
  });

  it("stays on the title's row with Refresh beside it, however narrow the page is", () => {
    render(withChoice({ commands: refresh }));
    expect(document.querySelector('[data-ov-lane]')?.getAttribute('data-ov-lane')).toBe(
      'icon-only',
    );
  });

  it("is on no header without a choice to offer, and on no header below the page's own", () => {
    const { rerender } = render(header({ commands: refresh }));
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();

    rerender(withChoice({ level: 2 }));
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();
  });
});

describe('a reason that is the tip of its command', () => {
  it('is said by the switched-off command and written under no title, and leaves the reason of another to be written', () => {
    const quiet = {
      id: 'add',
      label: 'Add',
      onSelect: () => undefined,
      disabledReason: 'Nothing takes one.',
      tipReason: true,
    };
    const { rerender } = render(header({ commands: { primary: quiet } }));
    const add = screen.getByRole('button', { name: 'Add' });
    expect(add.getAttribute('data-ov-tip')).toBe('Nothing takes one.');
    expect(add.getAttribute('aria-disabled')).toBe('true');
    expect(document.querySelector('[data-ov-reason]')).toBeNull();
    rerender(
      header({
        commands: {
          primary: quiet,
          secondary: [
            { id: 'run', label: 'Run', onSelect: () => undefined, disabledReason: 'Not now.' },
          ],
        },
      }),
    );
    expect(document.querySelector('[data-ov-reason]')?.textContent).toBe('Not now.');
  });
});

describe('PageHeader linked facts', () => {
  it('draws a fact with a target as a link, and every such fact past the four that only say', () => {
    render(
      <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
        {header({
          facts: [
            ...['a', 'b', 'c', 'd', 'e'].map((text) => ({ text })),
            { text: '3 failed', to: { page: 'failed' } },
          ],
        })}
      </LinkProvider>,
    );
    expect(screen.getByRole('link', { name: '3 failed' }).getAttribute('href')).toBe('#failed');
    expect(screen.getByText('d')).toBeTruthy();
    expect(screen.queryByText('e')).toBeNull();
  });
});

describe('PageHeader linked facts that change and that do not fit', () => {
  const linked = (count: number, texts: readonly string[] = ['failed', 'stuck', 'running']) => (
    <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
      {header({
        facts: texts.map((text) => ({ text: `${String(count)} ${text}`, to: { page: text } })),
      })}
    </LinkProvider>
  );

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('keeps the link, and the focus on it, when its count changes', () => {
    const { rerender } = render(linked(4));
    const link = screen.getByRole('link', { name: '4 failed' });
    link.focus();
    rerender(linked(5));
    expect(screen.getByRole('link', { name: '5 failed' })).toBe(link);
    expect(document.activeElement).toBe(link);
  });

  /** Every fact is `fact` px wide and the line `room`. */
  const widths = (fact: number, room: { value: number }) => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? fact : room.value);
    });
  };

  it('folds the links past the line into one +n button, and leaves no Tab stop behind', () => {
    widths(100, { value: 160 });
    render(linked(2));
    expect(screen.getByRole('button', { name: '2 more: 2 stuck, 2 running' })).toBeTruthy();
    const out = ['2 stuck', '2 running'].map((name) => screen.getByText(name).closest('[inert]'));
    expect(out).not.toContain(null);
    expect(screen.getByText('2 failed').closest('[inert]')).toBeNull();
  });

  it('rounds a width up, so that a link a fraction too wide folds and is not cut', () => {
    widths(53.4, { value: 160 });
    render(linked(2));
    expect(screen.getByRole('button', { name: /more:/ })).toBeTruthy();
  });

  it('keeps the +n menu open when a count in it changes', async () => {
    widths(100, { value: 160 });
    const { rerender } = render(linked(2));
    fireEvent.click(screen.getByRole('button', { name: /2 more/ }));
    expect(await screen.findAllByRole('menuitem')).toHaveLength(2);
    rerender(linked(3));
    await act(async () => Promise.resolve());
    expect(screen.queryAllByRole('menuitem')).toHaveLength(2);
  });

  it('keeps the link of a fact with an id when its target changes', () => {
    const fact = (state: string) => (
      <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
        {header({ facts: [{ id: 'stuck', text: '1 stuck', to: { page: state } }] })}
      </LinkProvider>
    );
    const { rerender } = render(fact('a,b'));
    const link = screen.getByRole('link', { name: '1 stuck' });
    link.focus();
    rerender(fact('b,a'));
    expect(screen.getByRole('link', { name: '1 stuck' })).toBe(link);
    expect(document.activeElement).toBe(link);
  });

  it('leaves nothing behind when one of two facts with the same id goes', () => {
    const held = { id: 'same', text: '5 held', to: { page: 'held' } };
    const unknown = { id: 'same', text: '6 unknown', to: { page: 'unknown' } };
    const facts = (list: ReadonlyArray<typeof held>) => (
      <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
        {header({ facts: list })}
      </LinkProvider>
    );
    const warned = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { rerender } = render(facts([held, unknown]));
    rerender(facts([unknown]));
    expect(screen.getAllByRole('link').map((link) => link.textContent)).toEqual(['6 unknown']);
    expect(warned).not.toHaveBeenCalled();
    warned.mockRestore();
  });

  it('gives the focus of the +n button to the last link when all of them fit again', () => {
    const room = { value: 160 };
    widths(100, room);
    const { rerender } = render(linked(2));
    screen.getByRole('button', { name: /2 more/ }).focus();
    room.value = 1000;
    rerender(linked(3));
    expect(screen.queryByRole('button', { name: /more:/ })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('link', { name: '3 running' }));
  });

  const provided = (
    facts: PageHeaderProps['facts'],
    onOpen: (page: string) => void = () => undefined,
    resource?: string,
  ) => (
    <LinkProvider
      handler={{
        hrefOf: (to) => `#${to.page}`,
        onOpen: (to) => {
          onOpen(to.page);
        },
        resources: { hrefOf: () => resource, onOpen: () => undefined },
      }}
    >
      {header({ facts })}
    </LinkProvider>
  );
  const three = ['failed', 'stuck', 'running'].map((id) => ({ id, text: id, to: { page: id } }));
  const openMore = async () => {
    fireEvent.click(screen.getByRole('button', { name: /more:/ }));
    return screen.findAllByRole('menuitem');
  };

  it('keeps the focus in the line when an open +n menu goes with its button', async () => {
    const room = { value: 160 };
    widths(100, room);
    const { rerender } = render(linked(2));
    screen.getByRole('button', { name: /2 more/ }).focus();
    await openMore();
    room.value = 1000;
    await act(async () => {
      rerender(linked(3));
    });
    expect(document.activeElement).toBe(screen.getByRole('link', { name: '3 running' }));
  });

  it('offers the copy of a folded fact in the menu', async () => {
    widths(100, { value: 160 });
    const onCopy = vi.fn();
    render(provided([three[0]!, { ...three[1]!, copy: { label: 'name', onCopy } }, three[2]!]));
    const items = await openMore();
    fireEvent.click(items.find((item) => item.textContent === 'Copy name')!);
    expect(onCopy).toHaveBeenCalledOnce();
  });

  it('dismisses an open menu when a folded link becomes one that opens', async () => {
    widths(100, { value: 160 });
    const facts = [three[0]!, { id: 'r', text: 'resource', to: { resource: undefined as never } }];
    const { rerender } = render(provided(facts));
    await openMore();
    await act(async () => {
      rerender(provided(facts, undefined, '#there'));
    });
    expect(screen.queryAllByRole('menuitem')).toHaveLength(0);
  });

  it('opens what is chosen with the provider the page has now', async () => {
    widths(100, { value: 160 });
    const first = vi.fn();
    const second = vi.fn();
    const { rerender } = render(provided(three, first));
    const items = await openMore();
    rerender(provided(three, second));
    fireEvent.click(items[0]!);
    expect([first.mock.calls, second.mock.calls]).toEqual([[], [['stuck']]]);
  });

  it('measures again when a fact gets an icon', () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      const fact = this.querySelector('svg') === null ? 100 : 130;
      return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? fact : 310);
    });
    const { rerender } = render(provided(three));
    expect(screen.queryByRole('button', { name: /more:/ })).toBeNull();
    rerender(provided([three[0]!, three[1]!, { ...three[2]!, icon: 'clock' }]));
    expect(screen.getByRole('button', { name: /more:/ })).toBeTruthy();
  });

  it('hands the focus of a link that a new order folds to the +n button', () => {
    widths(100, { value: 260 });
    const { rerender } = render(provided(three));
    screen.getByRole('link', { name: 'failed' }).focus();
    rerender(provided([three[1]!, three[2]!, three[0]!]));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: /more:/ }));
  });

  it('lets the plain facts give way past their least where the +n button has no other room', () => {
    const room = { value: 160 };
    widths(100, room);
    const plain = ['alpha', 'beta', 'gamma', 'delta'].map((text) => ({ text }));
    const { rerender } = render(provided([...plain, ...three]));
    const line = () => screen.getByText('alpha').closest('[data-ov-linked]')!;
    expect(line().hasAttribute('data-ov-tight')).toBe(true);
    room.value = 1000;
    rerender(provided([...plain, ...three]));
    expect(line().hasAttribute('data-ov-tight')).toBe(false);
  });

  it('keeps the tight mark where a plain fact measures less while it is squeezed', () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      const squeezed = this.parentElement?.hasAttribute('data-ov-tight') === true;
      const width = this.textContent === 'Live' ? (squeezed ? 37 : 42) : 100;
      return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? width : 87);
    });
    const facts = () => [{ text: 'Live' }, ...three];
    const { rerender } = render(provided(facts()));
    const line = screen.getByText('Live').closest('[data-ov-linked]')!;
    expect(line.hasAttribute('data-ov-tight')).toBe(true);
    rerender(provided(facts()));
    expect(line.hasAttribute('data-ov-tight')).toBe(true);
  });

  it('moves the Copy of a plain fact into the +n menu where the line has no room to keep it whole', () => {
    const onCopy = vi.fn();
    const facts = [{ text: 'i-0a1b', copy: { label: 'id', onCopy } }, ...three];
    const room = { value: 87 };
    widths(100, room);
    render(provided(facts));
    fireEvent.click(screen.getByRole('button', { name: /more:/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Copy id' }));
    expect(onCopy).toHaveBeenCalledOnce();
    expect(screen.getByText('i-0a1b').closest('[data-ov-tight]')).not.toBeNull();
  });

  it('keeps the Copy of a plain fact out of the menu where it stays in the line', () => {
    widths(100, { value: 250 });
    render(
      provided([{ text: 'i-0a1b', copy: { label: 'id', onCopy: () => undefined } }, ...three]),
    );
    fireEvent.click(screen.getByRole('button', { name: /more:/ }));
    expect(screen.queryByRole('menuitem', { name: 'Copy id' })).toBeNull();
  });

  it('keeps a link, and the focus on it, when its target is written in another key order', () => {
    const facts = (params: Record<string, string>) => [
      { text: 'Failed', to: { page: 'list', params } },
    ];
    const { rerender } = render(provided(facts({ x: '1', y: '2' })));
    const link = screen.getByRole('link', { name: 'Failed' });
    link.focus();
    rerender(provided(facts({ y: '2', x: '1' })));
    expect(screen.getByRole('link', { name: 'Failed' })).toBe(link);
    expect(document.activeElement).toBe(link);
  });

  it('keeps the focus on a link that the same update moves and makes room for', () => {
    const fact = { value: 100 };
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? fact.value : 260);
    });
    const facts = (names: string[]) => names.map((id) => ({ id, text: id, to: { page: id } }));
    const { rerender } = render(provided(facts(['alpha', 'beta', 'gamma', 'delta'])));
    const link = screen.getByRole('link', { name: 'alpha' });
    link.focus();
    fact.value = 30;
    rerender(provided(facts(['beta', 'gamma', 'alpha', 'delta'])));
    expect(document.activeElement).toBe(link);
  });

  it('gives the focus of the last link to a Copy that stays in the line', () => {
    const copy = { text: 'abc', copy: { label: 'id', onCopy: () => undefined } };
    const { rerender } = render(provided([copy, { id: 'one', text: 'one', to: { page: 'one' } }]));
    screen.getByRole('link', { name: 'one' }).focus();
    rerender(provided([copy]));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy id' }));
  });

  it('gives no focus back to a line that was hidden as a whole', () => {
    const facts = () => provided(three);
    const { rerender } = render(facts());
    const link = screen.getByRole('link', { name: 'failed' });
    link.focus();
    link.blur();
    rerender(facts());
    expect(document.activeElement).toBe(document.body);
  });

  it('reads a cut fact as free, so that one update after another answers the same', () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      // A fact that may be cut is squeezed by its neighbours, under its least.
      const width = this.hasAttribute('data-ov-long') ? 40 : 100;
      return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? width : 260);
    });
    const facts = () => [{ text: 'production-east' }, ...three];
    const { rerender } = render(provided(facts()));
    const fact = screen.getByText('production-east').closest('[data-ov-fact]')!;
    expect(fact.hasAttribute('data-ov-long')).toBe(true);
    rerender(provided(facts()));
    expect(fact.hasAttribute('data-ov-long')).toBe(true);
  });

  it('lets only a fact longer than the least it can be cut to give way', () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function read(
      this: Element,
    ) {
      return new DOMRect(0, 0, this.textContent === 'eu' ? 14 : 200);
    });
    render(
      <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: () => undefined }}>
        {header({
          facts: [{ text: 'eu' }, { text: 'production' }, { text: 'x', to: { page: 'x' } }],
        })}
      </LinkProvider>,
    );
    const long = (text: string) =>
      screen.getByText(text).closest('[data-ov-fact]')?.hasAttribute('data-ov-long');
    expect([long('eu'), long('production')]).toEqual([false, true]);
  });
});
