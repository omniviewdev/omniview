import axe from 'axe-core';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, useState, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PaneStack, type PaneStackPane } from './PaneStack';
import * as examples from './PaneStack.examples';

let height = 573;
let queue: FrameRequestCallback[] = [];
let resized: Array<() => void> = [];
let scrolledTo: string[] = [];
const nativeScroll = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollIntoView');

beforeEach(() => {
  height = 573;
  queue = [];
  resized = [];
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(() => height);
  scrolledTo = [];
  Element.prototype.scrollIntoView = function scrollIntoView(this: Element) {
    scrolledTo.push(this.querySelector('h2')?.textContent ?? '');
  };

  vi.stubGlobal('requestAnimationFrame', (run: FrameRequestCallback) => queue.push(run));
  vi.stubGlobal('cancelAnimationFrame', () => {
    queue = [];
  });
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(run: () => void) {
        resized.push(run);
      }

      observe = () => undefined;
      unobserve = () => undefined;
      disconnect = () => undefined;
    },
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  if (nativeScroll === undefined) {
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
  } else {
    Object.defineProperty(Element.prototype, 'scrollIntoView', nativeScroll);
  }
});

const PANES: readonly PaneStackPane[] = [
  {
    id: 'one',
    title: 'One',
    weight: 1,
    defaultWeight: 1,
    collapsed: false,
    children: <button type="button">In one</button>,
  },
  {
    id: 'two',
    title: 'Two',
    weight: 1,
    defaultWeight: 1,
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
  return {
    container,
    stack,
    tracks: () => stack.style.gridTemplateRows || stack.style.getPropertyValue('--_tracks'),
    title: (name: string) => screen.getByRole('button', { name }),
    edge: () => screen.getByRole('separator'),
  };
}

/** jsdom has no PointerEvent, so a mouse event carries what the splitter reads. */
function pointer(
  target: Element,
  type: 'pointerdown' | 'pointermove' | 'pointerup' | 'pointercancel' | 'lostpointercapture',
  clientY = 0,
) {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, clientY });
  Object.defineProperties(event, { pointerId: { value: 1 }, isPrimary: { value: true } });
  fireEvent(target, event);
}

function move(target: Element, clientY: number) {
  pointer(target, 'pointermove', clientY);
  act(() => {
    for (const run of queue.splice(0)) {
      run(0);
    }
  });
}

describe('PaneStack', () => {
  it('draws each pane as a region named by its title, a button in an h2, with one set of tracks', async () => {
    const { container, tracks, title } = setup();
    expect(tracks()).toBe('41px 250px 32px 250px 1fr');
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

  it("a closed pane is its header: no body, no edge and no actions, its status, its mark and its title's attributes", async () => {
    const { container, tracks, title } = setup({ collapsed: true });
    expect(tracks()).toBe('41px 500px 32px 0px 1fr');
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

  it('a press on a title closes and opens it, and keeps its weight', () => {
    const { title, tracks } = setup({ weight: 3 });
    fireEvent.click(title('Two'));
    expect(onChange).toHaveBeenLastCalledWith({
      one: { weight: 1, collapsed: false },
      two: { weight: 3, collapsed: true },
    });
    fireEvent.click(title('Two'));
    expect(tracks()).toBe('41px 125px 32px 375px 1fr');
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

describe('the edge between two panes', () => {
  it('says what it sizes, its value and its limits', () => {
    const { edge } = setup();
    expect(edge().getAttribute('aria-label')).toBe('Resize One and Two');
    expect(edge().getAttribute('aria-orientation')).toBe('horizontal');
    expect(
      ['aria-valuemin', 'aria-valuenow', 'aria-valuemax'].map((name) => edge().getAttribute(name)),
    ).toEqual(['88', '250', '412']);
    expect(edge().getAttribute('aria-valuetext')).toBe('One 250 pixels, Two 250 pixels');
  });

  it('a press without a move changes nothing', () => {
    const { edge, tracks } = setup();
    pointer(edge(), 'pointerdown');
    pointer(edge(), 'pointerup');
    expect(tracks()).toBe('41px 250px 32px 250px 1fr');
    expect(onChange).not.toHaveBeenCalled();
  });

  it('a drag writes the tracks once a frame and renders nothing; its release changes the panes once', () => {
    const { edge, tracks } = setup();
    pointer(edge(), 'pointerdown');
    draws.mockClear();
    pointer(edge(), 'pointermove', 10);
    expect(tracks()).toBe('41px 250px 32px 250px 1fr');
    move(edge(), 50);
    expect(tracks()).toBe('41px 300px 32px 200px 1fr');
    expect(draws).not.toHaveBeenCalled();
    expect(onChange).not.toHaveBeenCalled();
    pointer(edge(), 'pointerup', 50);
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      one: { weight: 1.2, collapsed: false },
      two: { weight: 0.8, collapsed: false },
    });
    expect(tracks()).toBe('41px 300px 32px 200px 1fr');
    expect(edge().getAttribute('aria-valuenow')).toBe('300');
  });

  it.each(['Escape', 'pointercancel', 'lostpointercapture'] as const)(
    '%s puts a drag back',
    (how) => {
      const { edge, tracks } = setup();
      pointer(edge(), 'pointerdown');
      move(edge(), 50);
      if (how === 'Escape') {
        fireEvent.keyDown(window, { key: 'Escape' });
      } else {
        pointer(edge(), how);
      }

      expect(tracks()).toBe('41px 250px 32px 250px 1fr');
      expect(onChange).not.toHaveBeenCalled();
    },
  );

  it("a drag far under a pane's minimum closes it, on either side, and the focus goes to its title", () => {
    const { edge, tracks, title } = setup();
    pointer(edge(), 'pointerdown');
    move(edge(), 192);
    expect(tracks()).toBe('41px 500px 32px 0px 1fr');
    pointer(edge(), 'pointerup', 192);
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      one: { weight: 1, collapsed: false },
      two: { weight: 1, collapsed: true },
    });
    expect(document.activeElement).toBe(title('Two'));

    fireEvent.click(title('Two'));
    pointer(edge(), 'pointerdown');
    move(edge(), -192);
    expect(tracks()).toBe('41px 0px 32px 500px 1fr');
    pointer(edge(), 'pointerup', -192);
    expect(title('One').getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(title('One'));
  });

  it('a double click and Enter go back to the default sizes', () => {
    const { edge } = setup({ weight: 3 });
    const reset = { one: { collapsed: false }, two: { collapsed: false } };
    fireEvent.doubleClick(edge());
    expect(onChange).toHaveBeenLastCalledWith(reset);
    fireEvent.keyDown(edge(), { key: 'ArrowDown' });
    fireEvent.keyDown(edge(), { key: 'Enter' });
    expect(onChange).toHaveBeenLastCalledWith(reset);
  });

  it('a reset leaves a closed pane closed', () => {
    const { container } = render(
      <PaneStack
        onChange={onChange}
        panes={[
          { ...PANES[0]!, weight: 3 },
          PANES[1]!,
          { ...PANES[0]!, id: 'three', title: 'Three', weight: 2, collapsed: true },
        ]}
      />,
    );
    fireEvent.doubleClick(within(container).getByRole('separator'));
    expect(onChange).toHaveBeenLastCalledWith({
      one: { collapsed: false },
      two: { collapsed: false },
      three: { collapsed: true },
    });
  });

  it.each([
    ['ArrowDown', false, '266'],
    ['ArrowUp', false, '234'],
    ['ArrowDown', true, '314'],
    ['ArrowUp', true, '186'],
    ['Home', false, '88'],
    ['End', false, '412'],
  ])('%s with Shift %s sizes to %s', (key, shiftKey, now) => {
    const { edge } = setup();
    fireEvent.keyDown(edge(), { key, shiftKey });
    expect(edge().getAttribute('aria-valuenow')).toBe(now);
  });

  it('sizes the open panes on both sides of a closed one', () => {
    const { container } = render(
      <PaneStack
        onChange={onChange}
        panes={[
          PANES[0]!,
          { ...PANES[1]!, collapsed: true },
          { ...PANES[0]!, id: 'three', title: 'Three' },
        ]}
      />,
    );
    expect(within(container).getByRole('separator').getAttribute('aria-label')).toBe(
      'Resize One and Three',
    );
  });
});

const paneOf = (at: number, change: Partial<PaneStackPane> = {}): PaneStackPane => ({
  id: `p${String(at)}`,
  title: `Pane ${String(at)}`,
  defaultWeight: 1,
  collapsed: false,
  children: <button type="button">{`In ${String(at)}`}</button>,
  ...change,
});
const several = (count: number) => Array.from({ length: count }, (_, at) => paneOf(at));

describe('any number of panes', () => {
  it.each([1, 3, 6, 12])(
    '%i of them: no open body is under four rows, and none is closed for want of room',
    async (count) => {
      height = 760;
      const { container } = render(<PaneStack panes={several(count)} onChange={onChange} />);
      const stack = container.querySelector<HTMLElement>('[data-ov-part="pane-stack"]')!;
      const bodies = stack.style
        .getPropertyValue('--_tracks')
        .split(' ')
        .filter((_, at) => at % 2 === 1)
        .map(parseFloat);
      expect(bodies).toHaveLength(count);
      expect(bodies.every((size) => size >= 88)).toBe(true);
      expect(screen.getAllByRole('region')).toHaveLength(count);
      expect(stack.hasAttribute('data-ov-scrolls')).toBe(count > 6);
      // A stack that scrolls has no height to divide.
      expect(screen.queryAllByRole('separator')).toHaveLength(count > 6 ? 0 : count - 1);
      expect(
        (
          await axe.run(container, {
            rules: { region: { enabled: false }, 'color-contrast': { enabled: false } },
          })
        ).violations,
      ).toEqual([]);
    },
  );

  it('brings the pane whose title takes the focus, and the one that is opened, into view where the stack scrolls', () => {
    height = 400;
    render(
      <Stack
        initial={several(6).map((pane, at) => (at === 5 ? { ...pane, collapsed: true } : pane))}
      />,
    );
    const title = (at: number) => screen.getByRole('button', { name: `Pane ${String(at)}` });
    act(() => {
      title(3).focus();
    });
    fireEvent.keyDown(title(3), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(title(4));
    expect(scrolledTo).toEqual(['Pane 3', 'Pane 4']);
    fireEvent.click(title(5));
    expect(scrolledTo.at(-1)).toBe('Pane 5');
  });

  it('a stack that does not scroll moves nothing into view', () => {
    const { title } = setup();
    act(() => {
      title('Two').focus();
    });
    expect(scrolledTo).toEqual([]);
  });
});

describe('a pane that nobody sized', () => {
  const laidOut = (heights: Readonly<Record<string, number>>) => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function rect(
      this: Element,
    ) {
      return DOMRect.fromRect({ width: 200, height: heights[this.textContent] ?? 0 });
    });
  };

  it('is as high as what is in it, follows it, and has its share once a person has moved its edge', () => {
    const heights: Record<string, number> = { 'In 0': 300, 'In 1': 110 };
    laidOut(heights);
    const { container } = render(<Stack initial={several(2)} />);
    const stack = container.querySelector<HTMLElement>('[data-stack]')!;
    const tracks = () => stack.style.getPropertyValue('--_tracks');
    expect(tracks()).toBe('41px 300px 32px 110px 1fr');
    heights['In 1'] = 160;
    act(() => {
      resized.forEach((run) => {
        run();
      });
    });
    expect(tracks()).toBe('41px 300px 32px 160px 1fr');
    // The rest of the height is empty: the edge gives it to the pane below.
    const edge = screen.getByRole('separator');
    expect([
      edge.getAttribute('aria-valuenow'),
      edge.getAttribute('aria-valuemax'),
      edge.getAttribute('aria-valuetext'),
    ]).toEqual(['300', '412', 'Pane 0 300 pixels, Pane 1 160 pixels']);
    fireEvent.keyDown(edge, { key: 'ArrowUp' });
    expect(tracks()).toBe('41px 284px 32px 216px 1fr');
  });

  it('is closed and opened without being sized', () => {
    render(<Stack initial={several(2)} />);
    onChange.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Pane 1' }));
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      p0: { collapsed: false },
      p1: { collapsed: true },
    });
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

  it('is changed by Alt with Up and Down on a title, which keeps the focus and what the bodies are scrolled to', () => {
    const onMove = vi.fn();
    render(<Ordered onMove={onMove} />);
    const title = screen.getByRole('button', { name: 'Pane 2' });
    expect(title.getAttribute('aria-keyshortcuts')).toBe('Alt+ArrowUp Alt+ArrowDown');
    const body = screen.getByText('In 2');
    body.scrollTop = 40;
    fireEvent.scroll(body);
    act(() => {
      title.focus();
    });
    fireEvent.keyDown(title, { key: 'ArrowUp', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('p2', 'p1');
    expect(titles()).toEqual(['Pane 0', 'Pane 2', 'Pane 1']);
    expect(document.activeElement).toBe(title);
    expect(body.scrollTop).toBe(40);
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
      weight: 1,
      defaultWeight: 1,
      collapsed: true,
      current: true,
      mark: { icon: 'box' },
      onPress: press,
      children: null,
    },
    { id: 'pane', title: 'Releases', weight: 1, defaultWeight: 1, collapsed: true, children: null },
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
