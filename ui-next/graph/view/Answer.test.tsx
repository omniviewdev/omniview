import { MenuHost } from '@omniviewdev/kit';
import type { GraphStatementResult } from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { sayOf } from '../core/present';
import type { GraphModel } from '../core/model';
import {
  answerRows,
  CONNECTION,
  edge,
  info,
  neighbourhood,
  PLUGIN,
  settle,
  wireEdge,
  wireNode,
  world,
  type World,
} from '../testing';
import { Answer } from './Answer';
import { useResultLayout } from './Results';
import { StructureContext } from './useStructure';

const first = wireNode('widgets', 'one');
const second = wireNode('widgets', 'two');
const together = { nodes: [first, second], edges: [wireEdge(0, 1)] };
const links = answerRows(
  [['thing', 'any']],
  [[{ node: 0 }], [{ node: 1 }], [{ node: 1 }], [{ edge: 0 }]],
  { graph: together },
);
const alone = answerRows([['resource', 'node']], [[{ node: 0 }]], {
  graph: { nodes: [first], edges: [] },
});
const scalar = answerRows([['count', 'integer']], [[{ int: 1 }]]);

function Current({ model }: { readonly model: GraphModel }) {
  const state = useSyncExternalStore(model.subscribe, model.getSnapshot);
  const { view, sent, resultId } = state.query;
  const grid = useResultLayout(sent, resultId);
  return view.kind === 'ready' ? (
    <StructureContext.Provider value={{ model, state }}>
      <MenuHost>
        <Answer
          model={model}
          state={state}
          answer={view}
          say={sayOf('utc', undefined, state.now)}
          grid={grid}
          empty={null}
        />
      </MenuHost>
    </StructureContext.Provider>
  ) : null;
}

async function open(memory?: unknown) {
  const made = world({ params: { plugin: PLUGIN, connection: CONNECTION, view: 'query' }, memory });
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
  await settle();
  made.model.setStatement('MATCH (n) RETURN n');
  const { unmount } = render(<Current model={made.model} />);
  return {
    ...made,
    close() {
      unmount();
      detach();
    },
  };
}

async function run(made: World, result: GraphStatementResult) {
  await act(async () => {
    made.model.runStatement();
  });
  await act(async () => {
    made.host.calls.statement.at(-1)?.resolve(result);
    await settle();
  });
}

const option = (name: string) => screen.getByRole('radio', { name });
const choose = (name: string) => fireEvent.click(option(name));
const row = (index: number) =>
  screen.getByRole('checkbox', { name: `Select row ${String(index)}` });
async function drawing() {
  await screen.findByRole('group', { name: 'Graph status' });
  return document.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
}

beforeEach(() => {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(420);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(420);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the views of one statement answer', () => {
  it('keeps a precise row through Graph, shows a node picked on the canvas back in Table and clears both together', async () => {
    const made = await open();
    await run(made, links);
    expect(option('Result graph')).toBeChecked();
    const picture = await drawing();
    expect(option('Graph')).toBeChecked();
    fireEvent.keyDown(picture, { key: 'l' });
    expect(option('List')).toBeChecked();
    expect(option('Result graph')).toBeChecked();
    expect(screen.getByRole('table')).toHaveTextContent('one');
    choose('Graph');
    expect(await drawing()).toBeInTheDocument();
    choose('Table');
    fireEvent.click(row(3));
    choose('Result graph');
    const canvas = await drawing();
    expect(canvas.querySelector('g[data-ov-hue][data-ov-selected="true"]')).toHaveAttribute(
      'data-ov-id',
      second.resource.addressKey,
    );
    choose('Table');
    expect(row(2)).not.toBeChecked();
    expect(row(3)).toBeChecked();
    choose('Result graph');
    const graph = await drawing();
    fireEvent.keyDown(graph, { key: 'Home' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    choose('Table');
    expect(row(1)).toBeChecked();
    fireEvent.click(row(1));
    choose('Result graph');
    const cleared = await drawing();
    expect(cleared.querySelector('g[data-ov-selected="true"]')).toBeNull();
    fireEvent.keyDown(cleared, { key: 'c' });
    fireEvent.keyDown(cleared, { key: 'Enter' });
    choose('Table');
    expect(row(4)).toBeChecked();
    expect(made.host.calls.statement).toHaveLength(1);
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    made.close();
  });

  it('uses the paired run for Graph from Plan and never resubmits that statement', async () => {
    const made = await open();
    await run(made, links);
    const before = await drawing();
    fireEvent.keyDown(before, { key: 'Enter' });
    fireEvent.keyDown(before, { key: 'Enter' });
    await act(async () => {
      made.host.calls.neighbourhood[0].resolve(
        neighbourhood(
          [
            { resource: first.resource, unresolved: false, state: 'live', depth: 0 },
            {
              resource: wireNode('widgets', 'three').resource,
              unresolved: false,
              state: 'live',
              depth: 1,
            },
          ],
          [edge(0, 1)],
        ),
      );
      await settle();
    });
    choose('Plan');
    await act(async () => {
      made.host.calls.statement[1]?.resolve(
        answerRows([['operation', 'string']], [[{ string: 'Scan' }]]),
      );
      await settle();
    });
    expect(option('Plan')).toBeChecked();
    choose('Result graph');
    const back = await drawing();
    expect(back.querySelectorAll('g[data-ov-hue]')).toHaveLength(3);
    expect(back.querySelector('g[data-ov-hue][data-ov-selected="true"]')).toHaveAttribute(
      'data-ov-id',
      first.resource.addressKey,
    );
    expect(made.host.calls.statement.map(({ request }) => request.explain)).toEqual([false, true]);
    expect(made.host.calls.neighbourhood).toHaveLength(1);
    await run(made, links);
    const fresh = await drawing();
    expect(fresh.querySelectorAll('g[data-ov-hue]')).toHaveLength(2);
    expect(fresh.querySelector('g[data-ov-selected="true"]')).toBeNull();
    made.close();
  });

  it('uses Table without edges, disables Graph without resources and restores the explicit choice only in its own tab', async () => {
    const made = await open();
    await run(made, alone);
    expect(option('Table')).toBeChecked();
    choose('Result graph');
    await drawing();
    await run(made, scalar);
    expect(option('Table')).toBeChecked();
    expect(option('Result graph')).toHaveAttribute('aria-disabled', 'true');
    expect(option('Result graph')).toHaveAccessibleDescription('No resources');
    made.close();

    const again = await open(made.memory.read());
    await run(again, alone);
    expect(option('Result graph')).toBeChecked();
    choose('Table');
    await run(again, links);
    expect(option('Table')).toBeChecked();
    again.close();

    const other = await open();
    await run(other, alone);
    expect(option('Table')).toBeChecked();
    other.close();
  });
});
