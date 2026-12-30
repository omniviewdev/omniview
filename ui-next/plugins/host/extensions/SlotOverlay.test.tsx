import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionOutlet,
  type ExtensionSource,
} from './extensionAuthority';
import { VIEW_NODE_PREFIX } from '../pages/sidebarMount';
import { SlotOverlay } from './SlotOverlay';
import { SlotOverlayGate } from './SlotOverlayGate';
import { createSlotSwitch } from './slotSwitch';

// The slot overlay's layer (EX5b): nothing at all while the overlay is off; while it is on, an outline and a numbered badge on each element a page marked as a place, and a legend that says by number what each is: `<owner>/<point>`, what kind of place and who fills it or that nobody does.
// jsdom lays nothing out, so every element is given the box a browser would give it.

/** Where an element is, when a test says so; every other element is where a browser would put an ordinary one. */
const where = new WeakMap<Element, DOMRect>();
const rectOf = (element: Element): DOMRect => where.get(element) ?? new DOMRect(10, 20, 300, 40);

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.replaceChildren();
  where.delete(document.body);
  where.delete(document.documentElement);
});

beforeEach(() => {
  vi.spyOn(Element.prototype, 'getClientRects').mockImplementation(function getClientRects(
    this: Element,
  ) {
    // An element in a hidden one has no box, as in a browser.
    return (this.closest('[hidden], .collapsed') === null
      ? [rectOf(this)]
      : []) as unknown as DOMRectList;
  });
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
    function getBoundingClientRect(this: Element) {
      return rectOf(this);
    },
  );
  // jsdom has no scrolling into view.
  Element.prototype.scrollIntoView = vi.fn();
});

const point = 'owner/tabs';
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  name: string,
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    name,
  };
}

const outlet = (): ExtensionOutlet => ({
  point,
  owner: 'owner',
  placement: 'detail-tab',
  ready: true,
  visible: true,
  subject: 'item',
  connection: 'west',
  visit: {},
  scopeKey: 'k',
  context: { kind: 'item' },
});
const mark = (points: string, parent: Element = document.body): HTMLElement => {
  const element = document.createElement('div');
  element.setAttribute('data-extension-slot', points);
  parent.append(element);
  return element;
};

const owner = source('owner', [tabs], [], [], 'Owner');
const withPeer = [
  owner,
  source('peer', [], [detail], [{ offer: 'detail', target: point }], 'Peer'),
];

/** How the window says a plugin: the name its manifest gave it. */
const called =
  (authority: ExtensionAuthority) =>
  (plugin: string): string =>
    authority.sourceName(plugin) ?? plugin;
const connectionKey = (_: string, connection: string): string => connection;

/** The overlay drawn over an authority that holds `sources`, on or off, saying a plugin by `name` (by default, the name its manifest gave it). */
async function drawn(
  sources: readonly ExtensionSource[] = [owner],
  on = true,
  name?: (plugin: string) => string,
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources(sources);
  const slots = createSlotSwitch();
  slots.set(on);
  const view = render(
    <SlotOverlay
      slots={slots}
      authority={authority}
      name={name ?? called(authority)}
      connection={connectionKey}
    />,
  );
  return { authority, slots, view };
}

const legend = () => screen.getByRole('region', { name: 'Extension slots' });
const expand = async () =>
  userEvent
    .setup()
    .click(within(legend()).getByRole('button', { name: /^Extension slots · \d+$/ }));
const rowOf = (n: number) => legend().querySelector<HTMLElement>(`[data-ext-row="${String(n)}"]`)!;

/** The window's next frame, which is when the layer measures a place that has come, gone or moved. */
const frame = async (): Promise<void> => {
  const { promise, resolve } = Promise.withResolvers<void>();
  requestAnimationFrame(() => {
    requestAnimationFrame(() => {
      resolve();
    });
  });
  await act(async () => {
    await promise;
  });
};

describe('the layer', () => {
  it('draws nothing while the overlay is off, however many places there are, and is there once it is on', async () => {
    const { authority, slots, view } = await drawn([owner], false);
    authority.subscribePoint(point, () => undefined);
    mark(point);
    expect(view.container).toBeEmptyDOMElement();
    act(() => {
      slots.set(true);
    });
    expect(view.container.querySelector('[data-extension-overlay]')).not.toBeNull();
    act(() => {
      slots.set(false);
    });
    expect(view.container).toBeEmptyDOMElement();
    authority.dispose();
  });

  it('outlines a marked place, numbers it, and says in the legend by that number its point, its kind and that nobody fills it', async () => {
    const { authority, view } = await drawn();
    authority.subscribePoint(point, () => undefined);
    mark(point);
    await frame();
    const box = view.container.querySelector('[data-ext-box]');
    expect(box).toHaveAttribute('data-ext-points', point);
    expect(box).toHaveAttribute('data-ext-n', '1');
    expect(box).not.toHaveAttribute('data-ext-filled');
    expect(box).toHaveAttribute('aria-hidden', 'true');
    expect(view.container.querySelector('[data-ext-badge="1"]')).toHaveTextContent('1');
    expect(box).not.toHaveTextContent(point);
    await expand();
    expect(rowOf(1)).toHaveTextContent(`1${point}Detail tab · Detail tabsempty`);
    authority.dispose();
  });

  it('names who fills a place that is placed, by the contributor and the offer', async () => {
    const { authority, view } = await drawn(withPeer);
    authority.subscribePoint(point, () => undefined);
    authority.setPlacement({}, outlet());
    mark(point);
    await frame();
    expect(view.container.querySelector('[data-ext-box]')).toHaveAttribute('data-ext-filled');
    await expand();
    expect(within(rowOf(1)).getByText('Peer › Detail')).toBeInTheDocument();
    authority.dispose();
  });

  it('says that a marked place names a point no running plugin declares, and lists a place a live page placed that is not on screen, with no number', async () => {
    const { authority } = await drawn();
    mark('owner/gone');
    authority.subscribePoint(point, () => undefined);
    await frame();
    await expand();
    expect(
      within(rowOf(1)).getByText('No running plugin declares this point.'),
    ).toBeInTheDocument();
    const rows = [...legend().querySelectorAll('li > button')];
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveAttribute('data-ext-row', '1');
    expect(rows[1]).toHaveTextContent(`–${point}`);
    expect(rows[1]).not.toHaveAttribute('data-ext-row');
    authority.dispose();
  });

  it('follows the live slots: a page that places a point after the overlay is on is listed', async () => {
    const { authority } = await drawn();
    await expand();
    expect(
      within(legend()).getByText('No page on this window has a place plugins may extend.'),
    ).toBeInTheDocument();
    await act(async () => {
      authority.subscribePoint(point, () => undefined);
      await Promise.resolve();
    });
    expect(within(legend()).getByText(point)).toBeInTheDocument();
    authority.dispose();
  });

  it('finds a place that comes while the overlay is on, and loses it when it goes', async () => {
    const { authority, view } = await drawn();
    const place = mark(point);
    await frame();
    expect(view.container.querySelectorAll('[data-ext-box]')).toHaveLength(1);
    place.remove();
    await frame();
    expect(view.container.querySelectorAll('[data-ext-box]')).toHaveLength(0);
    authority.dispose();
  });

  it('measures again when an ordinary element that held a place is shown, by its hidden attribute or by its class', async () => {
    const island = document.createElement('div');
    island.setAttribute('data-shell-region', 'island');
    const section = document.createElement('div');
    section.setAttribute('hidden', '');
    island.append(section);
    document.body.append(island);
    mark(point, section);
    const { authority, view } = await drawn();
    const boxes = () => view.container.querySelectorAll('[data-ext-box]').length;
    expect(boxes()).toBe(0);
    section.removeAttribute('hidden');
    await frame();
    expect(boxes()).toBe(1);
    section.classList.add('collapsed');
    await frame();
    expect(boxes()).toBe(0);
    section.classList.remove('collapsed');
    await frame();
    expect(boxes()).toBe(1);
    authority.dispose();
  });

  it('outlines the part of a place that a scrolling ancestor leaves on screen, and none of a place it hides', async () => {
    const scroller = document.createElement('div');
    scroller.setAttribute('style', 'overflow-x: auto; overflow-y: auto');
    document.body.append(scroller);
    where.set(document.body, new DOMRect(0, 0, 1024, 768));
    where.set(document.documentElement, new DOMRect(0, 0, 1024, 768));
    where.set(scroller, new DOMRect(100, 100, 200, 100));
    where.set(mark(point, scroller), new DOMRect(250, 150, 200, 100));
    where.set(mark('owner/legacy', scroller), new DOMRect(400, 300, 50, 50));
    const { authority, view } = await drawn();
    const boxes = [...view.container.querySelectorAll<HTMLElement>('[data-ext-box]')];
    expect(boxes.map((box) => box.getAttribute('data-ext-points'))).toEqual([point]);
    expect(
      ['--_x', '--_y', '--_w', '--_h'].map((name) => boxes[0]?.style.getPropertyValue(name)),
    ).toEqual(['250px', '150px', '50px', '50px']);
    authority.dispose();
  });

  it('follows the sources: the place of a plugin that starts after the overlay is on says what it is', async () => {
    const { authority } = await drawn([]);
    mark(point);
    await frame();
    await expand();
    expect(
      within(rowOf(1)).getByText('No running plugin declares this point.'),
    ).toBeInTheDocument();
    await act(async () => {
      await authority.replaceSources([owner]);
      await Promise.resolve();
    });
    expect(within(rowOf(1)).queryByText('No running plugin declares this point.')).toBeNull();
    expect(rowOf(1)).toHaveTextContent('Detail tab · Detail tabs');
    authority.dispose();
  });

  /** A menu point of the owner and an extension of the peer at it: who could fill a place that names the owner, since no page placed it. */
  const fillers = (): readonly ExtensionSource[] => {
    const menu = {
      ...definition,
      protocol: 'owner/action@1',
      kind: 'menu',
      id: 'actions',
      placement: 'context-menu',
      label: 'Actions',
      contract: { package: '@unit/points', version: '1.2.0', export: 'actions' },
    } as const satisfies ExtensionPoint;
    const note = {
      ...definition,
      protocol: 'owner/action@1',
      kind: 'menu',
      id: 'note',
      label: 'Note',
      requests: ['kind'],
      action: { kind: 'info' },
    } as const satisfies ExtensionOffer;
    return [
      source('owner', [menu], [], [], 'Owner'),
      source('peer', [], [note], [{ offer: 'note', target: 'owner/actions' }], 'Peer'),
    ];
  };

  it('follows the catalogue: who could fill a place that no page placed changes when an extension is turned off', async () => {
    const { authority } = await drawn(fillers());
    mark('owner');
    await frame();
    await expand();
    expect(rowOf(1)).toHaveTextContent('Peer › Note');
    await act(async () => {
      authority.setSwitches({ enabled: true, disabled: new Set(['peer/note']) });
      await Promise.resolve();
    });
    expect(rowOf(1)).not.toHaveTextContent('Peer › Note');
    expect(rowOf(1)).toHaveTextContent('empty');
    authority.dispose();
  });

  it('says a plugin by the name the window gives it', async () => {
    const { authority } = await drawn(fillers(), true, (plugin) => `the ${plugin} plugin`);
    mark('owner');
    await frame();
    await expand();
    expect(rowOf(1)).toHaveTextContent('the peer plugin › Note');
    authority.dispose();
  });

  it('is loaded when the switch is turned on, by the gate the window draws it through', async () => {
    const authority = new ExtensionAuthority();
    const slots = createSlotSwitch();
    render(
      <SlotOverlayGate
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
        onUnloaded={() => undefined}
      />,
    );
    expect(screen.queryByRole('region', { name: 'Extension slots' })).toBeNull();
    act(() => {
      slots.set(true);
    });
    expect(await screen.findByRole('region', { name: 'Extension slots' })).toBeVisible();
    authority.dispose();
  });

  it('has nothing to show where the window has no extension authority', () => {
    const slots = createSlotSwitch();
    slots.set(true);
    const { container } = render(
      <SlotOverlay
        slots={slots}
        authority={null}
        name={(plugin) => plugin}
        connection={connectionKey}
      />,
    );
    expect(container).toBeEmptyDOMElement();
  });
});

describe('the legend', () => {
  it('is a small pill that says how many places there are, opens into a list that scrolls, collapses with Hide, and is turned off by a control of its own', async () => {
    const { authority, slots } = await drawn();
    authority.subscribePoint(point, () => undefined);
    mark(point);
    await frame();
    const user = userEvent.setup();
    expect(
      within(legend()).getByRole('button', { name: 'Extension slots · 1' }),
    ).toBeInTheDocument();
    expect(within(legend()).queryByRole('heading')).toBeNull();
    await user.click(within(legend()).getByRole('button', { name: 'Extension slots · 1' }));
    expect(
      within(legend()).getByRole('heading', { name: 'Extension slots · 1' }),
    ).toBeInTheDocument();
    expect(
      within(legend()).getByRole('region', { name: 'Places plugins may extend' }),
    ).toHaveAttribute('tabindex', '0');
    await user.click(within(legend()).getByRole('button', { name: 'Hide' }));
    expect(slots.on).toBe(true);
    expect(within(legend()).queryByRole('heading')).toBeNull();
    await user.click(within(legend()).getByRole('button', { name: 'Turn off extension slots' }));
    expect(slots.on).toBe(false);
    authority.dispose();
  });

  it('is turned off from its opened list by Turn off, which is not Hide', async () => {
    const { authority, slots } = await drawn();
    await expand();
    await userEvent.setup().click(within(legend()).getByRole('button', { name: 'Turn off' }));
    expect(slots.on).toBe(false);
    authority.dispose();
  });

  it('moves to another corner of the window, one at a time', async () => {
    const { authority } = await drawn();
    await expand();
    const user = userEvent.setup();
    expect(legend()).toHaveAttribute('data-ext-dock', 'bottom-start');
    await user.click(within(legend()).getByRole('button', { name: 'Move' }));
    expect(legend()).toHaveAttribute('data-ext-dock', 'bottom-end');
    await user.click(within(legend()).getByRole('button', { name: 'Move' }));
    expect(legend()).toHaveAttribute('data-ext-dock', 'top-end');
    authority.dispose();
  });

  it('puts the focus on the control that takes the place of the one pressed, when the list opens and when it collapses', async () => {
    const { authority } = await drawn();
    const user = userEvent.setup();
    await user.click(within(legend()).getByRole('button', { name: /^Extension slots · \d+$/ }));
    expect(within(legend()).getByRole('button', { name: 'Hide' })).toHaveFocus();
    await user.click(within(legend()).getByRole('button', { name: 'Hide' }));
    expect(within(legend()).getByRole('button', { name: /^Extension slots · \d+$/ })).toHaveFocus();
    authority.dispose();
  });

  it('lights the outline of a row that is hovered or focused, and the row of a badge that is hovered', async () => {
    const { authority, view } = await drawn();
    authority.subscribePoint(point, () => undefined);
    mark(point);
    await frame();
    await expand();
    const user = userEvent.setup();
    const box = () => view.container.querySelector('[data-ext-box]')!;
    expect(box()).not.toHaveAttribute('data-ext-active');
    await user.hover(rowOf(1));
    expect(box()).toHaveAttribute('data-ext-active');
    await user.unhover(rowOf(1));
    expect(box()).not.toHaveAttribute('data-ext-active');
    act(() => {
      rowOf(1).focus();
    });
    expect(box()).toHaveAttribute('data-ext-active');
    act(() => {
      rowOf(1).blur();
    });
    expect(box()).not.toHaveAttribute('data-ext-active');
    await user.hover(view.container.querySelector('[data-ext-badge="1"]')!);
    expect(rowOf(1)).toHaveAttribute('data-ext-active');
    expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    authority.dispose();
  });
});

describe('the keys', () => {
  it('turns the overlay off with Escape from anywhere in the window, unless what was open took the key first', async () => {
    const { authority, slots } = await drawn();
    const taken = (event: KeyboardEvent): void => {
      event.preventDefault();
    };

    const field = document.createElement('input');
    document.body.append(field);
    field.addEventListener('keydown', taken);
    field.focus();
    await userEvent.setup().keyboard('{Escape}');
    expect(slots.on).toBe(true);
    field.removeEventListener('keydown', taken);
    await userEvent.setup().keyboard('{Escape}');
    expect(slots.on).toBe(false);
    authority.dispose();
  });

  it('gives the focus back to where it was when Escape or the control turns the overlay off, and not to the document', async () => {
    const before = document.createElement('button');
    before.textContent = 'before';
    document.body.append(before);
    before.focus();
    const { authority } = await drawn();
    const user = userEvent.setup();
    await user.click(within(legend()).getByRole('button', { name: /^Extension slots/ }));
    expect(legend().contains(document.activeElement)).toBe(true);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('region', { name: 'Extension slots' })).toBeNull();
    expect(document.activeElement).toBe(before);
    authority.dispose();
  });

  it('gives the focus back when the control in the legend turns it off, and leaves a focus that went elsewhere where it is', async () => {
    const before = document.createElement('button');
    document.body.append(before);
    before.focus();
    const { authority, slots } = await drawn();
    const user = userEvent.setup();
    await user.click(within(legend()).getByRole('button', { name: 'Turn off extension slots' }));
    expect(document.activeElement).toBe(before);
    act(() => {
      slots.set(true);
    });
    const elsewhere = document.createElement('input');
    document.body.append(elsewhere);
    elsewhere.focus();
    act(() => {
      slots.set(false);
    });
    expect(document.activeElement).toBe(elsewhere);
    authority.dispose();
  });
});

describe('what it holds', () => {
  /** The observers and the listeners of the page that exist now, counted as they are made and as they end. */
  function counting() {
    const observers = { resize: 0, mutation: 0, observed: [] as Node[] };
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor() {
          observers.resize += 1;
        }

        observe(): void {
          // Counted at its construction and its end.
        }

        unobserve(): void {
          // Counted at its construction and its end.
        }

        disconnect(): void {
          observers.resize -= 1;
        }
      },
    );
    const Native = MutationObserver;
    vi.stubGlobal(
      'MutationObserver',
      class extends Native {
        constructor(callback: MutationCallback) {
          super(callback);
          observers.mutation += 1;
        }

        override observe(target: Node, options?: MutationObserverInit): void {
          observers.observed.push(target);
          super.observe(target, options);
        }

        override disconnect(): void {
          observers.mutation -= 1;
          super.disconnect();
        }
      },
    );
    const open = new Map<string, number>();
    for (const target of [window, document]) {
      const [add, remove] = [
        target.addEventListener.bind(target),
        target.removeEventListener.bind(target),
      ];
      vi.spyOn(target, 'addEventListener').mockImplementation(
        (
          type: string,
          listener: EventListenerOrEventListenerObject,
          options?: boolean | AddEventListenerOptions,
        ) => {
          if (['resize', 'scroll', 'keydown', 'focusin'].includes(type)) {
            open.set(type, (open.get(type) ?? 0) + 1);
          }

          add(type, listener, options);
        },
      );
      vi.spyOn(target, 'removeEventListener').mockImplementation(
        (
          type: string,
          listener: EventListenerOrEventListenerObject,
          options?: boolean | EventListenerOptions,
        ) => {
          if (['resize', 'scroll', 'keydown', 'focusin'].includes(type)) {
            open.set(type, (open.get(type) ?? 0) - 1);
          }

          remove(type, listener, options);
        },
      );
    }

    return { observers, listeners: () => [...open].filter(([, n]) => n !== 0) };
  }

  it('has no observer, no listener of the page and nothing built of the authority while it is off, and has them only while it is on', async () => {
    const held = counting();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner]);
    const catalogue = vi.spyOn(authority, 'catalogue');
    const slots = createSlotSwitch();
    render(
      <SlotOverlay
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
      />,
    );
    expect(held.observers).toMatchObject({ resize: 0, mutation: 0 });
    expect(held.listeners()).toEqual([]);
    expect(catalogue).not.toHaveBeenCalled();
    act(() => {
      slots.set(true);
    });
    expect(held.observers.mutation).toBe(1);
    expect(
      held
        .listeners()
        .map(([type]) => type)
        .toSorted(),
    ).toEqual(['focusin', 'keydown', 'resize', 'scroll']);
    expect(catalogue).toHaveBeenCalled();
    act(() => {
      slots.set(false);
    });
    expect(held.observers).toMatchObject({ resize: 0, mutation: 0 });
    expect(held.listeners()).toEqual([]);
    authority.dispose();
  });

  it('holds its one subscription of the authority only while it is on, and lets go of it when it goes', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner]);
    let live = 0;
    const subscribeSlots = authority.subscribeSlots.bind(authority);
    vi.spyOn(authority, 'subscribeSlots').mockImplementation((listener) => {
      live += 1;
      const stop = subscribeSlots(listener);
      return () => {
        live -= 1;
        stop();
      };
    });
    const subscribeCatalogue = vi.spyOn(authority, 'subscribeCatalogue');
    const slots = createSlotSwitch();
    render(
      <SlotOverlay
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
      />,
    );
    expect(live).toBe(0);
    act(() => {
      slots.set(true);
    });
    expect(live).toBe(1);
    act(() => {
      slots.set(false);
    });
    expect(live).toBe(0);
    expect(subscribeCatalogue).not.toHaveBeenCalled();
    authority.dispose();
  });

  it('watches the three panes of the window for places that come and go, and the whole document only where there are none', async () => {
    const held = counting();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner]);
    const panes = ['sidebar', 'island', 'panel'].map((name) => {
      const pane = document.createElement('div');
      pane.setAttribute('data-shell-region', name);
      document.body.append(pane);
      return pane;
    });
    const slots = createSlotSwitch();
    slots.set(true);
    const { unmount } = render(
      <SlotOverlay
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
      />,
    );
    expect(held.observers.observed).toEqual(panes);
    unmount();
    document.body.replaceChildren();
    held.observers.observed.length = 0;
    render(
      <SlotOverlay
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
      />,
    );
    expect(held.observers.observed).toEqual([document.body]);
    authority.dispose();
  });

  it('measures again for a change that can move a place, and for no other: a table\u2019s rows and a terminal\u2019s lines are none', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner]);
    const island = document.createElement('div');
    island.setAttribute('data-shell-region', 'island');
    document.body.append(island);
    const slots = createSlotSwitch();
    slots.set(true);
    render(
      <SlotOverlay
        slots={slots}
        authority={authority}
        name={called(authority)}
        connection={connectionKey}
      />,
    );
    const frames = vi.spyOn(window, 'requestAnimationFrame').mockImplementation(() => 1);
    const settle = async () => {
      await act(async () => {
        await Promise.resolve();
      });
    };

    island.append(document.createElement('table'));
    island.firstElementChild?.setAttribute('class', 'rows');
    island.firstElementChild?.setAttribute('style', 'transform: none');
    await settle();
    expect(frames).not.toHaveBeenCalled();
    const marked = document.createElement('div');
    marked.setAttribute('data-extension-slot', point);
    island.append(marked);
    await settle();
    expect(frames).toHaveBeenCalledOnce();
    authority.dispose();
  });
});

describe('where the places are', () => {
  it('finds the group of the sidebar by its node ID, which says its point, and not the leaves of the group', async () => {
    const { authority, view } = await drawn();
    for (const id of [
      `${VIEW_NODE_PREFIX}${point}`,
      `${VIEW_NODE_PREFIX}${point}/peer/detail`,
      'browse',
    ]) {
      const row = document.createElement('li');
      row.setAttribute('role', 'treeitem');
      row.setAttribute('data-id', id);
      document.body.append(row);
    }

    await frame();
    expect(
      [...view.container.querySelectorAll('[data-ext-box]')].map((box) =>
        box.getAttribute('data-ext-points'),
      ),
    ).toEqual([point]);
    authority.dispose();
  });

  it('says a menu whose point the page chooses when it opens by the menu points of the plugin it is marked with', async () => {
    const menu = {
      ...definition,
      protocol: 'owner/action@1',
      kind: 'menu',
      id: 'actions',
      placement: 'context-menu',
      label: 'Actions',
      contract: { package: '@unit/points', version: '1.2.0', export: 'actions' },
    } as const satisfies ExtensionPoint;
    const { authority, view } = await drawn([source('owner', [menu], [], [], 'Owner')]);
    mark('owner');
    await frame();
    expect(view.container.querySelector('[data-ext-box]')).toHaveAttribute(
      'data-ext-points',
      'owner',
    );
    await expand();
    expect(within(rowOf(1)).getByText('owner/actions')).toBeInTheDocument();
    expect(within(rowOf(1)).getByText('Menu · Actions')).toBeInTheDocument();
    authority.dispose();
  });

  it('puts a badge at the corner of every one of three hundred places without one covering another, the legend or the edge of the window', async () => {
    const { authority, view } = await drawn();
    for (let i = 0; i < 300; i += 1) {
      mark(`owner/place-${String(i)}`);
    }

    await frame();
    const badges = [...view.container.querySelectorAll<HTMLElement>('[data-ext-badge]')].map(
      (badge) => {
        const read = (name: string) => Number.parseInt(badge.style.getPropertyValue(name), 10);
        return { x: read('--_x'), y: read('--_y'), width: read('--_w'), height: 16 };
      },
    );
    expect(badges).toHaveLength(300);
    const pill = { x: 12, y: 768 - 32 - 12 - 32, width: 232, height: 32 };
    const overlap = (
      a: { x: number; y: number; width: number; height: number },
      b: { x: number; y: number; width: number; height: number },
    ): boolean =>
      a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
    for (const [i, badge] of badges.entries()) {
      expect(
        badge.x >= 0 &&
          badge.y >= 0 &&
          badge.x + badge.width <= 1024 &&
          badge.y + badge.height <= 768,
      ).toBe(true);
      expect(overlap(badge, pill)).toBe(false);
      for (const other of badges.slice(i + 1)) {
        expect(overlap(badge, other)).toBe(false);
      }
    }

    authority.dispose();
  });
});
