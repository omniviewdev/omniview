import { describe, expect, it } from 'vitest';
import { UNLOADED_CAUSE, type Session } from '../../core/panel';
import { cardOf } from '../card';
import { completeLogCard, logCardOf, summaryFact } from './card';
import { DEFAULT_SELECTION } from './catalog';
import type { LogSessionRecord } from './LogStreams';

// What the hover card of a Logs session says (ch16 SCD1; the mock's `cardFor`): the kind, the resource as a link, the facts between the resource and the state (the sources, and that the reader paused),
// and the state in the words of a log. The host owns it: a plugin tells it what it must know (its resource) when it opens the session. The shell completes it (`../card.ts`): `Open <resource>` first,
// the session's cause as the reason of a failure, at most two buttons.

const session = (patch: Partial<Session> = {}): Session => ({
  id: 's1',
  tool: 'logs',
  plugin: 'acme',
  title: 'orders-api/app',
  scope: 'north',
  state: 'running',
  since: 0,
  cause: '',
  ...patch,
});

const record = (patch: Partial<LogSessionRecord> = {}): LogSessionRecord => ({
  id: 'item/orders-api/app',
  plugin: 'acme',
  resource: {
    label: 'Item orders-api',
    kind: 'Item',
    icon: 'layers',
    route: { plugin: 'acme', contribution: 'item', params: { name: 'orders-api' } },
  },
  snapshot: { state: 'streaming', paused: false, cause: undefined },
  selection: DEFAULT_SELECTION,
  limit: undefined,
  since: undefined,
  previous: false,
  options: undefined,
  ...patch,
});

const TOOL = { label: 'Logs', icon: 'scroll-text' };

describe('the card of a Logs session', () => {
  it("is a Logs card: its kind, its glyph and the resource it belongs to, as a link to the resource's page", () => {
    const card = logCardOf(session(), record());
    expect(card.kind).toBe('Logs');
    expect(card.icon).toBe('scroll-text');
    expect(card.resource).toEqual({
      label: 'Item orders-api',
      kind: 'Item',
      icon: 'layers',
      route: { plugin: 'acme', contribution: 'item', params: { name: 'orders-api' } },
    });
  });

  it('makes the route a route of the tab model, whatever way the plugin spelled it', () => {
    const card = logCardOf(
      session(),
      record({
        resource: {
          label: 'Item orders-api',
          route: {
            plugin: 'acme',
            contribution: 'item',
            params: { name: 'orders-api', zone: 'x' },
          },
        },
      }),
    );
    expect(card.resource?.route).toMatchObject({
      plugin: 'acme',
      contribution: 'item',
      params: { name: 'orders-api', zone: 'x' },
    });
  });

  it('is text, not a link, for a resource whose route the model does not know (a plain label stays)', () => {
    const card = logCardOf(
      session(),
      record({ resource: { label: 'Item orders-api', route: { plugin: '', contribution: '' } } }),
    );
    expect(card.resource).toMatchObject({ label: 'Item orders-api' });
    expect(card.resource?.route).toBeUndefined();
  });

  it('names the one source of a session, and lists several (three, then how many more)', () => {
    expect(
      logCardOf(
        session(),
        record({
          snapshot: {
            state: 'streaming',
            paused: false,
            cause: undefined,
            sources: [{ id: 'orders-api/app' }],
          },
        }),
      ).facts,
    ).toEqual([['Source', 'orders-api/app']]);
    expect(
      logCardOf(
        session(),
        record({
          snapshot: {
            state: 'streaming',
            paused: false,
            cause: undefined,
            sources: [{ id: 'a' }, { id: 'b' }],
          },
        }),
      ).facts,
    ).toEqual([['Sources', 'a, b']]);
    expect(
      logCardOf(
        session(),
        record({
          snapshot: {
            state: 'streaming',
            paused: false,
            cause: undefined,
            sources: ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id })),
          },
        }),
      ).facts,
    ).toEqual([['Sources', 'a, b, c and 2 more']]);
  });

  it("names a source by the label the feed gave it, as the log's rows do, and by its id when it gave none", () => {
    const sources = [
      { id: 'orders-api/app', label: 'app' },
      { id: 'orders-api/worker', label: '' },
      { id: 'orders-api/audit' },
    ];
    expect(
      logCardOf(
        session(),
        record({ snapshot: { state: 'streaming', paused: false, cause: undefined, sources } }),
      ).facts,
    ).toEqual([['Sources', 'app, orders-api/worker, orders-api/audit']]);
  });

  it('says after a listing update what the rows of the log say: the label the latest listing gives, and the id when it gives none', () => {
    const listed = (sources: ReadonlyArray<{ readonly id: string; readonly label?: string }>) =>
      logCardOf(
        session(),
        record({ snapshot: { state: 'streaming', paused: false, cause: undefined, sources } }),
      ).facts;
    expect(listed([{ id: 'orders-api/app', label: 'app' }])).toEqual([['Source', 'app']]);
    expect(listed([{ id: 'orders-api/app' }])).toEqual([['Source', 'orders-api/app']]);
    expect(listed([{ id: 'orders-api/app', label: '' }])).toEqual([['Source', 'orders-api/app']]);
  });

  it('says nothing of sources a feed does not list: a fact with no text is left out', () => {
    expect(logCardOf(session(), record()).facts).toEqual([]);
    expect(
      logCardOf(
        session(),
        record({ snapshot: { state: 'streaming', paused: false, cause: undefined, sources: [] } }),
      ).facts,
    ).toEqual([]);
  });

  it('says how many of the sources stream when the feed counts a set of them, in place of naming a few: the card of a log of hundreds of sources is not a list of three', () => {
    const summary = {
      total: 340,
      selected: 340,
      streaming: 20,
      waiting: 318,
      pending: 0,
      failed: 2,
      failureClass: 'forbidden',
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: false,
    };
    const snapshot = {
      state: 'streaming' as const,
      paused: false,
      cause: undefined,
      sources: [{ id: 'a' }, { id: 'b' }],
      summary,
    };
    expect(logCardOf(session(), record({ snapshot })).facts).toEqual([
      ['Sources', '20 of 340 streaming · 2 failed'],
    ]);
    expect(
      logCardOf(
        session(),
        record({ snapshot: { ...snapshot, summary: { ...summary, failed: 0 } } }),
      ).facts,
    ).toEqual([['Sources', '20 of 340 streaming']]);
    expect(
      logCardOf(
        session(),
        record({
          snapshot: {
            ...snapshot,
            summary: { ...summary, total: 1, selected: 1, streaming: 1, failed: 0 },
            sources: [{ id: 'a' }],
          },
        }),
      ).facts,
    ).toEqual([['Source', 'a']]);
  });

  it('counts the sources that stream out of the ones the selection takes, as the summary button does, and not out of the whole catalog', () => {
    const summary = {
      total: 60,
      selected: 30,
      streaming: 20,
      waiting: 10,
      pending: 0,
      failed: 2,
      failureClass: '',
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: false,
    };
    const snapshot = {
      state: 'streaming' as const,
      paused: false,
      cause: undefined,
      sources: [{ id: 'a' }, { id: 'b' }],
      summary,
    };
    expect(summaryFact(summary)).toEqual(['Sources', '20 of 30 streaming · 2 failed']);
    expect(logCardOf(session(), record({ snapshot })).facts).toEqual([
      ['Sources', '20 of 30 streaming · 2 failed'],
    ]);
    // One source selected of sixty: the card names it instead.
    expect(summaryFact({ ...summary, selected: 1, streaming: 1, failed: 0 })).toBeUndefined();
  });

  it('counts out of the catalog when the feed does not say how many are selected, and says only how many stream when it knows neither', () => {
    const summary = {
      total: 340,
      streaming: 20,
      waiting: 0,
      pending: 0,
      failed: 0,
      failureClass: '',
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: false,
    };
    expect(summaryFact(summary)).toEqual(['Sources', '20 of 340 streaming']);
    expect(summaryFact({ ...summary, total: undefined })).toEqual(['Sources', '20 streaming']);
    expect(summaryFact({ ...summary, total: undefined, failed: 2 })).toEqual([
      'Sources',
      '20 streaming · 2 failed',
    ]);
    expect(summaryFact({ ...summary, total: undefined, streaming: 1 })).toBeUndefined();
  });

  it('says that the reader paused it, as a fact: the session is still running', () => {
    const card = logCardOf(
      session(),
      record({
        snapshot: {
          state: 'paused',
          paused: true,
          cause: undefined,
          sources: [{ id: 'orders-api/app' }],
        },
      }),
    );
    expect(card.facts).toEqual([
      ['Source', 'orders-api/app'],
      ['Paused', 'Yes'],
    ]);
    expect(card.state?.label).toBe('Streaming');
  });

  it('does not say paused of a session that is over: the pause outlives the end in the feed, and means nothing then', () => {
    const ended = logCardOf(
      session({ state: 'ended' }),
      record({ snapshot: { state: 'ended', paused: true, cause: undefined } }),
    );
    expect(ended.facts).toEqual([]);
    const failed = logCardOf(
      session({ state: 'failed', cause: 'The log stream stopped. x.' }),
      record({
        snapshot: { state: 'failed', paused: true, cause: { stage: 'source', message: 'x' } },
      }),
    );
    expect(failed.facts).toEqual([]);
  });

  it("says how far back the session is read from when the reader chose a range, as a fact named with the plugin's own label for it, and the choice in words: a card is made when it opens, and says what is in force", () => {
    const options = { since: { label: 'Since' } };
    const range = { id: '15m', from: new Date('2026-12-02T09:45:00Z') } as const;
    expect(logCardOf(session(), record({ since: range, options })).facts).toEqual([
      ['Since', 'Last 15 minutes'],
    ]);
    expect(
      logCardOf(
        session(),
        record({
          since: { id: '1h', from: new Date('2026-12-02T09:00:00Z') },
          options: { since: { label: 'From' } },
        }),
      ).facts,
    ).toEqual([['From', 'Last hour']]);
  });

  it('says nothing of a range the session was not read from, and of one the feed does not say it supports: there is no word for it', () => {
    expect(logCardOf(session(), record({ options: { since: { label: 'Since' } } })).facts).toEqual(
      [],
    );
    expect(
      logCardOf(session(), record({ since: { id: '5m', from: new Date('2026-12-02T09:55:00Z') } }))
        .facts,
    ).toEqual([]);
  });

  it("says the previous reading is on with the plugin's own label for it, as it says that the reader paused: the host has no word of its own for it", () => {
    const options = { previous: { label: 'Previous instance' } };
    expect(logCardOf(session(), record({ previous: true, options })).facts).toEqual([
      ['Previous instance', 'Yes'],
    ]);
    expect(logCardOf(session(), record({ previous: false, options })).facts).toEqual([]);
    expect(logCardOf(session(), record({ previous: true })).facts).toEqual([]);
  });

  it('puts the range and the previous reading after the sources and before the pause, in that order', () => {
    const snapshot = {
      state: 'paused' as const,
      paused: true,
      cause: undefined,
      sources: [{ id: 'a' }, { id: 'b' }],
    };
    const options = { since: { label: 'Since' }, previous: { label: 'Previous instance' } };
    const range = { id: '5m', from: new Date('2026-12-02T09:55:00Z') } as const;
    expect(
      logCardOf(session(), record({ snapshot, since: range, previous: true, options })).facts,
    ).toEqual([
      ['Sources', 'a, b'],
      ['Since', 'Last 5 minutes'],
      ['Previous instance', 'Yes'],
      ['Paused', 'Yes'],
    ]);
  });

  it('words the state as the mock does for a log, and a creation that failed as one that never started', () => {
    expect(
      logCardOf(
        session({ state: 'starting' }),
        record({ snapshot: { state: 'starting', paused: false, cause: undefined } }),
      ).state?.label,
    ).toBe('Connecting');
    expect(logCardOf(session({ state: 'running' }), record()).state?.label).toBe('Streaming');
    expect(
      logCardOf(
        session({ state: 'ended' }),
        record({ snapshot: { state: 'ended', paused: false, cause: undefined } }),
      ).state?.label,
    ).toBe('Stream ended');
    expect(
      logCardOf(
        session({ state: 'failed' }),
        record({
          snapshot: { state: 'failed', paused: false, cause: { stage: 'source', message: 'x' } },
        }),
      ).state?.label,
    ).toBe('Failed');
    expect(
      logCardOf(
        session({ state: 'failed' }),
        record({
          snapshot: { state: 'failed', paused: false, cause: { stage: 'create', message: 'x' } },
        }),
      ).state?.label,
    ).toBe('Failed to start');
  });

  it('brings no button of its own: the shell adds `Open <resource>`, and a Logs session has nothing else the host can do for it (at most two, whatever is added)', () => {
    expect(logCardOf(session(), record()).actions).toBeUndefined();
  });

  it('is still a card for a session the registry holds no stream for (one restored from the last run, or whose plugin came back): the words of an ended log, and the resource the session itself remembers', () => {
    const card = logCardOf(
      session({
        state: 'ended',
        cause: 'Restored from the last session.',
        route: { plugin: 'acme', contribution: 'item', params: { name: 'orders-api' } },
      }),
      undefined,
    );
    expect(card).toMatchObject({
      kind: 'Logs',
      icon: 'scroll-text',
      state: { label: 'Stream ended' },
    });
    expect(card.resource).toBeUndefined();
    const resolved = cardOf(
      session({
        state: 'ended',
        cause: 'Restored from the last session.',
        route: { plugin: 'acme', contribution: 'item', params: { name: 'orders-api' } },
      }),
      TOOL,
      card,
      Date.now(),
    );
    expect(resolved.resource).toMatchObject({ label: 'orders-api/app' });
    expect(resolved.state.reason).toBe('Restored from the last session.');
  });
});

describe('the card as the shell completes it', () => {
  it("opens with `Open Item` first, shows the plugin's resource and the failure's reason, and never more than two buttons", () => {
    const failed = session({
      state: 'failed',
      cause: 'The log stream stopped. Failed to reconnect after 5 attempts.',
    });
    const resolved = cardOf(
      failed,
      TOOL,
      logCardOf(
        failed,
        record({
          snapshot: { state: 'failed', paused: false, cause: { stage: 'source', message: 'x' } },
        }),
      ),
      Date.now(),
    );
    expect(resolved.kind).toBe('Logs');
    expect(resolved.resource?.label).toBe('Item orders-api');
    expect(resolved.actions.map((action) => action.label)).toEqual(['Open Item']);
    expect(resolved.state).toMatchObject({
      label: 'Failed',
      role: 'error',
      reason: 'The log stream stopped. Failed to reconnect after 5 attempts.',
    });
  });

  it('says why a session ended when its plugin was unloaded, and not only that it ended: the cause the panel wrote is the reason the card gives, for the session that comes back with its plugin', () => {
    const unloaded = session({ state: 'ended', cause: UNLOADED_CAUSE });
    const resolved = cardOf(unloaded, TOOL, logCardOf(unloaded, undefined), Date.now());
    expect(resolved.state).toMatchObject({
      label: 'Stream ended',
      role: 'stopped',
      reason: 'The plugin was unloaded.',
    });
  });
});

describe("the host's card completed by the plugin's", () => {
  it("keeps the host's members where the plugin leaves them out: an own key holding `undefined`, as the plugin handle writes the members a plugin did not give, does not erase the host's", () => {
    const host = logCardOf(
      session(),
      record({
        snapshot: {
          state: 'streaming',
          paused: false,
          cause: undefined,
          sources: [{ id: 'orders-api/app' }],
        },
      }),
    );
    const completed = completeLogCard(host, {
      kind: undefined,
      icon: undefined,
      resource: undefined,
      facts: undefined,
      state: undefined,
      actions: [
        {
          label: 'Copy name',
          icon: undefined,
          onSelect: () => undefined,
          disabledReason: undefined,
        },
      ],
    });
    expect(completed).toMatchObject({
      kind: 'Logs',
      icon: 'scroll-text',
      resource: { label: 'Item orders-api' },
      facts: [['Source', 'orders-api/app']],
      state: { label: 'Streaming' },
    });
    expect(completed.actions).toHaveLength(1);
  });

  it('appends the sources the summary counts after the facts the plugin gives, and lets a fact of the plugin with the same label replace it', () => {
    const host = logCardOf(session(), record());
    const sources = ['Sources', '20 of 340 streaming'] as const;
    expect(completeLogCard(host, { facts: [['Region', 'north']] }, sources).facts).toEqual([
      ['Region', 'north'],
      sources,
    ]);
    expect(completeLogCard(host, { facts: [['Sources', 'every worker']] }, sources).facts).toEqual([
      ['Sources', 'every worker'],
    ]);
    expect(completeLogCard(host, { kind: 'Stream' }, sources).facts).toBe(host.facts);
  });

  it("lets the plugin's words win where it gives them, and is the host's card when the plugin gives none", () => {
    const host = logCardOf(session(), record());
    expect(completeLogCard(host, { kind: 'Stream', facts: [['Source', 'x']] })).toMatchObject({
      kind: 'Stream',
      facts: [['Source', 'x']],
      icon: 'scroll-text',
    });
    expect(completeLogCard(host, undefined)).toBe(host);
  });
});
