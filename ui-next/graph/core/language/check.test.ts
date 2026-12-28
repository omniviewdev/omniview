import { describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../../testing/graphDouble';
import { answerRows, CONNECTION, fakeTimers, PLUGIN, refusal } from '../../testing';
import { createCheck } from './check';

function lane() {
  const clock = fakeTimers();
  const { reads, calls } = createGraphDouble();
  const answer = vi.fn();
  const failed = vi.fn();
  const check = createCheck(clock.timers, reads.statement);
  const target = { pluginID: PLUGIN, route: { connection: CONNECTION } };
  const edit = (text: string) => {
    check.schedule(
      () => ({ target, text, params: { pick: 2 }, maxRows: 100, at: '1000000' }),
      answer,
      failed,
    );
  };

  return { clock, check, edit, answer, failed, reads: calls.statement, target };
}

describe('the check lane', () => {
  it('says that a check failed, with the host’s error, and never as a diagnostic, and says nothing for a check that was ended', async () => {
    const { clock, check, edit, answer, failed, reads } = lane();
    edit('MATCH (w) RETURN w');
    clock.rest();
    const error = {
      type: 'omniview:resource/forbidden',
      title: 'Access denied',
      status: 403,
      detail: 'no',
      code: 'FORBIDDEN',
    };
    reads[0]?.reject(error);
    await Promise.resolve();
    await Promise.resolve();
    expect(failed).toHaveBeenCalledWith(error);
    expect(answer).not.toHaveBeenCalled();

    edit('MATCH (w) RETURN w.name');
    clock.rest();
    check.stop();
    reads[1]?.reject(error);
    await Promise.resolve();
    await Promise.resolve();
    expect(failed).toHaveBeenCalledTimes(1);
  });
  it('explains only the last draft once after 500 ms, preserving parameters, time, target and row budget', async () => {
    const { clock, edit, answer, reads, target } = lane();
    edit('MATCH');
    clock.advance(490);
    edit('MATCH (w) RETURN w LIMIT $pick');
    clock.advance(499);
    expect(reads).toHaveLength(0);
    clock.advance(1);
    expect(reads[0]?.request).toEqual({
      target,
      text: 'MATCH (w) RETURN w LIMIT $pick',
      params: { pick: 2 },
      at: '1000000',
      maxRows: 100,
      explain: true,
    });
    reads[0]?.resolve(answerRows([], []));
    await Promise.resolve();
    expect(answer).toHaveBeenCalledWith(null);
    clock.advance(5000);
    expect(reads).toHaveLength(1);
  });

  it('cancels on edit without waiting for debounce and drops a stale refusal even after returning to identical text', async () => {
    const { clock, edit, answer, reads } = lane();
    edit('MATCH (w) RETURN w.nme');
    clock.rest();
    edit('MATCH (w) RETURN w.name');
    expect(reads[0]?.cancelled()).toBe(true);
    edit('MATCH (w) RETURN w.nme');
    clock.rest();
    const current = {
      code: 'UNKNOWN_PROPERTY',
      message: 'nme',
      line: 1,
      column: 20,
      endLine: 1,
      endColumn: 23,
    };
    reads[1]?.resolve({ envelopeVersion: 0, envelope: null, diagnostic: current, skipped: [] });
    reads[0]?.resolve(refusal('Stale', 1, 1));
    await Promise.resolve();
    expect(answer.mock.calls).toEqual([[current]]);
  });

  it('drops a pending or in-flight check on stop and skips drafts that cannot be sent', async () => {
    const { clock, check, edit, answer, reads } = lane();
    edit('MATCH');
    check.stop();
    clock.rest();
    check.schedule(() => undefined, answer, vi.fn());
    clock.rest();
    expect(reads).toHaveLength(0);
    edit('MATCH');
    clock.rest();
    check.stop();
    expect(reads[0]?.cancelled()).toBe(true);
    reads[0]?.resolve(refusal('Stale', 1, 1));
    await Promise.resolve();
    expect(answer).not.toHaveBeenCalled();
  });
});
