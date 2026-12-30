import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { sayOf } from '../core/present';
import { paramsOf } from '../route';
import {
  farNode,
  keyEdge,
  neighbourhood,
  node,
  opened,
  REQUEST,
  settle,
  stubNode,
  type World,
} from '../testing';
import { ComparePane } from './Compare';
import { edgeCard, nodeCard } from './GraphDetailLayer';
import { Inspector } from './Inspector';

// The parts of the page that draw what a link brought from another plugin, apart from the page: the card, the inspector of a relationship and of a stub, and the pane of a comparison. A stub is the kind and that it is not readable, and nothing else.

afterEach(cleanup);

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const READ = neighbourhood(
  [CENTRE, farNode('orbit', 'east', 'balancers', 'lb-1', 1), stubNode('vault', 'secrets', 1)],
  [keyEdge(0, 1), keyEdge(0, 2)],
);
const say = sayOf('utc', 'UTC', '1700000000000000');

const stubId = (made: World): string =>
  [...(made.model.getSnapshot().scene?.stubs.keys() ?? [])][0] ?? '';
const edgeToStub = (made: World): string =>
  [...(made.model.getSnapshot().scene?.edgeById.values() ?? [])].find(
    (line) => line.target === stubId(made),
  )?.id ?? '';

async function drawn(params = paramsOf(REQUEST)): Promise<World> {
  const made = await opened({ params });
  made.host.calls.neighbourhood[0]?.resolve(READ);
  made.host.calls.neighbourhood[1]?.resolve(READ);
  await settle();
  return made;
}

describe('the card of a resource a link reached', () => {
  it('says of a stub the kind and that it is not readable, and nothing else', async () => {
    const made = await drawn();
    const content = nodeCard(made.model, undefined)(stubId(made));

    expect(content?.label).toContain('secrets');
    render(<>{content?.content}</>);
    const card = document.querySelector<HTMLElement>('[data-graph-card="stub"]')!;
    expect(within(card).getAllByText(/secrets/iu).length).toBeGreaterThan(0);
    expect(within(card).getByRole('img', { name: 'Not readable' })).toBeDefined();
    expect(within(card).queryByRole('link')).toBeNull();
  });

  it('says of the line to a stub the kind, and that it is not readable, in its title', async () => {
    const made = await drawn();
    const content = edgeCard(made.model, undefined)(edgeToStub(made));

    expect(content?.label).toContain('not readable');
  });
});

describe('the inspector of what a link reached', () => {
  it('says of a stub the mark of its kind and that it is not readable, with no name, no link and no relationship', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: stubId(made) });
    render(<Inspector model={made.model} state={made.model.getSnapshot()} say={say} />);

    const panel = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(panel.getByRole('heading', { name: 'secrets' })).toBeDefined();
    expect(panel.getByRole('img', { name: 'Not readable' })).toBeDefined();
    expect(panel.queryByRole('link')).toBeNull();
    expect(panel.queryByRole('heading', { name: 'Relationships' })).toBeNull();
  });

  it('says of a relationship that ends at a stub, in its title and its rows, that the end is not readable', async () => {
    const made = await drawn();
    made.model.select({ kind: 'edge', id: edgeToStub(made) });
    render(<Inspector model={made.model} state={made.model.getSnapshot()} say={say} />);

    const panel = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(panel.getByRole('heading', { name: /secrets, not readable/u })).toBeDefined();
    expect(panel.getByText('secrets, not readable')).toBeDefined();
  });

  it('marks the stub in a relationship row of the resource it is reached from, beside its kind', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: CENTRE.resource.addressKey });
    render(<Inspector model={made.model} state={made.model.getSnapshot()} say={say} />);

    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('img', {
        name: 'Not readable',
      }),
    ).toBeDefined();
  });
});

describe('the pane of a comparison that holds a stub', () => {
  const ROUTE = { ...paramsOf(REQUEST), at: '1699990000000000', compare: 'live' };

  async function compared(): Promise<World> {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    made.host.calls.neighbourhood[1]?.resolve(READ);
    made.host.calls.changes
      .find((call) => call.request.limit === 0)
      ?.resolve({
        nodes: [],
        edges: [],
        next: '',
        coverage: READ.coverage,
        truncation: { truncated: false, causes: [] },
      });
    await settle();
    return made;
  }

  it('says of the stub the kind and that it is not readable, and of its line the kind it ends at', async () => {
    const made = await compared();
    made.model.select({ kind: 'node', id: stubId(made) });
    render(
      <ComparePane model={made.model} state={made.model.getSnapshot()} timeZone={undefined} />,
    );
    expect(screen.getByRole('img', { name: 'Not readable' })).toBeDefined();
    cleanup();

    made.model.select({ kind: 'edge', id: edgeToStub(made) });
    render(
      <ComparePane model={made.model} state={made.model.getSnapshot()} timeZone={undefined} />,
    );
    expect(screen.getByText('secrets, not readable')).toBeDefined();
  });
});
