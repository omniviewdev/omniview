import { describe, expect, it } from 'vitest';
import { createHostDocument, type HostDocument, type HostDocumentClient } from './hostDocument';
import { category, setting } from './model/testing';
import type { HostCommit, HostSnapshot } from './model/types';

// The window's client of one document, with every answer of the host held by the test: a question is answered when the test says so, in the order it says, so that the interleavings the host's events and the window's own writes make are
// exact. No timer is armed here: a read that fails is asked again after a wait, which these tests do not need.

const ID = { category: 'layout', setting: 'document' } as const;

/** The host's snapshot of a document at `revision`. */
const holding = (revision: number): HostSnapshot => ({
  categories: {
    layout: category('layout', 'Layout', '', '', [
      setting('document', 'text', 'Layout', '', JSON.stringify({ version: 1, revision })),
    ]),
  },
});

const committed = (revision: number): HostCommit => ({
  snapshot: holding(revision),
  applied: true,
  uncertain: false,
  message: '',
});

/** Lets what is waiting on a settled promise run. */
const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

type Rig = {
  readonly document: HostDocument;
  /** The questions the window put to the host, and the writes it made, each as the test settles it. */
  readonly questions: Array<PromiseWithResolvers<HostSnapshot>>;
  readonly writes: Array<PromiseWithResolvers<HostCommit>>;
  /** What the window held after each change of its snapshot, as `phase:revision`. */
  readonly seen: string[];
  /** The host says that a commit wrote to `categories`. */
  readonly tell: (categories: readonly string[]) => void;
  /** The page's events connection comes back. */
  readonly reconnect: () => void;
};

/** A document that is being listened to, and whose first question the host has answered with revision `first`. */
async function ready(first = 0): Promise<Rig> {
  const questions: Array<PromiseWithResolvers<HostSnapshot>> = [];
  const writes: Array<PromiseWithResolvers<HostCommit>> = [];
  const told = new Set<(categories: readonly string[]) => void>();
  const back = new Set<() => void>();
  const client: HostDocumentClient = {
    snapshot: async () => {
      const gate = Promise.withResolvers<HostSnapshot>();
      questions.push(gate);
      return gate.promise;
    },
    commit: async () => {
      const gate = Promise.withResolvers<HostCommit>();
      writes.push(gate);
      return gate.promise;
    },
    onChanged: (listener) => {
      told.add(listener);
      return () => {
        told.delete(listener);
      };
    },
    onReconnect: (listener) => {
      back.add(listener);
      return () => {
        back.delete(listener);
      };
    },
  };
  const document = createHostDocument(client, ID);
  const seen: string[] = [];
  document.subscribe(() => {
    const { phase, revision } = document.getSnapshot();
    seen.push(`${phase}:${revision}`);
  });
  questions[0]?.resolve(holding(first));
  await flush();
  expect(seen).toEqual([`ready:${String(first)}`]);
  return {
    document,
    questions,
    writes,
    seen,
    tell: (categories) => {
      for (const listener of [...told]) {
        listener(categories);
      }
    },
    reconnect: () => {
      for (const listener of [...back]) {
        listener();
      }
    },
  };
}

describe('the answers of the host, whatever order they arrive in', () => {
  it("does not drop the question that another window's write asked while this window's commit was out: it holds the newest revision when both have answered", async () => {
    const { document, questions, writes, seen, tell } = await ready();
    const swapping = document.swap('0', { version: 1 });
    // Another window writes after this one: its event asks, and the host takes this commit first.
    tell(['layout']);
    expect(questions).toHaveLength(2);
    writes[0]?.resolve(committed(1));
    await flush();
    questions[1]?.resolve(holding(2));
    await flush();

    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(document.getSnapshot().revision).toBe('2');
    expect(seen).toEqual(['ready:0', 'ready:1', 'ready:2']);
  });

  it("never goes back to an older revision: the commit's own answer, when it comes after a newer question's, says nothing", async () => {
    const { document, questions, writes, seen, tell } = await ready();
    const swapping = document.swap('0', { version: 1 });
    tell(['layout']);
    questions[1]?.resolve(holding(2));
    await flush();
    expect(document.getSnapshot().revision).toBe('2');
    writes[0]?.resolve(committed(1));

    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(document.getSnapshot().revision).toBe('2');
    expect(seen).toEqual(['ready:0', 'ready:2']);
  });

  it('holds the revision of its own write when it answers, even while a question asked before the host took the write is still out', async () => {
    const { document, questions, writes, tell } = await ready();
    const swapping = document.swap('0', { version: 1 });
    tell(['layout']);
    writes[0]?.resolve(committed(1));

    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(document.getSnapshot().revision).toBe('1');
    // The question the host answers late, with the document as it was before the write, changes nothing.
    questions[1]?.resolve(holding(0));
    await flush();
    expect(document.getSnapshot().revision).toBe('1');
  });

  it('asks again for a commit whose snapshot holds no document, and says no error meanwhile', async () => {
    const { document, questions, writes, seen } = await ready();
    const swapping = document.swap('0', { version: 1 });
    writes[0]?.resolve({
      snapshot: { categories: {} },
      applied: true,
      uncertain: false,
      message: 'Settings were saved, but the current settings view is unavailable.',
    });
    await flush();
    expect(questions).toHaveLength(2);
    expect(document.getSnapshot().phase).toBe('ready');
    questions[1]?.resolve(holding(1));

    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(seen).toEqual(['ready:0', 'ready:1']);
  });

  it('does not publish a read that a newer question overtook, and answers what the window holds', async () => {
    const { document, questions, seen, tell } = await ready();
    const reading = document.read();
    tell(['layout']);
    questions[2]?.resolve(holding(3));
    await flush();
    questions[1]?.resolve(holding(2));

    expect(await reading).toMatchObject({ phase: 'ready', revision: '3' });
    expect(seen).toEqual(['ready:0', 'ready:3']);
  });

  it('does not turn a newer answer into an error when a read that it overtook fails', async () => {
    const { document, questions, seen, tell } = await ready();
    const reading = document.read();
    tell(['layout']);
    questions[2]?.resolve(holding(1));
    await flush();
    questions[1]?.reject(new Error('the host did not answer'));

    expect(await reading).toMatchObject({ phase: 'ready', revision: '1' });
    expect(seen).toEqual(['ready:0', 'ready:1']);
  });

  it('says an error when the newest read fails, and holds the revision it read last', async () => {
    const { document, questions, seen } = await ready();
    const reading = document.read();
    questions[1]?.reject(new Error('the host did not answer'));

    expect(await reading).toMatchObject({ phase: 'error', revision: '0' });
    expect(seen).toEqual(['ready:0', 'error:0']);
  });

  it('tells a refused write that another window won, from the document it read, and holds that revision before it answers, though a newer question is out', async () => {
    const { document, questions, writes, tell } = await ready();
    const swapping = document.swap('0', { version: 1 });
    writes[0]?.reject(new Error('Settings could not be saved. Check the values and try again.'));
    await flush();
    // The refusal asks the host for the document it holds now; the event of the other window's write asks too, after that.
    expect(questions).toHaveLength(2);
    tell(['layout']);
    expect(questions).toHaveLength(3);
    questions[1]?.resolve(holding(1));

    expect(await swapping).toEqual({ kind: 'conflict' });
    // The store makes its next write on what the window holds: the revision the read found, with the newest question still out.
    expect(document.getSnapshot().revision).toBe('1');
    questions[2]?.resolve(holding(1));
    await flush();
    expect(document.getSnapshot().revision).toBe('1');
  });

  it('tells a refused write that no other window made as a failure of the write', async () => {
    const { document, questions, writes } = await ready();
    const swapping = document.swap('0', { version: 1 });
    const refusal = new Error('Settings could not be saved. Check the values and try again.');
    writes[0]?.reject(refusal);
    await flush();
    questions[1]?.resolve(holding(0));

    expect(await swapping).toEqual({ kind: 'failed', error: refusal });
  });
});

describe('the events connection coming back', () => {
  it('takes the first answer after it whatever its revision, and only that one: a host that restarted on a fresh state directory starts its revisions again', async () => {
    const { document, questions, writes, seen, tell, reconnect } = await ready(5);
    // Without a reconnect a lower revision is an old answer that came late.
    tell(['layout']);
    questions[1]?.resolve(holding(2));
    await flush();
    expect(document.getSnapshot().revision).toBe('5');

    reconnect();
    expect(questions).toHaveLength(3);
    questions[2]?.resolve(holding(0));
    await flush();
    expect(document.getSnapshot()).toMatchObject({ phase: 'ready', revision: '0' });
    expect(seen).toEqual(['ready:5', 'ready:0']);

    // The window writes on the revision it holds now, and the host takes it.
    const swapping = document.swap('0', { version: 1 });
    writes[0]?.resolve(committed(1));
    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(document.getSnapshot().revision).toBe('1');

    // After that first answer a lower revision is an old answer again.
    tell(['layout']);
    questions[3]?.resolve(holding(0));
    await flush();
    expect(document.getSnapshot().revision).toBe('1');
    expect(seen).toEqual(['ready:5', 'ready:0', 'ready:1']);
  });
});

describe('the categories it follows', () => {
  it('asks the host again for a commit that wrote to its category, and for no other', async () => {
    const { questions, tell } = await ready();
    tell(['developer']);
    tell([]);
    expect(questions).toHaveLength(1);
    tell(['layout']);
    expect(questions).toHaveLength(2);
    tell(['developer', 'layout']);
    expect(questions).toHaveLength(3);
  });
});
