import { describe, expect, it } from 'vitest';
import { createGraphHistoryFollower, GRAPH_WATCH_MAX_TARGETS } from '@omniviewdev/runtime/api';
import type { GraphHistoryEdge, GraphHistoryNeighbourhood, GraphHistoryNode, GraphWatchRequest } from '@omniviewdev/runtime/models';
import { createFollowerHost, type FollowerHost } from '../../testing/graphDouble';
import { address, connection, edge, keyOf, neighbourhood, node, opened, PLUGIN, resource, settle, type World } from '../testing';

// What a page that shows links makes the host watch. A link opens or closes when keys change at either end of it, and the host tells the window only of the connections its follower names: the page names its own connection, and the connections that the links
// of the graph it shows reach. These tests run the page over the window's real follower and a host that keeps every watch it is asked for, so what is checked is what the host is asked, and what the page does when the host nudges it.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const NEAR = node('sprockets', 's1', 1);

/** A resource of another connection, as a link of keys reaches it. */
const far = (plugin: string, key: string, depth = 1): GraphHistoryNode => {
  const id = `${plugin}-${key}`;
  return { ...node('gadgets', id, depth), resource: { ...resource('gadgets', id), pluginID: plugin, route: { connection: key } } };
};

/** A link that keys made, from one node of the answer to another. */
const linked = (source: number, target: number): GraphHistoryEdge => ({ ...edge(source, target, 'uses'), origin: 'keys', via: { kind: 'acme.serial', value: '', rule: 'uses a serial', strength: 'strong' } });

/** The neighbourhood of the centre with a resource of its own connection, and a link of keys to each of the resources that are given. */
const reaching = (...ends: readonly GraphHistoryNode[]) => neighbourhood([CENTRE, NEAR, ...ends], [edge(0, 1), ...ends.map((_, index) => linked(0, index + 2))]);

const named = (request: GraphWatchRequest | undefined): string[] => (request?.changes?.connections ?? []).map(({ pluginID, connection: key }) => `${pluginID}/${key}`);

/** The page, attached, with the answer of its first read of the graph given by `read`: the watch the host holds is the one of the answer. */
async function shown(host: FollowerHost, read = reaching(far('globex', 'east'), far('globex', 'west'))) {
  const made = await opened({ follower: host.follower });
  made.host.calls.neighbourhood[0]?.resolve(read);
  await settle();
  return made;
}

/** Answers the reads of the graph that are in flight with `answer`, and the ones they cause, until the page is idle: what the host told it while it was reading is read for as well. */
async function idle(made: World, answer: GraphHistoryNeighbourhood): Promise<void> {
  for (let turn = 0; turn < 5; turn += 1) {
    const before = made.host.calls.neighbourhood.length;
    made.host.calls.neighbourhood.at(-1)?.resolve(answer);
    await settle();
    if (made.host.calls.neighbourhood.length === before) {
      return;
    }
  }
}

describe('a page that shows links', () => {
  it('follows its own connection from the start, and the connections that the links of what it has read reach once it has read them', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await opened({ follower: host.follower });
    expect(host.asked.map(named), 'before it has read anything it can name only its own connection').toEqual([['acme/north']]);

    made.host.calls.neighbourhood[0]?.resolve(reaching(far('globex', 'east'), far('globex', 'west')));
    await settle();

    expect(host.asked.map(named), 'its connection first, and then the ones its links reach').toEqual([['acme/north'], ['acme/north', 'globex/east', 'globex/west']]);
    expect(host.held(), 'the watch it has is let go of when the new one is granted').toEqual(['watch-2']);
    expect(host.released).toEqual(['watch-1']);
    expect(made.model.getSnapshot().live).toBe(true);
  });

  it('is told that the graph changed when a connection its links reach changes, and reads it again', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await shown(host);
    // The page reads again once the host has granted the watch that names the connections it gained: what changed in them since it read is not known.
    expect(made.host.calls.neighbourhood).toHaveLength(2);
    made.host.calls.neighbourhood[1]?.resolve(reaching(far('globex', 'east'), far('globex', 'west')));
    await settle();
    expect(host.asked, 'and the same answer asks the host for nothing').toHaveLength(2);

    host.nudge('watch-2');
    await settle();
    expect(made.host.calls.neighbourhood, 'a link opened or closed in a far connection: the host told the watch that names it').toHaveLength(3);
  });

  it('names no connection that only an edge that a resource declared reaches: a link is what keys made', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    await shown(host, neighbourhood([CENTRE, NEAR, far('globex', 'east')], [edge(0, 1), edge(0, 2)]));

    expect(host.asked.map(named), 'a declared relationship is recorded in the history of the connection the page follows').toEqual([['acme/north']]);
  });

  it('takes the watch again once when the connections its links reach are others, and not when a read says what it said', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await shown(host);
    expect(host.asked).toHaveLength(2);

    // The page reads again and the answer is another one that reaches the same connections.
    made.host.calls.neighbourhood[1]?.resolve(neighbourhood([CENTRE, NEAR, far('globex', 'west'), far('globex', 'east', 2)], [edge(0, 1), linked(0, 2), linked(1, 3)]));
    await settle();
    expect(host.asked, 'the same connections, in another order and another depth, are the same watch').toHaveLength(2);

    // It reaches another connection.
    host.nudge('watch-2');
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(reaching(far('globex', 'east'), far('initech', 'south')));
    await settle();
    expect(host.asked.map(named).slice(2)).toEqual([['acme/north', 'globex/east', 'initech/south']]);
    expect(host.held()).toEqual(['watch-3']);

    // It reaches none.
    host.nudge('watch-3');
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([CENTRE, NEAR], [edge(0, 1)]));
    await settle();
    expect(host.asked.map(named).slice(3)).toEqual([['acme/north']]);
    expect(host.held()).toEqual(['watch-4']);
  });

  it('keeps the connections of the graph it showed while it reads another resource of the connection, and follows the ones of that graph when it comes', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await shown(host);
    made.host.calls.neighbourhood[1]?.resolve(reaching(far('globex', 'east'), far('globex', 'west')));
    await settle();
    const asks = host.asked.length;

    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: keyOf(address('widgets', 'w2', CHECKOUT)) });
    await settle();
    expect(host.asked, 'nothing is given up and taken again while the next graph is read').toHaveLength(asks);

    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([node('widgets', 'w2', 0, 'live', CHECKOUT)], []));
    await settle();
    expect(host.asked.map(named).at(-1)).toEqual(['acme/north']);
  });

  it('follows the links of what it reads in another connection, and none of what it read before', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await opened({ follower: host.follower, connections: [connection('north'), connection('south')], recorded: [{ plugin: PLUGIN, connection: 'north' }, { plugin: PLUGIN, connection: 'south' }] });
    made.host.calls.neighbourhood[0]?.resolve(reaching(far('globex', 'east')));
    await settle();
    expect(named(host.asked.at(-1))).toEqual(['acme/north', 'globex/east']);

    made.model.chooseConnection(PLUGIN, 'south');
    await settle();
    expect(named(host.asked.at(-1)), 'the watch of the other connection names it and nothing the first one reached').toEqual(['acme/south']);
  });

  it('follows no connection that its links reach while it shows a time in the past, and again when it shows now', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await shown(host);
    const asks = host.asked.length;

    made.model.setInstant('1764931338000000');
    await settle();
    expect(host.asked.length, 'a graph of the past is not read again, so its page follows the state of the connection alone').toBe(asks + 1);
    expect(host.asked.at(-1)?.changes).toBeUndefined();

    made.model.setInstant('live');
    await settle();
    expect(named(host.asked.at(-1)), 'what the page read last still names the connections that its links reach, until it has read the graph of now').toEqual(['acme/north', 'globex/east', 'globex/west']);
  });
});

describe('a page whose links reach more connections than a watch may name', () => {
  const MANY = Array.from({ length: GRAPH_WATCH_MAX_TARGETS + 5 }, (_, index) => far('globex', `c${String(index).padStart(2, '0')}`));

  it('follows as many as the host takes, the nearest first, and says it is not live: what its links reach past them is not followed', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    // The farthest ones come first in the answer: the order of the watch is the nearest first, and by name.
    const answer = neighbourhood([CENTRE, NEAR, ...MANY.map((end, index) => ({ ...end, depth: index < 5 ? 3 : 1 }))], [edge(0, 1), ...MANY.map((_, index) => linked(0, index + 2))]);
    const made = await shown(host, answer);

    const last = named(host.asked.at(-1));
    expect(last).toHaveLength(GRAPH_WATCH_MAX_TARGETS);
    expect(last[0]).toBe('acme/north');
    expect(last.slice(1, 4), 'the ones that are not the nearest come last, and are the ones that are left out').toEqual(['globex/c05', 'globex/c06', 'globex/c07']);
    expect(last, 'the five that are farthest are not among them').not.toContain('globex/c00');
    expect(made.model.getSnapshot().live, 'the page says that what it shows through the ones that are left out may be out of date').toBe(false);
    expect(made.model.getSnapshot().following).toBe(false);

    // The reads that the grant caused are answered the same, and then the page is idle: the host tells it of a change of a connection that the watch names.
    await idle(made, answer);
    const reads = made.host.calls.neighbourhood.length;
    host.nudge(host.held()[0] ?? '');
    await settle();
    expect(made.host.calls.neighbourhood, 'and it reads for what it is told of, as ever: it is told of the connections that are followed').toHaveLength(reads + 1);
  });

  it('is live again when its links reach as many as a watch names', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    const made = await shown(host, neighbourhood([CENTRE, NEAR, ...MANY], [edge(0, 1), ...MANY.map((_, index) => linked(0, index + 2))]));
    expect(made.model.getSnapshot().live).toBe(false);

    host.nudge(host.held()[0] ?? '');
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([CENTRE, NEAR, ...MANY.slice(0, 3)], [edge(0, 1), ...[0, 1, 2].map((index) => linked(0, index + 2))]));
    await settle();
    expect(made.model.getSnapshot().live).toBe(true);
    expect(named(host.asked.at(-1))).toEqual(['acme/north', 'globex/c00', 'globex/c01', 'globex/c02']);
  });
});

describe('a page whose links reach a connection that the window may not read', () => {
  it('follows its own connection alone and says it is not live, and follows the ones it reaches again when the graph reaches others', async () => {
    const host = createFollowerHost(createGraphHistoryFollower);
    host.refuse((request) => (named(request).includes('globex/west') ? { code: 'FORBIDDEN' } : undefined));
    const made = await shown(host);

    expect(host.asked.map(named), 'the host refuses the watch as a whole: the one it has, which follows the connection alone, is kept').toEqual([['acme/north'], ['acme/north', 'globex/east', 'globex/west']]);
    expect(host.held()).toEqual(['watch-1']);
    expect(made.model.getSnapshot().live, 'what its links reach is not followed, and the page says so').toBe(false);

    await idle(made, reaching(far('globex', 'east'), far('globex', 'west')));
    const reads = made.host.calls.neighbourhood.length;
    host.nudge('watch-1');
    await settle();
    expect(made.host.calls.neighbourhood, 'it follows the rest: the connection it has is still told of, and the page reads for it').toHaveLength(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(reaching(far('globex', 'east')));
    await settle();
    expect(named(host.asked.at(-1))).toEqual(['acme/north', 'globex/east']);
    expect(host.held()).toEqual(['watch-2']);
    expect(made.model.getSnapshot().live, 'and is live when it is granted what its links reach now').toBe(true);
  });
});
