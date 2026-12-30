import axe from 'axe-core';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, useState, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PaneStack, type PaneStackPane } from './PaneStack';
import * as examples from './PaneStack.examples';

let scrolledTo: string[] = [];
const nativeScroll = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollIntoView');

beforeEach(() => {
  scrolledTo = [];
  Element.prototype.scrollIntoView = function scrollIntoView(this: Element) {
    scrolledTo.push(this.querySelector('h2')?.textContent ?? '');
  };
});

afterEach(() => {
  if (nativeScroll === undefined) {
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
  } else {
    Object.defineProperty(Element.prototype, 'scrollIntoView', nativeScroll);
  }
});

const PANES: readonly PaneStackPane[] = [
  { id: 'one', title: 'One', collapsed: false, children: <button type="button">In one</button> },
  {
    id: 'two',
    title: 'Two',
    collapsed: false,
    status: { role: 'error', label: '2 failed' },
    current: true,
    actions: <button type="button">Add</button>,
    end: <button type="button">End</button>,
    closedTitle: { 'data-stop': '' },
    'data-region': 'two',
    children: <button type="button">In two</button>,
  },
];

const onChange = vi.fn();
const draws = vi.fn();

function Stack({ initial }: { readonly initial: readonly PaneStackPane[] }) {
  const [panes, setPanes] = useState(initial);
  return (
    <Profiler id="stack" onRender={draws}>
      <PaneStack
        panes={panes}
        data-stack=""
        onChange={(next) => {
          onChange(next);
          setPanes(panes.map((pane) => ({ ...pane, ...next[pane.id] })));
        }}
      />
    </Profiler>
  );
}

function setup(change: Partial<PaneStackPane> = {}, extra: readonly PaneStackPane[] = []) {
  onChange.mockClear();
  const { container } = render(
    <Stack initial={[PANES[0]!, { ...PANES[1]!, ...change }, ...extra]} />,
  );
  draws.mockClear();
  const stack = container.querySelector<HTMLElement>('[data-stack]')!;
  return { container, stack, title: (name: string) => screen.getByRole('button', { name }) };
}

describe('PaneStack', () => {
  it('draws each pane as a region named by its title, a button in an h2, with one set of tracks', async () => {
    const { container, title } = setup();
    const two = screen.getByRole('region', { name: 'Two' });
    expect(two.dataset.region).toBe('two');
    expect(title('Two').parentElement?.tagName).toBe('H2');
    expect(title('Two').getAttribute('aria-expanded')).toBe('true');
    expect(document.getElementById(title('Two').getAttribute('aria-controls')!)?.textContent).toBe(
      'In two',
    );
    // What a closed pane has to say is not said by an open one.
    expect(within(two).queryByText('2 failed')).toBeNull();
    expect(title('Two').hasAttribute('aria-current')).toBe(false);
    expect(title('Two').hasAttribute('data-stop')).toBe(false);
    expect(title('Two').hasAttribute('aria-describedby')).toBe(false);
    expect(
      (
        await axe.run(container, {
          rules: { region: { enabled: false }, 'color-contrast': { enabled: false } },
        })
      ).violations,
    ).toEqual([]);
  });

  it('gives every element an id of its own, whatever the panes are called', () => {
    const { container } = render(
      <PaneStack
        onChange={onChange}
        panes={['orders', 'orders-title', 'orders-status', 'orders-note'].map((id) => ({
          ...PANES[0]!,
          id,
          note: 'Note',
          collapsed: true,
          status: { role: 'error', label: 'Bad' },
        }))}
      />,
    );
    const ids = [...container.querySelectorAll('[id]')].map((element) => element.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("a closed pane is its header: no body and no actions, its status, its mark and its title's attributes", async () => {
    const { container, title } = setup({ collapsed: true });
    expect(screen.queryByText('In two')).toBeNull();
    expect(screen.queryByRole('separator')).toBeNull();
    expect(screen.queryByText('Add')).toBeNull();
    expect(screen.getByText('End')).toBeTruthy();
    expect(screen.getByText('2 failed')).toBeTruthy();
    // The status is why the pane is worth opening, so the title says it to a reader, and a tip has all of it when it is cut.
    expect(title('Two')).toBe(screen.getByRole('button', { name: 'Two', description: '2 failed' }));
    expect(screen.getByText('2 failed').closest('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      '2 failed',
    );
    expect(title('Two').getAttribute('aria-expanded')).toBe('false');
    expect(title('Two').hasAttribute('aria-controls')).toBe(false);
    expect(title('Two').getAttribute('aria-current')).toBe('true');
    expect(title('Two').hasAttribute('data-stop')).toBe(true);
    expect(
      (
        await axe.run(container, {
          rules: { region: { enabled: false }, 'color-contrast': { enabled: false } },
        })
      ).violations,
    ).toEqual([]);
  });

  it('a press on a title closes and opens it', () => {
    const { title } = setup();
    fireEvent.click(title('Two'));
    expect(onChange).toHaveBeenLastCalledWith({
      one: { collapsed: false },
      two: { collapsed: true },
    });
    fireEvent.click(title('Two'));
    expect(title('Two').getAttribute('aria-expanded')).toBe('true');
  });

  it("the title's keys: Left closes, Right opens, Up and Down go to the next title", () => {
    const { title } = setup();
    title('Two').focus();
    fireEvent.keyDown(title('Two'), { key: 'ArrowRight' });
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.keyDown(title('Two'), { key: 'ArrowLeft' });
    expect(title('Two').getAttribute('aria-expanded')).toBe('false');
    fireEvent.keyDown(title('Two'), { key: 'ArrowRight' });
    expect(title('Two').getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(title('Two'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(title('One'));
    fireEvent.keyDown(title('One'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(title('One'));
    fireEvent.keyDown(title('One'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(title('Two'));
  });
});

const paneOf = (at: number, change: Partial<PaneStackPane> = {}): PaneStackPane => ({
  id: `p${String(at)}`,
  title: `Pane ${String(at)}`,
  collapsed: false,
  children: <button type="button">{`In ${String(at)}`}</button>,
  ...change,
});
const several = (count: number) => Array.from({ length: count }, (_, at) => paneOf(at));

describe('any number of panes', () => {
  it('are one list: no pane has a height or an edge, and none is closed for want of room', () => {
    const { container } = render(<PaneStack panes={several(12)} onChange={onChange} />);
    expect(container.querySelector('[style]')).toBeNull();
    expect(screen.queryByRole('separator')).toBeNull();
    expect(screen.getAllByRole('region')).toHaveLength(12);
  });

  it('bring the one that is opened into view, and nothing when one is closed', () => {
    render(<Stack initial={several(2)} />);
    const title = screen.getByRole('button', { name: 'Pane 1' });
    fireEvent.click(title);
    expect(scrolledTo).toEqual([]);
    fireEvent.click(title);
    expect(scrolledTo).toEqual(['Pane 1']);
  });
});

it('takes any text for the id of a pane', () => {
  render(
    <PaneStack
      onChange={onChange}
      panes={[paneOf(0, { id: 'North shelf / "2"', note: 'from Acme' })]}
    />,
  );
  const title = screen.getByRole('button', { name: 'Pane 0' });
  expect(screen.getByRole('region', { name: 'Pane 0 from Acme' })).toBeTruthy();
  expect(document.getElementById(title.getAttribute('aria-controls')!)?.textContent).toBe('In 0');
});

describe('the words after a title', () => {
  it("are in the name of the region and not in the title's, with a tip that has them whole", () => {
    setup({ note: 'from Acme' });
    expect(screen.getByRole('region', { name: 'Two from Acme' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Two' })).toBeTruthy();
    expect(screen.getByText('from Acme').getAttribute('data-ov-tip')).toBe('Two from Acme');
  });
});

describe('the order', () => {
  const Ordered = ({
    onMove,
  }: {
    readonly onMove: (id: string, before: string | undefined) => void;
  }) => {
    const [panes, setPanes] = useState(several(3));
    return (
      <PaneStack
        panes={panes}
        onChange={onChange}
        onMove={(id, before) => {
          onMove(id, before);
          const rest = panes.filter((pane) => pane.id !== id);
          rest.splice(
            before === undefined ? rest.length : rest.findIndex((pane) => pane.id === before),
            0,
            panes.find((pane) => pane.id === id)!,
          );
          setPanes(rest);
        }}
      />
    );
  };

  const titles = () => screen.getAllByRole('heading').map((heading) => heading.textContent);

  it('is changed by Alt with Up and Down on a title, which keeps the focus', () => {
    const onMove = vi.fn();
    render(<Ordered onMove={onMove} />);
    const title = screen.getByRole('button', { name: 'Pane 2' });
    expect(title.getAttribute('aria-keyshortcuts')).toBe('Alt+ArrowUp Alt+ArrowDown');
    act(() => {
      title.focus();
    });
    fireEvent.keyDown(title, { key: 'ArrowUp', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('p2', 'p1');
    expect(titles()).toEqual(['Pane 0', 'Pane 2', 'Pane 1']);
    expect(document.activeElement).toBe(title);
    fireEvent.keyDown(title, { key: 'ArrowDown', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('p2', undefined);
  });

  it('is fixed without `onMove`, and is not changed by a press in a body', () => {
    const { title } = setup();
    fireEvent.keyDown(title('Two'), { key: 'ArrowUp', altKey: true });
    expect(title('Two').hasAttribute('aria-keyshortcuts')).toBe(false);
    expect(titles()).toEqual(['One', 'Two']);
  });
});

describe('a pane that is a row', () => {
  const press = vi.fn();
  const panes: readonly PaneStackPane[] = [
    {
      id: 'row',
      title: 'Probe',
      collapsed: true,
      current: true,
      mark: { icon: 'box' },
      onPress: press,
      children: null,
    },
    { id: 'pane', title: 'Releases', collapsed: true, children: null },
  ];

  it('opens what it is for at a press, and is no disclosure', () => {
    const onChanged = vi.fn();
    render(<PaneStack panes={panes} onChange={onChanged} />);
    const row = screen.getByRole('button', { name: 'Probe' });
    expect(row.hasAttribute('aria-expanded')).toBe(false);
    expect(row.getAttribute('aria-current')).toBe('page');
    expect(row.querySelector('[data-ov-glyph="box"]')).not.toBeNull();
    expect(row.querySelector('[data-ov-glyph="chevron-right"]')).toBeNull();
    fireEvent.click(row);
    fireEvent.keyDown(row, { key: 'ArrowRight' });
    fireEvent.keyDown(row, { key: 'ArrowLeft' });
    expect(press).toHaveBeenCalledTimes(1);
    // The middle button opens it too; the right one, which asks for a menu, opens nothing.
    fireEvent(row, new MouseEvent('auxclick', { bubbles: true, button: 2 }));
    expect(press).toHaveBeenCalledTimes(1);
    fireEvent(row, new MouseEvent('auxclick', { bubbles: true, button: 1 }));
    expect(press).toHaveBeenCalledTimes(2);
    expect(onChanged).not.toHaveBeenCalled();
    // The pane beside it is a disclosure as before.
    expect(screen.getByRole('button', { name: 'Releases' }).getAttribute('aria-expanded')).toBe(
      'false',
    );
  });
});

it('renders every example', () => {
  for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
    const { container, unmount } = render(<Example />);
    expect(container.querySelector('button[aria-expanded]'), name).not.toBeNull();
    unmount();
  }
});
