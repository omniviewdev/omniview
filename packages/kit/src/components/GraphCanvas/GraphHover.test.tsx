import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Activity, StrictMode, useRef, type ComponentProps, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HoverCardHost, hoverCard } from '../HoverCard';
import { TooltipHost } from '../TooltipHost';
import type {
  GraphEngine,
  GraphEngineFrame,
  GraphEngineReport,
  GraphScene,
  GraphSceneEdge,
  GraphSceneNode,
  GraphSize,
} from './engine';
import { GraphCanvas } from './GraphCanvas';
import { canPreviewEdge, canPreviewNode, GraphHover } from './GraphHover';
import { GraphSceneView } from './GraphSceneView';
import { EDGE_SLOP } from './hit';
import { pathPoint } from './path';
import type { CanvasEdge, CanvasNode, GraphCanvasReady, GraphViewport } from './types';
import { chipLabel } from './words';

// ---- the drawing: the baseline renderer over a scene made by hand, so that what is marked on the screen and what the part reads are the same objects ----

const icon = { glyph: 'box', src: undefined, mode: undefined, tone: undefined } as const;
const card = { x0: -92, y0: -32, x1: 92, y1: 32 };
const SIZE: GraphSize = { width: 800, height: 500 };
const VIEW: GraphViewport = { x: 200, y: 180, k: 1 };

const node = (
  id: string,
  x: number,
  y: number,
  fields: Partial<GraphSceneNode> = {},
): GraphSceneNode => ({
  id,
  x,
  y,
  radius: 15,
  centre: false,
  form: 'card',
  box: { x0: x + card.x0, y0: y + card.y0, x1: x + card.x1, y1: y + card.y1 },
  label: id,
  fullLabel: id,
  sublabel: undefined,
  labelSide: 'right',
  labelled: true,
  kindLabel: 'Worker',
  hue: 'blue',
  state: 'present',
  mark: undefined,
  dimmed: false,
  hiddenConnections: 0,
  icon,
  ...fields,
});

const edge = (
  id: string,
  from: string,
  to: string,
  fields: Partial<GraphSceneEdge> = {},
): GraphSceneEdge => ({
  id,
  from,
  to,
  path: {
    kind: 'straight',
    points: [
      { x: 92, y: 0 },
      { x: 208, y: 0 },
    ],
  },
  arrow: undefined,
  label: 'uses',
  labelAt: { x: 150, y: 0 },
  labelled: true,
  state: 'present',
  mark: undefined,
  dimmed: false,
  weak: false,
  ...fields,
});

const sceneOf = (
  nodes: readonly GraphSceneNode[],
  edges: readonly GraphSceneEdge[],
): GraphScene => ({
  nodes,
  edges,
  rings: [],
  slots: [],
  centreId: undefined,
  bounds: { x0: -200, y0: -100, x1: 500, y1: 300 },
  content: { x0: -200, y0: -100, x1: 500, y1: 300 },
});

const api = node('api', 0, 0);
const database = node('database', 300, 0);
const cache = node('cache', 0, 150);
const uses = edge('uses', 'api', 'database');
const all = sceneOf([api, database, cache], [uses]);

type HoverProps = ComponentProps<typeof GraphHover>;
type CanvasProps = Partial<Omit<HoverProps, 'box'>> & {
  readonly nodeHover?: boolean;
  readonly edgeHover?: boolean;
  readonly onPointerDown?: () => void;
};

/** The box with the baseline's drawing in it and the hover card beside the drawing, as `GraphCanvas` lays them out. */
function Canvas({
  scene = all,
  viewport = VIEW,
  size = SIZE,
  zoom = 'full',
  nodeHover = true,
  edgeHover = true,
  onPointerDown,
  ...rest
}: CanvasProps): ReactElement {
  const box = useRef<HTMLDivElement>(null);
  return (
    <div ref={box} data-testid="canvas" onPointerDown={onPointerDown}>
      <div data-ov-camera="true">
        <GraphSceneView
          scene={scene}
          motion={undefined}
          highlight={undefined}
          viewport={viewport}
          size={size}
          zoom={zoom}
          selectedId={undefined}
          selectedEdgeId={undefined}
          focusedId={undefined}
          focusedEdgeId={undefined}
          hoveredId={undefined}
          hoveredEdgeId={undefined}
          nodeHover={nodeHover}
          edgeHover={edgeHover}
          labels="all"
          edgeLabels
          sublabels
          detail
          time="live"
          onImageError={() => undefined}
        />
      </div>
      <GraphHover
        box={box}
        scene={scene}
        viewport={viewport}
        size={size}
        zoom={zoom}
        focusedId={undefined}
        focusedEdgeId={undefined}
        hovered={undefined}
        engine={false}
        renderNodeHover={undefined}
        renderEdgeHover={undefined}
        {...rest}
      />
    </div>
  );
}

const content = (id: string) => ({ label: `Details of ${id}`, content: <p>{`About ${id}`}</p> });

/** What a caller passes: new functions are new authorities, so a test that re-renders keeps these two. */
function authority() {
  return {
    renderNodeHover: vi.fn((id: string) => content(id)),
    renderEdgeHover: vi.fn((id: string) => content(id)),
  };
}

/** `host: false` leaves the window without a card host; `tips` adds the one tooltip host of the window beside it. */
function mount(props: CanvasProps = {}, { host = true, tips = false } = {}) {
  const tree = (next: CanvasProps) => (
    <>
      {tips ? <TooltipHost /> : null}
      {host ? (
        <HoverCardHost>
          <Canvas {...next} />
        </HoverCardHost>
      ) : (
        <Canvas {...next} />
      )}
    </>
  );
  const view = render(tree(props));
  const update = (next: CanvasProps) => {
    view.rerender(tree(next));
  };

  return { ...view, update };
}

// ---- the browser, as far as the card needs it: popovers, the keyboard-visible and hover states, and the window's size ----

const realMatches = Element.prototype.matches;
const popover = new WeakSet<Element>();
const mouse = { pointerType: 'mouse' } as const;

beforeEach(() => {
  vi.useFakeTimers();
  HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
    popover.add(this);
    this.style.display = 'block';
  };

  HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
    popover.delete(this);
    this.style.display = '';
  };

  vi.spyOn(Element.prototype, 'matches').mockImplementation(function matches(
    this: Element,
    selector: string,
  ) {
    return selector === ':focus-visible'
      ? this === document.activeElement
      : selector === ':hover'
        ? false
        : realMatches.call(this, selector);
  });
  Object.defineProperty(document.documentElement, 'clientWidth', {
    configurable: true,
    value: 1440,
  });
  Object.defineProperty(document.documentElement, 'clientHeight', {
    configurable: true,
    value: 900,
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  Reflect.deleteProperty(document, 'visibilityState');
  Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
  Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
});

const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

/** The pointer reaches an element from outside the drawing. */
const reach = (element: Element, init: PointerEventInit = {}) => {
  fireEvent.pointerOver(element, { ...mouse, relatedTarget: document.body, ...init });
};

/** The pointer goes from one element to another, as a browser says it: out of the first, then over the second. */
const move = (from: Element, to: Element, init: PointerEventInit = {}) => {
  fireEvent.pointerOut(from, { ...mouse, relatedTarget: to });
  fireEvent.pointerOver(to, { ...mouse, relatedTarget: from, ...init });
};

const leave = (element: Element) => {
  fireEvent.pointerOut(element, { ...mouse, relatedTarget: document.body });
};

const byAttribute = <T extends Element>(name: string, id: string): T =>
  [...document.querySelectorAll<T>(`[${name}]`)].find(
    (element) => element.getAttribute(name) === id,
  )!;
const cardOf = (id: string) => byAttribute<HTMLElement>('data-ov-graph-node', id);
const strokeOf = (id: string) => byAttribute<SVGPathElement>('data-ov-graph-edge', id);
const marked = (name: string) =>
  [...document.querySelectorAll(`[${name}]`)].map((element) => element.getAttribute(name));
const anchor = (): HTMLElement => document.querySelector<HTMLElement>('[data-ov-card]')!;
const open = (): HTMLElement | null => screen.queryByRole('dialog');
const key = (name: string) => fireEvent.keyDown(document.body, { key: name });

const tooltip = (): HTMLElement => document.querySelector<HTMLElement>('[role="tooltip"]')!;
/** What the window's one polite live region says now: the only thing a card says aloud by itself. */
const region = (): HTMLElement =>
  document.querySelector<HTMLElement>('[aria-live="polite"][aria-atomic="true"]')!;
const said = (): string => region().textContent;
const place = (element: HTMLElement) => ({
  left: element.style.left,
  top: element.style.top,
  width: element.style.width,
  height: element.style.height,
});

describe('what the drawing offers to the pointer', () => {
  it('is a present original that a flow draws as itself, and a line of its own that is present and drawn', () => {
    const member: CanvasNode = {
      id: 'member',
      kind: 'unit',
      label: 'member',
      step: 1,
      state: 'present',
    };
    for (const form of ['card', 'pill', 'dot'] as const) {
      expect(canPreviewNode({ state: 'present', form, members: undefined })).toBe(true);
    }

    for (const form of ['stack', 'summary', undefined] as const) {
      expect(canPreviewNode({ state: 'present', form, members: undefined })).toBe(false);
    }

    for (const state of ['removed', 'last-seen', 'unavailable', 'group'] as const) {
      expect(canPreviewNode({ state, form: 'card', members: undefined })).toBe(false);
    }

    // A node that is only referred to, or that the caller may not read, is drawn as `unknown` and has a card that says what it is.
    expect(canPreviewNode({ state: 'unknown', form: 'card', members: undefined })).toBe(true);
    expect(canPreviewNode({ state: 'unknown', form: 'stack', members: undefined })).toBe(false);

    expect(canPreviewNode({ state: 'present', form: 'card', members: [member] })).toBe(false);
    expect(canPreviewEdge(uses, 'full')).toBe(true);
    expect(
      canPreviewEdge(edge('one', 'api', 'database', { path: { ...uses.path, count: 1 } }), 'full'),
    ).toBe(true);
    expect(
      canPreviewEdge(
        edge('merged', 'api', 'database', { path: { ...uses.path, count: 2 } }),
        'full',
      ),
    ).toBe(false);
    for (const state of ['removed', 'last-seen', 'unavailable'] as const) {
      expect(canPreviewEdge({ ...uses, state }, 'full')).toBe(false);
    }

    // The overview draws the spine alone: a line it does not draw has nothing to rest on.
    expect(canPreviewEdge(uses, 'overview')).toBe(false);
    expect(canPreviewEdge({ ...uses, spine: true }, 'overview')).toBe(true);
  });

  it('marks the cards and dots of present originals with their exact ids, and no stack, summary or node that is not there', () => {
    const member: CanvasNode = {
      id: 'member',
      kind: 'unit',
      label: 'member',
      step: 1,
      state: 'present',
    };
    const odd = node('worker/east "api"-7f9c: 1', 0, 300);
    const pill = node('pill', 300, 150, {
      form: 'pill',
      box: { x0: 250, y0: 139, x1: 350, y1: 161 },
    });
    const dot = node('dot', 300, 300, {
      form: 'dot',
      radius: 12,
      box: { x0: 230, y0: 280, x1: 370, y1: 320 },
    });
    const folded = [
      node('stack', -300, 0, { form: 'stack', state: 'group', members: [member] }),
      node('summary', -300, 150, { form: 'summary', state: 'group', members: [member] }),
      node('removed', -300, 300, { state: 'removed' }),
      node('seen', -600, 0, { state: 'last-seen' }),
      node('unknown', -600, 150, { state: 'unknown' }),
      node('unavailable', -600, 300, { state: 'unavailable' }),
    ];
    const scene = sceneOf([api, odd, pill, dot, ...folded], []);
    const { update } = mount({ scene });
    expect(marked('data-ov-graph-node').sort()).toEqual(
      ['api', 'dot', 'pill', 'unknown', odd.id].sort(),
    );
    update({ scene, nodeHover: false });
    expect(marked('data-ov-graph-node')).toEqual([]);
  });

  it('gives each present line of its own one stroke for the pointer, and draws the line itself once, with the stroke as its route', () => {
    const merged = edge('merged', 'api', 'cache', {
      path: {
        kind: 'straight',
        points: [
          { x: 0, y: 32 },
          { x: 0, y: 118 },
        ],
        count: 3,
      },
      labelAt: { x: 0, y: 75 },
    });
    const gone = edge('gone', 'database', 'cache', {
      state: 'removed',
      path: {
        kind: 'straight',
        points: [
          { x: 300, y: 32 },
          { x: 40, y: 140 },
        ],
      },
      labelAt: { x: 170, y: 86 },
    });
    const scene = sceneOf([api, database, cache], [uses, merged, gone]);
    const { container, update } = mount({ scene });
    expect(marked('data-ov-graph-edge')).toEqual(['uses']);
    const stroke = strokeOf('uses');
    const group = stroke.closest('g[data-ov-id="uses"]')!;
    expect(group.querySelectorAll('path[d]')).toHaveLength(1);
    expect(group.querySelector('use')?.getAttribute('href')).toBe(`#${stroke.id}`);
    for (const id of ['merged', 'gone']) {
      expect(document.querySelector(`g[data-ov-id="${id}"] > path[d]`)).not.toBeNull();
      expect(document.querySelector(`g[data-ov-id="${id}"] use`)).toBeNull();
    }

    // The camera scales the stroke with everything else, so its width in the scene keeps the reach of the geometry test on the screen.
    const reachOf = () => container.querySelector('svg')!.style.getPropertyValue('--_hit');
    expect(reachOf()).toBe(String(2 * EDGE_SLOP));
    update({ scene, viewport: { ...VIEW, k: 0.5 } });
    expect(reachOf()).toBe(String(4 * EDGE_SLOP));
    update({ scene, viewport: { ...VIEW, k: 4 } });
    expect(reachOf()).toBe(String((2 * EDGE_SLOP) / 4));
    update({ scene, edgeHover: false });
    expect(marked('data-ov-graph-edge')).toEqual([]);
    expect(reachOf()).toBe('');
    expect(document.querySelector('g[data-ov-id="uses"] > path[d]')).not.toBeNull();
    expect(document.querySelector('g[data-ov-id="uses"] use')).toBeNull();
  });
});

describe('a rest of the pointer on a node', () => {
  it('asks the caller for the exact original once, after 500 ms and not before, and draws what it gives', () => {
    const odd = node('worker/east "api"-7f9c: 1', 0, 300);
    const props = authority();
    mount({ scene: sceneOf([api, odd], []), ...props });
    reach(cardOf(odd.id));
    advance(499);
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    expect(open()).toBeNull();
    advance(1);
    expect(props.renderNodeHover.mock.calls).toEqual([[odd.id]]);
    expect(screen.getByRole('dialog', { name: `Details of ${odd.id}` }).textContent).toBe(
      `About ${odd.id}`,
    );
    expect(props.renderEdgeHover).not.toHaveBeenCalled();
    advance(5000);
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });

  it('hangs the card from the card it rests on, and says which item it is for', () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(500);
    expect(anchor().getAttribute('data-ov-card')).toBe('node:api');
    expect(place(anchor())).toEqual({
      left: '108px',
      top: '148px',
      width: '184px',
      height: '64px',
    });
    // The same item at another pose: the pose is the camera's, so the anchor follows the scene through it.
    leave(cardOf('api'));
    advance(120);
    update({ ...props, viewport: { x: 100, y: 80, k: 0.5 } });
    reach(cardOf('api'));
    advance(500);
    expect(place(anchor())).toEqual({ left: '54px', top: '64px', width: '92px', height: '32px' });
  });

  it('asks for none of the items it passes on the way, and for the one it comes to rest on', () => {
    const props = authority();
    mount(props);
    reach(cardOf('api'));
    advance(300);
    move(cardOf('api'), cardOf('database'));
    advance(300);
    move(cardOf('database'), cardOf('cache'));
    advance(499);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    advance(1);
    expect(props.renderNodeHover.mock.calls).toEqual([['cache']]);
    expect(screen.getByRole('dialog', { name: 'Details of cache' })).toBeTruthy();
  });

  it('moves between the parts of one card without starting again', () => {
    const props = authority();
    const named = node('api', 0, 0, { sublabel: 'East', fullSublabel: 'East' });
    mount({ ...props, scene: sceneOf([named, database], []) });
    const inner = cardOf('api').querySelector('span')!;
    reach(cardOf('api'));
    advance(300);
    move(cardOf('api'), inner);
    advance(200);
    expect(props.renderNodeHover.mock.calls).toEqual([['api']]);
  });

  it('never opens for a pointer that leaves first, and closes an open card after its grace', () => {
    const props = authority();
    mount(props);
    reach(cardOf('api'));
    advance(300);
    leave(cardOf('api'));
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    reach(cardOf('api'));
    advance(500);
    expect(open()).not.toBeNull();
    leave(cardOf('api'));
    advance(119);
    expect(open()).not.toBeNull();
    advance(1);
    expect(open()).toBeNull();
  });

  it('lets the pointer cross to the card and back to the item without closing the card or asking again', () => {
    const props = authority();
    mount(props);
    reach(cardOf('api'));
    advance(500);
    const dialog = screen.getByRole('dialog');
    move(cardOf('api'), dialog);
    advance(1000);
    expect(open()).toBe(dialog);
    move(dialog, cardOf('api'));
    advance(1000);
    expect(open()).toBe(dialog);
    expect(props.renderNodeHover.mock.calls).toEqual([['api']]);
    leave(cardOf('api'));
    advance(120);
    expect(open()).toBeNull();
  });

  it('is not started by a finger', () => {
    const props = authority();
    mount(props);
    fireEvent.pointerOver(cardOf('api'), { pointerType: 'touch' });
    advance(1000);
    expect(props.renderNodeHover).not.toHaveBeenCalled();
  });

  it('opens nothing for a node the caller has nothing to say about, and closes the card of the one before it', () => {
    const props = authority();
    const quiet = vi.fn((id: string) => (id === 'database' ? undefined : content(id)));
    mount({ ...props, renderNodeHover: quiet });
    reach(cardOf('api'));
    advance(500);
    expect(open()).not.toBeNull();
    move(cardOf('api'), cardOf('database'));
    expect(open()).toBeNull();
    advance(1000);
    expect(open()).toBeNull();
    expect(quiet.mock.calls).toEqual([['api'], ['database']]);
  });
});

describe('a rest of the keyboard', () => {
  it('waits on the ring, so that moving it through several nodes asks only for the one it settles on', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(200);
    update({ ...props, focusedId: 'database' });
    advance(200);
    update({ ...props, focusedId: 'cache' });
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(props.renderNodeHover.mock.calls).toEqual([['cache']]);
    const dialog = screen.getByRole('dialog', { name: 'Details of cache' });
    expect(
      dialog.firstElementChild?.hasAttribute('aria-live'),
      'what the card holds is not announced as it changes',
    ).toBe(false);
    expect(said()).toBe('Details of cache');
    expect(place(anchor())).toEqual({
      left: '108px',
      top: '298px',
      width: '184px',
      height: '64px',
    });
  });

  it('says which card opened once, through the window’s live region, and neither the pointer nor a change of what it holds says it', async () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(500);
    expect(said(), 'a pointer is not told of a card it asked for').toBe('');
    leave(cardOf('api'));
    advance(120);

    update({ ...props, focusedId: 'database' });
    expect(said()).toBe('');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(region(), { childList: true, characterData: true, subtree: true });
    advance(500);
    expect(said()).toBe('Details of database');
    // The host draws again, as it does when what the card holds changes: the sentence is not said again.
    update({ ...props, focusedId: 'database' });
    update({ ...props, focusedId: 'database' });
    await Promise.resolve();
    expect(records).toHaveLength(1);
    observer.disconnect();

    update({ ...props, focusedId: undefined });
    advance(120);
    expect(said(), 'a closed card leaves nothing to hear').toBe('');
  });

  it('closes on Escape without the key reaching the canvas, and stays closed until the ring moves', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(500);
    expect(open()).not.toBeNull();
    expect(key('Escape')).toBe(false);
    expect(open()).toBeNull();
    advance(5000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);

    update({ ...props, focusedId: 'database' });
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();

    // A rest that has not opened yet is ended by Escape too.
    update({ ...props, focusedId: 'cache' });
    advance(300);
    key('Escape');
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover.mock.calls).toEqual([['api'], ['database']]);
  });

  it('closes when the ring goes away, after the grace that lets the pointer or the focus take the card over', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(500);
    update({ ...props, focusedId: undefined });
    advance(119);
    expect(open()).not.toBeNull();
    advance(1);
    expect(open()).toBeNull();
    update({ ...props, focusedId: 'api' });
    advance(200);
    update({ ...props, focusedId: undefined });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });

  it('goes on waiting when the pointer comes to the item the ring waits on, instead of starting again', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(300);
    reach(cardOf('api'));
    advance(199);
    expect(open()).toBeNull();
    advance(1);
    expect(props.renderNodeHover.mock.calls).toEqual([['api']]);
    expect(said(), 'the ring came first: the card is the keyboard’s').toBe('Details of api');
  });

  it('opens no card for what the picture does not show', () => {
    const props = authority();
    const { update } = mount(props);
    const away = { ...VIEW, x: -2000 };
    update({ ...props, viewport: away, focusedId: 'api' });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    // While the ring waits, the picture can come to it (a reveal): the wait starts again where the item is seen.
    update({ ...props, viewport: away, focusedId: 'database' });
    advance(300);
    update({ ...props, viewport: VIEW, focusedId: 'database' });
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
    expect(props.renderNodeHover.mock.calls).toEqual([['database']]);
  });

  it('is replaced by the pointer, and the pointer leaving takes nothing of the ring’s', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(500);
    reach(cardOf('database'));
    expect(open()).toBeNull();
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
    leave(cardOf('database'));
    advance(120);
    expect(open()).toBeNull();
  });
});

describe('a rest on a line', () => {
  it('asks for that exact connection where the pointer met its stroke, and for no node', () => {
    const props = authority();
    mount(props);
    reach(strokeOf('uses'), { clientX: 150, clientY: 90 });
    advance(500);
    expect(props.renderEdgeHover.mock.calls).toEqual([['uses']]);
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Details of uses' }).textContent).toBe('About uses');
    expect(anchor().getAttribute('data-ov-card')).toBe('edge:uses');
    expect(place(anchor())).toEqual({
      left: `${String(150 - EDGE_SLOP)}px`,
      top: `${String(90 - EDGE_SLOP)}px`,
      width: `${String(2 * EDGE_SLOP)}px`,
      height: `${String(2 * EDGE_SLOP)}px`,
    });
  });

  it('goes from a line to the card it ends on as it goes from item to item', () => {
    const props = authority();
    mount(props);
    reach(strokeOf('uses'));
    advance(500);
    move(strokeOf('uses'), cardOf('database'));
    expect(open()).toBeNull();
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
    expect(props.renderEdgeHover).toHaveBeenCalledTimes(1);
  });

  it('is reached by the keyboard with the line before the node the ring came from, hanging from its word', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(200);
    update({ ...props, focusedId: 'api', focusedEdgeId: 'uses' });
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(props.renderEdgeHover.mock.calls).toEqual([['uses']]);
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    expect(place(anchor())).toEqual({
      left: `${String(350 - EDGE_SLOP)}px`,
      top: `${String(180 - EDGE_SLOP)}px`,
      width: `${String(2 * EDGE_SLOP)}px`,
      height: `${String(2 * EDGE_SLOP)}px`,
    });
    // The ring goes back to the node: the line's card is replaced by the node's, after the same wait.
    update({ ...props, focusedId: 'api' });
    expect(open()).toBeNull();
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
  });

  it('never previews a merged line, a line that is not present or one the zoom does not draw', () => {
    const merged = edge('merged', 'api', 'cache', {
      path: {
        kind: 'straight',
        points: [
          { x: 0, y: 32 },
          { x: 0, y: 118 },
        ],
        count: 3,
      },
      labelAt: { x: 0, y: 75 },
    });
    const gone = edge('gone', 'database', 'cache', {
      state: 'removed',
      labelAt: { x: 170, y: 86 },
    });
    const props = authority();
    const scene = sceneOf([api, database, cache], [uses, merged, gone]);
    const { update } = mount({ ...props, scene });
    for (const id of ['merged', 'gone']) {
      update({ ...props, scene, focusedId: 'api', focusedEdgeId: id });
      advance(1000);
      expect(open()).toBeNull();
    }

    update({ ...props, scene, zoom: 'overview', focusedId: 'api', focusedEdgeId: 'uses' });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderEdgeHover).not.toHaveBeenCalled();
  });
});

describe('a part of a card that has a tip of its own', () => {
  const chip = {
    id: 'cpu',
    text: 'CPU at 93 percent of its limit',
    tip: 'Over the alert at 90 percent',
    tone: 'warning',
  } as const;
  const whole = 'checkout-reconciler-preview-4x7b2';

  it('is the tooltip’s: a chip says its full text, and the card opens where the pointer rests elsewhere on the same card', () => {
    const props = authority();
    mount(
      { ...props, scene: sceneOf([node('api', 0, 0, { chips: [chip] }), database], []) },
      { tips: true },
    );
    const part = cardOf('api').querySelector('[data-ov-part="chip"]')!;
    reach(part);
    advance(500);
    expect(tooltip().textContent).toBe(chipLabel(chip));
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    move(part, cardOf('api'));
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
    expect(tooltip().textContent).toBe('');
  });

  it('is the tooltip’s too when the pointer comes to it from the card, and the open card goes', () => {
    const props = authority();
    mount(
      { ...props, scene: sceneOf([node('api', 0, 0, { chips: [chip] }), database], []) },
      { tips: true },
    );
    const part = cardOf('api').querySelector('[data-ov-part="chip"]')!;
    reach(cardOf('api'));
    advance(500);
    expect(open()).not.toBeNull();
    move(cardOf('api'), part);
    advance(120);
    expect(open()).toBeNull();
    advance(500);
    expect(tooltip().textContent).toBe(chipLabel(chip));
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });

  it('is the card’s for a name that is cut, whole or cut: the card is titled with the full name', () => {
    const props = authority();
    mount(
      {
        ...props,
        scene: sceneOf([node('api', 0, 0, { label: whole, fullLabel: whole }), database], []),
      },
      { tips: true },
    );
    const name = cardOf('api').querySelector<HTMLElement>('[data-ov-name], [data-ov-clip]')!;
    // The stylesheet measures the cut with the full name it draws from this attribute, so it stays where the tip goes.
    expect([name.getAttribute('data-ov-full'), name.hasAttribute('data-ov-clip')]).toEqual([
      whole,
      false,
    ]);
    Object.defineProperties(name, {
      scrollWidth: { configurable: true, value: 320 },
      clientWidth: { configurable: true, value: 140 },
    });
    name.style.overflow = 'hidden';
    reach(name);
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
    expect(tooltip().textContent).toBe('');
  });

  it('is the card’s for a name the scene already cut, and says the full name where the caller has nothing to say', () => {
    const shortened = sceneOf(
      [node('api', 0, 0, { label: 'checkout-…-4x7b2', fullLabel: whole }), database],
      [],
    );
    const props = authority();
    const { unmount } = mount({ ...props, scene: shortened }, { tips: true });
    reach(cardOf('api').querySelector('[data-ov-name], [data-ov-clip]')!);
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
    expect(tooltip().textContent).toBe('');
    unmount();

    mount({ ...props, renderNodeHover: vi.fn(() => undefined), scene: shortened }, { tips: true });
    reach(cardOf('api').querySelector('[data-ov-name], [data-ov-clip]')!);
    advance(500);
    expect(screen.getByRole('dialog', { name: whole })).toBeTruthy();
  });

  it('is the tooltip’s for a cut name where the canvas has no hover cards', () => {
    mount(
      {
        ...authority(),
        nodeHover: false,
        scene: sceneOf(
          [node('api', 0, 0, { label: 'checkout-…-4x7b2', fullLabel: whole }), database],
          [],
        ),
      },
      { tips: true },
    );
    reach(document.querySelector('[data-ov-id="api"] [data-ov-clip]')!);
    advance(500);
    expect(tooltip().textContent).toBe(whole);
    expect(open()).toBeNull();
  });
});

describe('what ends a rest', () => {
  it('is a wheel turn or a pinch over the drawing', () => {
    const props = authority();
    const { container } = mount(props);
    const canvas = container.querySelector('[data-testid="canvas"]')!;
    reach(cardOf('api'));
    advance(300);
    fireEvent.wheel(canvas, { deltaY: -10 });
    advance(1000);
    expect(open()).toBeNull();

    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    fireEvent(canvas, new Event('gesturestart', { bubbles: true }));
    expect(open()).toBeNull();
    expect(props.renderNodeHover.mock.calls).toEqual([['database']]);
  });

  it('is a press: it passes to the canvas whole, the host takes the card down, and the same rest does not bring it back', () => {
    const onPointerDown = vi.fn();
    const props = authority();
    mount({ ...props, onPointerDown });
    reach(cardOf('api'));
    advance(300);
    expect(fireEvent.pointerDown(cardOf('api'), { ...mouse, button: 0 })).toBe(true);
    expect(onPointerDown).toHaveBeenCalledTimes(1);
    advance(1000);
    expect(open()).toBeNull();

    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    fireEvent.pointerDown(cardOf('database'), { ...mouse, button: 0 });
    expect(open()).toBeNull();
    advance(5000);
    expect(open()).toBeNull();
    // Going away and coming back is a new rest.
    leave(cardOf('database'));
    reach(cardOf('database'));
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
  });

  it('is a change of the pose under the pointer, waiting or open, and the next rest is a new one', () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(300);
    update({ ...props, viewport: { ...VIEW, x: VIEW.x + 40 } });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    reach(cardOf('api'));
    advance(500);
    expect(open()).not.toBeNull();
    update({ ...props, viewport: { ...VIEW, x: VIEW.x + 80 } });
    expect(open()).toBeNull();
    advance(1000);
    expect(open()).toBeNull();
    reach(cardOf('database'));
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
  });

  it('is a change of the pose under a pointer that rests on a line, which is not in the line’s box', () => {
    const props = authority();
    const { update } = mount(props);
    reach(strokeOf('uses'), { clientX: 150, clientY: 90 });
    advance(300);
    update({ ...props, viewport: { ...VIEW, k: 2 } });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderEdgeHover).not.toHaveBeenCalled();
  });

  it('is a change of the pose under the ring, which waits again where the picture came to rest, as long as something waited or showed', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(300);
    update({ ...props, focusedId: 'api', viewport: { ...VIEW, x: VIEW.x + 40 } });
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
    expect(place(anchor())).toEqual({
      left: '148px',
      top: '148px',
      width: '184px',
      height: '64px',
    });

    // An open card closes when the picture moves under it, and comes back where the ring is.
    update({ ...props, focusedId: 'api', viewport: { ...VIEW, x: VIEW.x + 80 } });
    expect(open()).toBeNull();
    advance(500);
    expect(place(anchor())).toEqual({
      left: '188px',
      top: '148px',
      width: '184px',
      height: '64px',
    });
    expect(open()).not.toBeNull();

    // What Escape dismissed is not brought back by the picture moving.
    key('Escape');
    update({ ...props, focusedId: 'api', viewport: { ...VIEW, x: VIEW.x + 120 } });
    advance(5000);
    expect(open()).toBeNull();
  });

  it('is not brought back by a picture that moves after the host closed the card on its own', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api' });
    advance(500);
    expect(open()).not.toBeNull();
    act(() => {
      window.dispatchEvent(new Event('resize'));
    });
    expect(open()).toBeNull();
    update({ ...props, focusedId: 'api', viewport: { ...VIEW, x: VIEW.x + 40 } });
    advance(5000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });

  it('is the item leaving the scene, or no longer being a present original', () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(300);
    update({ ...props, scene: sceneOf([database, cache], [uses]) });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    update({ ...props, scene: all });
    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    update({ ...props, scene: sceneOf([api, { ...database, state: 'removed' }, cache], [uses]) });
    expect(open()).toBeNull();

    update({ ...props, scene: all, focusedId: 'cache' });
    advance(500);
    expect(open()).not.toBeNull();
    update({ ...props, scene: sceneOf([api, database], [uses]), focusedId: 'cache' });
    expect(open()).toBeNull();
  });

  it('is not an update that only repaints the item: the card stays and nothing is asked again', () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(500);
    const dialog = open();
    expect(dialog).not.toBeNull();
    update({
      ...props,
      scene: sceneOf(
        [{ ...api, activity: 'healthy' }, database, cache],
        [{ ...uses, dimmed: true }],
      ),
    });
    advance(1000);
    expect(open()).toBe(dialog);
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });

  it('is a line that the zoom stops drawing', () => {
    const props = authority();
    const { update } = mount(props);
    update({ ...props, focusedId: 'api', focusedEdgeId: 'uses' });
    advance(500);
    expect(open()).not.toBeNull();
    update({ ...props, focusedId: 'api', focusedEdgeId: 'uses', zoom: 'overview' });
    expect(open()).toBeNull();
  });

  it('is another authority, waiting or open: a new function is not the one that was asked', () => {
    const props = authority();
    const { update } = mount(props);
    reach(cardOf('api'));
    advance(300);
    const next = authority();
    update(next);
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    expect(next.renderNodeHover).not.toHaveBeenCalled();

    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    update(authority());
    expect(open()).toBeNull();

    const stable = authority();
    update(stable);
    reach(cardOf('cache'));
    advance(500);
    const dialog = open();
    update({ ...stable });
    expect(open()).toBe(dialog);
  });

  it('is the page being hidden', () => {
    const props = authority();
    mount(props);
    reach(cardOf('api'));
    advance(300);
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();
    Reflect.deleteProperty(document, 'visibilityState');

    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(open()).toBeNull();
  });

  it('is the drawing being kept alive but hidden, and the next rest is a new one', () => {
    const props = authority();
    const tree = (visible: boolean) => (
      <HoverCardHost>
        <Activity mode={visible ? 'visible' : 'hidden'}>
          <Canvas {...props} />
        </Activity>
      </HoverCardHost>
    );
    const view = render(tree(true));
    reach(cardOf('api'));
    advance(300);
    view.rerender(tree(false));
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    view.rerender(tree(true));
    reach(cardOf('database'));
    advance(500);
    expect(open()).not.toBeNull();
    view.rerender(tree(false));
    expect(open()).toBeNull();
  });

  it('is the drawing going away, with a card waiting or showing', () => {
    const props = authority();
    const view = render(
      <HoverCardHost>
        <Canvas {...props} />
      </HoverCardHost>,
    );
    reach(cardOf('api'));
    advance(300);
    view.rerender(<HoverCardHost />);
    advance(1000);
    expect(open()).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();

    view.rerender(
      <HoverCardHost>
        <Canvas {...props} />
      </HoverCardHost>,
    );
    reach(cardOf('api'));
    advance(500);
    expect(open()).not.toBeNull();
    view.rerender(<HoverCardHost />);
    expect(open()).toBeNull();
  });
});

describe('for an engine that draws the graph', () => {
  it('follows what the part’s geometry says is under the pointer, and no event of the drawing', () => {
    const props = authority();
    const { update } = mount({ ...props, engine: true });
    reach(cardOf('api'));
    advance(1000);
    expect(open()).toBeNull();

    update({ ...props, engine: true, hovered: { kind: 'node', id: 'api' } });
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(props.renderNodeHover.mock.calls).toEqual([['api']]);
    expect(place(anchor())).toEqual({
      left: '108px',
      top: '148px',
      width: '184px',
      height: '64px',
    });

    // A line is anchored at its word, as for the keyboard, since an engine has no point of the stroke to give.
    update({ ...props, engine: true, hovered: { kind: 'edge', id: 'uses' } });
    expect(open()).toBeNull();
    advance(500);
    expect(props.renderEdgeHover.mock.calls).toEqual([['uses']]);
    expect(place(anchor()).left).toBe(`${String(350 - EDGE_SLOP)}px`);

    update({ ...props, engine: true, hovered: undefined });
    advance(120);
    expect(open()).toBeNull();
  });

  it('does not take a pill, a docked original or what the scene does not hold for a node', () => {
    const props = authority();
    const { update } = mount({ ...props, engine: true });
    for (const hovered of [
      { kind: 'pill', id: 'api' },
      { kind: 'dock-more', id: 'api' },
      { kind: 'node', id: 'leaf-of-api' },
      { kind: 'edge', id: 'nowhere' },
    ] as const) {
      update({ ...props, engine: true, hovered });
      advance(1000);
      expect(open()).toBeNull();
    }

    expect(props.renderNodeHover).not.toHaveBeenCalled();
    expect(props.renderEdgeHover).not.toHaveBeenCalled();
  });

  it('goes back to the drawing’s own events when the engine fails, with nothing of the engine’s rest left', () => {
    const props = authority();
    const { update } = mount({ ...props, engine: true });
    update({ ...props, engine: true, hovered: { kind: 'node', id: 'api' } });
    advance(500);
    expect(open()).not.toBeNull();
    update({ ...props, engine: false, hovered: { kind: 'node', id: 'api' } });
    expect(open()).toBeNull();
    reach(cardOf('database'));
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of database' })).toBeTruthy();
  });
});

describe('how it sits in the window', () => {
  it('binds nothing per item: a drawing of two hundred cards adds no listener', () => {
    const props = authority();
    const { update } = mount(props);
    const add = vi.spyOn(EventTarget.prototype, 'addEventListener');
    const many = sceneOf(
      Array.from({ length: 200 }, (_, index) =>
        node(`worker-${String(index)}`, (index % 20) * 200, Math.floor(index / 20) * 100),
      ),
      [],
    );
    update({ ...props, scene: many });
    // The cards past the first slice mount in later tasks; none of those binds anything either.
    advance(1000);
    expect(document.querySelectorAll('[data-ov-graph-node]')).toHaveLength(200);
    expect(add).not.toHaveBeenCalled();
  });

  it('leaves the pointer to the canvas: a press on a card or a stroke reaches it whole, and the anchor is one empty element that takes no tab stop', () => {
    const onPointerDown = vi.fn();
    const props = authority();
    const { container } = mount({ ...props, onPointerDown });
    for (const target of [cardOf('api'), strokeOf('uses')]) {
      expect(fireEvent.pointerDown(target, { ...mouse, button: 0 })).toBe(true);
      expect(fireEvent.pointerMove(target, mouse)).toBe(true);
    }

    expect(onPointerDown).toHaveBeenCalledTimes(2);
    const element = container.querySelector('[data-testid="canvas"]')!.lastElementChild!;
    expect(element.matches('span')).toBe(true);
    expect([
      element.childElementCount,
      element.textContent,
      element.getAttribute('role'),
      element.getAttribute('tabindex'),
    ]).toEqual([0, '', null, null]);
    expect(screen.queryAllByRole('button')).toEqual([]);
  });

  it('is silent without a HoverCardHost: no card, no anchor, and nothing asked', () => {
    const props = authority();
    const { update } = mount(props, { host: false });
    reach(cardOf('api'));
    update({ ...props, focusedId: 'database' });
    advance(1000);
    expect(open()).toBeNull();
    expect(document.querySelector('[data-ov-card]')).toBeNull();
    expect(props.renderNodeHover).not.toHaveBeenCalled();
  });

  it('works when its effects run twice, as in a strict tree', () => {
    const props = authority();
    render(
      <StrictMode>
        <HoverCardHost>
          <Canvas {...props} />
        </HoverCardHost>
      </StrictMode>,
    );
    reach(cardOf('api'));
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();
    expect(props.renderNodeHover.mock.calls).toEqual([['api']]);
  });

  it('leaves the other triggers of the window as they were: the next card replaces an open one at once, while a rest in the drawing waits the whole delay', () => {
    const props = authority();
    render(
      <HoverCardHost render={(id) => ({ label: `Plain ${id}`, content: <p>{id}</p> })}>
        <button type="button" {...hoverCard('one')}>
          One
        </button>
        <button type="button" {...hoverCard('two')}>
          Two
        </button>
        <Canvas {...props} />
      </HoverCardHost>,
    );
    const one = screen.getByRole('button', { name: 'One' });
    const two = screen.getByRole('button', { name: 'Two' });
    reach(one);
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Plain one' })).toBeTruthy();
    move(one, two);
    expect(screen.getByRole('dialog', { name: 'Plain two' })).toBeTruthy();

    move(two, cardOf('api'));
    expect(open()).toBeNull();
    advance(499);
    expect(open()).toBeNull();
    advance(1);
    expect(screen.getByRole('dialog', { name: 'Details of api' })).toBeTruthy();

    move(cardOf('api'), one);
    expect(screen.getByRole('dialog', { name: 'Plain one' })).toBeTruthy();
    expect(props.renderNodeHover).toHaveBeenCalledTimes(1);
  });
});

describe('in a GraphCanvas', () => {
  const FLOW = {
    state: 'ready',
    layout: 'flow',
    label: 'Worker topology',
    centreId: 'primary',
    viewport: { x: 200, y: 180, k: 1 },
    kinds: { unit: { label: 'Worker', hue: 'blue', glyph: 'box' } },
    nouns: { node: { noun: 'worker', plural: 'workers' }, edge: { noun: 'link', plural: 'links' } },
  } as const satisfies Omit<GraphCanvasReady, 'nodes' | 'edges' | 'onSelect'> & {
    readonly label: string;
  };
  const unit = (id: string, label: string): CanvasNode => ({
    id,
    label,
    kind: 'unit',
    step: 1,
    state: 'present',
  });
  const primary = unit('primary', 'Primary worker');
  const receiver = unit('receiver', 'Receiving worker');
  const pipe: CanvasEdge = {
    id: 'delivery-route',
    from: primary.id,
    to: receiver.id,
    label: 'feeds',
    state: 'present',
    role: 'flow',
  };
  const props = () => ({
    ...FLOW,
    nodes: [primary, receiver],
    edges: [pipe],
    onSelect: vi.fn(),
    ...authority(),
  });
  const canvas = () => screen.getByRole('group', { name: FLOW.label });
  const press = (target: Element) => {
    fireEvent.pointerDown(target, {
      clientX: 5,
      clientY: 5,
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
    });
    fireEvent.pointerUp(target, {
      clientX: 5,
      clientY: 5,
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
    });
  };

  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
  });

  it('keeps the card of the ring when a click takes the focus into it, gives the focus back to the canvas when Escape closes it, and does not open it again for the focus that came back', () => {
    const unfold = (id: string) => ({
      label: `Details of ${id}`,
      content: <button type="button">Unfold</button>,
    });
    const input = { ...props(), renderNodeHover: vi.fn(unfold), renderEdgeHover: vi.fn(unfold) };
    render(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    act(() => {
      canvas().focus();
    });
    advance(500);
    const card = screen.getByRole('dialog', { name: 'Details of primary' });
    // A click on the card gives its button the focus and takes it from the canvas, whose ring goes away: the card is the person's now.
    act(() => {
      within(card).getByRole('button', { name: 'Unfold' }).focus();
    });
    advance(1000);
    expect(open()).toBe(card);

    fireEvent.keyDown(within(card).getByRole('button', { name: 'Unfold' }), { key: 'Escape' });
    expect(open()).toBeNull();
    expect(document.activeElement, 'the focus goes back to what the card is of').toBe(canvas());
    // The ring is on the same item again. That is no request for its card: the person has just closed it.
    advance(5000);
    expect(open()).toBeNull();
    expect(input.renderNodeHover.mock.calls.filter(([id]) => id === 'primary')).toHaveLength(1);

    // Leaving the item and coming back to it is a new rest, and so is the ring going to another item.
    act(() => {
      canvas().blur();
    });
    act(() => {
      canvas().focus();
    });
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of primary' })).toBeTruthy();
    fireEvent.keyDown(canvas(), { key: 'ArrowRight' });
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of receiver' })).toBeTruthy();
  });

  it('closes the card on the first Escape and leaves the selection to the second', () => {
    const input = { ...props(), selectedId: primary.id };
    render(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    act(() => {
      canvas().focus();
    });
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of primary' })).toBeTruthy();
    expect(fireEvent.keyDown(canvas(), { key: 'Escape' })).toBe(false);
    expect(open()).toBeNull();
    expect(input.onSelect).not.toHaveBeenCalled();
    fireEvent.keyDown(canvas(), { key: 'Escape' });
    expect(input.onSelect).toHaveBeenCalledExactlyOnceWith(undefined);
  });

  it('reaches a line of a graph that cannot select lines, by pointer and by C, and C and Enter select nothing', () => {
    const input = props();
    render(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    reach(strokeOf(pipe.id));
    advance(500);
    expect(screen.getByRole('dialog', { name: `Details of ${pipe.id}` })).toBeTruthy();
    leave(strokeOf(pipe.id));
    advance(120);
    expect(open()).toBeNull();

    act(() => {
      canvas().focus();
    });
    fireEvent.keyDown(canvas(), { key: 'c' });
    advance(500);
    expect(screen.getByRole('dialog', { name: `Details of ${pipe.id}` })).toBeTruthy();
    fireEvent.keyDown(canvas(), { key: 'Enter' });
    expect(input.onSelect).not.toHaveBeenCalled();
    expect(input.renderEdgeHover.mock.calls.every(([id]) => id === pipe.id)).toBe(true);
    expect(document.querySelector('[data-ov-picked="true"]')).toBeNull();
  });

  it('still selects the line a press lands on, from any point of its stroke', () => {
    const onSelectEdge = vi.fn();
    render(
      <HoverCardHost>
        <GraphCanvas {...props()} onSelectEdge={onSelectEdge} />
      </HoverCardHost>,
    );
    press(strokeOf(pipe.id));
    expect(onSelectEdge).toHaveBeenLastCalledWith(pipe.id);
  });

  it('asks for the ids that the caller’s own handlers are given, so that a card and an inspector speak of the same original', () => {
    const onSelectEdge = vi.fn();
    const input = { ...props(), onSelectEdge };
    render(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    press(cardOf('receiver'));
    expect(input.onSelect).toHaveBeenLastCalledWith('receiver');
    reach(cardOf('receiver'));
    advance(500);
    expect(input.renderNodeHover.mock.calls).toEqual([['receiver']]);

    press(strokeOf(pipe.id));
    expect(onSelectEdge).toHaveBeenLastCalledWith(pipe.id);
    reach(strokeOf(pipe.id));
    advance(500);
    expect(input.renderEdgeHover.mock.calls).toEqual([[pipe.id]]);
  });

  it('marks nothing and asks nothing for rings, for a time in a gap, or in the list', () => {
    const input = props();
    const { rerender } = render(
      <HoverCardHost>
        <GraphCanvas {...input} time="gap" />
      </HoverCardHost>,
    );
    expect(document.querySelector('[data-ov-graph-node], [data-ov-graph-edge]')).toBeNull();
    rerender(
      <HoverCardHost>
        <GraphCanvas {...input} layout="rings" />
      </HoverCardHost>,
    );
    expect(document.querySelector('[data-ov-graph-node], [data-ov-graph-edge]')).toBeNull();

    rerender(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    reach(cardOf('receiver'));
    advance(500);
    expect(open()).not.toBeNull();
    rerender(
      <HoverCardHost>
        <GraphCanvas {...input} view="list" />
      </HoverCardHost>,
    );
    expect(open()).toBeNull();
    expect(input.renderNodeHover.mock.calls).toEqual([['receiver']]);
  });

  it('starts again for another time of the graph or another fit: the old card is another authority’s', () => {
    const input = props();
    const { rerender } = render(
      <HoverCardHost>
        <GraphCanvas {...input} />
      </HoverCardHost>,
    );
    reach(cardOf('receiver'));
    advance(500);
    expect(open()).not.toBeNull();
    rerender(
      <HoverCardHost>
        <GraphCanvas {...input} time="past" />
      </HoverCardHost>,
    );
    expect(open()).toBeNull();

    reach(cardOf('receiver'));
    advance(500);
    expect(open()).not.toBeNull();
    rerender(
      <HoverCardHost>
        <GraphCanvas {...input} time="past" fit="another" />
      </HoverCardHost>,
    );
    expect(open()).toBeNull();
  });

  describe('with an engine', () => {
    let report: GraphEngineReport | undefined;
    const frames: GraphEngineFrame[] = [];
    const engine = (input: 'part' | 'engine'): GraphEngine => ({
      name: 'test',
      input,
      mount: (host) => {
        report = host.report;
        return {
          render: (frame) => {
            frames.push(frame);
          },
          destroy: () => undefined,
        };
      },
    });

    it('takes what an engine that picks for itself reports, and the card goes when the engine says the pointer left', () => {
      const input = props();
      render(
        <HoverCardHost>
          <GraphCanvas {...input} engine={engine('engine')} />
        </HoverCardHost>,
      );
      act(() => {
        report?.hover(receiver.id);
      });
      advance(500);
      expect(screen.getByRole('dialog', { name: 'Details of receiver' })).toBeTruthy();
      expect(input.renderNodeHover.mock.calls).toEqual([['receiver']]);
      act(() => {
        report?.hover(undefined);
      });
      advance(120);
      expect(open()).toBeNull();
    });

    it('takes what the part’s own geometry finds under the pointer when the engine only draws, for a card and for a line', () => {
      frames.length = 0;
      const input = props();
      render(
        <HoverCardHost>
          <GraphCanvas {...input} engine={engine('part')} />
        </HoverCardHost>,
      );
      const scene = frames.at(-1)!.scene;
      const card = scene.nodes.find(({ id }) => id === receiver.id)!;
      const at = (x: number, y: number) => ({
        clientX: 200 + x,
        clientY: 180 + y,
        pointerId: 1,
        pointerType: 'mouse',
      });
      fireEvent.pointerMove(canvas(), at(card.x, card.y));
      advance(500);
      expect(screen.getByRole('dialog', { name: 'Details of receiver' })).toBeTruthy();

      const line = scene.edges.find(({ id }) => id === pipe.id)!;
      const middle = pathPoint(line.path, 0.5);
      fireEvent.pointerMove(canvas(), at(middle.x, middle.y));
      expect(open()).toBeNull();
      advance(500);
      expect(screen.getByRole('dialog', { name: `Details of ${pipe.id}` })).toBeTruthy();
      expect(input.renderEdgeHover.mock.calls).toEqual([[pipe.id]]);
    });
  });
});

describe('a second line that is cut', () => {
  it('is shown by the rest itself where the caller has no card for it', () => {
    vi.useFakeTimers();
    try {
      mount({
        scene: sceneOf(
          [node('api', 0, 0, { sublabel: 'a-long-place-name', fullSublabel: 'a-long-place-name' })],
          [],
        ),
        renderNodeHover: () => undefined,
      });
      const line = screen.getByText(/a-long-place-name/, { selector: '[data-ov-line]' });
      Object.defineProperties(line, { scrollWidth: { value: 300 }, clientWidth: { value: 100 } });
      fireEvent.pointerOver(line, { pointerType: 'mouse' });
      act(() => {
        vi.advanceTimersByTime(600);
      });
      expect(screen.getByRole('dialog').textContent).toContain('Worker · a-long-place-name');
    } finally {
      vi.useRealTimers();
    }
  });
});
