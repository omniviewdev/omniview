import { fireEvent, render, type RenderResult } from '@testing-library/react';
import axe from 'axe-core';
import { createElement, type ComponentType } from 'react';
import { afterAll, describe, expect, it, vi } from 'vitest';
import { rootWrites } from '../scripts/rootWrites.ts';
import { examples } from './examples';

// The rules that hold for every part, held once over every example: axe finds no violation, nothing writes to the document root, and a part
// passes `data-*` to its element and nothing else. A part with no example keeps its own test.

const { PASS_THROUGH, reached, hostile } = vi.hoisted(() => {
  // The parts that promise `data-*`, with the element it has to land on where that is not just any.
  const PASS_THROUGH: Readonly<Record<string, string>> = {
    BrandMark: '*',
    Button: '*',
    Chip: '*',
    DataTable: '[role="region"]',
    Divider: '*',
    GroupHeader: '*',
    Icon: '*',
    IconButton: '*',
    KeyValue: '*',
    KindTile: '*',
    Link: '*',
    ListRows: '*',
    LoadingRegion: '*',
    LogView: '[role="group"]',
    MiddleEllipsis: '*',
    MissingValue: '*',
    Pending: '*',
    PluginIcon: '*',
    ProblemList: '*',
    ResourceGlyph: '*',
    RovingGroup: '*',
    SectionCard: '*',
    SettingsRow: '*',
    Sheet: '*',
    Stack: '*',
    StaleIndicator: '*',
    Status: '*',
    StatusSummary: '*',
    TabTooltip: '*',
    Tabs: '*',
    TagList: '*',
    Text: '*',
    ViewFrame: '*',
  };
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
globalThis.ResizeObserver ??= class {
  observe = () => undefined;
  unobserve = () => undefined;
  disconnect = () => undefined;
};

// What axe finds today and this change does not fix, by part. A rule leaves this list when the part is fixed.
const KNOWN: Readonly<Record<string, readonly string[]>> = {
  DataTable: ['empty-table-header'],
  DataView: ['empty-table-header'],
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
  it.each(Object.entries(set))(
    '%s: nothing for axe to find, no write to the document root, only data-* passed through',
    async (_name, Example) => {
      // A write of the value that is there already is not recorded: start each example on a bare root.
      document.documentElement.removeAttribute('style');
      let view: RenderResult | undefined;
      const mounted = rootWrites(() => {
        view = render(<Example />);
      });
      expect(leaks()).toEqual([]);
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
  expect(Object.keys(PASS_THROUGH).filter((name) => !reached.has(name))).toEqual([]);
});
