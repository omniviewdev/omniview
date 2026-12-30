import { describe, expect, it } from 'vitest';
import { DEFAULT_SELECTION, type LogSourceRow, type LogSourceSelection } from './catalog';
import type { LogSourceListing, LogStalled, LogSummary } from './feed';
import {
  CATALOG_STOPPED,
  emptyNoticeOf,
  waitingNoticeOf,
  endedNoticeOf,
  failureNote,
  failureOf,
  footerText,
  isOver,
  leftIn,
  onlyThis,
  PICKER_STATES,
  raiseLimitOf,
  retrySteps,
  rowOf,
  sameSelection,
  selectedOf,
  stalledText,
  statusNoteOf,
  triggerText,
  turnedAllOn,
  turnedOff,
  turnedOn,
} from './sources';

// What the host says and decides about the sources of a Logs session, as plain functions (LOGS-MS S4b): which source is selected, the selection a press of a chip makes, the words of the summary button, the picker's footer, the limit it
// offers to raise, why nothing streams, and what a refused change says. No word of what a source is: everything comes from the feed's own counts, labels and texts.

const summary = (patch: Partial<LogSummary> = {}): LogSummary => ({
  total: 340,
  selected: 340,
  streaming: 20,
  waiting: 0,
  pending: 0,
  failed: 0,
  failureClass: '',
  limit: 20,
  ceiling: 100,
  revision: 1,
  catalogStopped: false,
  ...patch,
});

describe('whether a listed source is selected', () => {
  it('is what the feed says: it streams or waits for a slot', () => {
    expect(selectedOf({ id: 'a', selected: true, state: 'waiting' })).toBe(true);
    expect(selectedOf({ id: 'a', selected: false, state: 'available' })).toBe(false);
  });

  it('is read from the state when the feed does not say: a source that is listed and not merely known is followed', () => {
    expect(selectedOf({ id: 'a' })).toBe(true);
    expect(selectedOf({ id: 'a', state: 'streaming' })).toBe(true);
    expect(selectedOf({ id: 'a', state: 'ended' })).toBe(true);
    expect(selectedOf({ id: 'a', state: 'available' })).toBe(false);
  });
});

describe('whether the session is over', () => {
  it('is when it ended or failed, and not before: a session that has not started, streams or is paused can still choose its sources', () => {
    expect(isOver({ state: 'ended' })).toBe(true);
    expect(isOver({ state: 'failed' })).toBe(true);
    expect(isOver({ state: 'starting' })).toBe(false);
    expect(isOver({ state: 'streaming' })).toBe(false);
    expect(isOver({ state: 'paused' })).toBe(false);
  });
});

describe('the selection a chip makes', () => {
  const rules: LogSourceSelection = { rules: [{ defaultsOnly: true }], include: [], exclude: [] };
  const fixed: LogSourceSelection = { rules: [], include: ['a', 'b'], exclude: [] };

  it('leaves a source out of a selection that has rules by excluding it, once, and keeps what it names', () => {
    expect(turnedOff(rules, 'a')).toEqual({
      rules: [{ defaultsOnly: true }],
      include: [],
      exclude: ['a'],
    });
    const named: LogSourceSelection = {
      rules: [{ defaultsOnly: true }],
      include: ['a'],
      exclude: [],
    };
    expect(turnedOff(named, 'a')).toEqual({
      rules: [{ defaultsOnly: true }],
      include: ['a'],
      exclude: ['a'],
    });
    const left = turnedOff(rules, 'a');
    expect(turnedOff(left, 'a')).toBe(left);
  });

  it('takes a source back by forgetting the exclusion, and pins the source no rule covers: it is not excluded and was not selected', () => {
    const left = turnedOff(rules, 'a');
    expect(turnedOn(left, 'a')).toEqual({
      rules: [{ defaultsOnly: true }],
      include: [],
      exclude: [],
    });
    expect(turnedOn(rules, 'c')).toEqual({
      rules: [{ defaultsOnly: true }],
      include: ['c'],
      exclude: [],
    });
    const pinned = turnedOn(rules, 'c');
    expect(turnedOn(pinned, 'c')).toBe(pinned);
  });

  it('keeps the pin of a source that was left out and comes back with it, the exclusion beside it standing until it is taken out', () => {
    const named: LogSourceSelection = {
      rules: [{ defaultsOnly: true }],
      include: ['a'],
      exclude: [],
    };
    expect(turnedOn(turnedOff(named, 'a'), 'a')).toEqual(named);
  });

  it('stops leaving a source out and does nothing else, for a source that is gone from the catalog: it is never pinned, and the same selection comes back when it is not left out', () => {
    const left = turnedOff(rules, 'a');
    expect(leftIn(left, 'a')).toEqual(rules);
    expect(leftIn(rules, 'a')).toBe(rules);
    expect(leftIn(fixed, 'c')).toBe(fixed);
    const named: LogSourceSelection = {
      rules: [{ defaultsOnly: true }],
      include: ['a'],
      exclude: ['a', 'b'],
    };
    expect(leftIn(named, 'a')).toEqual({
      rules: [{ defaultsOnly: true }],
      include: ['a'],
      exclude: ['b'],
    });
  });

  it('names what a fixed selection streams: a source is left out by forgetting its name, and taken by naming it', () => {
    expect(turnedOff(fixed, 'a')).toEqual({ rules: [], include: ['b'], exclude: [] });
    expect(turnedOff(fixed, 'c')).toBe(fixed);
    expect(turnedOn(fixed, 'c')).toEqual({ rules: [], include: ['a', 'b', 'c'], exclude: [] });
    expect(turnedOn(fixed, 'a')).toBe(fixed);
    expect(turnedOn({ rules: [], include: [], exclude: ['c'] }, 'c')).toEqual({
      rules: [],
      include: ['c'],
      exclude: [],
    });
  });

  it('is a fixed selection of the one source, pinned, for "Show only this", and the default rule again for "Show all"', () => {
    expect(onlyThis('a')).toEqual({ rules: [], include: ['a'], exclude: [] });
    expect(DEFAULT_SELECTION).toEqual({
      rules: [{ defaultsOnly: true }],
      include: [],
      exclude: [],
    });
  });

  it('asks for a pin on a failed source that is already pinned by taking the pin away first, and then putting it back: a pin that does not change asks for nothing', () => {
    expect(retrySteps(rules, 'a')).toEqual([
      { rules: [{ defaultsOnly: true }], include: ['a'], exclude: [] },
    ]);
    const pinned: LogSourceSelection = { rules: [], include: ['a', 'b'], exclude: [] };
    expect(retrySteps(pinned, 'a')).toEqual([
      { rules: [], include: ['b'], exclude: [] },
      { rules: [], include: ['b', 'a'], exclude: [] },
    ]);
  });

  it('puts the exclusion of a failed source that was left out aside when it pins it again', () => {
    const left: LogSourceSelection = {
      rules: [{ defaultsOnly: true }],
      include: [],
      exclude: ['a'],
    };
    expect(retrySteps(left, 'a')).toEqual([
      { rules: [{ defaultsOnly: true }], include: ['a'], exclude: [] },
    ]);
  });
});

describe('whether two selections are the same', () => {
  it('is whether they name and leave out the same sources and have the same rules, in any order', () => {
    const one: LogSourceSelection = {
      rules: [{ text: 'api', where: [{ key: 'part', values: ['app', 'proxy'] }] }],
      include: ['a', 'b'],
      exclude: ['c'],
    };
    const same: LogSourceSelection = {
      rules: [{ where: [{ key: 'part', values: ['proxy', 'app'] }], text: 'api' }],
      include: ['b', 'a'],
      exclude: ['c'],
    };
    expect(sameSelection(one, same)).toBe(true);
    expect(sameSelection(one, { ...same, exclude: [] })).toBe(false);
    expect(sameSelection(one, { ...same, include: ['a'] })).toBe(false);
    expect(sameSelection(one, { ...same, rules: [{ text: 'web' }] })).toBe(false);
    expect(sameSelection(one, { ...same, rules: [] })).toBe(false);
    expect(
      sameSelection(DEFAULT_SELECTION, {
        rules: [{ defaultsOnly: true, text: '' }],
        include: [],
        exclude: [],
      }),
    ).toBe(true);
  });
});

describe('the words of the summary button', () => {
  it('says how many sources of the whole catalog stream', () => {
    expect(triggerText(summary(), { shown: 1, listed: 3 })).toBe('20 of 340 sources');
  });

  it('says how many more match when sources wait, with the limit, and how many failed, when there are some', () => {
    expect(triggerText(summary({ waiting: 318 }), { shown: 1, listed: 3 })).toBe(
      '20 of 340 sources · 318 more match (limit 20)',
    );
    expect(triggerText(summary({ failed: 2 }), { shown: 1, listed: 3 })).toBe(
      '20 of 340 sources · 2 failed',
    );
    expect(triggerText(summary({ waiting: 318, failed: 2 }), { shown: 1, listed: 3 })).toBe(
      '20 of 340 sources · 318 more match (limit 20) · 2 failed',
    );
  });

  it('counts the sources that stream out of the ones the selection takes, and not out of the whole catalog: sixty sources in the catalog, thirty of them selected, twenty streaming', () => {
    const catalog = summary({ total: 60, selected: 30, streaming: 20, waiting: 10 });
    expect(triggerText(catalog, { shown: 1, listed: 3 })).toBe(
      '20 of 30 sources · 10 more match (limit 20)',
    );
    expect(
      triggerText(summary({ total: 340, selected: 20, streaming: 20 }), { shown: 1, listed: 3 }),
    ).toBe('20 of 20 sources');
  });

  it('never says "waiting", which is the strip\'s word for lines held back', () => {
    expect(triggerText(summary({ waiting: 318, failed: 2 }), { shown: 1, listed: 3 })).not.toMatch(
      /waiting/i,
    );
  });

  it('groups the thousands as the strip does', () => {
    expect(
      triggerText(
        summary({ total: 3_400, selected: 3_400, streaming: 1_200, waiting: 2_000, limit: 1_200 }),
        { shown: 1, listed: 3 },
      ),
    ).toBe('1,200 of 3,400 sources · 2,000 more match (limit 1,200)');
  });

  it('counts what it lists when the feed says no counts at all', () => {
    expect(triggerText(undefined, { shown: 3, listed: 5 })).toBe('3 of 5 sources');
  });

  it('says only how many stream when the feed knows neither how many are selected nor how many there are: what it lists is not the size of the catalog', () => {
    expect(
      triggerText(summary({ total: undefined, selected: undefined, streaming: 3 }), {
        shown: 1,
        listed: 7,
      }),
    ).toBe('3 streaming');
    expect(
      triggerText(
        summary({ total: undefined, selected: undefined, streaming: 3, waiting: 4, failed: 1 }),
        { shown: 1, listed: 7 },
      ),
    ).toBe('3 streaming · 4 more match (limit 20) · 1 failed');
  });

  it('counts out of the sources that are selected when the feed knows them and not the size of the catalog, and out of the catalog when it does not know how many are selected', () => {
    expect(
      triggerText(summary({ total: undefined, selected: 5, streaming: 3 }), {
        shown: 1,
        listed: 7,
      }),
    ).toBe('3 of 5 sources');
    expect(
      triggerText(summary({ total: 340, selected: undefined, streaming: 3 }), {
        shown: 1,
        listed: 7,
      }),
    ).toBe('3 of 340 sources');
  });
});

describe('the footer of the picker', () => {
  it('says how many of the catalog are selected and how many stream, with the limit, for the selection that is applied', () => {
    expect(footerText(summary({ selected: 20 }), false)).toBe(
      '20 of 340 selected, 20 stream (limit 20)',
    );
    expect(
      footerText(summary({ total: 60, selected: 30, streaming: 20, waiting: 10 }), false),
    ).toBe('30 of 60 selected, 20 stream, 10 more match (limit 20)');
  });

  it('says how many are selected without the size of the catalog when it does not know it, and leaves the selected out when it does not know how many they are', () => {
    expect(footerText(summary({ total: undefined, selected: 20 }), false)).toBe(
      '20 selected, 20 stream (limit 20)',
    );
    expect(footerText(summary({ selected: undefined, streaming: 3, limit: 5 }), false)).toBe(
      '3 stream (limit 5)',
    );
  });

  it('says how many more match when sources wait, in the words of the summary button', () => {
    expect(footerText(summary({ waiting: 320 }), false)).toBe(
      '340 of 340 selected, 20 stream, 320 more match (limit 20)',
    );
  });

  // Rewritten for the first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft): the footer ended with ", changes not applied", the part a footer that is cut loses first. The sentence that tells what Apply would do comes first.
  it('says first that the changes are not applied while the draft differs', () => {
    expect(footerText(summary({ selected: 20 }), true)).toBe(
      'Changes not applied. 20 of 340 selected, 20 stream (limit 20)',
    );
    expect(footerText(summary({ waiting: 320 }), true)).toBe(
      'Changes not applied. 340 of 340 selected, 20 stream, 320 more match (limit 20)',
    );
  });

  it('says the list of sources is no longer updated when the feed stopped following its catalog', () => {
    expect(footerText(summary({ selected: 20, catalogStopped: true }), false)).toBe(
      `20 of 340 selected, 20 stream (limit 20). ${CATALOG_STOPPED}`,
    );
    expect(footerText(summary({ selected: 20, unlisted: 12 }), false)).toBe(
      '20 of 340 selected, 20 stream (limit 20). 12 sources are not listed',
    );
    expect(footerText(summary({ selected: 20, unlisted: 1 }), false)).toBe(
      '20 of 340 selected, 20 stream (limit 20). 1 source is not listed',
    );
    expect(footerText(summary({ selected: 20, unlisted: 0 }), false)).toBe(
      '20 of 340 selected, 20 stream (limit 20)',
    );
    expect(footerText(summary({ selected: 20, catalogStopped: true }), true)).toBe(
      `Changes not applied. 20 of 340 selected, 20 stream (limit 20). ${CATALOG_STOPPED}`,
    );
    expect(CATALOG_STOPPED).toBe('The list of sources is no longer updated');
  });
});

// The first real run of LOGS-MS (evidence 22-j-nologs-web-logs): the cluster refused the logs of a workload's sources (24 failed of 60). After failures of one class in a row the scheduler holds promotions back, so the 36 that wait
// do not wait for a slot, and the strip still said "0 of 60 sources · 36 more match (limit 20) · 24 failed", with the limit as the reason, and the picker offered to raise it. What the feed says is the class of the failure (in its
// summary) and, for each source it lists, why it waits and how it failed. Nothing here names what a source is: the sentence and the class come from the feed.
describe('the failures behind sources that do not stream', () => {
  const DENIED = 'Access to the logs was denied.';
  const held = summary({
    total: 60,
    selected: 60,
    streaming: 0,
    waiting: 36,
    failed: 24,
    failureClass: 'FORBIDDEN',
  });
  const failedOne: LogSourceListing = {
    id: 'a',
    state: 'failed',
    message: DENIED,
    code: 'FORBIDDEN',
  };
  const heldOne: LogSourceListing = { id: 'b', state: 'waiting', waitingReason: 'breaker' };
  const limitedOne: LogSourceListing = { id: 'c', state: 'waiting', waitingReason: 'limit' };
  const FALLBACK = { shown: 1, listed: 3 };

  describe('what the feed says of them', () => {
    it('is nothing while the limit is why sources wait: the sources stream and the ones that wait have the slots to wait for', () => {
      expect(
        failureOf(
          summary({ streaming: 20, waiting: 318, failed: 2, failureClass: 'FORBIDDEN' }),
          [failedOne, limitedOne],
          undefined,
        ),
      ).toBeUndefined();
      expect(
        failureOf(summary({ streaming: 20, waiting: 318 }), [limitedOne], undefined),
      ).toBeUndefined();
    });

    it('is nothing when nothing fails and nothing waits, and when the feed gives no counts', () => {
      expect(failureOf(summary(), [], undefined)).toBeUndefined();
      expect(failureOf(undefined, [failedOne, heldOne], undefined)).toBeUndefined();
      expect(
        failureOf(summary({ streaming: 0, selected: 2, total: 2, failed: 0 }), [], undefined),
      ).toBeUndefined();
    });

    it('holds the waiting sources back when no source streams and the feed carries the class of the failures: the limit cannot be why they wait', () => {
      expect(failureOf(held, [], undefined)).toMatchObject({
        held: 36,
        failed: 24,
        failureClass: 'FORBIDDEN',
      });
    });

    it('holds them back when the feed says that is why a source waits, though others stream', () => {
      expect(
        failureOf(
          summary({ streaming: 5, waiting: 36, failed: 24, failureClass: 'FORBIDDEN' }),
          [failedOne, heldOne],
          undefined,
        ),
      ).toMatchObject({ held: 36 });
    });

    it('is the failure of a session that has stopped, with nothing held back, when no source streams and none waits, and the feed carries the class', () => {
      expect(
        failureOf(
          summary({
            total: 20,
            selected: 20,
            streaming: 0,
            waiting: 0,
            failed: 20,
            failureClass: 'FORBIDDEN',
          }),
          [failedOne],
          undefined,
        ),
      ).toMatchObject({ held: 0, failed: 20 });
    });

    it("says the feed's sentence for the failure: the words of the first source it lists as failed, and failing that the words of the stalled fact, and failing that the class in words", () => {
      const other: LogSourceListing = { id: 'd', state: 'failed', message: 'Another sentence.' };
      expect(failureOf(held, [other, failedOne], undefined)?.said).toBe('Another sentence.');
      const stalled: LogStalled = {
        failureClass: 'FORBIDDEN',
        failed: 24,
        message: 'The stalled words.',
      };
      expect(failureOf(held, [heldOne], stalled)?.said).toBe('The stalled words.');
      expect(
        failureOf(summary({ ...held, failureClass: 'PERMISSION_DENIED' }), [heldOne], undefined)
          ?.said,
      ).toBe('Permission denied');
      expect(failureOf(held, [{ id: 'e', state: 'failed', message: '  ' }], undefined)?.said).toBe(
        'Forbidden',
      );
    });

    it('says nothing of why when the feed names neither a sentence nor a class', () => {
      expect(
        failureOf(
          summary({ streaming: 0, waiting: 3, failed: 0, failureClass: '' }),
          [heldOne],
          undefined,
        )?.said,
      ).toBe('');
    });
  });

  describe('the words of the summary button', () => {
    it('says how many failed and why, and how many are held back, and never that the limit holds them: the limit is not why they wait', () => {
      const text = triggerText(held, FALLBACK, failureOf(held, [failedOne, heldOne], undefined));
      expect(text).toBe(
        '0 of 60 sources · 24 failed: Access to the logs was denied · 36 held back',
      );
      expect(text).not.toMatch(/limit|more match/);
    });

    it('says the class in words when no source gives a sentence', () => {
      expect(triggerText(held, FALLBACK, failureOf(held, [heldOne], undefined))).toBe(
        '0 of 60 sources · 24 failed: Forbidden · 36 held back',
      );
    });

    it('says no why when the feed names none, and no count of held sources when none are held', () => {
      const quiet = summary({ streaming: 0, waiting: 3, failed: 0, failureClass: '' });
      expect(triggerText(quiet, FALLBACK, failureOf(quiet, [heldOne], undefined))).toBe(
        '0 of 340 sources · 3 held back',
      );
      const stopped = summary({
        total: 20,
        selected: 20,
        streaming: 0,
        waiting: 0,
        failed: 20,
        failureClass: 'FORBIDDEN',
      });
      expect(triggerText(stopped, FALLBACK, failureOf(stopped, [failedOne], undefined))).toBe(
        '0 of 20 sources · 20 failed: Access to the logs was denied',
      );
    });

    it('says the same of failures that hold sources back while others stream', () => {
      const some = summary({
        total: 60,
        selected: 60,
        streaming: 5,
        waiting: 36,
        failed: 19,
        failureClass: 'FORBIDDEN',
      });
      expect(triggerText(some, FALLBACK, failureOf(some, [failedOne, heldOne], undefined))).toBe(
        '5 of 60 sources · 19 failed: Access to the logs was denied · 36 held back',
      );
    });

    it('says what it said when the limit is why sources wait: more match, with the limit, and how many failed', () => {
      const limited = summary({
        streaming: 20,
        waiting: 318,
        failed: 2,
        failureClass: 'FORBIDDEN',
      });
      expect(
        triggerText(limited, FALLBACK, failureOf(limited, [failedOne, limitedOne], undefined)),
      ).toBe('20 of 340 sources · 318 more match (limit 20) · 2 failed');
    });
  });

  describe('the footer of the picker', () => {
    it('says how many failed and why, and how many are held back, with no limit as the reason', () => {
      const text = footerText(held, false, failureOf(held, [failedOne, heldOne], undefined));
      expect(text).toBe(
        '60 of 60 selected, 0 stream, 24 failed: Access to the logs was denied, 36 held back',
      );
      expect(text).not.toMatch(/limit|more match/);
    });

    it('says first that the changes are not applied, and keeps the sentence about the catalog last', () => {
      const stopped = summary({ ...held, catalogStopped: true });
      expect(footerText(stopped, true, failureOf(stopped, [failedOne, heldOne], undefined))).toBe(
        `Changes not applied. 60 of 60 selected, 0 stream, 24 failed: Access to the logs was denied, 36 held back. ${CATALOG_STOPPED}`,
      );
    });

    it('offers no higher limit while failures hold sources back: raising it starts none of them', () => {
      expect(raiseLimitOf(held, failureOf(held, [heldOne], undefined))).toBeUndefined();
      const limited = summary({ streaming: 20, waiting: 320, ceiling: 100 });
      expect(raiseLimitOf(limited, failureOf(limited, [limitedOne], undefined))).toEqual({
        label: 'Raise limit to 100',
        value: 100,
      });
    });
  });

  describe('what the list says when nothing streams', () => {
    it('says it for the sources that failures hold back, which the stalled fact does not cover while sources wait', () => {
      expect(emptyNoticeOf(undefined, failureOf(held, [failedOne, heldOne], undefined))).toBe(
        'No source is streaming · 24 failed: Access to the logs was denied · 36 held back',
      );
    });

    it('says the stalled fact as it did, and adds the sources that are held back when there are some', () => {
      const stalled: LogStalled = { failureClass: 'FORBIDDEN', failed: 20, message: 'Forbidden' };
      expect(emptyNoticeOf(stalled, undefined)).toBe(
        'No source is streaming · 20 failed: Forbidden',
      );
      expect(emptyNoticeOf(stalled, failureOf(held, [heldOne], stalled))).toBe(
        'No source is streaming · 20 failed: Forbidden · 36 held back',
      );
    });

    it('says nothing while a source streams, and while the limit is why sources wait', () => {
      const some = summary({ streaming: 5, waiting: 36, failed: 19, failureClass: 'FORBIDDEN' });
      expect(
        emptyNoticeOf(undefined, failureOf(some, [failedOne, heldOne], undefined)),
      ).toBeUndefined();
      expect(
        emptyNoticeOf(
          undefined,
          failureOf(summary({ streaming: 20, waiting: 318 }), [limitedOne], undefined),
        ),
      ).toBeUndefined();
      expect(emptyNoticeOf(undefined, undefined)).toBeUndefined();
    });
  });
});

describe('the sentence the status strip says after the state', () => {
  const running = { state: 'streaming' } as const;

  it("is the refusal of a change before anything else while the session can still choose its sources: it is the person's news", () => {
    expect(
      statusNoteOf('The sources were not changed.', {
        ...running,
        endMessage: 'The read ended.',
        summary: summary({ catalogStopped: true }),
      }),
    ).toBe('The sources were not changed.');
    expect(statusNoteOf('The sources were not changed.', { state: 'paused' })).toBe(
      'The sources were not changed.',
    );
  });

  it('says after the end how many sources the list leaves out: what the session listed is still what a person reads', () => {
    expect(
      statusNoteOf(undefined, {
        state: 'ended',
        endMessage: 'The read ended.',
        summary: summary({ unlisted: 12 }),
      }),
    ).toBe('The read ended. 12 sources are not listed.');
    expect(statusNoteOf(undefined, { state: 'ended', summary: summary({ unlisted: 1 }) })).toBe(
      '1 source is not listed.',
    );
    expect(statusNoteOf(undefined, { state: 'failed', summary: summary({ unlisted: 12 }) })).toBe(
      '12 sources are not listed.',
    );
  });

  it("is how the session ended, and not a refusal that came before the end: the person's news is over with the session, and the words of the end stay", () => {
    expect(
      statusNoteOf('The sources were not changed.', {
        state: 'ended',
        endMessage: 'The read ended.',
      }),
    ).toBe('The read ended.');
    expect(statusNoteOf('The sources were not changed.', { state: 'ended' })).toBeUndefined();
    expect(statusNoteOf('The sources were not changed.', { state: 'failed' })).toBeUndefined();
  });

  it('is how the session ended, as the feed worded it, once it ended, and nothing of an end while it runs', () => {
    expect(
      statusNoteOf(undefined, {
        state: 'ended',
        endMessage: 'The read ended: 3 sources were not read.',
      }),
    ).toBe('The read ended: 3 sources were not read.');
    expect(
      statusNoteOf(undefined, {
        ...running,
        endMessage: 'The read ended: 3 sources were not read.',
      }),
    ).toBeUndefined();
    expect(
      statusNoteOf(undefined, { state: 'paused', endMessage: 'The read ended.' }),
    ).toBeUndefined();
    expect(statusNoteOf(undefined, { state: 'ended' })).toBeUndefined();
  });

  it('says the list of sources is no longer updated while the session runs and the feed stopped following its catalog, as a sentence', () => {
    expect(
      statusNoteOf(undefined, { ...running, summary: summary({ catalogStopped: true }) }),
    ).toBe(`${CATALOG_STOPPED}.`);
    expect(
      statusNoteOf(undefined, { state: 'paused', summary: summary({ catalogStopped: true }) }),
    ).toBe(`${CATALOG_STOPPED}.`);
    expect(
      statusNoteOf(undefined, { ...running, summary: summary({ catalogStopped: false }) }),
    ).toBeUndefined();
    expect(
      statusNoteOf(undefined, { ...running, summary: summary({ catalogStopped: undefined }) }),
    ).toBeUndefined();
  });

  it('says nothing of the catalog once the session is over: nothing follows it then', () => {
    expect(
      statusNoteOf(undefined, { state: 'ended', summary: summary({ catalogStopped: true }) }),
    ).toBeUndefined();
    expect(
      statusNoteOf(undefined, { state: 'failed', summary: summary({ catalogStopped: true }) }),
    ).toBeUndefined();
  });
});

describe('what became of a reading the reader asked for, in the strip', () => {
  const running = { state: 'streaming' } as const;
  const ended = (id: string): LogSourceListing => ({
    id,
    state: 'ended',
    message: 'No previous instance',
  });
  const streaming = (id: string): LogSourceListing => ({ id, state: 'streaming' });
  const NEWS = 'Read again: last 15 minutes';

  it("is said when nothing of the feed's own outranks it, whether the feed lists sources or not", () => {
    expect(statusNoteOf(undefined, running, NEWS)).toBe(NEWS);
    expect(
      statusNoteOf(undefined, { ...running, sources: [streaming('a'), ended('b')] }, NEWS),
    ).toBe(NEWS);
    expect(statusNoteOf(undefined, { state: 'paused', sources: [] }, NEWS)).toBe(NEWS);
  });

  it("ranks below that the list of sources is no longer updated: the feed's own fact, which the strip has no other word for", () => {
    expect(
      statusNoteOf(undefined, { ...running, summary: summary({ catalogStopped: true }) }, NEWS),
    ).toBe(`${CATALOG_STOPPED}.`);
  });

  it("ranks below that every source ended, which the kit's strip says itself: the host says nothing, so that its sentence is the one that shows", () => {
    expect(
      statusNoteOf(undefined, { ...running, sources: [ended('a'), ended('b')] }, NEWS),
    ).toBeUndefined();
    expect(
      statusNoteOf(undefined, { state: 'paused', sources: [ended('a')] }, NEWS),
    ).toBeUndefined();
    // A source that still streams, one that is not followed, and a feed the strip says nothing of while it starts, leave it said.
    expect(
      statusNoteOf(undefined, { ...running, sources: [ended('a'), streaming('b')] }, NEWS),
    ).toBe(NEWS);
    expect(
      statusNoteOf(
        undefined,
        { ...running, sources: [ended('a'), { id: 'b', state: 'failed' }] },
        NEWS,
      ),
    ).toBe(NEWS);
    expect(statusNoteOf(undefined, { state: 'starting', sources: [ended('a')] }, NEWS)).toBe(NEWS);
  });

  it("ranks below the refusal of a change of the sources, which is the person's own news and stands until they ask again", () => {
    expect(statusNoteOf('The sources were not changed.', running, NEWS)).toBe(
      'The sources were not changed.',
    );
    expect(
      statusNoteOf('The sources were not changed.', { ...running, sources: [ended('a')] }, NEWS),
    ).toBe('The sources were not changed.');
  });

  it('is not said once the session is over: how it ended is what the strip says', () => {
    expect(statusNoteOf(undefined, { state: 'ended', endMessage: 'The read ended.' }, NEWS)).toBe(
      'The read ended.',
    );
    expect(statusNoteOf(undefined, { state: 'ended' }, NEWS)).toBeUndefined();
    expect(statusNoteOf(undefined, { state: 'failed' }, NEWS)).toBeUndefined();
  });
});

describe('the limit the picker offers to raise', () => {
  it('is the number of sources that are selected, up to what the feed allows, when sources wait', () => {
    expect(raiseLimitOf(summary({ waiting: 320 }))).toEqual({
      label: 'Raise limit to 100',
      value: 100,
    });
    expect(raiseLimitOf(summary({ waiting: 40, selected: 60 }))).toEqual({
      label: 'Raise limit to 60',
      value: 60,
    });
  });

  it('is the sources that stream and wait when the feed does not say how many are selected', () => {
    expect(raiseLimitOf(summary({ waiting: 30, selected: undefined }))).toEqual({
      label: 'Raise limit to 50',
      value: 50,
    });
  });

  it('is not offered when nothing waits, or when the limit is as high as it goes, or the number of selected sources is no more than the limit', () => {
    expect(raiseLimitOf(summary({ waiting: 0 }))).toBeUndefined();
    expect(raiseLimitOf(summary({ waiting: undefined }))).toBeUndefined();
    expect(raiseLimitOf(summary({ waiting: 300, limit: 100 }))).toBeUndefined();
    expect(raiseLimitOf(summary({ waiting: 5, selected: 20 }))).toBeUndefined();
  });
});

describe('what the list says when nothing streams', () => {
  const stalled = (patch: Partial<LogStalled> = {}): LogStalled => ({
    failureClass: 'FORBIDDEN',
    failed: 20,
    message: 'Forbidden',
    ...patch,
  });

  it("says no source streams, how many failed and why, in the feed's sentence", () => {
    expect(stalledText(stalled())).toBe('No source is streaming · 20 failed: Forbidden');
    expect(stalledText(stalled({ failed: 1, message: 'The source is gone.' }))).toBe(
      'No source is streaming · 1 failed: The source is gone.',
    );
  });

  it('says the class of the failure in words when the feed gave no sentence, and says no more than the count when it gave neither', () => {
    expect(stalledText(stalled({ message: '  ', failureClass: 'PERMISSION_DENIED' }))).toBe(
      'No source is streaming · 20 failed: Permission denied',
    );
    expect(stalledText(stalled({ message: '', failureClass: undefined, failed: 3 }))).toBe(
      'No source is streaming · 3 failed',
    );
  });
});

describe('what the list says when every source ended', () => {
  const ended = (id: string, message?: string): LogSourceListing => ({
    id,
    label: id,
    state: 'ended',
    selected: true,
    ...(message === undefined ? {} : { message }),
  });

  it("says that every source ended, and the feed's words when the sources that have some all say the same: a source that has nothing more to give is not a failure", () => {
    expect(
      endedNoticeOf([ended('a', 'No previous instance'), ended('b', 'No previous instance')]),
    ).toBe('Every source has ended: No previous instance');
    expect(endedNoticeOf([ended('a', 'No previous instance'), ended('b')])).toBe(
      'Every source has ended: No previous instance',
    );
    expect(endedNoticeOf([ended('a', 'The source finished.')])).toBe(
      'Every source has ended: The source finished',
    );
  });

  it('says only that every source ended when the sources gave different words, or none', () => {
    expect(
      endedNoticeOf([ended('a', 'No previous instance'), ended('b', 'The source finished')]),
    ).toBe('Every source has ended');
    expect(endedNoticeOf([ended('a'), ended('b', '  ')])).toBe('Every source has ended');
  });

  it('leaves out the sources that are only in the catalog or are gone from it, as the strip does: they are not followed', () => {
    const listing: readonly LogSourceListing[] = [
      ended('a', 'No previous instance'),
      { id: 'b', label: 'b', state: 'available', selected: false },
      { id: 'c', label: 'c', state: 'removed' },
    ];
    expect(endedNoticeOf(listing)).toBe('Every source has ended: No previous instance');
  });

  it('says nothing while a source streams, waits, connects, fails or is not openable yet: something is still to come, or the failure is another sentence', () => {
    for (const state of [
      'streaming',
      'waiting',
      'pending',
      'connecting',
      'reconnecting',
      'failed',
    ] as const) {
      expect(
        endedNoticeOf([
          ended('a', 'No previous instance'),
          { id: 'b', label: 'b', state, selected: true },
        ]),
      ).toBeUndefined();
    }

    expect(
      endedNoticeOf([ended('a', 'No previous instance'), { id: 'b', label: 'b', selected: true }]),
    ).toBeUndefined();
  });

  it('says nothing for a listing with no source that ended: the feed lists none, or only sources that are not followed', () => {
    expect(endedNoticeOf([])).toBeUndefined();
    expect(
      endedNoticeOf([{ id: 'a', label: 'a', state: 'available', selected: false }]),
    ).toBeUndefined();
  });
});

describe('what a refused change says', () => {
  it('says the sources were not changed, and why, as the plugin said it, in one sentence', () => {
    expect(failureNote(new Error('The log session is closed.'))).toBe(
      'The sources were not changed: The log session is closed.',
    );
    expect(failureNote(new Error('the selection names too many sources'))).toBe(
      'The sources were not changed: the selection names too many sources.',
    );
  });

  it('says it with no reason when the plugin gave none', () => {
    expect(failureNote(new Error('  '))).toBe('The sources were not changed.');
    expect(failureNote(undefined)).toBe('The sources were not changed.');
    expect(failureNote('boom')).toBe('The sources were not changed: boom.');
  });

  it('says what became of the sources when a change made in steps was refused after its first step: they were put back, or they were changed in part and could not be', () => {
    expect(failureNote(new Error('The plugin refused the pin.'), 'restored')).toBe(
      'The sources were put back as they were: The plugin refused the pin.',
    );
    expect(failureNote(new Error('The plugin refused the pin.'), 'partial')).toBe(
      'The sources were changed in part and could not be put back: The plugin refused the pin.',
    );
    expect(failureNote(new Error(' '), 'restored')).toBe('The sources were put back as they were.');
    expect(failureNote(undefined, 'partial')).toBe(
      'The sources were changed in part and could not be put back.',
    );
  });
});

describe('the selection of "Show all"', () => {
  const DEFAULT_RULE = { defaultsOnly: true };

  it('keeps the rules and the pins the selection has, adds the default rule, and forgets every exclusion: the sources that were left out come back by the rules that took them', () => {
    const selection: LogSourceSelection = {
      rules: [{ text: 'api' }],
      include: ['p'],
      exclude: ['a', 'b'],
    };
    expect(turnedAllOn(selection, ['a'])).toEqual({
      rules: [{ text: 'api' }, DEFAULT_RULE],
      include: ['p'],
      exclude: [],
    });
  });

  it('pins a listed source that the selection did not leave out and does not take, which a person who shows every source means to see: the default rule may not cover it', () => {
    const selection: LogSourceSelection = { rules: [DEFAULT_RULE], include: [], exclude: ['a'] };
    expect(turnedAllOn(selection, ['a', 'init'])).toEqual({
      rules: [DEFAULT_RULE],
      include: ['init'],
      exclude: [],
    });
  });

  it('adds the default rule once, and does not name a source it names already', () => {
    expect(turnedAllOn({ rules: [DEFAULT_RULE], include: [], exclude: [] }, ['x'])).toEqual({
      rules: [DEFAULT_RULE],
      include: ['x'],
      exclude: [],
    });
    expect(turnedAllOn({ rules: [], include: ['a'], exclude: [] }, ['a', 'b'])).toEqual({
      rules: [DEFAULT_RULE],
      include: ['a', 'b'],
      exclude: [],
    });
    expect(
      turnedAllOn({ rules: [{ defaultsOnly: true, text: '' }], include: [], exclude: [] }, []),
    ).toEqual({ rules: [{ defaultsOnly: true, text: '' }], include: [], exclude: [] });
  });

  it('is not the default selection when the selection has more: the pins of a hand-picked choice are kept, as the rules of a search are', () => {
    const picked: LogSourceSelection = { rules: [], include: ['a', 'b'], exclude: ['c'] };
    expect(sameSelection(turnedAllOn(picked, []), DEFAULT_SELECTION)).toBe(false);
    expect(turnedAllOn(picked, [])).toEqual({
      rules: [DEFAULT_RULE],
      include: ['a', 'b'],
      exclude: [],
    });
  });
});

describe('a row of the picker', () => {
  const row = (patch: Partial<LogSourceRow> = {}): LogSourceRow => ({
    id: 'instance-001/main',
    label: 'instance-001/main',
    labels: { instance: 'instance-001', part: 'main' },
    state: 'streaming',
    selected: true,
    pinned: false,
    kind: 'log',
    default: true,
    ...patch,
  });

  it("is the feed's row: its id, label, values of the dimensions, whether it is in the default set, and its state", () => {
    expect(rowOf(row(), 20)).toEqual({
      id: 'instance-001/main',
      label: 'instance-001/main',
      values: { instance: 'instance-001', part: 'main' },
      default: true,
      state: 'streaming',
      note: undefined,
    });
    expect(rowOf(row({ default: false, state: 'available', selected: false }), 20)).toMatchObject({
      default: false,
      state: 'available',
    });
  });

  it('carries the visual the feed gave the source, to its row and to nothing else: what the picker draws before the label, and a row of the feed that has none has none', () => {
    const visual = {
      visual: 'res:["acme","north","items","item-1"]#container/main',
      type: 'type:acme/items',
    };
    expect(rowOf(row({ visual }), 20).visual).toBe(visual);
    expect(rowOf(row(), 20).visual).toBeUndefined();
  });

  it("says in its note why a source waits, in the feed's words, or with the limit when the reason is the limit", () => {
    expect(rowOf(row({ state: 'waiting', waitingReason: 'limit' }), 20).note).toBe(
      'limit 20 reached',
    );
    expect(rowOf(row({ state: 'waiting', waitingReason: 'limit' }), undefined).note).toBe(
      'limit reached',
    );
    expect(
      rowOf(row({ state: 'waiting', waitingReason: 'limit', message: 'The first 20 stream' }), 20)
        .note,
    ).toBe('The first 20 stream');
    expect(rowOf(row({ state: 'waiting', waitingReason: 'breaker' }), 20).note).toBe(
      'held back until the failures stop',
    );
    expect(rowOf(row({ state: 'waiting' }), 20).note).toBeUndefined();
  });

  it("says in its note how a source failed: the feed's words, else the class of the failure", () => {
    expect(rowOf(row({ state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }), 20).note).toBe(
      'Forbidden',
    );
    expect(rowOf(row({ state: 'failed', code: 'FORBIDDEN' }), 20).note).toBe('FORBIDDEN');
    expect(
      rowOf(row({ state: 'reconnecting', message: 'the connection was reset' }), 20).note,
    ).toBe('the connection was reset');
  });
});

describe('the states of the picker', () => {
  it("are the feed's nine, each with the word a person says and the role that gives it its glyph, so that a state is never colour alone", () => {
    expect(PICKER_STATES.map((state) => state.id)).toEqual([
      'streaming',
      'connecting',
      'reconnecting',
      'waiting',
      'pending',
      'ended',
      'failed',
      'available',
      'removed',
    ]);
    expect(PICKER_STATES.find((state) => state.id === 'failed')).toMatchObject({
      label: 'Failed',
      role: 'error',
    });
    expect(PICKER_STATES.find((state) => state.id === 'available')).toMatchObject({
      label: 'Not selected',
    });
    expect(PICKER_STATES.filter((state) => state.queued === true).map((state) => state.id)).toEqual(
      ['waiting', 'pending'],
    );
  });
});

describe('waitingNoticeOf', () => {
  const waits = (
    id: string,
    reason: string | undefined,
    state: 'pending' | 'streaming' | 'ended' = 'pending',
  ): LogSourceListing => ({
    id,
    label: `web/${id}`,
    state,
    selected: true,
    ...(reason === undefined ? {} : { labels: { waiting: reason } }),
  });

  it('names the one source and what it waits for, and counts several with each reason once', () => {
    expect(waitingNoticeOf([waits('app', 'ImagePullBackOff')])).toBe(
      'web/app is waiting to start: ImagePullBackOff',
    );
    expect(
      waitingNoticeOf([
        waits('a', 'ImagePullBackOff'),
        waits('b', 'ImagePullBackOff'),
        waits('c', 'CreateContainerConfigError'),
      ]),
    ).toBe('3 sources are waiting to start: ImagePullBackOff, CreateContainerConfigError');
  });

  it('speaks of the sources that wait though others have ended (a finished init container), and of nothing once all have', () => {
    expect(
      waitingNoticeOf([waits('setup', undefined, 'ended'), waits('app', 'ImagePullBackOff')]),
    ).toBe('web/app is waiting to start: ImagePullBackOff');
    expect(waitingNoticeOf([waits('setup', undefined, 'ended')])).toBeUndefined();
  });

  it('says nothing while a source that is followed has started, or waits for no word of a start', () => {
    expect(
      waitingNoticeOf([waits('a', 'ImagePullBackOff'), waits('b', undefined)]),
    ).toBeUndefined();
    expect(waitingNoticeOf([waits('a', 'ContainerCreating', 'streaming')])).toBeUndefined();
    expect(
      waitingNoticeOf([{ ...waits('a', 'ImagePullBackOff'), selected: false }]),
    ).toBeUndefined();
  });
});
