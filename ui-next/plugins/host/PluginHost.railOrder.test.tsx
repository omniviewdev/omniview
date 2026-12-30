import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../../shell/notices/testing';
import { acme, startedOn } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { RailControls } from './window/railLayout';
import { NO_ROUTE } from './pages/route';
// Parts the window reads for later, which no test here waits for. Read first, so that the file does not end in the middle of one.
import './pages/Held';
import './schemaPages/list';
import '../../shell/stripLists';

// The order of the rail is the host's (`railLayout.ts`): the plugin store tells each entry its place, and the window draws the rail in it, with the plugins the person took off it in the overflow menu, waits for the host's
// answer before it draws a rail, and says what the person does to the host. What the host keeps is the Go side's (`backend/pkg/plugin/rail`); what the shell does with a rail is `shell/Rail.test.tsx`.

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

const plugin = (name: string) =>
  acme({
    plugin: { name },
    rail: { icon: 'layers', label: name },
    sidebar: { label: `${name} navigation`, title: name, nodes: acme().sidebar.nodes },
  });
/** A plugin that is ready, in the place the host gave it (none: the host has not placed it). */
const ready = (id: string, name: string, place?: number): PluginEntry => ({
  id,
  name,
  phase: 'ready',
  contribution: plugin(name),
  ...(place === undefined ? {} : { place }),
});
const failed = (id: string, name: string, place?: number): PluginEntry => ({
  id,
  name,
  phase: 'failed',
  failure: { kind: 'missing', message: 'The interface could not be read.' },
  ...(place === undefined ? {} : { place }),
});

const controls = (over: Partial<RailControls> = {}): RailControls => ({
  status: 'ready',
  hidden: new Set(),
  onMove: vi.fn(),
  onHide: vi.fn(),
  ...over,
});

function mount(
  initial: readonly PluginEntry[],
  rail: RailControls | undefined,
  over: Partial<PluginHostProps> = {},
) {
  let entries = initial;
  const listeners = new Set<() => void>();
  const plugins = {
    getSnapshot: () => entries,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: startedOn(initial),
    rail,
    ...over,
  };
  const view = render(
    <MenuHost>
      <PluginHost {...props} />
    </MenuHost>,
  );
  return {
    ...view,
    again: (next: Partial<PluginHostProps>) => {
      view.rerender(
        <MenuHost>
          <PluginHost {...props} {...next} />
        </MenuHost>,
      );
    },
    set: (next: readonly PluginEntry[]) => {
      act(() => {
        entries = next;
        for (const listener of [...listeners]) {
          listener();
        }
      });
    },
  };
}

const group = () => screen.getByRole('group', { name: 'Plugins' });
const drawn = () =>
  within(group())
    .getAllByRole('button')
    .map((button) => button.getAttribute('aria-label'));

beforeAll(installPopover);
afterAll(teardown);
beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the rail in the order of the host', () => {
  it('draws the entries in the places the host gave the plugins, whatever the plugins declare and however they are listed', () => {
    // Declared: Alpha, Bravo, Charlie. Placed: Charlie, Alpha, Bravo.
    mount([ready('b', 'Bravo', 2), ready('c', 'Charlie', 0), ready('a', 'Alpha', 1)], controls());
    expect(drawn()).toEqual(['Charlie', 'Alpha', 'Bravo']);
  });

  it('puts a plugin that did not load where the person put it, and not at the end', () => {
    mount([ready('a', 'Alpha', 0), failed('b', 'Broken', 1), ready('c', 'Charlie', 2)], controls());
    expect(drawn()).toEqual(['Alpha', 'Broken, did not load', 'Charlie']);
  });

  it('puts a plugin the host has not placed after the ones it has', () => {
    mount([ready('z', 'Zed'), ready('b', 'Bravo', 1), ready('a', 'Alpha', 0)], controls());
    expect(drawn()).toEqual(['Alpha', 'Bravo', 'Zed']);
  });

  it('moves an entry when the host tells the store a new order, and loads nothing again', () => {
    const { set } = mount([ready('a', 'Alpha', 0), ready('b', 'Bravo', 1)], controls());
    expect(drawn()).toEqual(['Alpha', 'Bravo']);
    set([ready('a', 'Alpha', 1), ready('b', 'Bravo', 0)]);
    expect(drawn()).toEqual(['Bravo', 'Alpha']);
    // The page and its sidebar are still the tab's.
    expect(screen.getByRole('main', { name: 'Alpha workspace' })).toBeDefined();
  });

  it("draws the rail in the plugins' own order when the window has no order of the host's", () => {
    mount([ready('b', 'Bravo'), ready('a', 'Alpha')], undefined);
    expect(drawn()).toEqual(['Alpha', 'Bravo']);
  });
});

describe("the rail waits for the host's order", () => {
  it('is an empty track, reserved at its place, while the host has not answered, and is drawn once, with the entries in their places, when it has', () => {
    const entries = [ready('a', 'Alpha', 1), ready('b', 'Bravo', 0)];
    const { container, again } = mount(entries, controls({ status: 'loading' }));
    expect(container.querySelector('[data-shell-part="rail"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
    expect(screen.queryByRole('group', { name: 'Plugins' })).toBeNull();

    again({ rail: controls({ status: 'ready' }) });
    expect(drawn()).toEqual(['Bravo', 'Alpha']);
  });

  it("draws the rail when the host could not answer, in the plugins' own order", () => {
    mount([ready('b', 'Bravo'), ready('a', 'Alpha')], controls({ status: 'failed' }));
    expect(drawn()).toEqual(['Alpha', 'Bravo']);
  });

  it('does not take the rail away again for a host that is asked once more: only the first answer is waited for', () => {
    const { again } = mount([ready('a', 'Alpha', 0)], controls({ status: 'ready' }));
    expect(drawn()).toEqual(['Alpha']);
    again({ rail: controls({ status: 'loading' }) });
    expect(drawn()).toEqual(['Alpha']);
  });
});

describe('the plugins the person took off the rail', () => {
  const three = () => [ready('a', 'Alpha', 0), ready('b', 'Bravo', 1), ready('c', 'Charlie', 2)];

  it('are not drawn on the rail, and are in the menu of its last button, in their places', () => {
    mount(three(), controls({ hidden: new Set(['b']) }));
    expect(drawn()).toEqual(['Alpha', 'Charlie', 'More plugins']);
    fireEvent.click(screen.getByRole('button', { name: 'More plugins' }));
    const rows = [...screen.getByRole('menu').querySelectorAll('[role^="menuitem"]')].map((one) => [
      one.getAttribute('role'),
      one.getAttribute('aria-label'),
      one.getAttribute('aria-checked'),
    ]);
    expect(rows).toEqual([
      ['menuitem', 'Bravo', null],
      ['menuitemcheckbox', 'Alpha', 'true'],
      ['menuitemcheckbox', 'Bravo', 'false'],
      ['menuitemcheckbox', 'Charlie', 'true'],
    ]);
  });

  it('are gone to when they are chosen from the menu: the button is the current cell, and the page and the sidebar are theirs', () => {
    mount(three(), controls({ hidden: new Set(['b']) }));
    fireEvent.click(screen.getByRole('button', { name: 'More plugins' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Bravo' }));
    expect(screen.getByRole('main', { name: 'Bravo workspace' })).toBeDefined();
    expect(screen.getByRole('navigation', { name: 'Bravo navigation' })).toBeDefined();
    expect(screen.getByRole('button', { name: 'More plugins' }).getAttribute('aria-current')).toBe(
      'true',
    );
  });

  it('keep the sidebar they had: a plugin whose tab is on screen is current although it is off the rail', () => {
    mount(three(), controls({ hidden: new Set(['a']) }), {
      session: startedOn([ready('a', 'Alpha', 0)]),
    });
    expect(screen.getByRole('navigation', { name: 'Alpha navigation' })).toBeDefined();
    expect(screen.getByRole('button', { name: 'More plugins' }).getAttribute('aria-current')).toBe(
      'true',
    );
  });
});

describe('what the person does with the rail', () => {
  it('is told to the host: an entry taken off the rail from its menu, and one dropped before another with the keys', () => {
    const onHide = vi.fn();
    const onMove = vi.fn();
    mount(
      [ready('a', 'Alpha', 0), ready('b', 'Bravo', 1), ready('c', 'Charlie', 2)],
      controls({ onHide, onMove }),
    );

    fireEvent.contextMenu(screen.getByRole('button', { name: 'Bravo' }), {
      button: 2,
      clientX: 20,
      clientY: 80,
    });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Hide from rail' }));
    expect(onHide).toHaveBeenCalledExactlyOnceWith('b', true);

    act(() => {
      screen.getByRole('button', { name: 'Charlie' }).focus();
    });
    fireEvent.keyDown(screen.getByRole('button', { name: 'Charlie' }), {
      key: 'ArrowUp',
      altKey: true,
    });
    expect(onMove).toHaveBeenCalledExactlyOnceWith('c', 'b');
  });

  it("cannot be done where the window has no order of the host's: no entry is draggable, and none has a menu", () => {
    mount([ready('a', 'Alpha'), ready('b', 'Bravo')], undefined);
    for (const button of within(group()).getAllByRole('button')) {
      expect(button.hasAttribute('data-ov-sortable-item')).toBe(false);
      expect(button.hasAttribute('data-ov-menu')).toBe(false);
    }
  });
});
