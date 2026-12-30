import { describe, expect, it } from 'vitest';
import {
  CONNECTING,
  readNote,
  readsFace,
  readsReason,
  reopenFailure,
  SINCE_CHOICES,
  SINCE_DEFAULT,
  sinceChoice,
  SOURCES_BUSY,
} from './reads';

// What the host says about how a log is read (LOGS-MS 4.5): the choices of Since, the face of its control, what the log says once it was read again and why it was not, and why the controls cannot be used. The host's own words:
// nothing here names a kind of source. The words a plugin gives for its options (their labels) are the plugin's and come in as they are.

describe('the choices of Since', () => {
  it("are the five ranges the host offers, shortest first, each with its length and its words; the default is the log's own tail and is not one of them", () => {
    expect(SINCE_CHOICES.map(({ id, ms, label, words }) => [id, ms, label, words])).toEqual([
      ['5m', 5 * 60_000, 'Last 5 minutes', 'last 5 minutes'],
      ['15m', 15 * 60_000, 'Last 15 minutes', 'last 15 minutes'],
      ['1h', 60 * 60_000, 'Last hour', 'last hour'],
      ['6h', 6 * 60 * 60_000, 'Last 6 hours', 'last 6 hours'],
      ['24h', 24 * 60 * 60_000, 'Last 24 hours', 'last 24 hours'],
    ]);
    expect(SINCE_DEFAULT).toEqual({ label: 'Latest lines', words: 'latest lines' });
  });

  it("have words and a label for a choice, and the default's for none", () => {
    expect(sinceChoice('1h')).toMatchObject({ label: 'Last hour', words: 'last hour' });
    expect(sinceChoice(undefined)).toEqual(SINCE_DEFAULT);
  });
});

describe('the face of the control', () => {
  it('is the range, and the word of the plugin for the previous reading before it, with the length of the range alone', () => {
    expect(readsFace({ since: undefined, previous: false }, 'Previous container')).toBe(
      'Latest lines',
    );
    expect(readsFace({ since: '15m', previous: false }, undefined)).toBe('Last 15 minutes');
    expect(readsFace({ since: undefined, previous: true }, 'Previous container')).toBe(
      'Previous container',
    );
    expect(readsFace({ since: '1h', previous: true }, 'Previous container')).toBe(
      'Previous container · 1 h',
    );
  });
});

describe('what the log says once it was read again', () => {
  const none = { since: undefined, previous: false } as const;
  const range = '15m';

  it('names the range: "Read again: last 15 minutes"', () => {
    expect(readNote({ since: range, previous: false }, 'Previous instance')).toBe(
      'Read again: last 15 minutes',
    );
  });

  it("names the previous reading with the plugin's own label, and both when both are on", () => {
    expect(readNote({ since: undefined, previous: true }, 'Previous instance')).toBe(
      'Read again: Previous instance',
    );
    expect(readNote({ since: range, previous: true }, 'Earlier run')).toBe(
      'Read again: last 15 minutes, Earlier run',
    );
  });

  it('says the latest lines when nothing is asked for any more: both options are off', () => {
    expect(readNote(none, 'Previous instance')).toBe('Read again: latest lines');
  });
});

describe('why a log was not read again', () => {
  it('says so and gives the reason in a sentence of its own, whatever it ended with', () => {
    expect(reopenFailure('The plugin refused')).toBe(
      'The log was not read again: The plugin refused.',
    );
    expect(reopenFailure('The log session has ended.')).toBe(
      'The log was not read again: The log session has ended.',
    );
    expect(reopenFailure('Why?')).toBe('The log was not read again: Why?');
  });

  it('says only that it was not when there is no reason to give', () => {
    expect(reopenFailure('')).toBe('The log was not read again.');
    expect(reopenFailure('   ')).toBe('The log was not read again.');
  });
});

describe('why the controls cannot be used', () => {
  it('says the log is connecting while the feed that was just opened has not started, and the sources are being changed while a change of them is on its way; connecting first', () => {
    expect(readsReason({ connecting: true, changing: false })).toBe(CONNECTING);
    expect(readsReason({ connecting: false, changing: true })).toBe(SOURCES_BUSY);
    expect(readsReason({ connecting: true, changing: true })).toBe(CONNECTING);
    expect(readsReason({ connecting: false, changing: false })).toBeUndefined();
    expect(CONNECTING).toBe('The log is connecting');
    expect(SOURCES_BUSY).toBe('The sources are being changed');
  });
});
