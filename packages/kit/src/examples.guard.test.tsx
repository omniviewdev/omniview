import { fireEvent, render, type RenderResult } from '@testing-library/react';
import axe from 'axe-core';
import { createElement, Fragment, useId, type ComponentType } from 'react';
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

// Parts that promise `data-*` and that no example renders from the kit's entry: pieces another part draws. Only QuickFilters and GraphViewToggle
// have a `data-*` test of their own; the others have none. A new part that is not rendered fails the run until it gets an example or a line here.
const NOT_IN_EXAMPLES = [
  'ChangeDensity',
  'CollectionCount',
  'CoverageTrack',
  'GraphEdgeLabel',
  'GraphEdgeShape',
  'GraphList',
  'GraphNodeShape',
  'GraphRingShape',
  'GraphSlotShape',
  'GraphViewToggle',
  'QuickFilters',
  'TimeTicks',
];

// What a caller that bypasses the types could add, beside the class and the style.
const { PASS_THROUGH, INNER, NOT_PROMISED, clicked, hostile } = vi.hoisted(() => {
  const PASS_THROUGH: string[] = [];
  // Parts whose `data-*` is deliberately on an element inside their root: the control of a field, the list of a tree, the face inside a link.
  // For every other part it is on the root.
  const INNER: Readonly<Record<string, string>> = {
    Checkbox: 'input',
    GraphControls: '[role="toolbar"]',
    PathTree: 'ul',
    ResourceChip: '[data-ov-guard]',
    ResourceRef: '[data-ov-part="resource-ref"]',
    RichSelect: 'button',
    SearchField: 'input',
    Select: 'select',
    ValuePicker: 'button',
  };
  // Exports of a file that names the type, which take no `data-*` themselves.
  const NOT_PROMISED = new Set(
    (
      'GuideHeading GuideNote GuideRow HiddenValue LinkProvider PageLiveProvider PageTileProvider PopoverPanel SectionPart ToolbarSeparator ' +
      'VisualSourceProvider'
    ).split(' '),
  );
  // Parts that declare one of the hostile names as a prop of their own, and so may show what is given under it.
  const OWN_PROPS: Readonly<Record<string, readonly string[]>> = {
    Button: ['onClick'],
    Chip: ['onClick'],
    IconButton: ['onClick'],
    RailItem: ['onClick'],
  };
  const clicked: string[] = [];
  const hostile = (name: string, Part: ComponentType<Record<string, unknown>>) =>
    function Hostile(props: Record<string, unknown>) {
      const instance = `${name}${useId()}`;
      const own = new Set([...Object.keys(props), ...(OWN_PROPS[name] ?? [])]);
      const offered: Record<string, unknown> = {
        id: 'x-guard',
        title: 'x-guard',
        role: 'x-guard',
        tabIndex: -7,
        onClick: () => clicked.push(name),
      };
      const extra = Object.fromEntries(Object.entries(offered).filter(([key]) => !own.has(key)));

      // The markers on both sides tell which elements are this instance's own.
      return createElement(
        Fragment,
        null,
        createElement('template', { 'data-ov-before': instance }),
        createElement(Part, {
          ...extra,
          ...props,
          'data-ov-guard': instance,
          className: 'restyled',
          style: { color: 'red' },
          lang: 'x-guard',
          accessKey: '~',
        }),
        createElement('template', { 'data-ov-after': instance }),
      );
    };
  return { PASS_THROUGH, INNER, NOT_PROMISED, clicked, hostile };
});

const reached = new Set<string>();

vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<Record<string, unknown>>();
  // The parts that promise `data-*`: the components exported by a file that names the type. The promise is the type, so a part that stops
  // passing them on stays listed.
  const sources = import.meta.glob<string>(
    ['./components/**/*.tsx', '!**/*.test.tsx', '!**/*.examples.tsx'],
    { query: '?raw', import: 'default' },
  );
  const wrapped: Record<string, unknown> = {};
  for (const read of Object.values(sources)) {
    const source = await read();
    if (!source.includes('DataAttributes')) {
      continue;
    }

    for (const [, name] of source.matchAll(/^export (?:function|const) ([A-Z]\w*)/gm)) {
      const part = kit[name!] as { $$typeof?: symbol } | undefined;
      const kind = part?.$$typeof?.description;
      if (NOT_PROMISED.has(name!)) {
        continue;
      }

      if (typeof part === 'function' || kind === 'react.memo' || kind === 'react.forward_ref') {
        const Hostile = hostile(name!, part as ComponentType<Record<string, unknown>>);
        wrapped[name!] = typeof part === 'function' ? Object.assign(Hostile, part) : Hostile;
        PASS_THROUGH.push(name!);
      }
    }
  }

  return { ...kit, ...wrapped };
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

// What the guard finds today and this change does not fix, by part: the fault and its one element. An entry leaves this list when the part is fixed.
const KNOWN: Readonly<Record<string, readonly string[]>> = {
  // The two states that draw a notice instead of the form drop `data-*`.
  SchemaForm: ['SchemaForm: data-* is not on its root'],
  ThemeGallery: ['empty-table-header th[aria-label="Selection"]'],
  Workbench: ['aria-valid-attr-value #shelves-tab-all'],
};

const HOSTILE: ReadonlyArray<readonly [string, string]> = [
  ['id', 'x-guard'],
  ['title', 'x-guard'],
  ['role', 'x-guard'],
  ['tabindex', '-7'],
  ['lang', 'x-guard'],
  ['accesskey', '~'],
];

/** What each instance of a part did with what it was given. `data-*` has to be on its own root; nothing else has to arrive at all. */
function leaks(): string[] {
  const found: string[] = [];
  const marked = new Map<string, Element[]>();
  for (const element of document.querySelectorAll('[data-ov-guard]')) {
    const instance = element.getAttribute('data-ov-guard')!;
    marked.set(instance, [...(marked.get(instance) ?? []), element]);
  }

  for (const before of document.querySelectorAll('[data-ov-before]')) {
    const instance = before.getAttribute('data-ov-before')!;
    const name = /^[A-Za-z]+/.exec(instance)![0];
    const own: Element[] = [];
    for (
      let next = before.nextElementSibling;
      next !== null && next.getAttribute('data-ov-after') !== instance;
      next = next.nextElementSibling
    ) {
      own.push(next);
    }

    const given = marked.get(instance) ?? [];
    const inner = INNER[name];
    // A part that draws elsewhere (a portal) has no element of its own here, and is judged by where its `data-*` went.
    const placed =
      inner === undefined
        ? own.length === 0 || own.some((element) => given.includes(element))
        : own.length === 0 ||
          (given.length > 0 && given.every((element) => element.matches(inner)));
    if (!placed) {
      found.push(`${name}: data-* is not on its ${inner ?? 'root'}`);
    }

    if (given.length > 0) {
      reached.add(name);
    }
  }

  for (const element of document.querySelectorAll<HTMLElement | SVGElement>('*')) {
    const tag = element.localName;
    for (const [attribute, value] of HOSTILE) {
      if (element.getAttribute(attribute) === value) {
        found.push(`<${tag}>: a caller's ${attribute} reaches the element`);
      }
    }

    if (element.classList.contains('restyled') || element.style.color === 'red') {
      found.push(`<${tag}>: a caller's className or style reaches the element`);
    }
  }

  return found;
}

/** A click on each part's own element, once for each part and element name: a caller's `onClick` must not be on it. */
function clickRoots(): string[] {
  clicked.length = 0;
  const pressed = new Set<string>();
  for (const element of document.querySelectorAll('[data-ov-guard]')) {
    const kind = `${/^[A-Za-z]+/.exec(element.getAttribute('data-ov-guard')!)![0]} ${element.localName}`;
    if (!pressed.has(kind)) {
      pressed.add(kind);
      fireEvent.click(element);
    }
  }

  return clicked.map((name) => `${name}: a caller's onClick is called`);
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
      // Something was drawn: an example that renders nothing would pass every other line.
      expect(
        document.body.querySelector('body > :not(div), body > div > :not(template)') !== null ||
          document.body.textContent !== '',
      ).toBe(true);
      expect(leaks().filter((found) => !KNOWN[part]?.includes(found))).toEqual([]);
      if (name === first || AXE_EVERY_EXAMPLE.has(part)) {
        const { violations } = await axe.run(document.body, {
          rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
        });
        expect(
          violations.flatMap(({ id, nodes }) =>
            nodes
              .map((node) => `${id} ${node.target.join(' ')}`)
              .filter((found) => !KNOWN[part]?.includes(found)),
          ),
        ).toEqual([]);
      }

      let opened: string[] = [];
      const used = rootWrites(() => {
        opened = use();
        opened.push(...clickRoots());
        view!.unmount();
      });
      expect(opened).toEqual([]);
      expect([...mounted, ...used]).toEqual([]);
    },
  );
});

afterAll(() => {
  const unreached = PASS_THROUGH.filter((name) => !reached.has(name));
  expect(unreached.sort()).toEqual(NOT_IN_EXAMPLES);
});
