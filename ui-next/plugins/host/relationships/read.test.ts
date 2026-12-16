import { afterEach, describe, expect, it } from 'vitest';
import type { GraphHistoryNode } from '@omniviewdev/runtime/models';
import { neighbourhood, node } from '../../../graph/testing';
import { createRelationshipsRead, problemOf, type RelationshipsState } from './read';
import { createPortDouble, incarnate, link, REQUEST } from './testing';

// How the Relationships section reads, with no screen: what it asks of the hub and when, one read at a time, and what it says of a read that failed. Every read waits for the test to answer it.

const alpha = node('widgets', 'alpha', 0);
const one = neighbourhood([alpha, node('gadgets', 'g', 1)], [link(0, 1, 'uses')]);
const two = neighbourhood([alpha, node('gadgets', 'g', 1), node('gadgets', 'h', 1)], [link(0, 1, 'uses'), link(0, 2, 'uses')]);

/** Lets what a read answered reach the state: the read is the hub's call and the names of the kinds, joined. */
const settled = async (): Promise<void> => {
  for (let turn = 0; turn < 6; turn += 1) {
    await Promise.resolve();
  }
};

const unavailable = { code: 'UNAVAILABLE', title: 'Unavailable', message: 'The connection is not connected.' };
const invalid = { code: 'INVALID_REQUEST', title: 'Invalid request', message: 'Name a plugin and a connection together, or neither.' };
const forbidden = { code: 'FORBIDDEN', title: 'Forbidden', message: 'The caller may not read it.' };
const cancelled = { code: 'CANCELLED', title: 'Cancelled', message: 'The call was cancelled.' };

/** What a test started and has not stopped: a section that is not stopped is still told when the window is shown. */
const running: Array<() => void> = [];

afterEach(() => {
  for (const stop of running.splice(0)) {
    stop();
  }

  Reflect.deleteProperty(document, 'hidden');
});

/** The window is hidden or shown, as the browser says it: `document.hidden`, and the event that tells it changed. */
function setHidden(hidden: boolean): void {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event('visibilitychange'));
}

function started() {
  const double = createPortDouble();
  const read = createRelationshipsRead(double.port, REQUEST);
  const changes: RelationshipsState[] = [];
  read.subscribe(() => {
    changes.push(read.getSnapshot());
  });
  const stop = read.start();
  running.push(stop);
  return { ...double, read, changes, stop };
}

describe('the first read', () => {
  it('is one read of the object\'s neighbourhood, a step each way, made for its plugin and connection, and nothing is said until it answers', () => {
    const { asked, read, follower, named } = started();

    expect(asked).toHaveLength(1);
    expect(asked[0]?.request).toEqual({ target: { pluginID: 'acme', route: { connection: 'north' }, reference: REQUEST.reference }, up: 1, down: 1 });
    expect(named()).toBe(1);
    expect(read.getSnapshot()).toEqual({ kind: 'loading' });
    expect(follower.followed()).toEqual([{ target: { pluginID: 'acme', connectionID: 'north' }, data: true }]);
  });

  it('says the relationships once it answers, with the kinds named as their plugin names them', async () => {
    const { asked, read } = started();
    asked[0]?.answer(one);
    await settled();

    const state = read.getSnapshot();
    expect(state.kind === 'ready' ? state.relationships.groups.map((group) => [group.label, group.rows.map((row) => row.detail)]) : state).toEqual([['Uses', [{ kind: 'text', text: 'Gadget' }]]]);
  });

  it('says the types by their tokens when the plugin cannot give its catalog, and is not failed for it', async () => {
    const double = createPortDouble({ catalog: 'fails' });
    const read = createRelationshipsRead(double.port, REQUEST);
    read.start();
    double.asked[0]?.answer(one);
    await settled();

    const state = read.getSnapshot();
    expect(state.kind === 'ready' ? state.relationships.groups[0]?.rows[0]?.detail : state).toEqual({ kind: 'text', text: 'gadgets' });
  });
});

/** A resource of a connection of another plugin, as a link of keys reaches it. */
const faraway = (plugin: string, key: string): GraphHistoryNode => {
  const near = node('gadgets', `${plugin}-${key}`, 1);
  return { ...near, resource: { ...near.resource, pluginID: plugin, route: { connection: key } } };
};

/** The object with a link of keys to each of the resources that are given. */
const reaching = (...ends: readonly GraphHistoryNode[]) =>
  neighbourhood(
    [alpha, ...ends],
    ends.map((_, index) => link(0, index + 1, 'uses', { origin: 'keys' })),
  );

const NORTH = { pluginID: 'acme', connectionID: 'north' };
const EAST = { pluginID: 'globex', connectionID: 'east' };
const SOUTH = { pluginID: 'initech', connectionID: 'south' };

describe('what it follows', () => {
  it('is the connection of the object, and the connections that the links of what it has read reach once it has read them', async () => {
    const { asked, follower } = started();
    expect(follower.linked(), 'before it has read anything it can name only the connection').toEqual([{ target: NORTH, links: [] }]);

    asked[0]?.answer(reaching(faraway('globex', 'east'), faraway('initech', 'south')));
    await settled();
    expect(follower.linked()).toEqual([{ target: NORTH, links: [EAST, SOUTH] }]);
  });

  it('is read again when a connection that its links reach changes, and by no other connection that it does not follow', async () => {
    const { asked, follower } = started();
    asked[0]?.answer(reaching(faraway('globex', 'east')));
    await settled();

    follower.signal({ data: true }, SOUTH);
    expect(asked, 'a connection that no link of the answer reaches is not one it follows').toHaveLength(1);
    follower.signal({ recording: true }, EAST);
    expect(asked, 'and what the host records of a connection it does not follow is not its business: only its data is').toHaveLength(1);
    follower.signal({ data: true }, EAST);
    expect(asked).toHaveLength(2);
  });

  it('is the connections of the answer that came last: none when it reaches no link, and what it had when a read failed', async () => {
    const { asked, follower } = started();
    asked[0]?.answer(reaching(faraway('globex', 'east')));
    await settled();

    follower.signal({ data: true });
    asked[1]?.fail(unavailable);
    await settled();
    expect(follower.linked(), 'a failure says nothing of what its links reach').toEqual([{ target: NORTH, links: [EAST] }]);

    follower.signal({ data: true });
    asked[2]?.answer(one);
    await settled();
    expect(follower.linked()).toEqual([{ target: NORTH, links: [] }]);
  });

  it('begins again with the connections of the last answer it read, which it follows from the start', async () => {
    const { asked, follower, read, stop } = started();
    asked[0]?.answer(reaching(faraway('globex', 'east')));
    await settled();

    stop();
    expect(follower.linked(), 'a section that is not drawn follows nothing').toEqual([]);
    running.push(read.start());
    expect(follower.linked()).toEqual([{ target: NORTH, links: [EAST] }]);
  });
});

describe('what reads it again', () => {
  it('is a signal that the history changed or that what the host records of the connection did, and no other', async () => {
    const { asked, follower, read } = started();
    asked[0]?.answer(one);
    await settled();

    follower.signal({ record: true });
    expect(asked).toHaveLength(1);
    follower.signal({ data: true });
    expect(asked).toHaveLength(2);
    asked[1]?.answer(one);
    await settled();
    follower.signal({ recording: true });
    expect(asked).toHaveLength(3);
    expect(read.getSnapshot().kind).toBe('ready');
  });

  it('is one read at a time: the signals that come while a read runs are one more read after it, however many, and never a pile', async () => {
    const { asked, follower } = started();

    follower.signal({ data: true });
    follower.signal({ data: true });
    follower.signal({ recording: true });
    expect(asked).toHaveLength(1);
    asked[0]?.answer(one);
    await settled();
    expect(asked).toHaveLength(2);
    asked[1]?.answer(one);
    await settled();
    expect(asked).toHaveLength(2);
  });

  it('is the person\'s Refresh, which ends the read in flight and never delivers its answer', async () => {
    const { asked, read } = started();
    read.refresh();

    expect(asked.map((read) => read.cancelled)).toEqual([true, false]);
    asked[0]?.answer(two);
    await settled();
    expect(read.getSnapshot()).toEqual({ kind: 'loading' });
    asked[1]?.answer(one);
    await settled();
    expect(read.getSnapshot().kind).toBe('ready');
  });

  it('is nothing at all after it was stopped, which ends the read in flight and leaves no one followed', async () => {
    const { asked, follower, read, stop } = started();
    stop();

    expect(asked[0]?.cancelled).toBe(true);
    expect(follower.listening().changes).toBe(0);
    follower.signal({ data: true });
    read.refresh();
    asked[0]?.answer(one);
    await settled();
    expect(asked).toHaveLength(1);
    expect(read.getSnapshot()).toEqual({ kind: 'loading' });
  });

  it('keeps what it holds, and tells nobody, for an answer that says what the last said', async () => {
    const { asked, follower, changes } = started();
    asked[0]?.answer(one);
    await settled();
    expect(changes).toHaveLength(1);

    follower.signal({ data: true });
    asked[1]?.answer(neighbourhood([alpha, node('gadgets', 'g', 1)], [link(0, 1, 'uses')], { historyStart: '1000000' }));
    await settled();
    expect(changes).toHaveLength(1);
    follower.signal({ data: true });
    asked[2]?.answer(two);
    await settled();
    expect(changes).toHaveLength(2);
  });
});

describe('the incarnation of the object', () => {
  it('is asked of the hub as it is, and an answer about another incarnation is not drawn, where the right one is', async () => {
    const double = createPortDouble();
    const read = createRelationshipsRead(double.port, { ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'one' } });
    running.push(read.start());

    expect(double.asked[0]?.request.target.reference?.incarnation).toBe('one');
    double.asked[0]?.answer(neighbourhood([incarnate(alpha, 'two'), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]));
    await settled();
    expect(read.getSnapshot()).toMatchObject({ kind: 'ready', relationships: { visible: false, groups: [] } });

    double.follower.signal({ data: true });
    double.asked[1]?.answer(neighbourhood([incarnate(alpha, 'one'), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]));
    await settled();
    expect(read.getSnapshot()).toMatchObject({ kind: 'ready', relationships: { visible: true, count: 1 } });
  });
});

describe('a window that is hidden', () => {
  it('reads nothing for the signals that come, and one read when it is shown, for all of them', async () => {
    const { asked, follower } = started();
    asked[0]?.answer(one);
    await settled();

    setHidden(true);
    follower.signal({ data: true });
    follower.signal({ recording: true });
    expect(asked).toHaveLength(1);
    setHidden(false);
    expect(asked).toHaveLength(2);
    // Nothing was missed since: showing it again reads nothing.
    setHidden(true);
    setHidden(false);
    expect(asked).toHaveLength(2);
  });

  it('does not read at all while it is hidden, and reads once when it is shown', () => {
    setHidden(true);
    const { asked, read } = started();

    expect(asked).toHaveLength(0);
    expect(read.getSnapshot()).toEqual({ kind: 'loading' });
    setHidden(false);
    expect(asked).toHaveLength(1);
  });

  it('holds the read that signals were waiting for the read in flight to make, until it is shown', async () => {
    const { asked, follower } = started();
    follower.signal({ data: true });
    setHidden(true);
    asked[0]?.answer(one);
    await settled();

    expect(asked).toHaveLength(1);
    setHidden(false);
    expect(asked).toHaveLength(2);
  });

  it('holds the person\'s Refresh, and a section that was stopped reads nothing when it is shown', async () => {
    const { asked, read, stop } = started();
    asked[0]?.answer(one);
    await settled();

    setHidden(true);
    read.refresh();
    expect(asked).toHaveLength(1);
    stop();
    setHidden(false);
    expect(asked).toHaveLength(1);
  });
});

describe('an answer that causes a signal', () => {
  it('is one more read and not a loop: the read it causes finds the same, says nothing, and so causes none', async () => {
    const { asked, follower, read } = started();
    let told = false;
    read.subscribe(() => {
      if (!told) {
        told = true;
        follower.signal({ data: true });
      }
    });

    asked[0]?.answer(one);
    await settled();
    expect(asked).toHaveLength(2);
    asked[1]?.answer(one);
    await settled();
    expect(asked).toHaveLength(2);
    expect(read.getSnapshot().kind).toBe('ready');
  });
});

describe('the names of the kinds', () => {
  it('are asked once for as long as the section is drawn, and again for a Refresh and for a change of what is recorded of the connection, and not for a change of the history', async () => {
    const { asked, follower, read, named } = started();
    asked[0]?.answer(one);
    await settled();
    expect(named()).toBe(1);

    follower.signal({ data: true });
    asked[1]?.answer(one);
    await settled();
    expect(named()).toBe(1);
    follower.signal({ recording: true });
    asked[2]?.answer(one);
    await settled();
    expect(named()).toBe(2);
    read.refresh();
    expect(named()).toBe(3);
  });

  it('are asked again when the section is drawn again, and by the next read when the catalog could not be read', async () => {
    const double = createPortDouble({ catalog: 'fails' });
    const read = createRelationshipsRead(double.port, REQUEST);
    const stop = read.start();
    double.asked[0]?.answer(one);
    await settled();
    expect(double.named()).toBe(1);

    double.follower.signal({ data: true });
    expect(double.named()).toBe(2);
    stop();
    running.push(read.start());
    expect(double.named()).toBe(3);
  });
});

describe('a read that failed', () => {
  it('says the host\'s sentence and that asking again can help, and a signal reads it again', async () => {
    const { asked, follower, read } = started();
    asked[0]?.fail(unavailable);
    await settled();

    const state = read.getSnapshot();
    expect(state).toMatchObject({ kind: 'failed', busy: false, problem: { retry: true } });
    expect(state.kind === 'failed' ? state.problem.detail : '').toContain('The connection is not connected.');
    follower.signal({ data: true });
    expect(asked).toHaveLength(2);
  });

  it('is busy while the person asks again, and says the relationships when the read answers', async () => {
    const { asked, read } = started();
    asked[0]?.fail(unavailable);
    await settled();
    read.refresh();

    expect(read.getSnapshot()).toMatchObject({ kind: 'failed', busy: true });
    asked[1]?.answer(one);
    await settled();
    expect(read.getSnapshot().kind).toBe('ready');
  });

  it('offers no asking again for a refusal that asking again cannot change, and no signal reads it again', async () => {
    const { asked, follower, read } = started();
    asked[0]?.fail(invalid);
    await settled();

    expect(read.getSnapshot()).toMatchObject({ kind: 'failed', problem: { retry: false } });
    follower.signal({ data: true });
    follower.signal({ recording: true });
    expect(asked).toHaveLength(1);
  });

  it('drops the signals that waited for the read that was refused for good', async () => {
    const { asked, follower } = started();
    follower.signal({ data: true });
    follower.signal({ recording: true });
    asked[0]?.fail(forbidden);
    await settled();

    expect(asked).toHaveLength(1);
  });

  it('is not busy any more when the call the person asked for ended with no answer', async () => {
    const { asked, read } = started();
    asked[0]?.fail(unavailable);
    await settled();
    read.refresh();
    expect(read.getSnapshot()).toMatchObject({ kind: 'failed', busy: true });

    asked[1]?.fail(cancelled);
    await settled();
    expect(read.getSnapshot()).toMatchObject({ kind: 'failed', busy: false, problem: { retry: true } });
  });

  it('is told by the class of the refusal: the request, the caller\'s reach and what the connection does not support cannot be asked again', () => {
    const refused = (code: string) => problemOf({ code, title: 'Refused', message: 'The host\'s sentence.' }).retry;
    expect(['INVALID_REQUEST', 'FORBIDDEN', 'UNAUTHORIZED', 'UNSUPPORTED'].map(refused)).toEqual([false, false, false, false]);
    expect(['UNAVAILABLE', 'NOT_FOUND', 'RESET_REQUIRED', 'RESOURCE_LIMIT', 'INTERNAL'].map(refused)).toEqual([true, true, true, true, true]);
    expect(problemOf(new Error('The binding threw.')).retry).toBe(true);
  });

  it('is not a failure when the host ended the read', async () => {
    const { asked, read } = started();
    asked[0]?.fail({ code: 'CANCELLED', title: 'Cancelled', message: 'The read was ended.' });
    await settled();

    expect(read.getSnapshot()).toEqual({ kind: 'loading' });
  });
});
