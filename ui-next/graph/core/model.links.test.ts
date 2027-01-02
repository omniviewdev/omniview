import { describe, expect, it } from 'vitest';
import { paramsOf } from '../route';
import { STATUS_LINE } from '../words';
import {
  address,
  COMPLETE,
  edge,
  farNode,
  keyEdge,
  neighbourhood,
  node,
  opened,
  PLUGIN,
  REQUEST,
  settle,
  type World,
} from '../testing';
import { MAX_NODES } from './model';
import { compareMarksOf, sayOf, statusLineOf } from './present';

// Which links the page asks the hub to cross. The page names a link mode only when the person chose one: an untouched page asks what it always did, and the hub's own default (the strong links) applies. The hub decides what is linked and what the window may read of it;
// the page asks, draws what comes back, and reads again when the choice changes.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const READ = neighbourhood(
  [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
  [edge(0, 1)],
);
const TARGET = { pluginID: PLUGIN, route: { connection: 'north' }, reference: { address: CENTRE } };
const EARLIER = '1699990000000000';

const SETTLED = '1700000000000000';

/** The read of the graph that is in flight or last asked: the page reads once more when its feed is first bound, so the test answers whichever is the latest. */
const latest = (made: World) => made.host.calls.neighbourhood.at(-1);

/** A page drawn from a read that is complete up to an instant, so that it follows the changes around its centre, with every read it started answered. */
async function followed(options: Parameters<typeof opened>[0] = {}) {
  const made = await opened(options);
  for (let answered = 0; answered < 2; answered += 1) {
    made.host.calls.neighbourhood[answered]?.resolve({ ...READ, settled: SETTLED });
    await settle();
  }

  return made;
}

/** The binding of the feed of the resource that is shown, apart from the feed of the connection. */
const feedOf = (made: World) =>
  made.bindings
    .held('changes')
    .find((binding) => typeof binding.request === 'object' && 'target' in binding.request);

describe('the links the page asks for', () => {
  it('names none on an untouched page: the hub’s default applies', async () => {
    const made = await opened();

    expect(made.model.getSnapshot().ui.links).toBe('strong');
    expect(made.host.calls.neighbourhood.map((call) => call.request)).toEqual([
      {
        target: TARGET,
        at: '',
        up: 2,
        down: 2,
        relationships: [],
        maxNodes: MAX_NODES,
        attributes: ['displayName'],
      },
    ]);
  });

  it.each(['off', 'all'] as const)(
    'asks for %s once it is chosen, in one read of the graph that ends the one before',
    async (mode) => {
      const made = await opened();
      made.model.setLinks(mode);

      expect(made.model.getSnapshot().ui.links).toBe(mode);
      expect(made.host.calls.neighbourhood).toHaveLength(2);
      expect(made.host.calls.neighbourhood[1]?.request).toEqual({
        target: TARGET,
        at: '',
        up: 2,
        down: 2,
        relationships: [],
        maxNodes: MAX_NODES,
        attributes: ['displayName'],
        links: mode,
      });
    },
  );

  it('reads once for each choice, none for the one it already holds, and leaves out the default when it is chosen again', async () => {
    const made = await followed();
    const before = made.host.calls.neighbourhood.length;
    made.model.setLinks('strong');
    expect(made.host.calls.neighbourhood, 'the choice that stands is no new read').toHaveLength(
      before,
    );

    made.model.setLinks('off');
    expect(made.host.calls.neighbourhood).toHaveLength(before + 1);
    expect(latest(made)?.request.links).toBe('off');
    made.model.setLinks('off');
    expect(made.host.calls.neighbourhood).toHaveLength(before + 1);

    made.model.setLinks('strong');
    expect(made.host.calls.neighbourhood).toHaveLength(before + 2);
    expect(latest(made)?.request).not.toHaveProperty('links');
  });

  it('is kept with the tab: a page opened on what the tab remembers asks for it, and one that remembers nothing sensible asks for the default', async () => {
    const first = await followed();
    first.model.setLinks('off');
    const kept = first.memory.read() as Record<string, unknown>;
    expect(kept.links).toBe('off');

    const restored = await opened({ memory: kept });
    expect(restored.model.getSnapshot().ui.links).toBe('off');
    expect(restored.host.calls.neighbourhood[0]?.request.links).toBe('off');

    const garbled = await opened({ memory: { ...kept, links: 'sometimes' } });
    expect(garbled.model.getSnapshot().ui.links).toBe('strong');
    expect(garbled.host.calls.neighbourhood[0]?.request).not.toHaveProperty('links');
  });

  it('is not the route’s: the choice writes nothing to it', async () => {
    const made = await followed();
    made.model.setLinks('all');

    expect(made.routes).toEqual([]);
    expect(paramsOf(REQUEST)).not.toHaveProperty('links');
  });

  it('is asked of the changes of the axis and of the neighbourhood that is bound, in the same mode', async () => {
    const made = await followed();
    made.model.setLinks('off');
    for (let answered = 0; answered < 2; answered += 1) {
      latest(made)?.resolve({ ...READ, settled: SETTLED });
      await settle();
    }

    expect(made.host.calls.changes.at(-1)?.request).toMatchObject({ target: TARGET, links: 'off' });
    expect(made.bindings.held('neighbourhood').map(({ request }) => request)).toMatchObject([
      { links: 'off' },
    ]);
  });

  it('is read by the host again for a change under the weak links, as under any other', async () => {
    const made = await followed();
    made.model.setLinks('all');
    for (let answered = 0; answered < 2; answered += 1) {
      latest(made)?.resolve({ ...READ, settled: SETTLED });
      await settle();
    }

    expect(made.bindings.held('neighbourhood').map(({ request }) => request)).toMatchObject([
      { links: 'all' },
    ]);
    const before = made.host.calls.neighbourhood.length;
    made.signal({ data: true });
    expect(made.host.calls.neighbourhood).toHaveLength(before + 1);
    expect(latest(made)?.request.links).toBe('all');
  });

  it('is asked at both times of a comparison and of the changes between them', async () => {
    const made = await opened({
      params: { ...paramsOf(REQUEST), at: EARLIER, compare: 'live' },
      memory: { links: 'all' },
    });

    expect(made.host.calls.neighbourhood.map((call) => call.request.links)).toEqual(['all', 'all']);
    expect(made.host.calls.changes.find((call) => call.request.limit === 0)?.request.links).toBe(
      'all',
    );
  });

  it('draws what the hub answered for the choice and nothing of the answer before it', async () => {
    const made = await followed();
    made.model.setLinks('off');
    latest(made)?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    await settle();

    expect(made.model.getSnapshot().scene?.nodes.map((drawn) => drawn.label)).toEqual(['w1']);
  });
});

describe('a resource that a link brought from another plugin', () => {
  const FAR = farNode('orbit', 'east', 'balancers', 'lb-1', 1);

  async function selected() {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(
      neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), FAR], [keyEdge(0, 1)]),
    );
    await settle();
    made.model.select({ kind: 'node', id: FAR.resource.addressKey });
    return made;
  }

  it('has its versions read from the connection that holds it, not from the one the page is about', async () => {
    const made = await selected();

    expect(made.host.calls.history.at(-1)?.request.target).toMatchObject({
      pluginID: 'orbit',
      route: { connection: 'east' },
      reference: { address: { id: 'lb-1' } },
    });
  });

  it('does not make the History view about a resource of another connection: the page keeps its own', async () => {
    const made = await selected();
    made.model.setView('history');

    expect(made.model.getSnapshot().request.resource).toEqual(CENTRE);
  });

  it('is no population of this connection: the axis asks what was observed of its own kinds only', async () => {
    const made = await selected();
    await settle();

    expect(made.host.calls.coverage.at(-1)?.request.units?.map((unit) => unit.type)).toEqual([
      'widgets',
    ]);
  });
});

describe('a choice of links, while a comparison and the axis are drawn', () => {
  const ROUTE = { ...paramsOf(REQUEST), at: EARLIER, compare: 'live' };
  const FAR_ONE = farNode('orbit', 'east', 'balancers', 'lb-1', 1);
  const BOTH = neighbourhood(
    [node('widgets', 'w1', 0, 'live', CHECKOUT), FAR_ONE],
    [keyEdge(0, 1)],
  );

  async function compared(): Promise<World> {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(BOTH);
    made.host.calls.neighbourhood[1]?.resolve(BOTH);
    made.host.calls.changes
      .find((call) => call.request.limit === 0)
      ?.resolve({
        nodes: [
          { kind: 'modified', at: '1699995000000000', atGap: '', resource: FAR_ONE.resource },
        ],
        edges: [],
        next: '',
        coverage: COMPLETE,
        truncation: { truncated: false, causes: [] },
      });
    await settle();
    return made;
  }

  it('reads both times and the changes between them once for it, in the mode', async () => {
    const made = await compared();
    const before = {
      hoods: made.host.calls.neighbourhood.length,
      changes: made.host.calls.changes.length,
    };
    made.model.setLinks('off');
    made.model.setLinks('off');

    expect(made.host.calls.neighbourhood).toHaveLength(before.hoods + 2);
    expect(made.host.calls.neighbourhood.slice(-2).map((call) => call.request.links)).toEqual([
      'off',
      'off',
    ]);
    expect(
      made.host.calls.changes.slice(before.changes).filter((call) => call.request.limit === 0),
    ).toHaveLength(1);
  });

  it('reads the versions of a changed resource of another connection from the connection that holds it', async () => {
    const made = await compared();
    made.model.select({ kind: 'node', id: FAR_ONE.resource.addressKey });
    await settle();

    expect(made.host.calls.history.at(-1)?.request.target).toMatchObject({
      pluginID: 'orbit',
      route: { connection: 'east' },
    });
  });

  it('reads the changes of the axis again once for it, from the start of the range', async () => {
    const made = await followed();
    made.host.calls.changes[0]?.resolve({
      nodes: [],
      edges: [],
      next: '',
      coverage: COMPLETE,
      truncation: { truncated: false, causes: [] },
      settled: SETTLED,
    });
    await settle();
    const before = made.host.calls.changes.filter((call) => call.request.limit !== 0).length;
    made.model.setLinks('all');
    made.model.setLinks('all');

    const axis = made.host.calls.changes.filter((call) => call.request.limit !== 0);
    expect(axis).toHaveLength(before + 1);
    expect(axis.at(-1)?.request).toMatchObject({ links: 'all', cursor: '' });
  });
});

describe('the status line of a read with links', () => {
  const marksOf = (made: World): readonly string[] => {
    const state = made.model.getSnapshot();
    return statusLineOf(state, sayOf('utc', 'UTC', state.now)).flatMap((item) =>
      'badge' in item ? [item.badge.label] : [],
    );
  };

  it('says by one mark that the links are not all known while the hub says a connection is still being listed, and names no connection', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve({
      ...READ,
      coverage: {
        ...COMPLETE,
        indexing: [
          { plugin: 'other', connection: 'east', type: 'gadgets', state: 'listing' },
          { plugin: 'other', connection: 'west', type: 'gadgets', state: 'cold' },
        ],
      },
    });
    await settle();

    expect(
      marksOf(made).filter((label) => label === STATUS_LINE.marks.linksIndexing.label),
    ).toHaveLength(1);
  });

  it('says nothing of the probable links being old while they are chosen: the hub tells a change that only they make, as it does of the sure ones', async () => {
    const made = await opened({ memory: { links: 'all' } });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();

    expect(marksOf(made)).not.toContain('Probable as read');
  });

  it('says nothing of it of a comparison that ends now either', async () => {
    const made = await opened({
      params: { ...paramsOf(REQUEST), at: EARLIER, compare: 'live' },
      memory: { links: 'all' },
    });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    made.host.calls.neighbourhood[1]?.resolve(READ);
    made.host.calls.changes
      .find((call) => call.request.limit === 0)
      ?.resolve({
        nodes: [],
        edges: [],
        next: '',
        coverage: COMPLETE,
        truncation: { truncated: false, causes: [] },
      });
    await settle();

    const state = made.model.getSnapshot();
    expect(
      compareMarksOf(state, sayOf('utc', 'UTC', state.now)).map((mark) => mark.label),
    ).not.toContain('Probable as read');
  });

  it('says nothing of it when the hub says every type is listed', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();

    expect(marksOf(made)).not.toContain(STATUS_LINE.marks.linksIndexing.label);
  });
});
