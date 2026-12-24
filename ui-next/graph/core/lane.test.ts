import { describe, expect, it } from 'vitest';
import { deferred, type Deferred } from '../../testing/graphDouble';
import { createLane, type Cancellable, type Outcome } from './lane';

function lane() {
  const reads: Array<Deferred<string> & { readonly request: string }> = [];
  const made = createLane((request: string) => {
    const read = Object.assign(deferred<string>(), { request });
    reads.push(read);
    return read;
  });
  const answers: Array<Outcome<string>> = [];
  return {
    made,
    reads,
    answers,
    start: (key: string, request = key) => {
      made.start(key, request, (outcome) => {
        answers.push(outcome);
      });
    },
  };
}

const settle = async (): Promise<void> => {
  await Promise.resolve();
  await Promise.resolve();
};

describe('a lane', () => {
  it('delivers the answer of the read in flight, once', async () => {
    const one = lane();
    one.start('a');
    expect(one.made.busy()).toBe(true);
    expect(one.made.key()).toBe('a');

    one.reads[0]?.resolve('answer');
    await settle();

    expect(one.answers).toEqual([{ ok: true, answer: 'answer' }]);
    expect(one.made.busy()).toBe(false);
    expect(one.made.key()).toBe('a');
  });

  it('ends the read in flight when another is started, and drops its answer even when it comes', async () => {
    const one = lane();
    one.start('a');
    one.start('b');

    expect(one.reads[0]?.cancelled()).toBe(true);
    // The first read answers after all: a host that did not stop in time must not be heard.
    one.reads[0]?.resolve('stale');
    one.reads[1]?.resolve('fresh');
    await settle();

    expect(one.answers).toEqual([{ ok: true, answer: 'fresh' }]);
  });

  it('delivers a failure as an outcome, and drops the failure of a read that was ended', async () => {
    const one = lane();
    one.start('a');
    one.start('b');
    one.reads[0]?.reject(new Error('cancelled'));
    one.reads[1]?.reject(new Error('real'));
    await settle();

    expect(one.answers).toHaveLength(1);
    expect(one.answers[0]).toMatchObject({ ok: false });
  });

  it('does not cancel a read that has already answered when the next starts', async () => {
    const one = lane();
    one.start('a');
    one.reads[0]?.resolve('done');
    await settle();
    one.start('b');

    expect(one.reads[0]?.cancelled()).toBe(false);
  });

  it('delivers nothing for a read that was stopped, and forgets its key', async () => {
    const one = lane();
    one.start('a');
    one.made.stop();
    one.reads[0]?.resolve('late');
    await settle();

    expect(one.reads[0]?.cancelled()).toBe(true);
    expect(one.answers).toEqual([]);
    expect(one.made.key()).toBeUndefined();
    expect(one.made.busy()).toBe(false);
  });

  it('delivers a binding that threw as a failure, not as a throw into the caller', async () => {
    const answers: Array<Outcome<string>> = [];
    const broken = createLane((): Cancellable<string> => {
      throw new Error('the binding is gone');
    });

    expect(() => {
      broken.start('a', 'a', (outcome) => {
        answers.push(outcome);
      });
    }).not.toThrow();
    await settle();

    expect(answers).toHaveLength(1);
    expect(answers[0]).toMatchObject({ ok: false });
  });
});
