import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../core/notices/testing';
import { createTabsStore, type TabWindows } from '../core/tabs';
import { boot, cloudPage, dest, stackPage } from '../core/tabs/testing';
import { createNoticesAnnouncer } from '../notices/host';
import { Shell } from '../Shell';
import { TabCard } from './TabCard';

// The strip is read through the whole shell: it needs the tab model, the page region it controls and the ids they share. The model is the real one, over the fixture world's
// plugins (invented: cloud, stack, compute, database); nothing here is a real screen's word.

const PAGES = ['alpha', 'beta', 'gamma'] as const;

type Extras = {
  readonly onNewTab?: () => void;
  readonly pages?: readonly string[];
  readonly active?: number;
};

/** A shell over a model that holds one tab for each of `pages` (cloud pages: Alpha, Beta, Gamma), the one at `active` (from 0) on screen. */
function mount({ onNewTab, pages = PAGES, active = 0 }: Extras = {}) {
  const h = boot({ home: false });
  const ids = h.openAll(pages);
  if (ids.length > 0) {
    h.store.goto(active + 1);
  }

  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={({ id }) => <p>{`page of ${id}`}</p>}
      empty={<p>Nothing open</p>}
      onNewTab={onNewTab}
    />,
  );
  return { h, ids, user: userEvent.setup() };
}

const tab = (name: string | RegExp) => screen.getByRole('tab', { name });
const names = () =>
  screen.queryAllByRole('tab').map((element) => element.getAttribute('aria-label'));
const selected = () =>
  screen
    .getAllByRole('tab')
    .filter((element) => element.getAttribute('aria-selected') === 'true')
    .map((element) => element.getAttribute('aria-label'));

/** The close control of the tab with this title: the one button of its face that assistive technology does not see. */
const closeOf = (title: string): HTMLElement => {
  const face = tab(title).closest('[data-shell-part="tab"]');
  const close = face?.querySelector<HTMLElement>('button[aria-hidden="true"]');
  if (close === null || close === undefined) {
    throw new Error(`no close control for ${title}`);
  }

  return close;
};

afterEach(() => {
  cleanup();
});

describe('roles and names', () => {
  it("is a tablist named Open tabs with one tab for each of the model's, in order, and one of them selected", () => {
    mount({ active: 1 });

    const list = screen.getByRole('tablist', { name: 'Open tabs' });
    expect(
      within(list)
        .getAllByRole('tab')
        .map((element) => element.textContent),
    ).toEqual(['Alpha', 'Beta', 'Gamma']);
    expect(names()).toEqual(['Alpha', 'Beta', 'Gamma']);
    expect(selected()).toEqual(['Beta']);
  });

  it('is no tablist at all with no tab', () => {
    mount({ pages: [] });

    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.queryByRole('tab')).toBeNull();
  });

  it('controls the one page region, which is labelled by the selected tab', () => {
    mount({ active: 2 });
    const panel = screen.getByRole('tabpanel', { name: 'Gamma' });

    for (const element of screen.getAllByRole('tab')) {
      expect(element).toHaveAttribute('aria-controls', panel.id);
    }

    expect(panel).toHaveAttribute('aria-labelledby', tab('Gamma').id);
  });

  it('has a close control for each tab for the pointer: hidden from assistive technology (a button may not sit in a tablist), out of the tab order, with its tooltip text', () => {
    mount();

    for (const title of ['Alpha', 'Beta', 'Gamma']) {
      const close = closeOf(title);
      expect(close).toHaveAttribute('aria-hidden', 'true');
      expect(close).toHaveAttribute('tabindex', '-1');
      expect(close).not.toHaveAttribute('aria-label');
      expect(close).toHaveAttribute('data-ov-tip', `Close ${title}`);
    }

    expect(screen.queryByRole('button', { name: /^Close/ })).toBeNull();
  });

  it('tells a screen reader how to close a tab, since its close control is out of the tab order: Delete, on the tab itself', () => {
    mount();

    for (const title of ['Alpha', 'Beta', 'Gamma']) {
      expect(tab(title)).toHaveAttribute('aria-keyshortcuts', 'Delete');
    }
  });

  it('has a New tab control only when the host gives one, with tabs or with none (an empty window has a way forward, decision A17)', () => {
    const first = mount();
    expect(screen.queryByRole('button', { name: 'New tab' })).toBeNull();
    first.h.store.dispose();
    cleanup();

    const second = mount({ onNewTab: vi.fn() });
    expect(screen.getByRole('button', { name: 'New tab' })).toBeInTheDocument();
    second.h.store.dispose();
    cleanup();

    mount({ onNewTab: vi.fn(), pages: [] });
    expect(screen.getByRole('button', { name: 'New tab' })).toBeInTheDocument();
    expect(screen.queryByRole('tablist')).toBeNull();
  });

  it('says what a tab is in words as well as marks: unsaved changes, pinned, preview and needs attention', () => {
    const { h, ids } = mount();

    act(() => {
      h.store.setUnsaved(ids[0], true);
      h.store.pin(ids[1], true);
      h.store.markAttention(ids[2], 'warning');
    });

    expect(names()).toEqual(['Beta, pinned', 'Alpha, unsaved changes', 'Gamma, needs attention']);
  });

  it('shows a dot on the close control of a tab with unsaved changes, and on no other', () => {
    const { h, ids } = mount();
    const marks = () =>
      screen
        .getAllByRole('tab')
        .map(
          (tab) =>
            tab.parentElement?.querySelector('button[aria-hidden="true"] [data-ov-glyph="dot"]') !=
            null,
        );
    expect(marks()).toEqual([false, false, false]);

    act(() => {
      h.store.setUnsaved(ids[0], true);
    });

    expect(marks()).toEqual([true, false, false]);
    // The cross is still there: it takes the dot's place when the pointer is on the tab.
    expect(
      screen.getAllByRole('tab')[0].parentElement?.querySelector('[data-ov-glyph="close"]'),
    ).not.toBeNull();
  });

  it('tells two tabs that read alike by the qualifier the model derives, in the name and in the face', () => {
    const h = boot({ home: false });
    const [first, second] = [
      h.open(dest('compute', 'instances'), { how: 'new' }),
      h.open(dest('database', 'instances'), { how: 'new' }),
    ];
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => null}
        empty={null}
      />,
    );

    const [one, two] = screen.getAllByRole('tab');
    const identity = (id: string) => h.store.selectors.identity(h.state(), id);
    expect(identity(first)?.name).not.toBe(identity(second)?.name);
    expect(one).toHaveAccessibleName(identity(first)?.name);
    expect(two).toHaveAccessibleName(identity(second)?.name);
    expect(one?.textContent).not.toBe(two?.textContent);
    expect(identity(first)?.qualifier).not.toBe('');
  });
});

describe('what tells two tabs apart: the connection by its name (the mock: a face carries no scope by default, and the muted text after the title tells tabs that would read alike apart)', () => {
  // A route carries a connection by its KEY; the page says its NAME, which is the scope's label and what the model tells twins apart by (C1g). The key is the scope's id and is drawn nowhere.
  const KEYS = { north: 'north-57a082bd74', south: 'south-0f3c9d21aa' } as const;

  /** A strip of tabs on the pages `[page, connection]`, the first on screen: every page is titled by its page, and says its connection by name. */
  function mountConnections(opened: ReadonlyArray<readonly [string, keyof typeof KEYS]>) {
    const store = createTabsStore({
      contributions: {
        describe: (route) => {
          const key = route.params.connection === KEYS.north ? KEYS.north : KEYS.south;
          const connection = key === KEYS.north ? 'north' : 'south';
          const title = route.contribution === 'nodes' ? 'Nodes' : 'Services';
          return {
            title,
            icon: 'box',
            pluginName: 'Acme',
            scope: { id: key, label: connection },
            path: ['Acme', connection, title],
            facets: [],
            context: {
              plugin: { id: 'acme', name: 'Acme' },
              connection: { id: key, name: connection, visual: `conn:acme/${key}` },
            },
          };
        },
        home: () => undefined,
      },
    });
    for (const [page, connection] of opened) {
      store.open(
        { route: { plugin: 'acme', contribution: page, params: { connection: KEYS[connection] } } },
        { how: 'new' },
      );
    }

    store.goto(1);
    render(
      <Shell
        registration={{ plugin: { name: 'Acme' } }}
        tabs={store}
        renderPage={() => null}
        empty={null}
      />,
    );
    const text = (index: number) => screen.getAllByRole('tab')[index]?.textContent;
    /** What the card of the tab at `index` says: the kit's tooltip over the tab's own record, as the window's hover host draws it. */
    const cardOf = (index: number) => {
      const id = store.getSnapshot().order[index] ?? '';
      const card = render(<TabCard store={store} id={id} />);
      const said = card.container.textContent;
      card.unmount();
      return said;
    };

    return { store, text, cardOf };
  }

  it('says the connection of each of two tabs that read alike, by its name: the face draws it after the title, the accessible name carries it, and the key is in no text, name or tip', () => {
    const { text, cardOf } = mountConnections([
      ['nodes', 'north'],
      ['nodes', 'south'],
    ]);

    expect(screen.getAllByRole('tab').map((element) => element.getAttribute('aria-label'))).toEqual(
      ['Nodes, north', 'Nodes, south'],
    );
    expect([text(0), text(1)]).toEqual(['Nodesnorth', 'Nodessouth']);
    const everything = [
      document.body.textContent,
      ...[...document.body.querySelectorAll('[aria-label], [data-ov-card]')].flatMap((element) => [
        element.getAttribute('aria-label'),
        element.getAttribute('data-ov-card'),
      ]),
      cardOf(0),
      cardOf(1),
    ].join('\n');
    expect(everything).not.toContain('57a082bd74');
    expect(everything).not.toContain('0f3c9d21aa');
    expect(cardOf(0)).toContain('north');
  });

  it('says nothing of the connection on a tab that reads like no other, in its face (a window has one connection, and the strip names none), and still carries it in its accessible name and its card', () => {
    const { text, cardOf } = mountConnections([
      ['nodes', 'north'],
      ['services', 'north'],
    ]);

    expect([text(0), text(1)]).toEqual(['Nodes', 'Services']);
    expect(screen.getAllByRole('tab').map((element) => element.getAttribute('aria-label'))).toEqual(
      ['Nodes, north', 'Services, north'],
    );
    expect(cardOf(0)).toBe('NodesAcmeConnectionnorthPathNodes');
  });

  it('tells only the twins apart: a third tab that reads like neither says no connection, whatever the others say', () => {
    const { text } = mountConnections([
      ['nodes', 'north'],
      ['nodes', 'south'],
      ['services', 'north'],
    ]);

    expect([text(0), text(1), text(2)]).toEqual(['Nodesnorth', 'Nodessouth', 'Services']);
  });

  it('takes the qualifier off a tab when its twin closes: a lone tab draws none', () => {
    const { store, text } = mountConnections([
      ['nodes', 'north'],
      ['nodes', 'south'],
    ]);
    expect(text(0)).toBe('Nodesnorth');

    act(() => {
      store.close(store.getSnapshot().order[1]);
    });

    expect(screen.getAllByRole('tab')).toHaveLength(1);
    expect(text(0)).toBe('Nodes');
  });
});

describe('the roving tab stop', () => {
  it('is one stop: the tab on screen, and the close controls are none', () => {
    mount({ active: 1 });

    expect(screen.getAllByRole('tab').map((element) => element.tabIndex)).toEqual([-1, 0, -1]);
  });

  it('gives a background-only view a keyboard stop without selecting or mounting it', async () => {
    const { h, user } = mount({ pages: [] });
    act(() => {
      h.store.open(
        {
          route: { kind: 'extension-view', plugin: 'owner', point: 'tools', offer: 'peer/manager' },
        },
        { how: 'background' },
      );
    });
    const item = screen.getByRole('tab');
    expect(item).toHaveAttribute('tabindex', '0');
    expect(item).toHaveAttribute('aria-selected', 'false');
    expect(item).not.toHaveFocus();
    expect(screen.queryByRole('tabpanel')).toBeNull();
    act(() => {
      item.focus();
    });
    await user.keyboard('{Enter}');
    expect(item).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tabpanel')).toHaveTextContent(`page of ${h.current()}`);
  });

  it('follows the focus inside the strip, and goes back to the tab on screen when the focus leaves', async () => {
    const { user } = mount({ active: 1 });
    act(() => {
      tab('Alpha').focus();
    });
    expect(screen.getAllByRole('tab').map((element) => element.tabIndex)).toEqual([0, -1, -1]);

    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(tab('Gamma')).toHaveFocus();
    expect(screen.getAllByRole('tab').map((element) => element.tabIndex)).toEqual([-1, -1, 0]);

    act(() => {
      tab('Gamma').blur();
    });
    expect(screen.getAllByRole('tab').map((element) => element.tabIndex)).toEqual([-1, 0, -1]);
  });

  it('keeps one stop when the focus goes from a tab to its own close control', () => {
    mount({ active: 1 });
    act(() => {
      tab('Alpha').focus();
    });
    act(() => {
      closeOf('Alpha').focus();
    });

    expect(screen.getAllByRole('tab').filter((element) => element.tabIndex === 0)).toHaveLength(1);
  });
});

describe('keys on a focused tab', () => {
  it('moves the focus with ArrowRight and ArrowLeft, wrapping, and selects nothing', async () => {
    const { user, h } = mount();
    act(() => {
      tab('Alpha').focus();
    });

    await user.keyboard('{ArrowRight}');
    expect(tab('Beta')).toHaveFocus();
    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(tab('Alpha')).toHaveFocus();
    await user.keyboard('{ArrowLeft}');
    expect(tab('Gamma')).toHaveFocus();
    expect(selected()).toEqual(['Alpha']);
    expect(h.active()).toBe(h.ids()[0]);
  });

  it('jumps to the first and the last with Home and End', async () => {
    const { user } = mount({ active: 1 });
    act(() => {
      tab('Beta').focus();
    });

    await user.keyboard('{End}');
    expect(tab('Gamma')).toHaveFocus();
    await user.keyboard('{Home}');
    expect(tab('Alpha')).toHaveFocus();
    expect(selected()).toEqual(['Beta']);
  });

  it("selects the focused tab with Enter and with Space, the button's own click", async () => {
    const { user } = mount();
    act(() => {
      tab('Beta').focus();
    });

    await user.keyboard('{Enter}');
    expect(selected()).toEqual(['Beta']);
    act(() => {
      tab('Gamma').focus();
    });
    await user.keyboard(' ');
    expect(selected()).toEqual(['Gamma']);
  });

  it('closes the focused tab with Delete and puts the focus on its right neighbour', async () => {
    const { user, h } = mount();
    act(() => {
      tab('Alpha').focus();
    });

    await user.keyboard('{Delete}');
    expect(names()).toEqual(['Beta', 'Gamma']);
    expect(tab('Beta')).toHaveFocus();
    expect(h.ids()).toHaveLength(2);
  });

  it('closes with Backspace as well, and puts the focus on the left neighbour when it was the last tab', async () => {
    const { user } = mount({ active: 2 });
    act(() => {
      tab('Gamma').focus();
    });

    await user.keyboard('{Backspace}');
    expect(names()).toEqual(['Alpha', 'Beta']);
    expect(tab('Beta')).toHaveFocus();
  });

  it('closes a tab that is not on screen without moving the one that is', async () => {
    const { user } = mount({ active: 0 });
    act(() => {
      tab('Beta').focus();
    });

    await user.keyboard('{Delete}');
    expect(names()).toEqual(['Alpha', 'Gamma']);
    expect(selected()).toEqual(['Alpha']);
    expect(tab('Gamma')).toHaveFocus();
  });

  it('ignores every key that comes with a modifier', async () => {
    const { user } = mount();
    act(() => {
      tab('Beta').focus();
    });

    for (const modifier of ['Control', 'Alt', 'Meta', 'Shift']) {
      await user.keyboard(
        `{${modifier}>}{ArrowRight}{ArrowLeft}{Home}{End}{Delete}{Backspace}{/${modifier}}`,
      );
    }

    expect(tab('Beta')).toHaveFocus();
    expect(names()).toEqual(['Alpha', 'Beta', 'Gamma']);
  });

  it('leaves the keys it does not own to the browser', () => {
    mount();
    act(() => {
      tab('Beta').focus();
    });

    expect(fireEvent.keyDown(tab('Beta'), { key: 'a' })).toBe(true);
    expect(fireEvent.keyDown(tab('Beta'), { key: 'ArrowDown' })).toBe(true);
    expect(fireEvent.keyDown(tab('Beta'), { key: 'ArrowRight' })).toBe(false);
  });

  it('wraps and closes for a single tab without throwing', async () => {
    const { user } = mount({ pages: ['alpha'] });
    act(() => {
      tab('Alpha').focus();
    });

    await user.keyboard('{ArrowRight}{ArrowLeft}{Home}{End}');
    expect(tab('Alpha')).toHaveFocus();
    await user.keyboard('{Delete}');
    expect(screen.getByText('Nothing open')).toBeInTheDocument();
  });
});

// jsdom lays nothing out: four faces 100 px wide at x = 0, 104, 213 and 317 (the separator of the two pinned tabs takes 5 px more) in a scroller 500 px wide and 32 px high from y = 4.
const rect = (left: number, right: number) => () => ({
  left,
  right,
  width: right - left,
  top: 4,
  bottom: 36,
  height: 32,
  x: left,
  y: 4,
  toJSON: () => ({}),
});

/** Alpha and Beta pinned, then Gamma and Delta, with notices so a move can be heard; `windows` is what the app gives the model (a browser tab gives none). */
function mountDraggable(windows?: TabWindows) {
  const h = boot({ home: false });
  const ids = h.openAll(['alpha', 'beta', 'gamma', 'delta']);
  h.store.pin(ids[0], true);
  h.store.pin(ids[1], true);
  const announcer = createNoticesAnnouncer();
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={windows === undefined ? h.store : { ...h.store, windows }}
      renderPage={() => null}
      empty={null}
      notices={{ store: makeNotices().store, announcer }}
    />,
  );
  const scroller = screen.getByRole('tablist');
  scroller.getBoundingClientRect = rect(0, 500);
  [0, 104, 213, 317].forEach((left, at) => {
    (scroller.children[at] as HTMLElement).getBoundingClientRect = rect(left, left + 100);
  });

  return { h, ids, told: () => announcer.polite.getSnapshot().text };
}

describe('moving the focused tab with Alt and Shift (ch16 S45)', () => {
  /** The strip of `mountDraggable` with the focus on Beta. */
  function mountMovable() {
    const world = mountDraggable();
    act(() => {
      tab(/^Beta/).focus();
    });
    return { ...world, user: userEvent.setup() };
  }

  it('moves the tab to the end with Alt+Shift+End, keeps the focus on it and says where it went and that it is no longer pinned', async () => {
    const { h, user, told } = mountMovable();

    await user.keyboard('{Alt>}{Shift>}{End}{/Shift}{/Alt}');
    expect(h.titles()).toEqual(['Alpha', 'Gamma', 'Delta', 'Beta']);
    expect(tab('Beta')).toHaveFocus();
    expect(told()).toBe('Beta moved to position 4 of 4, unpinned');
  });

  it('moves one place at a time with the arrows, and a tab crossing the end of the pinned tabs is pinned or unpinned by it', async () => {
    const { h, user, told } = mountMovable();

    await user.keyboard('{Alt>}{Shift>}{ArrowRight}{/Shift}{/Alt}');
    expect(h.titles()).toEqual(['Alpha', 'Gamma', 'Beta', 'Delta']);
    expect(told()).toBe('Beta moved to position 3 of 4, unpinned');
    await user.keyboard('{Alt>}{Shift>}{ArrowLeft}{/Shift}{/Alt}');
    expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
    expect(told()).toBe('Beta moved to position 2 of 4');
    await user.keyboard('{Alt>}{Shift>}{ArrowLeft}{/Shift}{/Alt}');
    expect(h.titles()).toEqual(['Beta', 'Alpha', 'Gamma', 'Delta']);
    expect(told()).toBe('Beta moved to position 1 of 4, pinned');
    expect(tab(/^Beta/)).toHaveFocus();
  });

  it('says nothing and moves nothing at an end of the strip', async () => {
    const { h, user, told } = mountMovable();
    act(() => {
      tab(/^Alpha/).focus();
    });

    await user.keyboard('{Alt>}{Shift>}{ArrowLeft}{Home}{/Shift}{/Alt}');
    expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
    expect(told()).toBe('');
  });
});

describe('the mouse', () => {
  it("selects a tab on the press, as a browser's tabs do", async () => {
    const { user } = mount();

    await user.pointer({ keys: '[MouseLeft>]', target: tab('Gamma') });
    expect(selected()).toEqual(['Gamma']);
  });

  it('selects a tab on the click, and a touch only on the click so a swipe still scrolls the strip', async () => {
    const { user } = mount();

    await user.pointer({ keys: '[TouchA>]', target: tab('Beta') });
    expect(selected()).toEqual(['Alpha']);
    await user.pointer({ keys: '[/TouchA]', target: tab('Beta') });
    expect(selected()).toEqual(['Beta']);

    await user.click(tab('Gamma'));
    expect(selected()).toEqual(['Gamma']);
  });

  it('closes a tab on a middle click, and does not select it first', () => {
    const { h } = mount();

    fireEvent(
      tab('Beta'),
      new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }),
    );

    expect(names()).toEqual(['Alpha', 'Gamma']);
    expect(selected()).toEqual(['Alpha']);
    expect(h.ids()).toHaveLength(2);
  });

  it("stops the middle button's autoscroll on the press, and leaves the other buttons alone", () => {
    mount();

    expect(fireEvent.mouseDown(tab('Beta'), { button: 1 })).toBe(false);
    expect(fireEvent.mouseDown(tab('Beta'), { button: 0 })).toBe(true);
    fireEvent(
      tab('Beta'),
      new MouseEvent('auxclick', { button: 2, bubbles: true, cancelable: true }),
    );
    expect(names()).toHaveLength(3);
  });

  it('closes the tab whose close control is clicked, and leaves the tab on screen where it is', async () => {
    const { user } = mount();

    await user.click(closeOf('Beta'));
    expect(names()).toEqual(['Alpha', 'Gamma']);
    expect(selected()).toEqual(['Alpha']);

    await user.click(closeOf('Alpha'));
    expect(names()).toEqual(['Gamma']);
    expect(selected()).toEqual(['Gamma']);
  });

  it("runs the host's new-tab action from the New tab control", async () => {
    const onNewTab = vi.fn();
    const { user } = mount({ onNewTab });

    await user.click(screen.getByRole('button', { name: 'New tab' }));
    expect(onNewTab).toHaveBeenCalledTimes(1);
  });
});

describe('dragging a tab with the pointer (ch16 S45, S56 to S59)', () => {
  const pointer = (x: number, y = 20) => ({
    pointerId: 1,
    isPrimary: true,
    pointerType: 'mouse',
    button: 0,
    clientX: x,
    clientY: y,
  });
  const nextFrame = async () => {
    await act(async () => {
      const { promise, resolve } = Promise.withResolvers<void>();
      requestAnimationFrame(() => {
        resolve();
      });
      await promise;
    });
  };

  /** Presses on a tab at `from` and travels to `to` (and `y`, 20 px: in the strip), then waits for the frame that draws the marker. The release is the test's. */
  async function drag(title: RegExp, from: number, to: number, y?: number) {
    fireEvent.pointerDown(tab(title), pointer(from));
    fireEvent.pointerMove(screen.getByRole('tablist'), pointer(to, y));
    await nextFrame();
  }

  const release = (x: number, y?: number) => {
    fireEvent.pointerUp(screen.getByRole('tablist'), pointer(x, y));
  };

  it("moves a tab where it is dropped and only then: the order is the model's own until the release, the tab keeps the focus and the move is said", async () => {
    const { h, told } = mountDraggable();

    await drag(/^Alpha/, 50, 300);
    expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
    expect(document.querySelector('[data-shell-part="window"]')).toHaveAttribute(
      'data-tab-dragging',
    );
    release(300);

    expect(h.titles()).toEqual(['Beta', 'Gamma', 'Alpha', 'Delta']);
    expect(tab(/^Alpha/)).toHaveFocus();
    expect(told()).toBe('Alpha moved to position 3 of 4, unpinned');
  });

  it.each([
    [
      'inside the pinned tabs pins it',
      /^Delta/,
      367,
      120,
      ['Alpha', 'Delta', 'Beta', 'Gamma'],
      'Delta moved to position 2 of 4, pinned',
    ],
    [
      'on the pinned side of the separator pins it',
      /^Delta/,
      367,
      206,
      ['Alpha', 'Beta', 'Delta', 'Gamma'],
      'Delta moved to position 3 of 4, pinned',
    ],
    [
      'on the other side of the separator unpins the last pinned tab',
      /^Beta/,
      154,
      211,
      ['Alpha', 'Beta', 'Gamma', 'Delta'],
      'Beta moved to position 2 of 4, unpinned',
    ],
  ])('a drop %s', async (_case, title, from, to, order, said) => {
    const { h, told } = mountDraggable();

    await drag(title, from, to);
    release(to);

    expect(h.titles()).toEqual(order);
    expect(told()).toBe(said);
  });

  it.each([
    ['Escape', () => fireEvent.keyDown(screen.getByRole('tablist'), { key: 'Escape' })],
    ['the window losing the focus', () => fireEvent.blur(window)],
    [
      'a cancelled pointer',
      () => fireEvent.pointerCancel(screen.getByRole('tablist'), pointer(300)),
    ],
  ])(
    'puts the tab back when %s ends the drag: the order, the window and the faces are as they were',
    async (_cause, end) => {
      const { h } = mountDraggable();

      await drag(/^Alpha/, 50, 300);
      expect(document.querySelector('[data-dragging]')).not.toBeNull();
      expect(document.querySelector('[style*="translate"]')).not.toBeNull();
      end();
      release(300);

      expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
      expect(
        document.querySelector(
          '[data-tab-dragging], [data-dragging], [data-shell-part="tabDrag"], [style*="translate"]',
        ),
      ).toBeNull();
    },
  );

  describe('with other windows to take a tab (S58)', () => {
    const windows = () => {
      const way = {
        move: vi.fn<(x: number, y: number) => void>(),
        drop: vi.fn<(x: number, y: number) => void>(),
        cancel: vi.fn<() => void>(),
      };
      const stop = vi.fn();
      return {
        way,
        stop,
        others: () => [],
        moveUnavailable: () => undefined,
        moveToNew: vi.fn<TabWindows['moveToNew']>(() => ({ status: 'done' })),
        moveTo: vi.fn<TabWindows['moveTo']>(() => ({ status: 'noop' })),
        dragOut: vi.fn<TabWindows['dragOut']>(() => way),
        receive: vi.fn<TabWindows['receive']>(() => stop),
      };
    };

    it('takes a tab out through them: asked for the way out when the pointer leaves the strip, told where it goes and where it is released, and the tab stays where it is until a window has it', async () => {
      const given = windows();
      const { h, ids } = mountDraggable(given);

      await drag(/^Alpha/, 50, 300, 70);
      expect(given.dragOut.mock.calls).toEqual([[ids[0]]]);
      expect(given.way.move.mock.calls).toEqual([[300, 70]]);
      expect(document.querySelector('[data-shell-part="tabDrag"]')?.children).toHaveLength(3);
      release(300, 70);

      expect(given.way.drop.mock.calls).toEqual([[300, 70]]);
      expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
      expect(
        document.querySelector('[data-tab-dragging], [data-dragging], [data-shell-part="tabDrag"]'),
      ).toBeNull();
    });

    it('keeps the tab and hides the drop outline when the window refuses to take it out', async () => {
      const given = windows();
      given.dragOut.mockReturnValue(undefined);
      const { h } = mountDraggable(given);

      await drag(/^Alpha/, 50, 300, 70);
      const visible = document.querySelectorAll('[data-shell-part="tabDrag"] > :not([hidden])');
      expect([...visible].map((part) => part.getAttribute('data-shell-part'))).toEqual([
        'tabGhost',
      ]);
      release(300, 70);
      expect(h.titles()).toEqual(['Alpha', 'Beta', 'Gamma', 'Delta']);
    });

    it('is the place a tab dragged in from another window lands, for as long as the strip is there: it marks the gap the point is over, answers the index the tab takes, and takes the marker away', () => {
      const given = windows();
      mountDraggable(given);
      const receive = given.receive.mock.calls[0]?.[0];

      expect(given.receive).toHaveBeenCalledTimes(1);
      expect(receive?.({ x: 300, y: 20 })).toMatchObject({ to: 3, pinned: undefined });
      expect(document.querySelector('[data-shell-part="tabDrag"]')).not.toBeNull();
      expect(receive?.(undefined)).toBeUndefined();
      expect(document.querySelector('[data-shell-part="tabDrag"]')).toBeNull();

      expect(given.stop).not.toHaveBeenCalled();
      cleanup();
      expect(given.stop).toHaveBeenCalledTimes(1);
    });
  });
});

describe('layout it cannot see', () => {
  it('reveals the tab on screen without throwing or scrolling when nothing has a layout (jsdom has none)', () => {
    const { h, ids } = mount({
      pages: Array.from({ length: 14 }, (_item, index) => `page-${String(index)}`),
    });
    const scroller = screen.getByRole('tablist');

    expect(() => {
      act(() => {
        h.store.activate(ids[13]);
        h.store.activate(ids[0]);
      });
      fireEvent.keyDown(tab(/Page-1$/), { key: 'End' });
    }).not.toThrow();
    expect(scroller.scrollLeft).toBe(0);
  });

  it('reveals a tab that is cut off, by the distance it is out of the strip', () => {
    const { h, ids } = mount();
    const scroller = screen.getByRole('tablist');
    const rect = (left: number, right: number) => () => ({
      left,
      right,
      width: right - left,
      top: 0,
      bottom: 32,
      height: 32,
      x: left,
      y: 0,
      toJSON: () => ({}),
    });
    scroller.getBoundingClientRect = rect(0, 200);
    const face = scroller.querySelector('[data-tab-id="' + ids[2] + '"]')!;
    (face as HTMLElement).getBoundingClientRect = rect(260, 400);

    act(() => {
      h.store.activate(ids[2]);
    });

    expect(scroller.scrollLeft).toBe(200);
  });

  it('keeps the selected tab in view when contributed controls narrow the strip without changing the tabs', () => {
    let resized: (() => void) | undefined;
    const observe = vi.fn();
    const disconnect = vi.fn();
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe = observe;
        unobserve = vi.fn();
        disconnect = disconnect;
        constructor(callback: () => void) {
          resized = callback;
        }
      },
    );
    try {
      mount({ active: 2 });
      const scroller = screen.getByRole('tablist');
      vi.spyOn(scroller, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 200, 32));
      vi.spyOn(
        tab('Gamma').closest('[data-shell-part="tab"]')!,
        'getBoundingClientRect',
      ).mockReturnValue(new DOMRect(180, 0, 96, 32));
      expect(observe).toHaveBeenCalledWith(scroller);
      resized?.();
      expect(scroller.scrollLeft).toBe(76);
      cleanup();
      expect(disconnect).toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('pinned and preview tabs (ch16 S23, S24)', () => {
  /** A pinned tab, a preview tab (a search result of another plugin, so it is a tab of its own) and a plain tab, the preview on screen. */
  function mountMarked() {
    const h = boot({ home: false });
    const plain = h.open(cloudPage('instances'));
    const pinned = h.open(cloudPage('volumes'), { how: 'new' });
    const preview = h.open(stackPage('services'), { source: 'search' });
    h.store.pin(pinned, true);
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ id }) => <p>{`page of ${id}`}</p>}
        empty={null}
      />,
    );
    const face = (id: string) =>
      document.querySelector<HTMLElement>(`[data-shell-part="tab"][data-tab-id="${id}"]`)!;
    return { h, plain, pinned, preview, face, user: userEvent.setup() };
  }

  it('marks a pinned tab and a preview tab apart from a plain one, with a glyph each and the flag on the face for the stylesheet', () => {
    const { plain, pinned, preview, face } = mountMarked();

    expect(face(pinned)).toHaveAttribute('data-pinned');
    expect(face(preview)).toHaveAttribute('data-preview');
    expect(face(plain)).not.toHaveAttribute('data-pinned');
    expect(face(plain)).not.toHaveAttribute('data-preview');
    const glyphs = (id: string) =>
      [...face(id).querySelectorAll('[data-ov-glyph]')].map((svg) =>
        svg.getAttribute('data-ov-glyph'),
      );
    expect(glyphs(pinned)).toContain('pin');
    expect(glyphs(preview)).toContain('eye');
    expect(glyphs(plain)).not.toContain('pin');
    expect(glyphs(plain)).not.toContain('eye');
  });

  const previewed = () =>
    screen
      .getAllByRole('tab')
      .some((element) => element.getAttribute('aria-label')?.includes('preview'));

  it('makes a preview tab permanent on a double-click on it', async () => {
    const { h, preview, user } = mountMarked();
    expect(previewed()).toBe(true);

    await user.dblClick(screen.getByRole('tab', { name: /preview/ }));

    expect(previewed()).toBe(false);
    expect(h.state().tabs[preview]?.flags.preview).toBe(false);
  });

  it.each([
    ['a press', (page: HTMLElement) => fireEvent.pointerDown(page)],
    ['a key', (page: HTMLElement) => fireEvent.keyDown(page, { key: 'a' })],
  ])('makes a preview tab permanent on %s in its page', (_case, press) => {
    const { preview } = mountMarked();

    press(screen.getByText(`page of ${preview}`));

    expect(previewed()).toBe(false);
  });

  it('keeps a preview tab a preview while only its tab is pressed once', async () => {
    const { user } = mountMarked();

    await user.click(screen.getByRole('tab', { name: /preview/ }));

    expect(previewed()).toBe(true);
  });
});
