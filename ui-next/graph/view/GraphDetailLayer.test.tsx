import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { sayOf } from '../core/present';
import { address, edge, info, keyOf, neighbourhood, node, settle, world } from '../testing';
import { GraphDetailLayer, LiveMeasures, nodeCard, useGraphDetail } from './GraphDetailLayer';
import { Inspector } from './Inspector';

// The layer that the canvas of Explore is drawn in: what a card says of a resource is what the inspector says of it, and the signals are asked about the cards in view and no others. The observer is replaced by a part that keeps what it was asked.

const asked = vi.hoisted(() => ({
  props: [] as Array<{
    readonly enabled: boolean;
    readonly measures: unknown;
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

beforeEach(() => {
  asked.props.length = 0;
});

afterEach(cleanup);

/** A flow of live status, read: the centre says a status since a minute and a half ago, its findings, and the facts the host says as chips. */
async function live() {
  const made = world();
  made.model.setProjection(undefined, false, 'flow');
  made.model.setLiveStatus(true);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  const centre = Object.assign({}, node('widgets', 'w1', 0, 'live', CHECKOUT), {
    attributes: {
      status: 'Degraded',
      statusRole: 'attention',
      statusSince: instant(START - 90_000),
      restarts: 3,
      readyReplicas: 1,
      desiredReplicas: 2,
      createdAt: START - 90_000,
    },
    findings: { count: 2, severity: 'warning' },
  });
  made.host.calls.neighbourhood[0]?.resolve({
    ...neighbourhood(
      [
        centre,
        node('assemblies', 'line-1', -1),
        node('sprockets', 's1', 1),
        node('sprockets', 's2', 1),
      ],
      [edge(1, 0, 'owns'), edge(0, 2, 'owns'), edge(0, 3, 'owns')],
    ),
    settled: instant(START),
  });
  await settle();
  return { ...made, detach };
}

const factsOf = (root: ParentNode): string | undefined =>
  root.querySelector('[data-graph-facts="node"]')?.textContent;

it('says in the card what the inspector says of the same resource: its status since when, its findings, its chips and its relationships by type', async () => {
  const made = await live();
  made.model.select({ kind: 'node', id: CENTRE });
  const state = made.model.getSnapshot();
  const inspector = render(
    <Inspector model={made.model} state={state} say={sayOf(state.ui.zone, 'UTC', state.now)} />,
  );
  const inspected = factsOf(inspector.container);
  inspector.unmount();

  const card = nodeCard(made.model, 'UTC')(CENTRE);
  expect(card?.label).toBe('w1, details');
  const shown = render(<>{card?.content}</>);
  expect(inspected).toBeDefined();
  expect(factsOf(shown.container), 'the same rows, in the same words').toBe(inspected);
  for (const said of [
    'Degraded',
    'since',
    '2 findings · Warning',
    '3 restarts',
    '1/2 ready',
    'Age 1 min',
    'Owned by 1',
    'Owns 2',
  ]) {
    expect(inspected, said).toContain(said);
  }

  expect(
    nodeCard(made.model, 'UTC')('not a resource'),
    'a resource the picture does not hold has no card',
  ).toBeUndefined();
  expect(
    shown.container.textContent,
    'the whole of where it is, which its card on the canvas may cut',
  ).toContain('checkout');
  // The card follows the model while it is open, so it is closed before the model lets go.
  shown.unmount();
  made.detach();
});

it('asks the signals about the cards in view and no others, and about none while no measure is chosen or the picture is not live', async () => {
  const made = await live();
  let report: ((ids: readonly string[]) => void) | undefined;
  function Probe() {
    report = useGraphDetail()?.onVisibleNodes;
    return null;
  }

  const draw = (state = made.model.getSnapshot()) => (
    <MenuHost>
      <GraphDetailLayer model={made.model} state={state} timeZone="UTC">
        <Probe />
        <LiveMeasures valuesOn={state.valuesOn} />
      </GraphDetailLayer>
    </MenuHost>
  );
  const { rerender } = render(draw());
  const latest = () => asked.props.at(-1);
  expect(made.model.getSnapshot().valuesOn).toBe(true);
  expect(latest()).toMatchObject({ enabled: false, subjects: [] });
  expect(
    report,
    'the canvas is asked to report nothing while no measure is chosen',
  ).toBeUndefined();

  fireEvent.click(screen.getByRole('button', { name: 'Live measures: Off' }));
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'From catalog', hidden: true }));
  expect(report).toBeTypeOf('function');
  act(() => {
    report?.([CENTRE, CHILD, 'not a card']);
  });
  expect(latest()?.enabled).toBe(true);
  expect(latest()?.measures).toBe('catalog');
  expect(
    latest()?.subjects.map(({ id }) => id),
    'a card that is in view, and no id that the picture does not hold',
  ).toEqual([CENTRE, CHILD]);

  made.model.setLiveStatus(false);
  await settle();
  rerender(draw());
  expect(made.model.getSnapshot().valuesOn).toBe(false);
  expect(latest()).toMatchObject({ enabled: false, subjects: [] });
  expect(
    screen.queryByRole('button', { name: /Live measures/ }),
    'and the choice is not offered',
  ).toBeNull();
  made.detach();
});
