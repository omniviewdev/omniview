import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DataView } from '../DataView';
import { HoverCardHost, hoverCard } from '../HoverCard';
import { SearchField } from '../SearchField';
import { TooltipHost } from '../TooltipHost';
import { ListFilterBar, type ListFilterBarField } from './ListFilterBar';
import * as examples from './ListFilterBar.examples';

const FIELDS: readonly ListFilterBarField[] = [
  { id: 'state', label: 'State' },
  { id: 'node', label: 'Node', aliases: ['machine'] },
  { id: 'labels', label: 'Labels' },
  { id: 'annotations', label: 'Annotations' },
  { id: 'region', label: 'Region' },
  { id: 'owner', label: 'Owner' },
];
const OPTIONS: Readonly<Record<string, readonly string[]>> = {
  state: ['Running', 'Failed'],
  node: ['Worker 01', 'Worker 02'],
  labels: ['tier=backend'],
  annotations: ['managed'],
  region: ['West'],
  owner: ['Team A'],
};
const PINS = ['state', 'node', 'labels', 'annotations'];
const NONE: readonly string[] = [];
type Selection = Readonly<Record<string, readonly string[]>>;

function Editor({
  field,
  selected,
  onChange,
}: {
  readonly field: ListFilterBarField;
  readonly selected: readonly string[];
  readonly onChange: (values: readonly string[]) => void;
}) {
  const [draft, setDraft] = useState('');
  return (
    <>
      <SearchField label={`Draft for ${field.label}`} value={draft} onValueChange={setDraft} />
      {OPTIONS[field.id]?.map((option) => (
        <label key={option}>
          <input
            type="checkbox"
            checked={selected.includes(option)}
            onChange={(event) => {
              onChange(
                event.target.checked
                  ? [...selected, option]
                  : selected.filter((value) => value !== option),
              );
            }}
          />
          {option}
        </label>
      ))}
    </>
  );
}

function Harness({
  fields = FIELDS,
  primary,
  initial = {},
  pins,
  panelMessage,
}: {
  readonly fields?: readonly ListFilterBarField[];
  readonly primary?: string | undefined;
  readonly initial?: Selection;
  readonly pins?:
    | { readonly ids: readonly string[]; readonly onChange: (ids: readonly string[]) => void }
    | undefined;
  readonly panelMessage?: string | undefined;
}) {
  const [text, setText] = useState('');
  const [pinned, setPinned] = useState<readonly string[]>(PINS);
  const [applied, setApplied] = useState(initial);
  const update = (id: string, values: readonly string[]) => {
    setApplied((previous) => {
      if (values.length > 0) {
        return { ...previous, [id]: values };
      }

      return Object.fromEntries(Object.entries(previous).filter(([field]) => field !== id));
    });
  };

  return (
    <>
      <ListFilterBar
        label="Search and filter items"
        search={<SearchField label="Search items" value={text} onValueChange={setText} />}
        fields={fields.map((field): ListFilterBarField => {
          const values = applied[field.id];
          return values === undefined
            ? field
            : {
                ...field,
                readSelection: () => ({
                  rules: [{ op: 'anyOf', values: values.map((label) => ({ label })) }],
                }),
              };
        })}
        primary={primary}
        pinned={pins?.ids ?? pinned}
        onPinnedChange={pins?.onChange ?? setPinned}
        appliedOrder={Object.keys(applied)}
        panelMessage={panelMessage}
        renderEditor={(id) => (
          <Editor
            field={fields.find((field) => field.id === id)!}
            selected={applied[id] ?? NONE}
            onChange={(values) => {
              update(id, values);
            }}
          />
        )}
        onRemoveField={(id) => {
          update(id, NONE);
        }}
        onClear={() => {
          setApplied({});
          setText('');
        }}
      />
      <button type="button">Other command</button>
    </>
  );
}

const bar = () => screen.getByRole('group', { name: 'Search and filter items' });
const dialog = () => screen.getByRole('dialog', { name: 'Filter fields' });
const add = () => screen.getByRole('button', { name: 'Add filter' });
const literal = () => screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search items' });
const search = () =>
  within(dialog()).getByRole<HTMLInputElement>('searchbox', { name: 'Search filter fields' });
const section = (name: string) => within(dialog()).getByRole('button', { name });
const draft = (field: string) =>
  within(dialog()).getByRole<HTMLInputElement>('searchbox', { name: `Draft for ${field}` });
const row = () =>
  Array.from(bar().querySelectorAll<HTMLButtonElement>('button[data-ov-filter-field]'));
const trigger = (id: string) => row().find((button) => button.dataset.ovFilterField === id)!;
const rowIds = () => row().map((button) => button.dataset.ovFilterField);

function mockFacetLane(width: number) {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: HTMLElement,
  ) {
    const isProbe = this.tagName === 'SPAN';
    const lane = isProbe ? this.parentElement : this;
    if (lane?.previousElementSibling?.getAttribute('data-ov-part') !== 'add-filter') {
      return new DOMRect();
    }

    return isProbe ? new DOMRect(0, 0, 104, 0) : new DOMRect(0, 0, width, 28);
  });
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('ListFilterBar', () => {
  it('opens editors independently and retains the same panel, drafts, and toolbar slots across selections', () => {
    render(<Harness />);
    const addButton = add();
    const original = row();
    expect(rowIds()).toEqual(PINS);
    fireEvent.click(addButton);
    const panel = dialog();
    expect(document.activeElement).toBe(search());
    expect(within(panel).queryByRole('searchbox', { name: /^Draft for / })).toBeNull();

    fireEvent.click(section('Node'));
    const node = draft('Node');
    fireEvent.change(node, { target: { value: 'Worker' } });
    fireEvent.click(section('Labels'));
    fireEvent.click(section('Annotations'));
    fireEvent.click(within(panel).getByRole('checkbox', { name: 'tier=backend' }));
    fireEvent.click(within(panel).getByRole('checkbox', { name: 'managed' }));

    expect(dialog()).toBe(panel);
    expect(add()).toBe(addButton);
    expect(rowIds()).toEqual(PINS);
    row().forEach((button, index) => {
      expect(button).toBe(original[index]);
    });
    expect(
      within(bar()).getAllByRole('button', {
        name: 'Labels tier=backend',
        description: /tier=backend/,
      }),
    ).toContain(trigger('labels'));
    expect(
      within(bar()).getAllByRole('button', { name: 'Annotations managed', description: /managed/ }),
    ).toContain(trigger('annotations'));
    expect(draft('Node')).toBe(node);
    expect(node.value).toBe('Worker');

    fireEvent.click(trigger('labels'));
    expect(dialog()).toBe(panel);
    expect(within(panel).queryByRole('checkbox', { name: 'tier=backend' })).toBeNull();
    expect(within(panel).getByRole('checkbox', { name: 'managed', checked: true })).toBeTruthy();
    expect(draft('Node')).toBe(node);
  });

  it('appends within the pinned and applied parts of the row and treats pinning and removal independently', () => {
    render(<Harness fields={[...FIELDS].reverse()} />);
    fireEvent.click(add());
    const panel = dialog();
    const pin = section('Pin Owner to toolbar');
    act(() => {
      pin.focus();
    });
    fireEvent.pointerDown(pin);
    fireEvent.click(pin);
    expect(section('Owner').getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(section('Unpin Owner from toolbar'));
    expect(rowIds()).toEqual([...PINS, 'owner']);
    expect(screen.queryByRole('button', { name: 'Clear search and filters' })).toBeNull();

    const owner = trigger('owner');
    fireEvent.click(section('Region'));
    fireEvent.click(within(panel).getByRole('checkbox', { name: 'West' }));
    expect(rowIds()).toEqual([...PINS, 'owner', 'region']);
    expect(trigger('owner')).toBe(owner);

    fireEvent.click(section('Owner'));
    fireEvent.click(within(panel).getByRole('checkbox', { name: 'Team A' }));
    fireEvent.click(section('Unpin Owner from toolbar'));
    expect(rowIds()).toEqual([...PINS, 'region', 'owner']);
    expect(trigger('owner')).toBe(owner);
    expect(
      within(bar()).getAllByRole('button', { name: 'Owner Team A', description: /Team A/ }),
    ).toContain(trigger('owner'));
    expect(within(panel).getByRole('checkbox', { name: 'Team A', checked: true })).toBeTruthy();

    const remove = section('Remove Owner filter');
    act(() => {
      remove.focus();
    });
    fireEvent.pointerDown(remove);
    fireEvent.click(remove);
    expect(rowIds()).toEqual([...PINS, 'region']);
    expect(document.activeElement).toBe(section('Owner'));
    expect(within(panel).getByRole('checkbox', { name: 'Team A', checked: false })).toBeTruthy();

    fireEvent.click(section('Pin Region to toolbar'));
    fireEvent.click(section('Remove Region filter'));
    expect(within(bar()).getAllByRole('button', { name: 'Region' })).toContain(trigger('region'));
    expect(section('Unpin Region from toolbar')).toBeTruthy();
  });

  it.each([
    [99, []],
    [100, ['state']],
    [203, ['state']],
    [204, ['state', 'node']],
  ] as const)('fits exactly the facets and intervening gaps in a %ipx lane', (width, expected) => {
    mockFacetLane(width);
    const resize = new Set<() => void>();
    vi.stubGlobal('ResizeObserver', function ResizeObserver(callback: () => void) {
      resize.add(callback);
      return {
        observe: () => undefined,
        unobserve: () => undefined,
        disconnect: () => resize.delete(callback),
      };
    });
    render(<Harness />);
    const lane = add().nextElementSibling as HTMLElement;
    lane.style.columnGap = '4px';
    act(() => {
      for (const update of resize) {
        update();
      }
    });
    expect(rowIds()).toEqual(expected);
  });

  it('keeps the same visible facet when a one-slot pane remounts after unpinning an applied field', () => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: HTMLElement,
    ) {
      if (this.previousElementSibling?.getAttribute('data-ov-part') === 'add-filter') {
        return new DOMRect(0, 0, 120, 28);
      }

      return this.tagName === 'SPAN' && this.getAttribute('aria-hidden') === 'true'
        ? new DOMRect(0, 0, 100, 0)
        : new DOMRect();
    });

    function Page() {
      const [pinned, setPinned] = useState<readonly string[]>(PINS);
      const [visit, setVisit] = useState(0);
      return (
        <>
          <Harness
            key={visit}
            initial={{ state: ['Running'] }}
            pins={{ ids: pinned, onChange: setPinned }}
          />
          <button
            type="button"
            onClick={() => {
              setVisit((previous) => previous + 1);
            }}
          >
            Reopen page
          </button>
        </>
      );
    }

    render(<Page />);
    expect(rowIds()).toEqual(['state']);
    fireEvent.click(add());
    fireEvent.click(section('Unpin State from toolbar'));
    expect(rowIds()).toEqual(['node']);

    fireEvent.click(screen.getByRole('button', { name: 'Reopen page' }));
    expect(rowIds()).toEqual(['node']);
    fireEvent.click(add());
    expect(section('Pin State to toolbar')).toBeTruthy();
    expect(section('Remove State filter')).toBeTruthy();
  });

  it('announces a refused toolbar action in the panel without replacing the focused control', () => {
    const { rerender } = render(<Harness />);
    fireEvent.click(add());
    const pin = section('Pin Owner to toolbar');
    act(() => {
      pin.focus();
    });
    const panelMessage = 'This toolbar layout cannot be saved.';
    rerender(<Harness panelMessage={panelMessage} />);
    expect(within(dialog()).getByRole('alert').textContent).toBe(panelMessage);
    expect(document.activeElement).toBe(pin);
    expect(rowIds()).toEqual(PINS);

    fireEvent.keyDown(pin, { key: 'Escape' });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.activeElement).toBe(add());
  });

  it('packs expanded fields together even during discovery without remounting their editors', () => {
    render(<Harness />);
    fireEvent.click(trigger('node'));
    const node = draft('Node');
    fireEvent.change(node, { target: { value: 'Worker' } });
    fireEvent.change(search(), { target: { value: 's' } });
    const labels = section('Labels');
    fireEvent.click(labels);

    const headings = within(dialog()).getAllByRole('button', {
      name: /^(State|Node|Labels|Annotations)$/,
    });
    expect(headings.slice(0, 2)).toEqual([section('Node'), labels]);
    expect(document.activeElement).toBe(labels);
    expect(draft('Node')).toBe(node);
    expect(node.value).toBe('Worker');
  });

  it('opens the primary field on empty discovery but keeps catalog ranking for typed discovery', () => {
    render(
      <Harness
        primary="state"
        fields={[
          { id: 'node', label: 'Node', aliases: ['source'] },
          { id: 'state', label: 'State', aliases: ['source'] },
        ]}
      />,
    );
    fireEvent.click(trigger('node'));
    fireEvent.keyDown(add(), { key: 'ArrowDown' });
    const input = search();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(document.activeElement).toBe(section('State'));
    expect(draft('State')).toBeTruthy();

    fireEvent.change(input, { target: { value: 'source' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(document.activeElement).toBe(section('Node'));
  });

  it.each(['catalog', 'editor'] as const)(
    'dismisses the panel on Escape from a nonempty %s search but not during composition',
    (from) => {
      render(<Harness />);
      const opener = from === 'catalog' ? add() : trigger('node');
      fireEvent.click(opener);
      const input = from === 'catalog' ? search() : draft('Node');
      fireEvent.change(input, { target: { value: 'Worker' } });
      fireEvent.keyDown(input, { key: 'Escape', isComposing: true });
      fireEvent.keyDown(input, { key: 'Escape', keyCode: 229 });
      expect(input.value).toBe('Worker');
      expect(dialog().contains(input)).toBe(true);

      fireEvent.keyDown(input, { key: 'Escape' });
      expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
      expect(document.activeElement).toBe(opener);
    },
  );

  it('finds an alias past a large catalog without interrupting composition or unmounting a different open editor', () => {
    const filler = Array.from({ length: 64 }, (_, index) => ({
      id: `extra-${index}`,
      label: `Extra ${index}`,
    }));
    render(<Harness fields={[...filler, ...FIELDS]} />);
    fireEvent.keyDown(add(), { key: 'ArrowDown' });
    const input = search();
    fireEvent.click(section('State'));
    const state = draft('State');
    fireEvent.change(state, { target: { value: 'kept' } });
    fireEvent.change(input, { target: { value: 'MACH' } });
    expect(within(dialog()).queryByRole('button', { name: 'Extra 63' })).toBeNull();
    expect(section('Node').getAttribute('aria-expanded')).toBe('false');
    expect(fireEvent.keyDown(input, { key: ' ' })).toBe(true);
    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });
    fireEvent.keyDown(input, { key: 'Enter', keyCode: 229 });
    expect(within(dialog()).queryByRole('searchbox', { name: 'Draft for Node' })).toBeNull();

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(draft('Node')).toBeTruthy();
    expect(document.activeElement).toBe(section('Node'));
    expect(draft('State')).toBe(state);
    expect(state.value).toBe('kept');
    fireEvent.keyDown(section('Node'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(section('State'));
  });

  it('restores the opener on Escape and Close but leaves outside focus alone', () => {
    render(<Harness />);
    const node = trigger('node');
    fireEvent.keyDown(node, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(section('Node'));
    fireEvent.keyDown(draft('Node'), { key: 'Escape', isComposing: true });
    expect(dialog()).toBeTruthy();
    fireEvent.keyDown(draft('Node'), { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(document.activeElement).toBe(node);

    fireEvent.click(add());
    fireEvent.click(section('Close filter fields'));
    expect(document.activeElement).toBe(add());

    fireEvent.click(add());
    const outside = screen.getByRole('button', { name: 'Other command' });
    act(() => {
      outside.focus();
    });
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(document.activeElement).toBe(outside);

    fireEvent.click(add());
    fireEvent.pointerDown(outside);
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(document.activeElement).not.toBe(add());
  });

  it('retains the open editor through a narrow fold and falls back to Filter when the opener folded', () => {
    let laneWidth = 365;
    const resize = new Set<() => void>();
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function clientWidth(
      this: Element,
    ) {
      return this === document.documentElement ? 1440 : Math.round(laneWidth / 0.8);
    });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: HTMLElement,
    ) {
      if (this.previousElementSibling?.getAttribute('data-ov-part') === 'add-filter') {
        return new DOMRect(0, 0, laneWidth, 28);
      }

      return this.tagName === 'SPAN' && this.getAttribute('aria-hidden') === 'true'
        ? new DOMRect(0, 0, 80, 0)
        : new DOMRect();
    });
    vi.stubGlobal('ResizeObserver', function ResizeObserver(callback: () => void) {
      resize.add(callback);
      return {
        observe: () => undefined,
        unobserve: () => undefined,
        disconnect: () => resize.delete(callback),
      };
    });

    render(<Harness initial={{ node: ['Worker 01'] }} />);
    fireEvent.click(trigger('node'));
    const panel = dialog();
    const node = draft('Node');
    act(() => {
      node.focus();
    });
    fireEvent.change(node, { target: { value: 'Worker' } });
    act(() => {
      laneWidth = 200;
      resize.forEach((notify) => {
        notify();
      });
    });
    expect(rowIds()).toEqual(['state', 'node']);
    expect(document.activeElement).toBe(node);
    act(() => {
      laneWidth = 50;
      resize.forEach((notify) => {
        notify();
      });
    });
    expect(rowIds()).toEqual([]);
    expect(dialog()).toBe(panel);
    expect(document.activeElement).toBe(node);
    expect(node.value).toBe('Worker');
    expect(add()).toBe(
      screen.getByRole('button', { name: 'Add filter', description: '1 active filter' }),
    );
    fireEvent.keyDown(node, { key: 'Escape' });
    expect(document.activeElement).toBe(add());
  });

  it('holds the same panel bounds inside a narrow pane while fields expand', () => {
    const paneLeft = 440;
    const paneWidth = 218;
    const paneBottom = 438;
    const rowBottom = 124;
    vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(1440);
    vi.spyOn(document.documentElement, 'clientHeight', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: HTMLElement,
    ) {
      if (this.hasAttribute('data-ov-view')) {
        return new DOMRect(paneLeft, 28, paneWidth, paneBottom - 28);
      }

      if (this.dataset.ovPart === 'list-filter-bar') {
        return new DOMRect(paneLeft, 96, paneWidth, rowBottom - 96);
      }

      if (this.dataset.ovPart === 'add-filter') {
        return new DOMRect(paneLeft + 164, 96, 42, rowBottom - 96);
      }

      return new DOMRect();
    });
    render(
      <DataView
        label="Items"
        cards={{ items: [], getKey: () => '', renderCard: () => null }}
        toolbar={<Harness />}
        toolbarLayout="compact"
        footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
      />,
    );
    fireEvent.click(add());
    const panel = dialog();
    const bounds = () =>
      ['--_x', '--_edge', '--_width', '--_height'].map((key) =>
        Number.parseFloat(panel.style.getPropertyValue(key)),
      );
    const original = bounds();
    const [left, top, width, height] = original as [number, number, number, number];
    expect(left).toBeGreaterThanOrEqual(paneLeft);
    expect(left + width).toBeLessThanOrEqual(paneLeft + paneWidth);
    expect(top).toBeGreaterThan(rowBottom);
    expect(top + height).toBeLessThanOrEqual(paneBottom);
    fireEvent.click(section('Node'));
    fireEvent.click(section('Labels'));
    expect(dialog()).toBe(panel);
    expect(bounds()).toEqual(original);
  });

  it('keeps the panel in the visible viewport and follows both viewport pan and resize', () => {
    const layoutHeight = 900;
    const visual = Object.assign(new EventTarget(), {
      offsetLeft: 420,
      offsetTop: 100,
      width: 440,
      height: 420,
    });
    vi.stubGlobal('visualViewport', visual);
    vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(1440);
    vi.spyOn(document.documentElement, 'clientHeight', 'get').mockReturnValue(layoutHeight);
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: HTMLElement,
    ) {
      if (this.dataset.ovPart === 'list-filter-bar') {
        return new DOMRect(196, 260, 990, 28);
      }

      if (this.dataset.ovPart === 'add-filter') {
        return new DOMRect(430, 260, 64, 28);
      }

      return new DOMRect();
    });

    render(<Harness />);
    fireEvent.click(add());
    const panel = dialog();
    const input = search();
    const length = (name: string) => Number.parseFloat(panel.style.getPropertyValue(name));
    const visibleBounds = () => {
      const x = length('--_x');
      const edge = length('--_edge');
      const width = length('--_width');
      const height = length('--_height');
      const top = panel.dataset.ovSide === 'top' ? layoutHeight - edge - height : edge;
      expect(x).toBeGreaterThanOrEqual(visual.offsetLeft);
      expect(x + width).toBeLessThanOrEqual(visual.offsetLeft + visual.width);
      expect(top).toBeGreaterThanOrEqual(visual.offsetTop);
      expect(top + height).toBeLessThanOrEqual(visual.offsetTop + visual.height);
      return { x, top, width };
    };

    const before = visibleBounds();
    act(() => {
      visual.offsetLeft = 505;
      visual.offsetTop = 40;
      visual.dispatchEvent(new Event('scroll'));
    });
    const panned = visibleBounds();
    expect(panned.x).toBeGreaterThan(before.x);
    expect(panned.top).toBeLessThan(before.top);

    act(() => {
      visual.width = 300;
      visual.height = 370;
      visual.dispatchEvent(new Event('resize'));
    });
    expect(visibleBounds().width).toBeLessThan(panned.width);
    expect(dialog()).toBe(panel);
    expect(document.activeElement).toBe(input);
  });

  it('removes a focused condition with Delete without entering its editor and clears literal search separately', () => {
    render(<Harness initial={{ node: ['Worker 01'], owner: ['Team A'] }} />);
    const input = literal();
    fireEvent.change(input, { target: { value: 'node:Worker/A' } });
    const owner = trigger('owner');
    act(() => {
      owner.focus();
    });
    fireEvent.keyDown(owner, { key: 'Delete' });
    expect(rowIds()).toEqual(PINS);
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(input.value).toBe('node:Worker/A');
    expect(document.activeElement).toBe(add());

    act(() => {
      input.focus();
    });
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input.value).toBe('');
    expect(trigger('node')).toBe(
      screen.getByRole('button', { name: 'Node Worker 01', description: /Worker 01/ }),
    );
    fireEvent.change(input, { target: { value: 'core' } });
    fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
    expect(input.value).toBe('');
    expect(rowIds()).toEqual(PINS);
    expect(trigger('node')).toBe(screen.getByRole('button', { name: 'Node' }));
    expect(document.activeElement).toBe(input);
  });
});

describe('ListFilterBar previews', () => {
  const previewFixture = (fields: readonly ListFilterBarField[]) => (
    <HoverCardHost>
      <Harness fields={fields} />
    </HoverCardHost>
  );
  const advancePreview = () => {
    act(() => {
      vi.advanceTimersByTime(500);
    });
  };

  const focusForPreview = (button: HTMLElement) => {
    act(() => {
      button.focus();
    });
    advancePreview();
  };

  beforeEach(() => {
    vi.useFakeTimers();
    const matches = Element.prototype.matches;
    vi.spyOn(Element.prototype, 'matches').mockImplementation(function match(
      this: Element,
      selector,
    ) {
      if (selector === ':focus-visible') {
        return this === document.activeElement;
      }

      if (selector === ':popover-open') {
        return this instanceof HTMLElement && this.style.display === 'block';
      }

      return selector === ':hover' ? false : matches.call(this, selector);
    });
    // jsdom has no popover top layer. The real host still owns focus, timing, and content.
    Object.defineProperties(HTMLElement.prototype, {
      showPopover: {
        configurable: true,
        value(this: HTMLElement) {
          this.style.display = 'block';
        },
      },
      hidePopover: {
        configurable: true,
        value(this: HTMLElement) {
          this.style.display = 'none';
        },
      },
    });
  });

  afterEach(() => {
    cleanup();
    Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
    Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
    vi.useRealTimers();
  });

  it('uses the visible compact text as the name and exposes the full exact selection separately', () => {
    const opaque = '  A=B, x · “Y”\nNext line  ';
    const long = `Path/${'mixedCase/'.repeat(18)}end`;
    const description = 'Find items associated with these identifiers.';
    render(
      previewFixture([
        {
          id: 'node',
          label: 'Node',
          description,
          readSelection: () => ({
            rules: [
              {
                op: 'anyOf',
                values: [
                  { label: opaque },
                  { label: '' },
                  { label: 'Empty string' },
                  { label: long },
                ],
              },
            ],
          }),
        },
      ]),
    );
    const button = screen.getByRole('button', {
      name: /^Node A=B, x · “Y”\\nNext line \+3$/,
      description:
        /Find items associated with these identifiers.*4 values.*Empty string \(zero characters\).*Literal text: Empty string/s,
    });
    expect(
      within(button).getByText('  A=B, x · “Y”\\nNext line  ', { normalizer: (text) => text }),
    ).toBeTruthy();
    expect(within(button).getByText('+3')).toBeTruthy();
    focusForPreview(button);
    const card = within(screen.getByRole('dialog', { name: 'Node details' }));
    expect(card.getByText(description)).toBeTruthy();
    const values = within(card.getByRole('list', { name: 'Values' }));
    expect(
      values.getByText(opaque, { normalizer: (text) => text }).closest('bdi')?.textContent,
    ).toBe(opaque);
    expect(values.getByText(long)).toBeTruthy();
    const empties = values
      .getAllByText('Empty string')
      .map((label) => within(label.closest('li')!));
    expect(empties.at(0)!.getByText('Zero characters:')).toBeTruthy();
    expect(empties.at(1)!.getByText('Literal text:')).toBeTruthy();
    expect(document.activeElement).toBe(button);
  });

  it('selects glyphs from the literal token rather than its compact spelling', () => {
    const booleanWord = '\nYes';
    const status = 'Waiting\n';
    render(
      previewFixture([
        {
          id: 'state',
          label: 'State',
          readSelection: () => ({
            rules: [
              {
                op: 'anyOf',
                values: [
                  { label: booleanWord, visual: { role: 'healthy' } },
                  { label: status, visual: { role: 'progress', queued: true } },
                ],
              },
            ],
          }),
        },
      ]),
    );
    const rawText = { normalizer: (text: string) => text };
    const button = trigger('state');
    const compact = within(button).getByText('\\nYes', rawText).closest('bdi')!;
    expect(compact.querySelector('[data-ov-glyph]')).toBeNull();

    focusForPreview(button);
    const card = within(screen.getByRole('dialog', { name: 'State details' }));
    const exactBoolean = card.getByText(booleanWord, rawText).closest('bdi')!;
    const exactStatus = card.getByText(status, rawText).closest('bdi')!;
    expect(exactBoolean.querySelector('[data-ov-glyph]')).toBeNull();
    expect(exactStatus.querySelector('[data-ov-glyph="clock"]')).not.toBeNull();
  });

  it('refreshes the refinement in a chip and its preview without changing the selected word', () => {
    let dark = '#112233';
    const field: ListFilterBarField = {
      id: 'state',
      label: 'State',
      readSelection: () => ({
        rules: [
          {
            op: 'anyOf',
            values: [
              {
                label: 'Failed again',
                visual: {
                  role: 'error',
                  refinement: {
                    owner: 'atlas',
                    id: 'startup',
                    refines: 'status-error',
                    defaults: { dark },
                  },
                },
              },
            ],
          },
        ],
      }),
    };
    const paint = (element: HTMLElement) =>
      within(element).getByText('Failed again').style.getPropertyValue('--_status-refinement');
    render(previewFixture([field]));
    const button = trigger('state');
    expect(paint(button)).toContain('#112233');

    dark = '#445566';
    focusForPreview(button);
    expect(paint(screen.getByRole('dialog', { name: 'State details' }))).toContain('#445566');
    expect(paint(trigger('state'))).toContain('#445566');
  });

  it('draws the image an applied value has, in the chip and in its card, and follows the source when it says another image', () => {
    let image = '/_/plugins/atlas/icon?v=1';
    const field: ListFilterBarField = {
      id: 'plugin',
      label: 'Plugin',
      readSelection: () => ({
        rules: [
          {
            op: 'anyOf',
            values: [{ label: 'Atlas', visual: { icon: 'puzzle', tone: 'teal', image } }],
          },
        ],
      }),
    };
    const sourceOf = (element: HTMLElement) =>
      within(element)
        .getByText('Atlas')
        .closest('[data-ov-part="facet-label"]')
        ?.querySelector('img')
        ?.getAttribute('src');
    render(previewFixture([field]));
    const button = trigger('plugin');
    expect(sourceOf(button)).toBe('/_/plugins/atlas/icon?v=1');
    expect(button.querySelector('svg[data-ov-glyph="puzzle"]')).toBeNull();

    // The source now says another image: the card reads it fresh, and the chip is brought up to date with the card.
    image = '/_/plugins/atlas/icon?v=2';
    focusForPreview(button);
    expect(sourceOf(screen.getByRole('dialog', { name: 'Plugin details' }))).toBe(
      '/_/plugins/atlas/icon?v=2',
    );
    expect(sourceOf(trigger('plugin'))).toBe('/_/plugins/atlas/icon?v=2');
  });

  it('keeps each key and condition together and opens the editor on Down from a focused preview', () => {
    render(
      previewFixture([
        {
          id: 'labels',
          label: 'Labels',
          readSelection: () => ({
            rules: [
              { key: 'owner,scope=x', op: 'present' },
              { key: 'environment', op: 'missing' },
              {
                key: 'tier',
                op: 'anyOf',
                values: [{ label: 'A=B, C', visual: { role: 'error' } }],
              },
            ],
          }),
        },
      ]),
    );
    const name = 'Labels Present owner,scope=x +2';
    const button = screen.getByRole('button', { name, description: /3 conditions/ });
    expect(within(button).getByText('Present')).toBeTruthy();
    expect(within(button).getByText('+2')).toBeTruthy();
    focusForPreview(button);
    const card = within(screen.getByRole('dialog', { name: 'Labels details' }));
    const conditions = within(card.getByRole('list', { name: 'Applied conditions' }));
    const present = within(conditions.getByText('owner,scope=x').closest('li')!);
    const missing = within(conditions.getByText('environment').closest('li')!);
    const values = within(conditions.getByText('tier').closest('li')!);
    expect(present.getByText('owner,scope=x')).toBeTruthy();
    expect(present.getByText('Present')).toBeTruthy();
    expect(missing.getByText('environment')).toBeTruthy();
    expect(missing.getByText('Missing')).toBeTruthy();
    expect(values.getByText('tier').closest('bdi')?.textContent).toBe('tier');
    expect(values.getByText('A=B, C').closest('bdi')?.textContent).toBe('A=B, C');

    fireEvent.keyDown(button, { key: 'ArrowDown' });
    const heading = section(name);
    expect(document.activeElement).toBe(heading);
    expect(draft('Labels')).toBeTruthy();

    fireEvent.click(heading);
    act(() => {
      search().focus();
    });
    focusForPreview(heading);
    expect(screen.getByRole('dialog', { name: 'Labels details' })).toBeTruthy();
    fireEvent.keyDown(heading, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
  });

  it('refreshes the focused trigger before preview and replaces an open preview after a policy publication', () => {
    let allowed = true;
    const publishedFields = (): readonly ListFilterBarField[] => [
      {
        id: 'labels',
        label: 'Labels',
        readSelection: () =>
          allowed
            ? {
                rules: [
                  { key: 'restricted key', op: 'anyOf', values: [{ label: 'Restricted operand' }] },
                ],
              }
            : { withheld: 1 },
      },
    ];
    const { rerender } = render(previewFixture(publishedFields()));
    const button = screen.getByRole('button', { name: 'Labels Restricted operand' });
    allowed = false;
    act(() => {
      button.focus();
    });
    expect(within(button).queryByText('Restricted operand')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Labels 1 hidden', description: '1 selection withheld' }),
    ).toBe(button);
    advancePreview();
    const card = within(screen.getByRole('dialog', { name: 'Labels details' }));
    expect(card.getByText('1 selection withheld')).toBeTruthy();
    expect(card.queryByText('restricted key')).toBeNull();
    expect(card.queryByText('Restricted operand')).toBeNull();

    allowed = true;
    rerender(previewFixture(publishedFields()));
    expect(card.getByText('Restricted operand')).toBeTruthy();
    allowed = false;
    rerender(previewFixture(publishedFields()));
    expect(card.getByText('1 selection withheld')).toBeTruthy();
    expect(card.queryByText('restricted key')).toBeNull();
    expect(card.queryByText('Restricted operand')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Labels 1 hidden', description: '1 selection withheld' }),
    ).toBe(button);

    rerender(previewFixture([]));
    expect(screen.queryByRole('dialog', { name: 'Labels details' })).toBeNull();
  });

  it('refreshes on pointer entry and removes stale operands from the trigger when a pending preview detects revocation', () => {
    let allowed = true;
    const publishedFields = (): readonly ListFilterBarField[] => [
      {
        id: 'labels',
        label: 'Labels',
        readSelection: () =>
          allowed ? { rules: [{ key: 'Restricted key', op: 'present' }] } : { withheld: 1 },
      },
    ];
    const { rerender } = render(previewFixture(publishedFields()));
    const button = screen.getByRole('button', {
      name: 'Labels Present Restricted key',
      description: /Restricted key/,
    });
    allowed = false;
    fireEvent.pointerOver(button, { pointerType: 'mouse' });
    expect(within(button).queryByText('Restricted key')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Labels 1 hidden', description: '1 selection withheld' }),
    ).toBe(button);
    fireEvent.pointerOut(button);

    allowed = true;
    rerender(previewFixture(publishedFields()));
    expect(within(button).getByText('Restricted key')).toBeTruthy();
    fireEvent.pointerOver(button, { pointerType: 'mouse' });
    allowed = false;
    advancePreview();
    const card = within(screen.getByRole('dialog', { name: 'Labels details' }));
    expect(card.getByText('1 selection withheld')).toBeTruthy();
    expect(card.queryByText('Restricted key')).toBeNull();
    expect(within(button).queryByText('Restricted key')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Labels 1 hidden', description: '1 selection withheld' }),
    ).toBe(button);
  });

  it.each(['focus', 'pointer', 'delayed preview'] as const)(
    'retires a withdrawn rule on %s while other rules stay readable',
    (entry) => {
      let keys = ['Restricted key', 'Public key'];
      render(
        previewFixture([
          {
            id: 'labels',
            label: 'Labels',
            readSelection: () => ({ rules: keys.map((key) => ({ key, op: 'present' })) }),
          },
        ]),
      );
      const button = screen.getByRole('button', {
        name: 'Labels Present Restricted key +1',
        description: /Restricted key/,
      });

      if (entry === 'delayed preview') {
        fireEvent.pointerOver(button, { pointerType: 'mouse' });
      }

      keys = ['Public key'];
      if (entry === 'focus') {
        act(() => {
          button.focus();
        });
      } else if (entry === 'pointer') {
        fireEvent.pointerOver(button, { pointerType: 'mouse' });
      }

      const readable = {
        name: 'Labels Present Public key',
        description: 'Key Literal text: Public key. Present',
      };
      if (entry !== 'delayed preview') {
        expect(screen.getByRole('button', readable)).toBe(button);
      }

      advancePreview();
      expect(screen.getByRole('button', readable)).toBe(button);
      const card = within(screen.getByRole('dialog', { name: 'Labels details' }));
      expect(card.getByText('Public key')).toBeTruthy();
      expect(card.queryByText('Restricted key')).toBeNull();
    },
  );

  it('retires prior results when focus observes a denied read that a later render cannot repeat', () => {
    const read = vi
      .fn<NonNullable<ListFilterBarField['readSelection']>>()
      .mockReturnValue({ rules: [{ key: 'Previously readable key', op: 'present' }] });
    function Owner() {
      const [actionAvailable, setActionAvailable] = useState(true);
      return (
        <>
          <Harness
            fields={[
              {
                id: 'labels',
                label: 'Labels',
                readSelection: () => {
                  const result = read();
                  return 'withheld' in result
                    ? {
                        ...result,
                        onWithheld: () => {
                          setActionAvailable(false);
                        },
                      }
                    : result;
                },
              },
            ]}
          />
          {actionAvailable ? <button type="button">Act on prior result</button> : null}
        </>
      );
    }

    render(<Owner />);
    expect(screen.getByRole('button', { name: 'Act on prior result' })).toBeTruthy();
    read.mockReturnValueOnce({ withheld: 1 });
    act(() => {
      trigger('labels').focus();
    });
    expect(screen.queryByRole('button', { name: 'Act on prior result' })).toBeNull();
  });

  it.each(['section', 'toolbar'] as const)(
    'keeps drafts when pressing inside its %s preview, but not an unrelated preview',
    (source) => {
      render(
        <HoverCardHost render={() => ({ label: 'Other details', content: <p>Unrelated text</p> })}>
          <Harness
            fields={[
              { id: 'node', label: 'Node' },
              {
                id: 'labels',
                label: 'Labels',
                readSelection: () => ({ rules: [{ key: 'owner', op: 'present' }] }),
              },
            ]}
          />
          <button type="button" {...hoverCard('outside')}>
            Outside preview
          </button>
        </HoverCardHost>,
      );
      fireEvent.click(add());
      fireEvent.click(section('Node'));
      const node = draft('Node');
      fireEvent.change(node, { target: { value: 'Keep this draft' } });
      focusForPreview(source === 'section' ? section('Labels Present owner') : trigger('labels'));
      const card = screen.getByRole('dialog', { name: 'Labels details' });
      fireEvent.pointerDown(within(card).getByText('owner'));
      fireEvent.pointerDown(card);
      expect(draft('Node')).toBe(node);
      expect(node.value).toBe('Keep this draft');

      fireEvent.pointerOver(screen.getByRole('button', { name: 'Outside preview' }), {
        pointerType: 'mouse',
      });
      advancePreview();
      fireEvent.pointerDown(
        within(screen.getByRole('dialog', { name: 'Other details' })).getByText('Unrelated text'),
      );
      expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    },
  );

  it('discloses clipped plain field names without adding a tooltip under a rich preview', () => {
    const plain = 'A long plain field label';
    const rich = 'A long field label with a description';
    render(
      <HoverCardHost>
        <TooltipHost />
        <Harness
          fields={[
            { id: 'node', label: plain },
            { id: 'state', label: rich, description: 'Full description' },
          ]}
        />
      </HoverCardHost>,
    );
    const clipped = (label: string) => {
      const text = within(screen.getByRole('button', { name: label })).getByText(
        label,
      ).parentElement!;
      text.style.overflow = 'hidden';
      Object.defineProperties(text, { clientWidth: { value: 40 }, scrollWidth: { value: 180 } });
      return text;
    };

    const plainTrigger = clipped(plain);
    const richTrigger = clipped(rich);
    fireEvent.pointerOver(plainTrigger, { pointerType: 'mouse' });
    advancePreview();
    expect(screen.getByRole('tooltip').textContent).toBe(plain);
    fireEvent.pointerOut(plainTrigger);
    fireEvent.pointerOver(richTrigger, { pointerType: 'mouse' });
    advancePreview();
    expect(
      within(screen.getByRole('dialog', { name: `${rich} details` })).getByText('Full description'),
    ).toBeTruthy();
    expect(screen.queryByRole('tooltip')).toBeNull();
  });
});

const EXAMPLE_MATRIX = [
  {
    name: 'Default',
    lane: 208,
    facets: ['State', 'Node'],
    state: 'State',
    applied: 0,
    failed: false,
  },
  {
    name: 'WithEnd',
    lane: 208,
    facets: ['State', 'Node'],
    state: 'State',
    applied: 0,
    failed: false,
  },
  { name: 'NarrowApplied', lane: 48, facets: [], state: 'State Failed', applied: 2, failed: true },
  {
    name: 'LoadedOnly',
    lane: 208,
    facets: ['State Running +1', 'Node'],
    state: 'State Running +1',
    applied: 1,
    failed: true,
  },
] as const;

const INSPECTOR_EXAMPLES = ['Inspector', 'InspectorCollapsed', 'InspectorPending'] as const;

describe('ListFilterBar examples: the a11y matrix', () => {
  it('has one row for every example', () => {
    expect(
      [...EXAMPLE_MATRIX.map(({ name }) => name), 'Pending', ...INSPECTOR_EXAMPLES].sort(),
    ).toEqual(Object.keys(examples).sort());
  });

  it.each(INSPECTOR_EXAMPLES)(
    '%s: exposes the dock and its controls to assistive technology',
    async (name) => {
      mockFacetLane(name === 'InspectorCollapsed' ? 120 : 420);
      const Example = examples[name];
      const { container } = render(<Example />);
      const toggle = within(bar()).getByRole('button', { name: 'Add filter' });
      if (name === 'InspectorPending') {
        expect(toggle.getAttribute('aria-disabled')).toBe('true');
      } else if (name === 'InspectorCollapsed') {
        expect(toggle.hasAttribute('aria-controls')).toBe(false);
        expect(within(bar()).queryByRole('button', { name: /more active filters/ })).toBeNull();
      } else {
        expect(toggle.getAttribute('aria-controls')).toBe(dialog().id);
        fireEvent.keyDown(search(), { key: 'Enter' });
        expect(
          within(dialog()).getByRole('checkbox', { name: 'Failed', checked: true }),
        ).toBeTruthy();
      }

      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(result.violations.map(({ id }) => id)).toEqual([]);
    },
  );

  it.each(EXAMPLE_MATRIX)(
    '$name: names filters and gives keyboard access to choices',
    async ({ name, lane, facets, state, applied, failed }) => {
      mockFacetLane(lane);
      const Example = examples[name];
      const { container } = render(<Example />);
      expect(literal().tabIndex).toBe(0);
      expect(row()).toEqual(
        facets.map((label) => within(bar()).getByRole('button', { name: label, expanded: false })),
      );
      const filter = within(bar()).getByRole('button', {
        name: 'Add filter',
        expanded: false,
        ...(applied === 0
          ? {}
          : { description: `${applied} active ${applied === 1 ? 'filter' : 'filters'}` }),
      });
      fireEvent.keyDown(filter, { key: 'ArrowDown' });
      expect(filter.getAttribute('aria-controls')).toBe(dialog().id);
      expect(document.activeElement).toBe(search());
      fireEvent.keyDown(search(), { key: 'Enter' });
      expect(document.activeElement).toBe(section(state));
      expect(
        within(dialog()).getByRole('checkbox', { name: 'Failed', checked: failed }).tabIndex,
      ).toBe(0);

      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          ({ id, nodes }) => `${id}: ${nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
      ).toEqual([]);
    },
  );
});

it('keeps a selected loaded count when the draft narrows suggestions', () => {
  render(<examples.LoadedOnly />);
  fireEvent.click(trigger('node'));
  const editor = within(dialog());
  fireEvent.click(editor.getByRole('checkbox', { name: 'worker-01' }));
  expect(editor.getByRole('checkbox', { name: 'worker-02', checked: false })).toBeTruthy();
  fireEvent.change(editor.getByRole('searchbox', { name: 'Search node values' }), {
    target: { value: 'zz' },
  });
  expect(editor.queryByRole('checkbox', { name: 'worker-02' })).toBeNull();
  const selected = editor.getByRole('checkbox', { name: 'worker-01', checked: true });
  expect(within(selected.closest('label')!.parentElement!).getByText('2 loaded')).toBeTruthy();
});

describe('a pending bar', () => {
  const pendingBar = (pending: boolean) => (
    <ListFilterBar
      label="Search and filter items"
      search={
        <SearchField
          label="Search items"
          value=""
          onValueChange={() => undefined}
          pending={pending}
        />
      }
      fields={FIELDS}
      pinned={PINS}
      onPinnedChange={() => undefined}
      renderEditor={() => <div>editor</div>}
      onRemoveField={() => undefined}
      onClear={() => undefined}
      pending={pending}
    />
  );

  it('keeps the Filter command and the pinned fields where they will be, unavailable and still Tab stops, and opens no panel', () => {
    mockFacetLane(300);
    render(pendingBar(true));
    const add = screen.getByRole('button', { name: 'Add filter' });
    expect(add.getAttribute('aria-disabled')).toBe('true');
    expect(add.tabIndex).toBe(0);
    fireEvent.click(add);
    fireEvent.keyDown(add, { key: 'ArrowDown' });
    const facet = screen
      .getAllByRole('button')
      .find((button) => button.hasAttribute('data-ov-filter-field'))!;
    expect(facet.getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(facet);
    fireEvent.keyDown(facet, { key: 'ArrowDown' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('opens its panel again once it is no longer pending', () => {
    mockFacetLane(300);
    const { rerender } = render(pendingBar(true));
    rerender(pendingBar(false));
    const add = screen.getByRole('button', { name: 'Add filter' });
    expect(add.hasAttribute('aria-disabled')).toBe(false);
    fireEvent.click(add);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });
});

it('is pending inside a DataView that is loading, with no prop, and opens its panel once the rows are here', () => {
  mockFacetLane(300);
  const view = (state: 'loading' | 'ready') => (
    <DataView
      label="Items"
      toolbar={
        <ListFilterBar
          label="Search and filter items"
          search={<SearchField label="Search items" value="" onValueChange={() => undefined} />}
          fields={FIELDS}
          pinned={PINS}
          onPinnedChange={() => undefined}
          renderEditor={() => <div>editor</div>}
          onRemoveField={() => undefined}
          onClear={() => undefined}
        />
      }
      table={{ rows: [], getRowKey: () => '', columns: [] }}
      footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
      state={{ kind: state }}
    />
  );
  const { rerender } = render(view('loading'));
  const add = screen.getByRole('button', { name: 'Add filter' });
  expect(add.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(add);
  expect(screen.queryByRole('dialog')).toBeNull();
  rerender(view('ready'));
  expect(screen.getByRole('button', { name: 'Add filter' })).toBe(add);
  fireEvent.click(add);
  expect(screen.getByRole('dialog')).toBeTruthy();
});

it('dismisses an open panel when the collection starts loading, and removes or clears no filter while it does', () => {
  mockFacetLane(300);
  const onRemove = vi.fn();
  const onClear = vi.fn();
  const bar = (state: 'loading' | 'ready') => (
    <DataView
      label="Items"
      toolbar={
        <ListFilterBar
          label="Search and filter items"
          search={<SearchField label="Search items" value="" onValueChange={() => undefined} />}
          fields={FIELDS.map((field) =>
            field.id === 'state'
              ? {
                  ...field,
                  readSelection: () => ({
                    rules: [{ op: 'anyOf' as const, values: [{ label: 'Running' }] }],
                  }),
                }
              : field,
          )}
          pinned={PINS}
          onPinnedChange={() => undefined}
          renderEditor={() => <div>editor</div>}
          onRemoveField={onRemove}
          onClear={onClear}
        />
      }
      table={{ rows: [], getRowKey: () => '', columns: [] }}
      footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
      state={{ kind: state }}
    />
  );
  const { rerender } = render(bar('ready'));
  fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
  expect(screen.getByRole('dialog')).toBeTruthy();
  rerender(bar('loading'));
  expect(screen.queryByRole('dialog')).toBeNull();
  const facet = screen
    .getAllByRole('button')
    .find((button) => button.getAttribute('data-ov-filter-field') === 'state')!;
  fireEvent.keyDown(facet, { key: 'Delete' });
  fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
  expect(onRemove).not.toHaveBeenCalled();
  expect(onClear).not.toHaveBeenCalled();
  rerender(bar('ready'));
  fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
  expect(onClear).toHaveBeenCalledOnce();
});

it('draws the Pending example with its filters unavailable and its search editable', () => {
  mockFacetLane(300);
  render(<examples.Pending />);
  expect(screen.getByRole('button', { name: 'Add filter' }).getAttribute('aria-disabled')).toBe(
    'true',
  );
  expect(screen.getByRole('searchbox', { name: 'Search items' }).getAttribute('aria-busy')).toBe(
    'true',
  );
});
