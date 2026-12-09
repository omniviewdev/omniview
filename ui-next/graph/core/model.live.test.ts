import { describe, expect, it } from 'vitest';
import { resourceKeyOf } from '@omniviewdev/runtime/ui/v1';
import { address, catalogOf, changePage, changes, connection, coverageResult, edge, info, neighbourhood, node, nodeChange, opened, PLUGIN, recording, scanned, settle, version, versions, world, type World } from '../testing';
import { addressKeyOf } from '../route';
import { CHANGES_PAGE, CHANGES_PAGES, HISTORY_PAGE, UPDATING_AFTER_MS, UPDATING_LEAST_MS } from './model';

// A page that follows the history reads it when the host says that it changed and on no other cause. The host here is a client that counts every call and answers when the test says; the clock is the test's, and ten minutes of it pass with the host saying
// nothing. What is counted is what the page asks of the history: at most one read of a part at a time, and one more when signals came while it ran, however many.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const BIGGER = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed'), node('sprockets', 's3', 1)], [edge(0, 1), edge(0, 2), edge(0, 3)]);
const OBSERVED = [{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '1', gaps: [] }];
const TARGET = { pluginID: PLUGIN, connectionID: 'north' };
const TEN_MINUTES = 10 * 60 * 1000;

/** The fake clock's start, in milliseconds, and an instant `after` milliseconds from it, as the history writes one (microseconds). */
const START = 1_700_000_000_000;
const instant = (after: number): string => String((START + after) * 1000);

/** An answer with the instant it is complete up to. */
const settledAt = <Read extends Record<string, unknown>>(read: Read, after: number): Read & { readonly settled: string } => ({ ...read, settled: instant(after) });

/** How many calls the page has made to the host's history, by what it read. */
const counts = (made: World): Record<string, number> => Object.fromEntries(Object.entries(made.host.calls).map(([name, list]) => [name, list.length]));

/** A page drawn and its axis read, all as of `settled` milliseconds after the clock started: the neighbourhood, the changes (one, at 500) and the coverage are answered. */
async function followed(options: Parameters<typeof world>[0] = {}, settled = 1_000): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, settled));
  await settle();
  made.host.calls.changes[0]?.resolve(settledAt(changes([instant(500)]), settled));
  made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), settled));
  await settle();
  return made;
}

/** The read of the changes between the two times of a comparison, apart from the axis's own. */
const windowOf = (made: World) => made.host.calls.changes.filter((call) => call.request.limit === 0).at(-1);

const tells = (made: World, flags: { readonly data?: boolean; readonly recording?: boolean } = { data: true }): void => {
  made.follower.signal(flags, TARGET);
};

/** The host says the history changed and the graph read for it answers with `read` as of `after` ms: the changes after the ones held are read once it has, since it says whether a resource came or went. */
const refreshed = async (made: World, after: number, read = READ): Promise<void> => {
  tells(made);
  made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(read, after));
  await settle();
};

describe('a page that the host tells nothing', () => {
  it('reads nothing in ten minutes of Explore: not the graph, the axis, the details of what is selected, nor what the host records', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();

    const before = counts(made);
    made.advance(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    expect(made.timers.pending(), 'no timer waits to read').toBe(0);
  });

  it('reads nothing in ten minutes of a comparison that ends now, nor of one that ends at a time', async () => {
    const ROUTE = { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: instant(-3_600_000) };
    for (const compare of ['live', instant(-1_800_000)]) {
      const made = await opened({ params: { ...ROUTE, compare } });
      made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
      made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 1_000));
      windowOf(made)?.resolve(settledAt(changePage(), 1_000));
      await settle();

      const before = counts(made);
      made.advance(TEN_MINUTES);
      expect(counts(made), compare).toEqual(before);
    }
  });

  it('reads nothing in ten minutes of the History view, nor of the Advanced view', async () => {
    const listed = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), view: 'history' } });
    listed.host.calls.history[0]?.resolve(versions([version('1000')]));
    listed.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    const before = counts(listed);
    listed.advance(TEN_MINUTES);
    expect(counts(listed)).toEqual(before);

    const advanced = await opened({ params: { plugin: PLUGIN, connection: 'north', view: 'advanced' } });
    advanced.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    const held = counts(advanced);
    advanced.advance(TEN_MINUTES);
    expect(counts(advanced)).toEqual(held);
  });

  it('reads nothing of the past by itself, and nothing for a signal either', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: instant(-3_600_000) } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    made.host.calls.changes[0]?.resolve(settledAt(changes([]), 0));
    made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 0));
    await settle();

    const before = counts(made);
    tells(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made)).toEqual(before);
    expect(made.model.getSnapshot().following).toBe(false);
  });
});

describe('a signal that the history changed', () => {
  it('reads the graph, the coverage and the versions of what is selected again, once each, and the changes once the graph has answered, drawing the last until the new come', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    const before = counts(made);

    tells(made);

    expect(counts(made), 'the changes wait for the graph, which says whether a resource came or went').toEqual({ ...before, neighbourhood: before.neighbourhood + 1, coverage: before.coverage + 1, history: before.history + 1 });
    expect(made.model.getSnapshot().scene?.nodes, 'the last graph stays drawn').toHaveLength(3);
    expect(made.model.getSnapshot().details, 'and what was said of the resource').toMatchObject({ kind: 'ready' });

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 4_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(4);
    expect(made.host.calls.changes, 'a resource came: one read of the whole range').toHaveLength(before.changes + 1);
    expect(made.host.calls.changes.at(-1)?.request.from).not.toBe(instant(1_000));
    expect(made.host.calls.changes.at(-1)?.request.to).not.toBe('');
  });

  it('reads the changes after the instant the ones it holds are complete up to, and joins them: the bars of the range are not read again', async () => {
    const made = await followed();
    expect(made.host.calls.changes[0]?.request).toMatchObject({ limit: CHANGES_PAGE, cursor: '' });

    await refreshed(made, 4_000);

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '', limit: CHANGES_PAGE, cursor: '' });
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000), instant(3_000)]), 4_000));
    await settle();

    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500)), BigInt(instant(2_000)), BigInt(instant(3_000))]);
    expect(made.model.getSnapshot().axis.changes).toBe('ready');

    await refreshed(made, 5_000);
    expect(made.host.calls.changes[2]?.request).toMatchObject({ from: instant(4_000) });
  });

  it('replaces what it held after the instant it was complete up to: a change it saw before it was settled is the new read’s to say, and is held once', async () => {
    const made = await followed();
    // The first read held a change at 500 and, past what was settled, one at 1,500.
    made.advance(0);
    await refreshed(made, 2_000);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(1_500)]), 2_000));
    await settle();
    await refreshed(made, 3_000);
    made.host.calls.changes[2]?.resolve(settledAt(changes([instant(1_500), instant(2_500)]), 3_000));
    await settle();

    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500)), BigInt(instant(1_500)), BigInt(instant(2_500))]);
  });

  it('is one more read, however many came while one was in flight: nothing piles up', async () => {
    const made = await followed();
    tells(made);
    const slow = made.host.calls.neighbourhood.at(-1);
    expect(made.host.calls.neighbourhood).toHaveLength(2);

    for (let signal = 0; signal < 25; signal += 1) {
      tells(made);
    }

    expect(made.host.calls.neighbourhood, 'one read at a time').toHaveLength(2);
    expect(made.host.calls.coverage.filter((call) => !call.cancelled())).toHaveLength(2);
    expect(slow?.cancelled()).toBe(false);

    slow?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(made.host.calls.neighbourhood, 'and one more for all that came').toHaveLength(3);

    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(made.host.calls.neighbourhood, 'nothing came since').toHaveLength(3);
  });

  it('reads the changes once the graph has answered, however slow it is, and for all the signals that came meanwhile: the coverage and the versions do not wait for it', async () => {
    const made = await followed();
    tells(made);
    tells(made);
    tells(made);

    expect(made.host.calls.coverage.filter((call) => !call.cancelled()), 'the coverage is read again at once').toHaveLength(2);
    expect(made.host.calls.changes, 'the changes wait for the graph').toHaveLength(1);
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 3_000));
    await settle();

    expect(made.host.calls.changes, 'one read of what came after theirs, for all of them').toHaveLength(2);
    expect(made.host.calls.neighbourhood, 'and the graph is read once more for what came while it ran').toHaveLength(3);
  });

  it('keeps the graph that is drawn, says the last read failed, and asks again at the next signal, and not before', async () => {
    const made = await followed();
    tells(made);
    made.host.calls.neighbourhood[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: { kind: 'other' } });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
    made.advance(TEN_MINUTES);
    expect(made.host.calls.neighbourhood, 'a failed read is not asked again by the clock').toHaveLength(2);

    tells(made);
    expect(made.host.calls.neighbourhood).toHaveLength(3);
    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: undefined });
  });

  it('keeps the answer it holds when the read again says the same, so that nothing that is drawn is made again', async () => {
    const made = await followed();
    const before = made.model.getSnapshot().scene;

    tells(made);
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 5_000));
    await settle();

    expect(made.model.getSnapshot().scene, 'the same scene, not an equal one').toBe(before);
    expect(made.model.getSnapshot().now, 'and the page is as of what the answer says').toBe(instant(5_000));
  });

  it('is read once for the signals of the host for a connection the page shows, and not for another', async () => {
    const made = await followed({ connections: [connection('north'), connection('south')] });
    const before = counts(made);

    made.follower.signal({ data: true }, { pluginID: PLUGIN, connectionID: 'south' });
    expect(counts(made)).toEqual(before);
  });

  it('does not read what it follows when the host says only what it records of the connection changed, but reads what it records, the whole range of the changes and the graph', async () => {
    const made = await followed();
    const before = counts(made);

    tells(made, { recording: true });

    expect(counts(made).info).toBe(before.info + 1);
    expect(made.host.calls.info.at(-1)?.request).toEqual({ pluginID: PLUGIN, route: { connection: 'north' } });
    expect(made.host.calls.changes.at(-1)?.request, 'the whole range, not what came after the last').toMatchObject({ from: expect.not.stringMatching(/^1700000001000000$/u) as string });
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });

  it('does not ask what the host records of the connection when it says only that the history changed, nor when it says its record did', async () => {
    const made = await followed();
    const before = counts(made).info;

    tells(made);
    made.follower.signal({ record: true }, TARGET);

    expect(counts(made).info).toBe(before);
  });
});

describe('the changes of the axis', () => {
  it('are read whole again when the range is another: another preset, the steps, or the resource', async () => {
    const made = await followed();
    made.model.setPreset('24h');

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request.to, 'a read of the whole range names where it ends').not.toBe('');
    expect(made.host.calls.changes[1]?.request.from).not.toBe(instant(1_000));
  });

  it('are read whole again when what came after them cannot be joined to them: the host cut it, dated nothing, or found a change after a gap', async () => {
    const cut = await followed();
    await refreshed(cut, 2_000);
    cut.host.calls.changes[1]?.resolve(changePage([nodeChange('modified', instant(2_000), 'widgets', 'w1')], [], 'more'));
    await settle();
    expect(cut.host.calls.changes, 'the tail was cut: the range is read whole').toHaveLength(3);
    expect(cut.host.calls.changes[2]?.request.from).not.toBe(instant(1_000));
    expect(cut.host.calls.changes[2]?.request.limit).toBe(CHANGES_PAGE);
    expect(cut.model.getSnapshot().axis.changes, 'the bars drawn stay while it is read').toBe('ready');
    expect(cut.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500))]);

    const gap = await followed();
    await refreshed(gap, 2_000);
    gap.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)], '', instant(1_500)), 3_000));
    await settle();
    expect(gap.host.calls.changes, 'a change found after a gap has no time of its own').toHaveLength(3);

    const unsaid = await opened();
    unsaid.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    unsaid.host.calls.changes[0]?.resolve(changes([instant(500)]));
    await settle();
    await refreshed(unsaid, 2_000);
    expect(unsaid.host.calls.changes, 'the first read named no instant: the range is read whole').toHaveLength(2);
    expect(unsaid.host.calls.changes[1]?.request.limit).toBe(CHANGES_PAGE);
    expect(unsaid.host.calls.changes[1]?.request.to).not.toBe('');
  });

  it('are read whole again when the host went back: what came after them says it is complete up to before they were', async () => {
    const made = await followed();
    await refreshed(made, 2_000);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)]), 500));
    await settle();

    expect(made.host.calls.changes).toHaveLength(3);
  });

  it('keep what they hold of a range that was cut, and are not read again for a signal: what came after would not be in it', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    for (let page = 0; page < CHANGES_PAGES; page += 1) {
      made.host.calls.changes[page]?.resolve({ ...settledAt(changes([instant(page)], `cursor-${String(page)}`), 1_000) });
      await settle();
    }

    const before = made.host.calls.changes.length;
    tells(made);
    expect(made.host.calls.changes).toHaveLength(before);
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesCut: true });
  });

  it('draw the bars of the range as it slides, with no read: the right end is the page’s instant', async () => {
    const made = await followed();
    const before = made.model.getSnapshot().axis.range;

    tells(made);
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 60_000));
    made.host.calls.changes[1]?.resolve(settledAt(changes([]), 60_000));
    await settle();
    const after = made.model.getSnapshot().axis.range;

    expect(BigInt(after.to) - BigInt(before.to)).toBe(59_000_000n);
    expect(made.host.calls.changes, 'one read of what came after, none for the range').toHaveLength(2);
  });

  it('are read once more for the person asking again, and keep the bars of the range while it is read', async () => {
    const made = await followed();
    made.model.retry('changes');

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.model.getSnapshot().axis.density).toBeDefined();
    expect(made.model.getSnapshot().axis.changes).toBe('loading');
  });
});

describe('the instant a page that follows now is as of', () => {
  it('is what the last answer says it is complete up to, and moves when the page reads and never by itself', async () => {
    const made = await followed({}, 7_000);
    expect(made.model.getSnapshot().now).toBe(instant(7_000));

    made.advance(TEN_MINUTES);
    expect(made.model.getSnapshot().now, 'the clock moved on, and the page did not').toBe(instant(7_000));

    tells(made);
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, TEN_MINUTES + 2_000));
    await settle();
    expect(made.model.getSnapshot().now).toBe(instant(TEN_MINUTES + 2_000));
  });

  it('is the clock at the answer when the answer says no instant', async () => {
    const made = await opened();
    made.advance(3_000);
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();

    expect(made.model.getSnapshot().now).toBe(instant(3_000));
  });

  it('is the end of the range of the axis, and the bars after it are not drawn', async () => {
    const made = await followed({}, 2_000);

    expect(made.model.getSnapshot().axis.range.to).toBe(instant(2_000));
  });

  it('follows now only while the page is told: live, and showing now', async () => {
    const made = await followed();
    expect(made.model.getSnapshot().following).toBe(true);

    made.follower.live(false);
    expect(made.model.getSnapshot().following).toBe(false);
    expect(made.model.getSnapshot().live).toBe(false);
    made.follower.live(true);
    expect(made.model.getSnapshot().following).toBe(true);
  });
});

describe('a page that is hidden, and one that is not told', () => {
  it('holds no read and no timer while it is hidden, whatever the host says, and reads once when it is shown again', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    made.detach();
    expect(made.follower.listening()).toEqual({ changes: 0, live: 0 });

    const before = counts(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'hidden: nothing is read').toEqual(before);
    expect(made.timers.pending()).toBe(0);

    made.attach();
    expect(counts(made), 'shown: one read of each part, the access among them, and the changes when the graph has answered').toEqual({
      ...before,
      info: before.info + 1,
      neighbourhood: before.neighbourhood + 1,
      coverage: before.coverage + 1,
      history: before.history + 1,
    });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(made.host.calls.changes).toHaveLength(before.changes + 1);
    expect(made.model.getSnapshot().scene?.nodes, 'the last graph is drawn until the new one comes').toHaveLength(3);
  });

  it('reads nothing by a signal while it is not live, says so, and reads each part once when it is live again', async () => {
    const made = await followed();
    made.follower.live(false);
    expect(made.model.getSnapshot().live).toBe(false);

    const before = counts(made);
    tells(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'not live: nothing is read').toEqual(before);

    made.follower.live(true);
    expect(made.model.getSnapshot().live).toBe(true);
    expect(counts(made), 'live again: one read of each part for all that was missed').toEqual({ ...before, info: before.info + 1, neighbourhood: before.neighbourhood + 1, changes: before.changes + 1, coverage: before.coverage + 1 });
  });

  it('reads what it must to draw something when it is shown while it is not live, and then waits to be told', async () => {
    const made = world();
    made.follower.live(false);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    expect(made.host.calls.neighbourhood, 'a first read is not a read again').toHaveLength(1);
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();

    const before = counts(made);
    made.advance(TEN_MINUTES);
    expect(counts(made)).toEqual(before);
    expect(made.model.getSnapshot().live).toBe(false);
  });

  it('waits to be told when it is shown again while it is not live, drawing what it has', async () => {
    const made = await followed();
    made.detach();
    made.follower.live(false);
    const before = counts(made);

    made.attach();
    expect(counts(made), 'nothing is read until the host tells the page').toEqual(before);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);

    made.follower.live(true);
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });
});

describe('what says that the graph is being updated', () => {
  /** What the page said of being updated, each time it changed. */
  const updatingLog = (made: World): boolean[] => {
    const log: boolean[] = [made.model.getSnapshot().updating];
    made.model.subscribe(() => {
      const { updating } = made.model.getSnapshot();
      if (log.at(-1) !== updating) {
        log.push(updating);
      }
    });
    return log;
  };

  it('is not said of a read that is over before UPDATING_AFTER_MS, and no render is made for it', async () => {
    const made = await followed();
    const log = updatingLog(made);

    for (let refresh = 0; refresh < 5; refresh += 1) {
      tells(made);
      made.advance(UPDATING_AFTER_MS - 1);
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000 + refresh));
      await settle();
    }

    expect(log, 'it was never said').not.toContain(true);
    expect(made.model.getSnapshot().updating).toBe(false);
    expect(made.timers.pending(), 'and nothing waits to say it').toBe(0);
  });

  it('is said once a read has lasted UPDATING_AFTER_MS, and stays at least UPDATING_LEAST_MS after it is said, however soon the read ends', async () => {
    const made = await followed();
    const log = updatingLog(made);
    tells(made);
    made.advance(UPDATING_AFTER_MS);
    expect(made.model.getSnapshot().updating).toBe(true);

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(made.model.getSnapshot().updating, 'the read is over and it stays').toBe(true);

    made.advance(UPDATING_LEAST_MS - 1);
    expect(made.model.getSnapshot().updating).toBe(true);
    made.advance(1);
    expect(made.model.getSnapshot().updating).toBe(false);
    expect(log).toEqual([false, true, false]);
  });

  it('does not blink: a read that follows one that was said, while it stays, keeps it, and it ends once', async () => {
    const made = await followed();
    const log = updatingLog(made);
    tells(made);
    made.advance(UPDATING_AFTER_MS);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();

    tells(made);
    made.advance(UPDATING_LEAST_MS);
    expect(made.model.getSnapshot().updating, 'another read is in flight').toBe(true);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    made.advance(UPDATING_LEAST_MS);

    expect(made.model.getSnapshot().updating).toBe(false);
    expect(log).toEqual([false, true, false]);
  });

  it('is not said while the first graph is read, which the canvas says, nor of a graph that is not followed', async () => {
    const first = await opened();
    first.advance(UPDATING_AFTER_MS * 10);
    expect(first.model.getSnapshot().updating).toBe(false);

    const past = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: instant(-3_600_000) } });
    past.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    await settle();
    tells(past);
    past.advance(UPDATING_AFTER_MS * 10);
    expect(past.model.getSnapshot().updating).toBe(false);
  });
});

describe('a resource that is selected and is no longer read', () => {
  const FIRST = resourceKeyOf(address('sprockets', 's1'));

  it('stays selected, drawn where it was as a resource that is gone, until another is selected', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();

    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1, 'removed')], [edge(0, 1)]), 2_000));
    await settle();
    const { scene, selection, inspector } = made.model.getSnapshot();

    expect(selection).toEqual({ kind: 'node', id: FIRST });
    expect(scene?.nodes.find((drawn) => drawn.id === FIRST)).toMatchObject({ state: 'removed', live: false, label: 's1' });
    expect(scene?.byId.get(FIRST)?.state).toBe('removed');
    expect(inspector).toMatchObject({ kind: 'node', node: { state: 'removed' } });
    expect(scene?.read.resources, 'what was read is counted, and the ghost was not read').toBe(2);

    // It stays through the next read, and a read that holds it again draws it as it is.
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1, 'removed')], [edge(0, 1)]), 3_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes.some((drawn) => drawn.id === FIRST)).toBe(true);

    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 4_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes.find((drawn) => drawn.id === FIRST)).toMatchObject({ state: 'present' });
  });

  it('reads what the history says of a resource that is gone, as it does for any removed resource', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();

    const asked = made.host.calls.history.at(-1)?.request;
    expect(asked, 'the newest version too, for when it was removed').toMatchObject({ limit: 1 });
    expect(made.host.calls.history.filter((call) => !call.cancelled()).length).toBeGreaterThan(0);
  });

  it('is let go of when the person selects something else, or nothing', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(2);

    made.model.select({ kind: 'node', id: resourceKeyOf(CENTRE) });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(1);

    const again = await followed();
    again.model.select({ kind: 'node', id: FIRST });
    tells(again);
    again.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();
    again.model.deselect('node');
    expect(again.model.getSnapshot().scene?.nodes).toHaveLength(1);
    expect(again.model.getSnapshot().selection).toBeUndefined();
  });

  it('is not kept for another time or another resource: the selection of a graph that was moved away from is dropped as it was', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.model.setInstant(instant(-3_600_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 0));
    await settle();

    expect(made.model.getSnapshot().selection).toBeUndefined();
  });
});

describe('the History view, followed', () => {
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), view: 'history' };
  const NEWEST = version('3000000000000000', '');
  const MIDDLE = version('2000000000000000', '3000000000000000');
  const OLDEST = version('1000000000000000', '2000000000000000');

  it('reads the first page again for a signal and puts what is new at the top of the list, with the versions read further kept', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve({ ...versions([MIDDLE]), next: 'page-2' });
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    made.model.loadMoreVersions();
    made.host.calls.history[1]?.resolve(versions([OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [MIDDLE, OLDEST], more: { kind: 'end' } });

    tells(made);
    expect(made.host.calls.history[2]?.request).toMatchObject({ cursor: '', limit: HISTORY_PAGE });
    expect(made.host.calls.coverage, 'the gaps are read again when what the host records changes, not when the history does').toHaveLength(1);
    made.host.calls.history[2]?.resolve({ ...versions([NEWEST, { ...MIDDLE, to: '3000000000000000' }]), next: 'cursor-of-the-new-page-2' });
    await settle();

    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [NEWEST, { ...MIDDLE, to: '3000000000000000' }, OLDEST], more: { kind: 'end' } });
  });

  it('keeps the list it holds when the read again says nothing new, and the first page alone is replaced by the new one', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE, OLDEST]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    const list = made.model.getSnapshot().history.list;

    tells(made);
    made.host.calls.history[1]?.resolve(versions([MIDDLE, OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.list, 'the same list, not an equal one').toBe(list);

    tells(made);
    made.host.calls.history[2]?.resolve(versions([NEWEST, MIDDLE, OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [NEWEST, MIDDLE, OLDEST] });
  });

  it('is one read at a time and one more for the signals that came meanwhile', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();

    tells(made);
    tells(made);
    tells(made);
    expect(made.host.calls.history).toHaveLength(2);
    made.host.calls.history[1]?.resolve(versions([NEWEST, MIDDLE]));
    await settle();
    expect(made.host.calls.history).toHaveLength(3);
  });

  it('reads the gaps again when the host says what it records changed, and keeps the versions it has while it reads', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();

    tells(made, { recording: true });
    expect(made.host.calls.coverage).toHaveLength(2);
    expect(made.model.getSnapshot().history.gaps, 'the gaps read before stay').toMatchObject({ kind: 'ready' });
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready' });
  });

  it('keeps the list when a read again fails, and asks again at the next signal', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    await settle();
    tells(made);
    made.host.calls.history[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [MIDDLE], more: { kind: 'end' } });
    tells(made);
    expect(made.host.calls.history).toHaveLength(3);
  });

  it('is read again for a signal while the page shows a time in the past: a list of versions is not as of a time', async () => {
    const made = await opened({ params: { ...ROUTE, at: instant(-3_600_000) } });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    await settle();

    tells(made);
    expect(made.host.calls.history).toHaveLength(2);
  });
});

describe('the Advanced view, followed', () => {
  const ADVANCED = { plugin: PLUGIN, connection: 'north', view: 'advanced' };

  it('reads what is recorded again for a signal while it shows now, with the two statements the page makes for its examples, and the list read before stays; it runs no statement of the person', async () => {
    const made = await opened({ params: ADVANCED });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve({ envelopeVersion: 0, envelope: null, diagnostic: { message: 'no', line: 1, column: 1 } });
    await settle();
    const before = counts(made);

    tells(made);

    expect(counts(made)).toEqual({ ...before, catalog: before.catalog + 1, joins: before.joins + 1, carriers: before.carriers + 1 });
    expect(made.model.getSnapshot().advanced.catalog).toMatchObject({ kind: 'ready', stale: undefined });
    made.host.calls.catalog.at(-1)?.resolve(catalogOf());
    await settle();
    expect(made.host.calls.statement, 'the statement of the person is run when the person runs it').toHaveLength(1);
  });

  it('keeps the list and says it could not be read again when the read again fails', async () => {
    const made = await opened({ params: ADVANCED });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    tells(made);
    made.host.calls.catalog[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().advanced.catalog).toMatchObject({ kind: 'ready', catalog: catalogOf(), stale: { kind: 'other' } });
  });

  it('is not read again while the page shows a time in the past', async () => {
    const made = await opened({ params: { ...ADVANCED, at: instant(-3_600_000) } });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    const before = counts(made);

    tells(made);
    expect(counts(made)).toEqual(before);
  });
});

describe('a comparison that ends now, followed', () => {
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: instant(-3_600_000), compare: 'live' };

  async function compared(): Promise<World & { readonly detach: () => void }> {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 1_000));
    windowOf(made)?.resolve(settledAt(changePage(), 1_000));
    await settle();
    return made;
  }

  it('reads the two graphs and the changes between them again for a signal, once for all that came while it ran', async () => {
    const made = await compared();
    const before = counts(made);

    tells(made);
    tells(made);
    tells(made);

    expect(counts(made)).toMatchObject({ neighbourhood: before.neighbourhood + 2 });
    expect(made.model.getSnapshot().following).toBe(true);
    made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(READ, 2_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 3_000));
    windowOf(made)?.resolve(settledAt(changePage(), 3_000));
    await settle();
    expect(counts(made).neighbourhood, 'and once more for what came meanwhile').toBe(before.neighbourhood + 4);
    expect(made.model.getSnapshot().now).toBe(instant(3_000));
  });
});

describe('what is shown with a signal that names more than the page follows', () => {
  it('reads again the graph of the connection that the person chooses, and no longer follows the one it showed', async () => {
    const made = await followed({ connections: [connection('north'), connection('south')], recorded: [{ plugin: PLUGIN, connection: 'north' }, { plugin: PLUGIN, connection: 'south' }] });
    made.model.chooseConnection(PLUGIN, 'south');
    expect(made.follower.followed()).toEqual([{ target: { pluginID: PLUGIN, connectionID: 'south' }, data: true }]);

    const before = counts(made);
    tells(made);
    expect(counts(made), 'a signal of the connection it showed is none of its business').toEqual(before);
  });

  it('follows the connection it shows with data, while it is attached, and stops following it when it is detached', async () => {
    const made = await opened();

    expect(made.follower.followed()).toEqual([{ target: { pluginID: PLUGIN, connectionID: 'north' }, data: true }]);
    made.detach();
    expect(made.follower.listening()).toEqual({ changes: 0, live: 0 });
    made.attach();
    expect(made.follower.followed()).toHaveLength(1);
  });

  it('says that the page is not live until the host tells it that it is, and again when it stops being told', async () => {
    const made = await opened();
    expect(made.model.getSnapshot().live, 'the follower tells a page that is told at once').toBe(true);

    made.follower.live(false);
    expect(made.model.getSnapshot().live).toBe(false);
    made.follower.live(true);
    expect(made.model.getSnapshot().live).toBe(true);

    made.detach();
    expect(made.model.getSnapshot().live, 'a page that follows nothing has nothing to be not live of').toBe(true);
  });

  it('is told once for what the host takes its interest against, and reads what it was told: a graph read before the interest was granted is read again', async () => {
    const made = await followed();
    const before = counts(made);

    // What the follower tells a page when it grants what the page follows with: everything.
    made.follower.signal({ data: true, recording: true, record: true }, TARGET);

    expect(counts(made)).toMatchObject({ info: before.info + 1, neighbourhood: before.neighbourhood + 1, changes: before.changes + 1 });
  });

  it('reads the changes a scan bound marked as it read them, and says so, as it did', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    made.host.calls.changes[0]?.resolve(scanned(settledAt(changes([instant(500)]), 1_000)));
    await settle();

    expect(made.model.getSnapshot().axis.changesScanCut).toBe(true);
    tells(made);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)]), 3_000));
    await settle();
    expect(made.model.getSnapshot().axis.changesScanCut, 'a tail that is not cut leaves what the whole range said').toBe(true);
  });

  it('draws a graph that a recording signal brings back, from nothing, when the history was cleared', async () => {
    const made = await followed();
    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(info({ recording: recording({ environment: false, cleared: '1772366400000000' }) }));
    await settle();

    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
    expect(made.model.getSnapshot().axis.changes).toBe('idle');
  });
});

describe('the changes of the axis, and the resources of the graph', () => {
  it('reads the whole range, and not what came after, each time a resource came or went, and only what came after while none did', async () => {
    const made = await followed();

    // A resource came.
    await refreshed(made, 2_000, BIGGER);
    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request.from, 'the whole range').not.toBe(instant(1_000));
    expect(made.host.calls.changes[1]?.request.limit).toBe(CHANGES_PAGE);
    expect(made.model.getSnapshot().axis.changes, 'what is drawn stays while it is read').toBe('ready');
    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500))]);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(100), instant(500), instant(1_800)]), 2_000));
    await settle();
    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(100)), BigInt(instant(500)), BigInt(instant(1_800))]);

    // None came or went: what came after.
    await refreshed(made, 3_000, BIGGER);
    expect(made.host.calls.changes).toHaveLength(3);
    expect(made.host.calls.changes[2]?.request).toMatchObject({ from: instant(2_000), to: '' });
    made.host.calls.changes[2]?.resolve(settledAt(changes([instant(2_500)]), 3_000));
    await settle();

    // One went.
    await refreshed(made, 4_000, READ);
    expect(made.host.calls.changes).toHaveLength(4);
    expect(made.host.calls.changes[3]?.request.from, 'the whole range again').not.toBe(instant(3_000));
  });

  it('does not take other relationships of the same resources for a resource that came or went', async () => {
    const made = await followed();
    await refreshed(made, 2_000, neighbourhood(READ.nodes, [edge(0, 1)]));

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '' });
  });

  it('reads what came after the held changes when the graph read for the signal failed: nothing says that a resource came', async () => {
    const made = await followed();
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.reject(new Error('boom'));
    await settle();

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '' });
  });

  it('is not held back by a graph that is read again as fast as the signals come: a read of the changes follows each answer of it', async () => {
    const made = await followed();
    for (let round = 1; round <= 3; round += 1) {
      tells(made);
      tells(made);
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, round * 1_000 + 1_000));
      await settle();
      expect(made.host.calls.changes, `a read of the changes follows the answer ${String(round)}, though the graph is being read again for the second signal`).toHaveLength(round + 1);
      made.host.calls.changes.at(-1)?.resolve(settledAt(changes([]), round * 1_000 + 1_000));
      await settle();
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, round * 1_000 + 1_500));
      await settle();
    }
  });
});

describe('what the page asks the host to tell it', () => {
  const NOW_ROUTE = { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE) };
  const asks = (made: World): boolean[] => made.follower.followed().map((entry) => entry.data);

  it('asks to be told that the history changed only while what it shows is read again for it, and is not told of it otherwise', async () => {
    const made = await followed();
    expect(asks(made)).toEqual([true]);

    made.model.showGraphAt(instant(-3_600_000));
    expect(asks(made), 'a time in the past is not read again').toEqual([false]);
    const before = counts(made);
    tells(made);
    expect(counts(made)).toEqual(before);

    made.model.setRoute(NOW_ROUTE);
    expect(asks(made), 'and now is').toEqual([true]);
  });

  it('asks for it in the History view, which lists what the history holds now, and in a comparison that ends now, and not in one that ends at a time or in the Advanced view at a time', async () => {
    const history = await opened({ params: { ...NOW_ROUTE, view: 'history' } });
    expect(asks(history)).toEqual([true]);

    const live = await opened({ params: { ...NOW_ROUTE, at: instant(-3_600_000), compare: 'live' } });
    expect(asks(live)).toEqual([true]);

    const ended = await opened({ params: { ...NOW_ROUTE, at: instant(-3_600_000), compare: instant(-1_800_000) } });
    expect(asks(ended)).toEqual([false]);

    const advanced = await opened({ params: { plugin: PLUGIN, connection: 'north', view: 'advanced', at: instant(-3_600_000) } });
    expect(asks(advanced)).toEqual([false]);
  });
});
