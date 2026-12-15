import { describe, expect, it } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { createRelationshipsRead, problemOf, type RelationshipsState } from './read';
import { createPortDouble, link, REQUEST } from './testing';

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

function started() {
  const double = createPortDouble();
  const read = createRelationshipsRead(double.port, REQUEST);
  const changes: RelationshipsState[] = [];
  read.subscribe(() => {
    changes.push(read.getSnapshot());
  });
  return { ...double, read, changes, stop: read.start() };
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
