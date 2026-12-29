import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from 'vitest';
import type { ExtensionBinding } from './extensionAuthority';
import {
  ExtensionDiagnostics,
  MAX_RECORDS,
  MAX_MESSAGE,
  messageOf,
  recordKey,
  SLOW_LOAD_MS,
  SLOW_RENDER_MS,
} from './extensionDiagnostics';

const names = { contributor: 'Peer', offer: 'Broken', owner: 'Owner', point: 'Detail tabs' };
const binding = (offer = 'peer/broken', point = 'owner/tabs'): ExtensionBinding => ({
  point,
  offer,
  ownerGeneration: 'owner-one',
  contributorGeneration: 'peer-one',
  featureExports: [],
  viewExports: ['broken'],
  generation: 1,
  declaration: {
    id: 'broken',
    label: 'Broken',
    kind: 'view',
    protocol: 'owner/item@1',
    fields: {},
    requests: [],
  },
  placement: 'detail-tab',
  fields: [],
});
const record = (diagnostics: ExtensionDiagnostics, b = binding()) =>
  diagnostics.getSnapshot().records.get(recordKey(b));
let report: MockInstance<typeof console.error>;

beforeEach(() => {
  report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('failures', () => {
  it('attributes a failure to <plugin>/<offer> at <owner>/<point>, in the names of the plugins, and says it on the console', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    const thrown = new Error('boom');
    diagnostics.failed(binding(), 'render', thrown);
    expect(record(diagnostics)?.failure).toMatchObject({
      stage: 'render',
      sentence: 'Peer › Broken failed in Owner › Detail tabs: boom',
    });
    expect(report).toHaveBeenCalledWith('[extensions] peer/broken at owner/tabs', thrown);
  });

  it('keeps the failure until a step of the same kind completes, and not for a step of another kind', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    diagnostics.failed(binding(), 'load', undefined, 'Its views module did not load within 5 s.');
    expect(record(diagnostics)?.failure?.sentence).toBe(
      'Peer › Broken failed in Owner › Detail tabs: Its views module did not load within 5 s.',
    );
    diagnostics.timed(binding(), 'render', 5);
    expect(record(diagnostics)?.failure?.stage).toBe('load');
    diagnostics.timed(binding(), 'load', 5);
    expect(record(diagnostics)?.failure).toBeUndefined();
    expect(record(diagnostics)?.timings).toEqual({ load: 5, render: 5 });
  });

  it.each([
    ['an Error says its own message', new Error('boom'), 'boom'],
    [
      'a message of many lines is one line',
      new Error('first\n\tsecond   \u0000third'),
      'first second third',
    ],
    [
      'a message longer than 200 characters is cut with an ellipsis',
      new Error('x'.repeat(300)),
      `${'x'.repeat(MAX_MESSAGE - 1)}…`,
    ],
    [
      'a cut never splits a surrogate pair',
      new Error(`${'x'.repeat(MAX_MESSAGE - 2)}😀😀`),
      `${'x'.repeat(MAX_MESSAGE - 2)}…`,
    ],
    [
      'a bidirectional override, a zero-width and a private-use character are gone',
      new Error('a\u202Eb\u200Bc\uE000d'),
      'abcd',
    ],
    [
      'a terminal escape is gone whole, and a bare escape character is a space',
      new Error('red \u001b[31mtext\u001b[0m\u001bend'),
      'red text end',
    ],
    ['an Error with no message says so', new Error(), 'It threw an Error with no message.'],
    [
      'a message of nothing but format characters says so',
      new Error('\u202E\u200B'),
      'It threw an Error with no message.',
    ],
    ['a string is not an Error', 'boom', 'It threw a non-Error value.'],
    [
      'an object that looks like an Error is not one',
      { message: 'boom' },
      'It threw a non-Error value.',
    ],
  ])('%s', (_, thrown, said) => {
    expect(messageOf(thrown)).toBe(said);
  });

  it('never runs a getter or a trap of what a plugin threw', () => {
    const getter = vi.fn(() => 'secret');
    const trap = vi.fn(() => {
      throw new Error('trap');
    });
    const withGetter = Object.defineProperty(new Error('own'), 'message', { get: getter });
    const proxied = new Proxy(new Error('boom'), {
      getPrototypeOf: trap,
      getOwnPropertyDescriptor: trap,
    });
    expect(messageOf(withGetter)).toBe('It threw an Error with no message.');
    expect(messageOf(proxied)).toBe('It threw a non-Error value.');
    expect(getter).not.toHaveBeenCalled();
  });

  it('says the same failure once: it is the same record, and nobody is told again', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    const listener = vi.fn();
    diagnostics.subscribe(listener);
    diagnostics.failed(binding(), 'render', new Error('boom'));
    const first = diagnostics.getSnapshot();
    diagnostics.failed(binding(), 'render', new Error('boom'));
    expect(diagnostics.getSnapshot()).toBe(first);
    expect(listener).toHaveBeenCalledOnce();
    expect(report).toHaveBeenCalledTimes(2);
    diagnostics.failed(binding(), 'render', new Error('another'));
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('lets a listener that throws cost nobody else their call, and the caller nothing of its record', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    const later = vi.fn();
    diagnostics.subscribe(() => {
      throw new Error('listener bug');
    });
    diagnostics.subscribe(later);
    expect(() => {
      diagnostics.failed(binding(), 'render', new Error('boom'));
    }).not.toThrow();
    expect(later).toHaveBeenCalledOnce();
    expect(record(diagnostics)?.failure?.stage).toBe('render');
    expect(report).toHaveBeenCalledWith(
      '[extensions] a listener of the extensions threw',
      expect.objectContaining({ message: 'listener bug' }),
    );
  });
});

describe('slow records', () => {
  it.each([
    ['load', SLOW_LOAD_MS],
    ['render', SLOW_RENDER_MS],
  ] as const)(
    'a %s over its limit is slow, with its time in the sentence, until a later one is not',
    (stage, limit) => {
      const diagnostics = new ExtensionDiagnostics(() => names);
      diagnostics.timed(binding(), stage, limit);
      expect(record(diagnostics)?.slow).toBeUndefined();
      diagnostics.timed(binding(), stage, limit + 400.4);
      expect(record(diagnostics)?.slow).toEqual({
        stage,
        ms: limit + 400,
        sentence: `Peer › Broken took ${(limit + 400).toLocaleString('en-US')} ms to ${stage} in Owner › Detail tabs.`,
      });
      diagnostics.timed(binding(), stage, limit);
      expect(record(diagnostics)?.slow).toBeUndefined();
      expect(record(diagnostics)?.timings[stage]).toBe(limit);
    },
  );

  it('is never slow for a step that has no limit, and a fast render does not clear a slow load', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    diagnostics.timed(binding(), 'load', SLOW_LOAD_MS + 1);
    diagnostics.timed(binding(), 'evaluate', 60_000);
    diagnostics.timed(binding(), 'render', 1);
    expect(record(diagnostics)?.slow?.stage).toBe('load');
    expect(record(diagnostics)?.timings).toEqual({
      load: SLOW_LOAD_MS + 1,
      evaluate: 60_000,
      render: 1,
    });
  });
});

describe('what the window still admits', () => {
  it('records nothing for a binding that is no longer admitted, however late its answer comes, and forgets what it had', () => {
    let admitted = true;
    const diagnostics = new ExtensionDiagnostics(() => (admitted ? names : undefined));
    diagnostics.failed(binding(), 'load', undefined, 'Its views module could not be read.');
    diagnostics.timed(binding(), 'render', 500);
    expect(record(diagnostics)).toBeDefined();
    admitted = false;
    diagnostics.failed(binding('peer/other'), 'render', new Error('late'));
    diagnostics.timed(binding('peer/other'), 'render', 500);
    expect([...diagnostics.getSnapshot().records.keys()]).toEqual([recordKey(binding())]);
    diagnostics.forget(binding());
    expect(diagnostics.getSnapshot().records.size).toBe(0);
  });

  it('keeps one snapshot while nothing changes, and tells whoever subscribed only of a change', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    const listener = vi.fn();
    const stop = diagnostics.subscribe(listener);
    const empty = diagnostics.getSnapshot();
    diagnostics.forget(binding());
    expect(diagnostics.getSnapshot()).toBe(empty);
    diagnostics.timed(binding(), 'render', 10);
    diagnostics.timed(binding(), 'render', 10.2);
    expect(listener).toHaveBeenCalledOnce();
    stop();
    diagnostics.timed(binding(), 'render', 11);
    expect(listener).toHaveBeenCalledOnce();
  });

  it('counts the changes of the failures and of nothing else, so that a time is no change of what a failure says', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    const failures = () => diagnostics.getSnapshot().failures;
    diagnostics.timed(binding(), 'render', 10);
    expect(failures()).toBe(0);
    diagnostics.failed(binding(), 'render', new Error('boom'));
    expect(failures()).toBe(1);
    diagnostics.failed(binding(), 'render', new Error('boom'));
    diagnostics.timed(binding(), 'load', 10);
    expect(failures()).toBe(1);
    diagnostics.timed(binding(), 'render', 11);
    expect(failures()).toBe(2);
    diagnostics.forget(binding());
    expect(failures()).toBe(2);
  });

  it('keeps at most 128 records, dropping the oldest that says nothing is wrong before any that does', () => {
    const diagnostics = new ExtensionDiagnostics(() => names);
    diagnostics.failed(binding('peer/o0'), 'render', new Error('boom'));
    for (let i = 1; i < MAX_RECORDS; i++) {
      diagnostics.timed(binding(`peer/o${String(i)}`), 'render', 1);
    }

    expect(diagnostics.getSnapshot().records.size).toBe(MAX_RECORDS);
    diagnostics.timed(binding('peer/last'), 'render', 1);
    const keys = [...diagnostics.getSnapshot().records.keys()];
    expect(keys).toHaveLength(MAX_RECORDS);
    expect(keys).toContain(recordKey(binding('peer/o0')));
    expect(keys).not.toContain(recordKey(binding('peer/o1')));
    expect(keys.at(-1)).toBe(recordKey(binding('peer/last')));
  });
});
