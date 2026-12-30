// The examples of the strip of sources as the parts page meets them: each is a component with no props. jsdom has no layout, so the width of the strip's box is a number the test sets and its observer tells (once the example is
// drawn, as an engine's does when it starts to watch a box it has laid out), and the strip measures text with an estimate; what is asserted is that each example shows the state it is named for at a width where that state is what the strip shows.
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '../Menu';
import * as examples from './SourceChips.examples';

let boxWidth = 0;
/** The observers of the page and what each watches. */
const watchers: Array<{
  readonly callback: (entries: Array<{ readonly target: Element }>) => void;
  readonly observed: Element[];
}> = [];

beforeEach(() => {
  boxWidth = 0;
  watchers.length = 0;
  vi.stubGlobal(
    'ResizeObserver',
    class {
      readonly watcher: (typeof watchers)[number];

      constructor(callback: (entries: Array<{ readonly target: Element }>) => void) {
        this.watcher = { callback, observed: [] };
        watchers.push(this.watcher);
      }

      observe(element: Element) {
        this.watcher.observed.push(element);
      }

      unobserve(element: Element) {
        this.watcher.observed.splice(this.watcher.observed.indexOf(element), 1);
      }

      disconnect() {
        this.watcher.observed.length = 0;
      }
    },
  );
  vi.useFakeTimers({
    toFake: [
      'setTimeout',
      'clearTimeout',
      'setInterval',
      'clearInterval',
      'requestAnimationFrame',
      'cancelAnimationFrame',
      'performance',
      'Date',
    ],
  });
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function clientWidth(
    this: Element,
  ) {
    return this.getAttribute('data-ov-part') === 'source-chips' ? boxWidth : 0;
  });
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute('role') === 'grid' ? 600 : 0;
    },
  });
});

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight');
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const show = (Example: () => ReactElement, width: number) => {
  boxWidth = width;
  const view = render(
    <MenuHost>
      <Example />
    </MenuHost>,
  );
  act(() => {
    for (const watcher of watchers) {
      if (watcher.observed.length > 0) {
        watcher.callback(watcher.observed.map((target) => ({ target })));
      }
    }
  });
  act(() => {
    vi.advanceTimersByTime(300);
  });
  return view;
};

const chips = () => within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button');

/** The chip at a place, which the test says is there. */
const chipAt = (index: number): HTMLElement => {
  const found = chips().at(index);
  if (found === undefined) {
    throw new Error(`No chip at ${String(index)}`);
  }

  return found;
};

describe('the examples of the strip of sources', () => {
  it('has one for each state worth seeing: few sources, many, every state of a source, the failed and the waiting, a narrow row, a listing that is part of a bigger catalog and the log that holds it', () => {
    expect(Object.keys(examples).sort()).toEqual([
      'FailedAndWaiting',
      'FewSources',
      'InLogView',
      'ManySources',
      'Narrow',
      'PartOfTheCatalog',
      'States',
    ]);
  });

  it('FewSources: the sources are chips, the first two on', () => {
    show(examples.FewSources, 2000);
    expect(chips().length).toBeGreaterThanOrEqual(3);
    expect(chips()[0]?.getAttribute('aria-pressed')).toBe('true');
  });

  it('FewSources: a press is reported 300 ms after, and the example says what was reported', () => {
    show(examples.FewSources, 2000);
    fireEvent.click(chipAt(2));
    expect(screen.getByRole('status').textContent).not.toMatch(/^Reported/);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('status').textContent).toMatch(/^Reported: on /);
  });

  it('ManySources: more sources than a row holds are one summary button that says how many are on of how many there are, and opens the picker', () => {
    show(examples.ManySources, 600);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    const summary = screen.getByRole('button', { name: /^\d+ of \d+ sources$/ });
    fireEvent.click(summary);
    expect(screen.getByRole('dialog', { name: 'Sources' })).toBeTruthy();
  });

  it('PartOfTheCatalog: a listing of the three sources that are on, of 340, is the summary at a width where three chips fit, and the picker leads to the rest', () => {
    show(examples.PartOfTheCatalog, 2000);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    const summary = screen.getByRole('button', { name: '3 of 340 sources' });
    fireEvent.click(summary);
    expect(screen.getByRole('dialog', { name: 'Sources' })).toBeTruthy();
  });

  it('Narrow: a row with room for a few of its chips is the summary too', () => {
    show(examples.Narrow, 120);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(screen.getByRole('button', { name: /sources$/ })).toBeTruthy();
  });

  it('States: a chip for each state a source can be in, each with its glyph, and the words in its tooltip', () => {
    show(examples.States, 4000);
    const said = chips().map((chip) => chip.getAttribute('data-ov-state'));
    for (const state of [
      'connecting',
      'reconnecting',
      'waiting',
      'pending',
      'streaming',
      'ended',
      'failed',
      'removed',
      'available',
    ]) {
      expect(said).toContain(state);
    }

    for (const chip of chips()) {
      const state = chip.getAttribute('data-ov-state');
      const marked = state !== 'streaming' && state !== 'available';
      expect(chip.querySelector('[data-ov-glyph]') !== null).toBe(marked);
      // A source with a state worth a glyph says the state in words after its name, on a line of its own; one with none says its name only.
      const tip = chip.getAttribute('data-ov-tip') ?? '';
      expect(tip.includes('\n')).toBe(marked);
    }
  });

  it('FailedAndWaiting: the failed source says why and offers to try it again in its menu, and the sources over the limit wait', () => {
    show(examples.FailedAndWaiting, 4000);
    const failed = chips().find((chip) => chip.getAttribute('data-ov-state') === 'failed');
    if (failed === undefined) {
      throw new Error('No source failed');
    }

    expect(failed.getAttribute('data-ov-tip')).toMatch(/Failed: /);
    expect(
      chips().filter((chip) => chip.getAttribute('data-ov-state') === 'waiting').length,
    ).toBeGreaterThan(1);
    fireEvent.contextMenu(failed, { button: 2, clientX: 10, clientY: 10 });
    expect(screen.getByRole('menuitem', { name: 'Try again' })).toBeTruthy();
  });

  it('InLogView: the strip is in the filter row of a log that follows the same sources', () => {
    show(examples.InLogView, 2000);
    const filters = screen.getByRole('group', { name: 'Log filters' });
    expect(within(filters).getByRole('group', { name: 'Sources' })).toBeTruthy();
    expect(screen.getByRole('grid')).toBeTruthy();
  });
});
