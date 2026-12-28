import { describe, expect, it, vi } from 'vitest';
import { createLogChoice } from './choice';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceSelection } from './catalog';

// What a person has chosen of the sources of a session, between the moment they ask and the moment the feed answers (LOGS-MS S4b): the choice is on the screen at once, the calls to the feed go one after the other,
// and one that the feed refuses puts the choice back as the feed last accepted it and says so. Framework-free: a store `useSyncExternalStore` reads.

const ONLY_A: LogSourceSelection = { rules: [], include: ['a'], exclude: [] };
const LEFT_B: LogSourceSelection = { rules: [{ defaultsOnly: true }], include: [], exclude: ['b'] };

/** A feed whose answers the test gives, one call at a time. */
function holding() {
  const calls: Array<{
    readonly selection: LogSourceSelection;
    readonly limit: number | undefined;
    readonly answer: PromiseWithResolvers<LogSelectionResult>;
  }> = [];
  return {
    calls,
    select: async (selection: LogSourceSelection, limit?: number): Promise<LogSelectionResult> => {
      const answer = Promise.withResolvers<LogSelectionResult>();
      calls.push({ selection, limit, answer });
      return answer.promise;
    },
  };
}

/** Lets the promise callbacks that are due run, however many a call of the choice goes through (it is a few: the answer, the unit, the loop). */
const settle = async (): Promise<void> => {
  for (let tick = 0; tick < 12; tick += 1) {
    await Promise.resolve();
  }
};

describe('a choice of sources', () => {
  it("starts as the session's selection, with nothing asked, nothing shown on trust, nothing hidden and nothing said", () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    expect(choice.getSnapshot()).toEqual({
      selection: DEFAULT_SELECTION,
      overlay: new Map(),
      pending: 0,
      revision: undefined,
      note: undefined,
      hidden: new Set(),
    });
  });

  it('is on the screen at once and asks the feed: the selection and what the person turned on and off are the state before the feed answers', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    const heard = vi.fn();
    choice.subscribe(heard);
    choice.request([{ selection: LEFT_B }], new Map([['b', false]]));
    expect(choice.getSnapshot()).toMatchObject({
      selection: LEFT_B,
      overlay: new Map([['b', false]]),
      pending: 1,
      note: undefined,
    });
    expect(heard).toHaveBeenCalledTimes(1);
    expect(feed.calls).toHaveLength(1);
    expect(feed.calls[0]).toMatchObject({ selection: LEFT_B, limit: undefined });
    feed.calls[0]?.answer.resolve({ revision: 4, limit: 20 });
    await settle();
    expect(choice.getSnapshot()).toMatchObject({
      selection: LEFT_B,
      pending: 0,
      revision: 4,
      note: undefined,
    });
  });

  it('passes the limit a step names', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A, limit: 40 }]);
    expect(feed.calls[0]).toMatchObject({ selection: ONLY_A, limit: 40 });
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 40 });
    await settle();
  });

  it('sends the calls one after the other, each when the one before was answered, so the feed hears them in the order they were asked', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: LEFT_B }]);
    choice.request([{ selection: ONLY_A }]);
    expect(feed.calls).toHaveLength(1);
    expect(choice.getSnapshot()).toMatchObject({ selection: ONLY_A, pending: 2 });
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    expect(feed.calls).toHaveLength(2);
    expect(feed.calls[1]?.selection).toBe(ONLY_A);
    feed.calls[1]?.answer.resolve({ revision: 3, limit: 20 });
    await settle();
    expect(choice.getSnapshot()).toMatchObject({ selection: ONLY_A, pending: 0, revision: 3 });
  });

  it('keeps what was turned on and off while the calls are on their way, and starts again from nothing when the feed has answered them all', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: LEFT_B }], new Map([['b', false]]));
    choice.request([{ selection: ONLY_A }], new Map([['a', true]]));
    expect(choice.getSnapshot().overlay).toEqual(
      new Map([
        ['b', false],
        ['a', true],
      ]),
    );
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    feed.calls[1]?.answer.resolve({ revision: 3, limit: 20 });
    await settle();
    choice.request([{ selection: DEFAULT_SELECTION }], new Map([['c', true]]));
    expect(choice.getSnapshot().overlay).toEqual(new Map([['c', true]]));
    feed.calls[2]?.answer.resolve({ revision: 4, limit: 20 });
    await settle();
  });

  it('puts the selection back as the feed last accepted it, forgets what it asked after, and says what happened, when the feed refuses', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: LEFT_B }], new Map([['b', false]]));
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    choice.request([{ selection: ONLY_A }], new Map([['a', true]]));
    choice.request([{ selection: DEFAULT_SELECTION }]);
    feed.calls[1]?.answer.reject(new Error('The plugin cannot do that'));
    await settle();
    expect(choice.getSnapshot()).toMatchObject({
      selection: LEFT_B,
      overlay: new Map(),
      pending: 0,
      note: 'The sources were not changed: The plugin cannot do that.',
    });
    expect(feed.calls).toHaveLength(2);
  });

  it('says nothing of an earlier refusal once the person asks again', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A }]);
    feed.calls[0]?.answer.reject(new Error('no'));
    await settle();
    expect(choice.getSnapshot().note).toBe('The sources were not changed: no.');
    choice.request([{ selection: LEFT_B }]);
    expect(choice.getSnapshot().note).toBeUndefined();
    feed.calls[1]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
  });

  it('says nothing of a refusal once it is dismissed, without the person asking again: the news of something else they asked comes after it, and nobody is told when there was none', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    const heard = vi.fn();
    choice.subscribe(heard);
    choice.dismiss();
    expect(heard).not.toHaveBeenCalled();
    choice.request([{ selection: ONLY_A }]);
    feed.calls[0]?.answer.reject(new Error('no'));
    await settle();
    expect(choice.getSnapshot().note).toBe('The sources were not changed: no.');
    heard.mockClear();
    choice.dismiss();
    expect(choice.getSnapshot().note).toBeUndefined();
    expect(choice.getSnapshot().selection).toEqual(DEFAULT_SELECTION);
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('does not send the steps that come after one the feed refused: they were asked on top of a choice the feed did not accept', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A }, { selection: LEFT_B }]);
    feed.calls[0]?.answer.reject(new Error('refused'));
    await settle();
    expect(feed.calls).toHaveLength(1);
    expect(choice.getSnapshot()).toMatchObject({ selection: DEFAULT_SELECTION, pending: 0 });
  });

  it('sends the selection from before the request again when a step after the first is refused, so that a change made in steps is one unit: what the feed accepted of it is undone, and the person is told the sources were put back', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A }, { selection: LEFT_B }], new Map([['a', true]]));
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    feed.calls[1]?.answer.reject(new Error('refused'));
    await settle();
    expect(feed.calls).toHaveLength(3);
    expect(feed.calls[2]?.selection).toBe(DEFAULT_SELECTION);
    feed.calls[2]?.answer.resolve({ revision: 4, limit: 20 });
    await settle();
    expect(choice.getSnapshot()).toMatchObject({
      selection: DEFAULT_SELECTION,
      overlay: new Map(),
      pending: 0,
      revision: 4,
      note: 'The sources were put back as they were: refused.',
    });
  });

  it('puts back the limit the feed had as well: the limit of the last answer before the request', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: LEFT_B }]);
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 30 });
    await settle();
    choice.request([{ selection: ONLY_A, limit: 40 }, { selection: DEFAULT_SELECTION }]);
    feed.calls[1]?.answer.resolve({ revision: 3, limit: 40 });
    await settle();
    feed.calls[2]?.answer.reject(new Error('refused'));
    await settle();
    expect(feed.calls[3]).toMatchObject({ selection: LEFT_B, limit: 30 });
    feed.calls[3]?.answer.resolve({ revision: 5, limit: 30 });
    await settle();
  });

  it('says the sources were changed in part when the selection from before is refused as well, and holds what the feed has: the steps it accepted', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A }, { selection: LEFT_B }]);
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    feed.calls[1]?.answer.reject(new Error('refused'));
    await settle();
    feed.calls[2]?.answer.reject(new Error('refused again'));
    await settle();
    expect(choice.getSnapshot()).toMatchObject({
      selection: ONLY_A,
      overlay: new Map(),
      pending: 0,
      note: 'The sources were changed in part and could not be put back: refused.',
    });
  });

  it('sends nothing that was asked after a unit that was refused, and the unit before it is put back first', async () => {
    const feed = holding();
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select);
    choice.request([{ selection: ONLY_A }, { selection: LEFT_B }]);
    choice.request([{ selection: DEFAULT_SELECTION }]);
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    feed.calls[1]?.answer.reject(new Error('refused'));
    await settle();
    feed.calls[2]?.answer.resolve({ revision: 4, limit: 20 });
    await settle();
    expect(feed.calls.map((call) => call.selection)).toEqual([ONLY_A, LEFT_B, DEFAULT_SELECTION]);
    expect(choice.getSnapshot()).toMatchObject({ pending: 0, selection: DEFAULT_SELECTION });
  });

  it("asks nothing once the session can no longer choose its sources, and says nothing of a call that comes back refused after that: its end is not the person's news", async () => {
    const feed = holding();
    let open = true;
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select, () => open);
    choice.request([{ selection: ONLY_A }], new Map([['a', true]]));
    choice.request([{ selection: LEFT_B }]);
    open = false;
    feed.calls[0]?.answer.reject(new Error('The log session has ended.'));
    await settle();
    expect(feed.calls).toHaveLength(1);
    expect(choice.getSnapshot()).toMatchObject({
      selection: DEFAULT_SELECTION,
      overlay: new Map(),
      pending: 0,
      note: undefined,
    });
    choice.request([{ selection: ONLY_A }]);
    expect(feed.calls).toHaveLength(1);
    expect(choice.getSnapshot()).toMatchObject({ pending: 0, note: undefined });
  });

  it('drops the calls that wait for their turn when the session ended while an earlier one was answered: the selection is what the feed accepted', async () => {
    const feed = holding();
    let open = true;
    const choice = createLogChoice(DEFAULT_SELECTION, feed.select, () => open);
    choice.request([{ selection: ONLY_A }]);
    choice.request([{ selection: LEFT_B }]);
    open = false;
    feed.calls[0]?.answer.resolve({ revision: 2, limit: 20 });
    await settle();
    expect(feed.calls).toHaveLength(1);
    expect(choice.getSnapshot()).toMatchObject({
      selection: ONLY_A,
      pending: 0,
      overlay: new Map(),
      note: undefined,
    });
  });

  it('asks nothing of a feed that has no calls to choose with, and changes nothing but what the view hides', () => {
    const choice = createLogChoice(DEFAULT_SELECTION, undefined);
    choice.request([{ selection: ONLY_A }], new Map([['a', true]]));
    expect(choice.getSnapshot()).toMatchObject({
      selection: DEFAULT_SELECTION,
      pending: 0,
      overlay: new Map(),
    });
  });

  it('hides sources in the view alone, and shows them again: a new set each time, so a view that is given it draws again', () => {
    const choice = createLogChoice(DEFAULT_SELECTION, undefined);
    const heard = vi.fn();
    choice.subscribe(heard);
    choice.hide(['a', 'b'], true);
    const first = choice.getSnapshot().hidden;
    expect([...first]).toEqual(['a', 'b']);
    choice.hide(['a'], false);
    expect([...choice.getSnapshot().hidden]).toEqual(['b']);
    expect(choice.getSnapshot().hidden).not.toBe(first);
    expect(heard).toHaveBeenCalledTimes(2);
    choice.hide(['zzz'], false);
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('holds what the reader chose to show of the sources in the view alone, as a selection: none at first, and the one they chose after', () => {
    const choice = createLogChoice(DEFAULT_SELECTION, undefined);
    const heard = vi.fn();
    choice.subscribe(heard);
    expect(choice.getSnapshot().view).toBeUndefined();
    choice.setView(ONLY_A);
    expect(choice.getSnapshot().view).toBe(ONLY_A);
    expect(heard).toHaveBeenCalledTimes(1);
    choice.setView(LEFT_B);
    expect(choice.getSnapshot().view).toBe(LEFT_B);
    expect(choice.getSnapshot()).toMatchObject({ selection: DEFAULT_SELECTION, hidden: new Set() });
  });

  it('stops telling a listener that unsubscribed', () => {
    const choice = createLogChoice(DEFAULT_SELECTION, undefined);
    const gone = vi.fn();
    const stop = choice.subscribe(gone);
    stop();
    stop();
    choice.hide(['a'], true);
    expect(gone).not.toHaveBeenCalled();
  });
});
