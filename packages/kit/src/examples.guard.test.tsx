import { fireEvent, render, type RenderResult } from '@testing-library/react';
import axe from 'axe-core';
import { createElement, type ComponentType } from 'react';
import { afterAll, describe, expect, it, vi } from 'vitest';
import { rootWrites } from '../scripts/rootWrites.ts';
import { examples } from './examples';

// The rules that hold for every part, held once over the examples: nothing writes to the document root and a part passes `data-*` to its element
// and nothing else (every example), and axe finds no violation (every example of the parts in AXE_EVERY_EXAMPLE, the first one of each other part).
// One render serves all three. A part with no example keeps its own test.

// axe is nearly all the time of a run. These are the parts whose states differ in what a reader gets, so each of their examples is read.
const AXE_EVERY_EXAMPLE = new Set(
  (
    'ActivityTrack BarChart BarList CapacityMap ChangeList ChoiceCards Count DiffView Donut Field FilterList Gauge GraphCanvas Heatmap ' +
    'HistoryList Legend LevelMeter LineChart Matrix Meter NavList NumberInput ObjectTree PathTree Picture RichSelect SchemaForm SecretInput ' +
    'SectionGrid Select Slider Stat StackBar TextArea TextInput TimeAxis Timeline Toggle Tree ValueChange'
  ).split(' '),
);

// Parts that promise `data-*` and that no example renders from the kit's entry: providers, and pieces another part draws. A new part that is
// not rendered fails the run until it gets an example or a line here.
const NOT_IN_EXAMPLES = [
  'ChangeDensity',
  'CollectionCount',
  'CoverageTrack',
  'GraphList',
  'GraphViewToggle',
  'GuideHeading',
  'GuideNote',
  'GuideRow',
  'HiddenValue',
  'LinkProvider',
  'PageLiveProvider',
  'PageTileProvider',
  'PopoverPanel',
  'QuickFilters',
  'SectionPart',
  'TimeTicks',
  'ToolbarSeparator',
  'VisualSourceProvider',
];

const { PASS_THROUGH, reached, hostile } = vi.hoisted(() => {
  const PASS_THROUGH: Record<string, string> = {};
  const reached = new Set<string>();
  // The part as the examples use it, with what a caller that bypasses the types could add.
  const hostile = (name: string, Part: ComponentType<Record<string, unknown>>) =>
    function Hostile(props: Record<string, unknown>) {
      return createElement(Part, {
        ...props,
        'data-ov-guard': name,
        className: 'restyled',
        style: { color: 'red' },
        lang: 'x-guard',
        accessKey: '~',
      });
    };
  return { PASS_THROUGH, reached, hostile };
});

vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<Record<string, ComponentType<Record<string, unknown>>>>();
  // The parts that promise `data-*`: those whose own file names the type. The promise is the type, so a part that stops passing them on stays listed.
  const sources = import.meta.glob<string>(
    ['./components/**/*.tsx', '!**/*.test.tsx', '!**/*.examples.tsx'],
    { query: '?raw', import: 'default' },
  );
  for (const read of Object.values(sources)) {
    const source = await read();
    if (source.includes('DataAttributes')) {
      for (const [, name] of source.matchAll(/^export function ([A-Z]\w*)/gm)) {
        if (kit[name!] !== undefined) {
          PASS_THROUGH[name!] = '*';
        }
      }
    }
  }

  // Where `data-*` has to land on one element of several.
  Object.assign(PASS_THROUGH, {
    Button: 'button',
    DataTable: '[role="region"]',
    Icon: 'svg',
    IconButton: 'button',
    Link: 'a',
    LogView: '[role="group"]',
  });
  const wrapped = Object.keys(PASS_THROUGH).map((name) => [name, hostile(name, kit[name]!)]);
  return { ...kit, ...Object.fromEntries(wrapped) };
});

// What jsdom does not have: a modal dialog, which opens as the attribute does, and an element's size observer.
const dialog = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};
dialog.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};
Element.prototype.scrollIntoView ??= () => undefined;
globalThis.ResizeObserver ??= class {
  observe = () => undefined;
  unobserve = () => undefined;
  disconnect = () => undefined;
};

// What axe finds today and this change does not fix, by part. A rule leaves this list when the part is fixed.
const KNOWN: Readonly<Record<string, readonly string[]>> = {
  ThemeGallery: ['empty-table-header'],
  Workbench: ['aria-valid-attr-value'],
};

function leaks(): string[] {
  const found: string[] = [];
  for (const element of document.querySelectorAll<HTMLElement | SVGElement>('[data-ov-guard]')) {
    const name = element.getAttribute('data-ov-guard')!;
    if (element.matches(PASS_THROUGH[name]!)) {
      reached.add(name);
    } else {
      found.push(`${name}: data-* is on <${element.localName}>, not on ${PASS_THROUGH[name]}`);
    }

    for (const attribute of ['lang', 'accesskey']) {
      if (element.hasAttribute(attribute)) {
        found.push(`${name}: ${attribute} reaches the element`);
      }
    }

    if (element.classList.contains('restyled') || element.style.color === 'red') {
      found.push(`${name}: className or style reaches the element`);
    }
  }

  return found;
}

// One command of the example, by keyboard and pointer: enough for a write, or a part, that waits for a first use.
function use(): string[] {
  const target = document.querySelector('button, [role="tab"], [role="checkbox"], input');
  if (target !== null) {
    fireEvent.focus(target);
    fireEvent.keyDown(target, { key: 'ArrowRight' });
    fireEvent.click(target);
    const opened = leaks();
    fireEvent.keyDown(target, { key: 'Escape' });
    return opened;
  }

  return [];
}

describe.each(Object.entries(examples))('the examples of %s', (part, set) => {
  const first = Object.keys(set)[0];
  it.each(Object.entries(set))(
    '%s: no write to the document root, only data-* passed through, nothing for axe to find',
    async (name, Example) => {
      // A write of the value that is there already is not recorded: start each example on a bare root.
      document.documentElement.removeAttribute('style');
      let view: RenderResult | undefined;
      const mounted = rootWrites(() => {
        view = render(<Example />);
      });
      expect(leaks()).toEqual([]);
      if (name === first || AXE_EVERY_EXAMPLE.has(part)) {
        const { violations } = await axe.run(document.body, {
          rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
        });
        expect(
          violations
            .filter(({ id }) => !KNOWN[part]?.includes(id))
            .map(
              ({ id, nodes }) => `${id}: ${nodes.map((node) => node.target.join(' ')).join(', ')}`,
            ),
        ).toEqual([]);
      }

      let opened: string[] = [];
      const used = rootWrites(() => {
        opened = use();
        view!.unmount();
      });
      expect(opened).toEqual([]);
      expect([...mounted, ...used]).toEqual([]);
    },
  );
});

afterAll(() => {
  const unreached = Object.keys(PASS_THROUGH).filter((name) => !reached.has(name));
  expect(unreached.sort()).toEqual(NOT_IN_EXAMPLES);
});
