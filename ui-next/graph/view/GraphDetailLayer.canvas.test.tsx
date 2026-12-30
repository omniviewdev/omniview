import { GraphCanvas, HoverCardHost, MenuHost } from '@omniviewdev/kit';
import type { GraphExplanation, GraphNode } from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { GraphSnapshot } from '../core/model';
import {
  address,
  COMPLETE,
  edge,
  info,
  keyOf,
  neighbourhood,
  node,
  settle,
  world,
  type World,
} from '../testing';
import { deferred, type Deferred } from '../../testing/graphDouble';
import { CANVAS } from '../words';
import { GraphDetailLayer, LiveMeasures, useGraphDetail } from './GraphDetailLayer';

// The layer with the kit's own canvas under it: a rest of the pointer on a card or a line of a flow opens what the page says of it, and the cards in view are what the signals are asked about. The pointer, the clock and the geometry are the test's, as the kit's own tests have
// them (jsdom has no layout). The observer is replaced by a part that keeps what it was asked.

const asked = vi.hoisted(() => ({
  props: [] as Array<{
    readonly enabled: boolean;
    readonly subjects: ReadonlyArray<{ readonly id: string }>;
  }>,
}));
vi.mock('./GraphSignalObserver', () => ({
  GraphSignalObserver: (props: (typeof asked.props)[number]) => {
    asked.props.push(props);
    return null;
  },
}));

const START = 1_700_000_000_000;
const instant = (millis: number): string => String(millis * 1_000);
const CHECKOUT = [['region', 'checkout']] as const;
const CENTRE = keyOf(address('widgets', 'w1', CHECKOUT));
const CHILD = keyOf(address('sprockets', 's1'));
const STORED = { ...edge(0, 1, 'owns'), sense: 'forward', origin: 'stored' } as const;

const advance = (ms: number): void => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

const pointer = { pointerType: 'mouse' };
const hover = (target: Element): void => {
  fireEvent.pointerOver(target, pointer);
  advance(500);
};

// jsdom needs the browser's popover visibility and keyboard focus behaviour, as the kit's tests give it.
const popoverMethods = ['showPopover', 'hidePopover'] as const;
const popoverDescriptors = popoverMethods.map((method) =>
  Object.getOwnPropertyDescriptor(HTMLElement.prototype, method),
);
const matches = Element.prototype.matches;

beforeEach(() => {
  asked.props.length = 0;
  vi.useFakeTimers();
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
  vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, selector) {
    if (selector === ':focus-visible') {
      return this === document.activeElement;
    }

    return selector === ':hover' ? false : matches.call(this, selector);
  });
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
        this.style.display = '';
      },
    },
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  popoverMethods.forEach((method, index) => {
    const descriptor = popoverDescriptors[index];
    if (descriptor === undefined) {
      Reflect.deleteProperty(HTMLElement.prototype, method);
    } else {
      Object.defineProperty(HTMLElement.prototype, method, descriptor);
    }
  });
});

type Live = World & {
  readonly detach: () => void;
  readonly explained: ReadonlyArray<Deferred<GraphExplanation>>;
  readonly nodes: readonly GraphNode[];
};

/** A flow of live status that the host answered: the centre says a status, findings and the facts of the host, and owns one resource. */
async function live(explain = false): Promise<Live> {
  const explained: Array<Deferred<GraphExplanation>> = [];
  const made = world(
    explain
      ? {
          explain: () => {
            const call = deferred<GraphExplanation>();
            explained.push(call);
            return call;
          },
        }
      : {},
  );
  made.model.setProjection(undefined, false, 'flow');
  made.model.setLiveStatus(true);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await vi.advanceTimersByTimeAsync(0);
  await settle();
  const centre = Object.assign({}, node('widgets', 'w1', 0, 'live', CHECKOUT), {
    attributes: { status: 'Degraded', statusRole: 'attention', restarts: 3 },
    findings: { count: 2, severity: 'warning' },
  });
  const nodes: readonly GraphNode[] = [centre, node('sprockets', 's1', 1)];
  made.host.calls.neighbourhood[0]?.resolve({
    ...neighbourhood(nodes, [STORED]),
    settled: instant(START),
  });
  await settle();
  return { ...made, detach, explained, nodes };
}

function Canvas({ state }: { readonly state: GraphSnapshot }) {
  const detail = useGraphDetail();
  const { scene } = state;
  return scene === undefined ? null : (
    <GraphCanvas
      state="ready"
      layout="flow"
      label="Graph"
      nodes={scene.nodes}
      edges={scene.edges}
      kinds={scene.kinds}
      nouns={{ node: CANVAS.nodes, edge: CANVAS.edges }}
      {...detail}
      centreId={scene.centreId}
      viewport={{ x: 200, y: 180, k: 1 }}
      onSelect={vi.fn()}
      onSelectEdge={vi.fn()}
    />
  );
}

const draw = (made: Live, state = made.model.getSnapshot()) => (
  <HoverCardHost>
    <MenuHost>
      <GraphDetailLayer model={made.model} state={state} timeZone="UTC">
        <LiveMeasures valuesOn={state.valuesOn} />
        <Canvas state={state} />
      </GraphDetailLayer>
    </MenuHost>
  </HoverCardHost>
);

const graph = () => screen.getByRole('group', { name: 'Graph' });

it('opens what the page says of a resource when the pointer rests on its card, and closes it when the pointer leaves', async () => {
  const made = await live();
  render(draw(made));
  const card = within(graph()).getByRole('img', { name: /^w1\b/u });
  hover(card);

  const preview = screen.getByRole('dialog', { name: 'w1, details' });
  for (const said of ['Degraded', '2 findings · Warning', '3 restarts', 'Owns 1']) {
    expect(preview.textContent, said).toContain(said);
  }

  fireEvent.pointerOut(card, { ...pointer, relatedTarget: document.body });
  advance(120);
  expect(screen.queryByRole('dialog')).toBeNull();
  made.detach();
});

it('keeps the card open through a change of the picture, and says what the picture says after it', async () => {
  const made = await live();
  const view = render(draw(made));
  hover(within(graph()).getByRole('img', { name: /^w1\b/u }));
  expect(screen.getByRole('dialog', { name: 'w1, details' }).textContent).not.toContain('Review');

  const centre = Object.assign({}, node('widgets', 'w1', 0, 'live', CHECKOUT), {
    attributes: { status: 'Review required', statusRole: 'attention' },
  });
  // The card follows the model, so what the model does while it is open is done inside `act`, as any change of a store that is drawn.
  await act(async () => {
    made.advance(1_500);
    made.signal({ data: true });
    const changed = {
      ...neighbourhood([centre, node('sprockets', 's1', 1)], [STORED]),
      settled: instant(START + 2_000),
    };
    // The graph is read at the end of the gap, for the first page of its feed, and again for the change: both say what the picture says after it.
    made.host.calls.neighbourhood.at(-1)?.resolve(changed);
    await vi.advanceTimersByTimeAsync(0);
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(changed);
    await vi.advanceTimersByTimeAsync(0);
    await settle();
  });
  view.rerender(draw(made));
  expect(
    screen.getByRole('dialog', { name: 'w1, details' }).textContent,
    'the card follows the model it was opened over',
  ).toContain('Review required');
  view.unmount();
  made.detach();
});

it('opens the card of a line with its facts, and reads why it links its ends only when the disclosure opens', async () => {
  const made = await live(true);
  const view = render(draw(made));
  hover(graph().querySelector('path[data-ov-graph-edge]') ?? graph());
  const preview = screen.getByRole('dialog', { name: 'w1 owns s1, details' });
  for (const said of ['Strength', 'Sure', 'Source', 'Recorded', 'Direction', 'Forward']) {
    expect(preview.textContent, said).toContain(said);
  }

  expect(made.explained, 'nothing is read for a card that stays closed').toHaveLength(0);
  // The host takes a card down in the task after a click on one of its controls, unless the control only unfolds the card: that task has to run, on the clock the page has.
  vi.useRealTimers();
  fireEvent.click(within(preview).getByRole('button', { name: 'Why linked' }));
  expect(made.explained).toHaveLength(1);
  const task = Promise.withResolvers<void>();
  setTimeout(task.resolve, 0);
  await act(async () => {
    await task.promise;
  });
  expect(
    screen.getByRole('dialog', { name: 'w1 owns s1, details' }),
    'unfolding the explanation does not close the card',
  ).toBe(preview);
  await act(async () => {
    made.explained[0]?.resolve({
      related: true,
      nodes: [...made.nodes],
      edges: [{ ...STORED, label: '' }],
      coverage: COMPLETE,
      truncation: { truncated: false, causes: [] },
    });
    await Promise.resolve();
  });
  expect(
    within(screen.getByRole('dialog', { name: 'w1 owns s1, details' })).getByText(
      'Declared by a resource and recorded',
    ),
  ).toBeDefined();
  view.unmount();
  made.detach();
});

it('reports the cards in view to the layer, which asks the signals about them alone, and about none once the page is hidden', async () => {
  const made = await live();
  render(draw(made));
  expect(asked.props.at(-1)).toMatchObject({ enabled: false, subjects: [] });

  fireEvent.click(screen.getByRole('button', { name: 'Live measures: Off' }));
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'From catalog', hidden: true }));
  const latest = () => asked.props.at(-1);
  expect(latest()?.enabled).toBe(true);
  expect(
    latest()
      ?.subjects.map(({ id }) => id)
      .sort(),
  ).toEqual([CENTRE, CHILD].sort());

  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  expect(latest()?.subjects, 'a hidden page has no card in view').toEqual([]);
  made.detach();
});
