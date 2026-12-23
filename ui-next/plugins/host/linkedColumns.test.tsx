import { GraphQueryClient } from '@omniviewdev/runtime/api';
import type { GraphLinked, GraphLinkedRequest } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { useLinkedColumns } from './linkedColumns';
import type { WindowGraph } from './graphHost';

vi.mock('@omniviewdev/runtime/api', async (original) => ({ ...await original<Record<string, unknown>>(), GraphQueryClient: { Linked: vi.fn(), Catalog: vi.fn() } }));

const linked = vi.mocked(GraphQueryClient.Linked);
const catalog = vi.mocked(GraphQueryClient.Catalog);

type Row = { readonly name: string; readonly revision: string };
const ROUTE = { connection: 'east', authority: 'a1' };
const recordOf = (row: Row) => ({
  route: ROUTE,
  record: { reference: { address: { provider: 'acme', authority: 'a1', type: 'widgets', scope: [], id: row.name }, incarnation: `uid-${row.name}` }, sourceRevision: row.revision },
});
const rowsOf = (from: number, to: number, revision = '1'): readonly Row[] => Array.from({ length: to - from }, (_, i) => ({ name: `w${String(from + i)}`, revision }));
let weak = false;
const graph = { getSnapshot: () => ({ weakLinks: weak }) } as unknown as WindowGraph;

/** An answer of one gear to every root; `cold` says the gears are not indexed yet. */
const answer = (cold = false) => async (request: GraphLinkedRequest) => Promise.resolve({
  roots: (request.roots ?? []).map(() => (cold
    ? { found: true, nodes: [], edges: [], count: { n: 0, atLeast: true } }
    : { found: true, nodes: [{ resource: { reference: { address: { type: 'gears', id: 'gear-1' } } } }], edges: [], count: { n: 3, atLeast: false } })),
  coverage: { partial: cold, unobserved: [], ...(cold ? { indexing: [{ plugin: 'acme', connection: 'east', type: 'gears', state: 'cold' }] } : {}) },
  truncation: {},
} as unknown as GraphLinked);

const reads = (implementation: (request: GraphLinkedRequest) => Promise<GraphLinked>) => {
  // The client's promise can be cancelled; nothing here cancels one.
  linked.mockImplementation(implementation as unknown as typeof GraphQueryClient.Linked);
};

function Harness({ rows }: { readonly rows: readonly Row[] }) {
  const columns = useLinkedColumns(graph, 'acme', 'east', recordOf as never, rows);
  const [column] = columns?.columns({ order: ['linked:gears'] }) ?? [];
  return (
    <>
      <ul>{rows.map((row) => <li key={row.name} data-testid={row.name}>{column?.cell(row)}</li>)}</ul>
      <output>{columns?.offered().map(({ id }) => id).join()}</output>
    </>
  );
}

const settle = async () => act(async () => {
  await vi.dynamicImportSettled(); await new Promise<void>((done) => {
    queueMicrotask(done); 
  }); 
});

beforeEach(() => {
  weak = false;
  reads(answer());
  catalog.mockResolvedValue({ linkedTypes: { state: 'listed', types: [{ pluginID: 'acme', type: 'gears', weak: false }, { pluginID: 'acme', type: 'cogs', weak: true }], truncated: false } } as never);
});
afterEach(() => {
  cleanup(); vi.clearAllMocks(); 
});

it('reads a page of 50 rows with one call, and the next page with one more', async () => {
  const view = render(<Harness rows={rowsOf(0, 50)} />);
  await settle();

  expect(linked).toHaveBeenCalledTimes(1);
  expect(linked.mock.calls[0]?.[0]).toMatchObject({ target: { pluginID: 'acme', route: ROUTE }, types: ['gears'], links: 'strong' });
  expect(linked.mock.calls[0]?.[0].roots).toHaveLength(50);
  expect(screen.getByTestId('w0').textContent).toBe('3 · gear-1');

  view.rerender(<Harness rows={rowsOf(0, 100)} />);
  await settle();

  expect(linked).toHaveBeenCalledTimes(2);
  expect(linked.mock.calls[1]?.[0].roots?.map((root) => root.address.id)).toEqual(rowsOf(50, 100).map((row) => row.name));
});

it('reads again only the row that changed', async () => {
  const view = render(<Harness rows={rowsOf(0, 3)} />);
  await settle();
  view.rerender(<Harness rows={[...rowsOf(0, 2), ...rowsOf(2, 3, '2')]} />);
  await settle();

  expect(linked).toHaveBeenCalledTimes(2);
  expect(linked.mock.calls[1]?.[0].roots?.map((root) => root.address.id)).toEqual(['w2']);
});

it('marks a link of a type that is not indexed yet, and never says none', async () => {
  reads(answer(true));
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(screen.getByTestId('w0').textContent).toBe('Indexing…');
});

it('says that a count is not known, and never zero, where the type is not recorded', async () => {
  reads(async (request) => Promise.resolve({
    roots: (request.roots ?? []).map(() => ({ found: true, nodes: [], edges: [], count: { n: 0, atLeast: true } })),
    coverage: { partial: true, unobserved: [] }, truncation: {},
  } as unknown as GraphLinked));
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Linked: gears: Not known.');
});

it.each([
  { setting: false, offered: 'linked:gears' },
  { setting: true, offered: 'linked:gears,linked:cogs' },
])('offers a type that only probable links join with those on alone ($setting)', async ({ setting, offered }) => {
  weak = setting;
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(catalog).toHaveBeenCalledTimes(1);
  expect(catalog.mock.calls[0]?.[0]).toEqual({ target: { pluginID: 'acme', route: ROUTE }, type: 'widgets' });
  expect(screen.getByRole('status').textContent).toBe(offered);
});

it('asks again when the columns are next offered, where the types were not all known', async () => {
  catalog.mockResolvedValueOnce({ linkedTypes: { state: 'notKnownYet', types: [], truncated: false } } as never);
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  await settle();

  expect(catalog).toHaveBeenCalledTimes(2);
  expect(screen.getByRole('status').textContent).toBe('linked:gears');
});

it('offers none for a type nothing links to', async () => {
  catalog.mockResolvedValue({ linkedTypes: { state: 'listed', types: [], truncated: false } } as never);
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(screen.getByRole('status').textContent).toBe('');
});
