import { describe, expect, it, vi } from 'vitest';
import {
  openResourceShellFeed,
  type ResourceShellFrame,
  type ResourceShellIdentity,
  type ResourceShellTransport,
} from './resourceShellFeed';
import type { TerminalFeedSnapshot } from './feed';
import { failureLines, laneOf, sessionStateOf, stateWords } from './state';

function transport() {
  const start = Promise.withResolvers<{
    id: string;
    attachment: string;
    replay: string;
    shell?: ResourceShellIdentity;
  }>();
  const frames: Array<PromiseWithResolvers<ResourceShellFrame>> = [];
  const service = {
    create: vi.fn(async () => start.promise),
    check: vi.fn(async () => true),
    close: vi.fn(async () => undefined),
    write: vi.fn(async (_id: string, _lease: string, _data: string) => undefined),
    resize: vi.fn(async () => undefined),
    read: vi.fn(async (_id: string, _attachment: string, _signal: AbortSignal) => {
      const pending = Promise.withResolvers<ResourceShellFrame>();
      frames.push(pending);
      return pending.promise;
    }),
  } satisfies ResourceShellTransport;
  const open = () => openResourceShellFeed(service, 'owner', 'id', '{}');
  return {
    service,
    frames,
    open,
    attach: (shell?: ResourceShellIdentity) => {
      start.resolve({
        id: 'id',
        attachment: 'native-lease',
        replay: btoa('before'),
        ...(shell === undefined ? {} : { shell }),
      });
    },
    fail: (error: unknown) => {
      start.reject(error);
    },
  };
}

describe('native resource shell feed', () => {
  it('orders replay before private live bytes; attachment checks never touch exec I/O', async () => {
    const { service, frames, open, attach } = transport();
    const { feed, ready, verify } = open();
    expect(feed.read().bytes).toBe(0);
    expect(await verify()).toBe(false);
    expect(service.read).not.toHaveBeenCalled();
    attach();
    await ready;
    expect(service.read).toHaveBeenCalledTimes(1);
    expect(service.read.mock.calls[0].slice(0, 2)).toEqual(['id', 'native-lease']);
    frames[0].resolve({ state: 'running', data: btoa('after') });
    await service.read.mock.results[0].value;
    expect(feed.read().chunks.map((chunk) => String.fromCharCode(...chunk))).toEqual([
      'before',
      'after',
    ]);
    expect(await verify()).toBe(true);
    expect(service.check).toHaveBeenCalledWith('id', 'native-lease', '', expect.any(AbortSignal));
    expect(service.write).not.toHaveBeenCalled();
    expect(service.resize).not.toHaveBeenCalled();
    frames[1].resolve({ state: 'detached', data: '' });
    await service.read.mock.results[1].value;
    // The host no longer holds the shell, and does not say why. No other tab can take a resource shell, so none has.
    expect(feed.getSnapshot()).toMatchObject({ state: 'ended', exit: { closedBy: 'released' } });
    expect(feed.getSnapshot().detached).toBeUndefined();
    expect(await verify()).toBe(false);
    feed.write('never sent');
    expect(service.write).not.toHaveBeenCalled();
    await feed.close();
    expect(service.close).not.toHaveBeenCalled();
  });

  it('never sends an id-only close; a launch cancelled in flight closes its eventual native attachment', async () => {
    const { service, open, attach } = transport();
    const { feed, ready } = open();
    await feed.close();
    attach();
    await ready;
    expect(service.close).toHaveBeenCalledExactlyOnceWith('id', 'native-lease');
    expect(service.read).not.toHaveBeenCalled();
    expect(feed.getSnapshot().state).toBe('ended');
  });

  it('cancels a blocked read, ignores an uncooperative late response and preserves already received output', async () => {
    const { service, open, attach, frames } = transport();
    const { feed, ready } = open();
    attach();
    await ready;
    const signal = service.read.mock.calls[0][2];
    await feed.close();
    expect(signal.aborted).toBe(true);
    frames[0].resolve({ data: btoa('late'), state: 'running' });
    await service.read.mock.results[0].value;
    expect(feed.read().chunks.map((chunk) => String.fromCharCode(...chunk))).toEqual(['before']);
    expect(service.read).toHaveBeenCalledTimes(1);
    expect(service.close).toHaveBeenCalledTimes(1);
  });

  it.each([
    ['input', 'write', 'Input could not reach this resource shell.'],
    ['its size', 'resize', 'The resource shell could not resize.'],
  ] as const)(
    'keeps the last output of a shell that has just ended and refuses %s: the read says how it ended; another refusal is a failure',
    async (_, send, words) => {
      const use = (feed: ReturnType<ReturnType<typeof transport>['open']>['feed']) => {
        if (send === 'write') {
          feed.write('x');
        } else {
          feed.resize(80, 24);
        }
      };

      const refusing = async (error: Error) => {
        const made = transport();
        const opened = made.open();
        made.attach();
        await opened.ready;
        const refused = Promise.withResolvers<undefined>();
        made.service[send].mockImplementationOnce(async () => refused.promise);
        use(opened.feed);
        refused.reject(error);
        await refused.promise.catch(() => undefined);
        await Promise.resolve();
        return { ...made, feed: opened.feed };
      };

      const ended = await refusing(hostError({ type: 'omniview:session/not-found', status: 404 }));
      ended.frames[0].resolve({ state: 'ended', data: btoa('why it ended') });
      await ended.service.read.mock.results[0].value;
      expect(ended.feed.getSnapshot()).toMatchObject({ state: 'ended' });
      expect(ended.feed.read().chunks.map((chunk) => String.fromCharCode(...chunk))).toEqual([
        'before',
        'why it ended',
      ]);
      expect(ended.service.close).not.toHaveBeenCalled();

      const broken = await refusing(
        hostError({ type: 'omniview:resource/forbidden', status: 403 }),
      );
      expect(broken.feed.getSnapshot()).toMatchObject({
        state: 'failed',
        cause: { message: words },
      });
      expect(broken.service.close).toHaveBeenCalledTimes(1);
    },
  );

  it("sends no close after the host's final failed frame, which forgot the shell with it; a live shell is still closed", async () => {
    const dead = transport();
    const { feed, ready } = dead.open();
    dead.attach();
    await ready;
    dead.frames[0].resolve({ state: 'failed', data: '' });
    await vi.waitFor(() => {
      expect(feed.getSnapshot().state).toBe('failed');
    });
    expect(dead.service.close).not.toHaveBeenCalled();
    await feed.close();
    expect(dead.service.close).not.toHaveBeenCalled();

    const live = transport();
    const opened = live.open();
    live.attach();
    await opened.ready;
    await opened.feed.close();
    expect(live.service.close).toHaveBeenCalledExactlyOnceWith('id', 'native-lease');
  });

  it('preserves oversized paste order across bounded writes, with only one write in flight', async () => {
    const { service, open, attach } = transport();
    const { feed, ready } = open();
    attach();
    await ready;
    const ack = Promise.withResolvers<undefined>();
    service.write.mockImplementationOnce(async () => ack.promise);
    const bytes = Uint8Array.from({ length: 82_000 }, (_, i) => i % 251);
    feed.writeBinary(bytes);
    feed.writeBinary(Uint8Array.of(255, 253));
    expect(service.write).toHaveBeenCalledTimes(1);
    ack.resolve(undefined);
    await vi.waitFor(() => {
      expect(service.write).toHaveBeenCalledTimes(4);
    });
    const parts = service.write.mock.calls.map(([id, lease, data]) => {
      expect([id, lease]).toEqual(['id', 'native-lease']);
      const part = atob(data);
      expect(part.length).toBeLessThanOrEqual(32 * 1024);
      return part;
    });
    expect(Array.from(parts.join(''), (c) => c.charCodeAt(0))).toEqual([...bytes, 255, 253]);
    await feed.close();
  });
});

// The provider's command reports the shell it chose inside the resource (the host takes the report from the start of the output): the session names it as its program, with what is behind its name and the shells the
// resource does not have, and keeps saying it once the shell is over.
describe('the shell a resource shell runs', () => {
  it('is the one the attachment reports, and an ended session still says it', async () => {
    const { service, frames, open, attach } = transport();
    const { feed, ready } = open();
    attach({
      name: 'sh',
      path: '/bin/sh',
      target: `/${'nested/'.repeat(10)}usr/bin/dash`,
      missing: ['bash', 'zsh', 'ash'],
    });
    await ready;
    expect(feed.getSnapshot()).toMatchObject({
      state: 'running',
      program: 'sh',
      shellChoice: { target: 'dash', missing: ['bash', 'zsh', 'ash'] },
    });
    frames[0].resolve({ state: 'ended', data: '' });
    await service.read.mock.results[0].value;
    expect(feed.getSnapshot()).toMatchObject({ state: 'ended', program: 'sh' });
  });

  it('is the one a later read reports, though no output came with it; a report with no name, or with words that are not text, says nothing', async () => {
    const { service, frames, open, attach } = transport();
    const { feed, ready } = open();
    attach();
    await ready;
    expect(feed.getSnapshot().program).toBeUndefined();
    const told = vi.fn();
    feed.subscribe(told);
    frames[0].resolve({
      state: 'running',
      data: '',
      shell: { name: 'bash', path: '/usr/bin/bash', missing: null },
    });
    await service.read.mock.results[0].value;
    expect(told).toHaveBeenCalled();
    expect(feed.getSnapshot()).toMatchObject({
      state: 'running',
      program: 'bash',
      shellChoice: { missing: [] },
    });
    expect(feed.getSnapshot().shellChoice?.target).toBeUndefined();

    frames[1].resolve({ state: 'running', data: btoa('$ '), shell: { path: '/bin/zsh' } });
    await service.read.mock.results[1].value;
    expect(feed.getSnapshot().program).toBe('bash');
    frames[2].resolve({ state: 'running', data: '' });
    await vi.waitFor(() => {
      expect(feed.getSnapshot().state).toBe('failed');
    });
  });
});

// What a person reads when a shell does not start: the host's own words for a failed start (`state.ts`), around the provider's (a title and a detail), which the host's text gate cleans and bounds.
// The words here are neutral: the host knows no plugin.
const REFUSED = { title: 'Program not found', detail: 'The program "run" is not available here.' };
const SENTENCE = 'Program not found. The program "run" is not available here.';
const GENERIC = 'The resource shell could not start.';
/** An error of a bound call, as the page receives it: the host's envelope as one JSON string. */
const hostError = (envelope: Record<string, unknown>) =>
  new Error(
    JSON.stringify({
      type: 'omniview:session/failed',
      status: 502,
      title: 'Failed',
      detail: '',
      ...envelope,
    }),
  );

/** The feed of a shell whose launch the provider refused, once it has said so. */
async function failedAtLaunch(error: unknown): Promise<TerminalFeedSnapshot> {
  const { open, fail } = transport();
  const { feed, ready } = open();
  fail(error);
  await ready;
  return feed.getSnapshot();
}

/** The feed of a shell that was launched and then failed with this final frame, once it has said so. */
async function failedByFrame(frame: Record<string, unknown>): Promise<TerminalFeedSnapshot> {
  const { frames, open, attach } = transport();
  const { feed, ready } = open();
  attach();
  await ready;
  frames[0].resolve({ state: 'failed', data: '', ...frame });
  await vi.waitFor(() => {
    expect(feed.getSnapshot().state).toBe('failed');
  });
  return feed.getSnapshot();
}

/** What the panel says of the snapshot: the state, the status line, the lines of the terminal and the card's reason. */
const wordsOf = (snapshot: TerminalFeedSnapshot) => ({
  state: stateWords(snapshot),
  lane: laneOf(snapshot),
  lines: failureLines(snapshot),
  cause: sessionStateOf(snapshot).cause,
});

describe("a resource shell that did not start, in the person's words", () => {
  it("says why the provider refused the launch: its title and its detail, in the status line and in the terminal's bracketed line", async () => {
    const snapshot = await failedAtLaunch(hostError(REFUSED));
    expect(snapshot).toMatchObject({
      state: 'failed',
      cause: { stage: 'start', message: SENTENCE },
    });
    expect(wordsOf(snapshot)).toEqual({
      state: 'Failed to start',
      lane: { words: 'Failed to start', note: `Couldn't start the terminal. ${SENTENCE}` },
      lines: ['[The terminal could not start]', `[${SENTENCE}]`],
      cause: `Couldn't start the terminal. ${SENTENCE}`,
    });
  });

  it('says why the provider ended a shell that never wrote anything, from the reason of its failed final frame', async () => {
    const snapshot = await failedByFrame({ reason: REFUSED });
    expect(snapshot).toMatchObject({
      state: 'failed',
      cause: { stage: 'start', message: SENTENCE },
    });
    expect(wordsOf(snapshot).lines).toEqual(['[The terminal could not start]', `[${SENTENCE}]`]);
  });

  it('keeps the generic words when no reason is usable, and for a failure that has none: a shell that ran and was left with a status is presented as it was', async () => {
    for (const reason of [
      undefined,
      null,
      {},
      { title: '', detail: ' ' },
      { title: 7, detail: {} },
      { title: '\u001b[31m\u202e\u0000', detail: '\u200b' },
    ]) {
      const snapshot = await failedByFrame({ data: btoa('exec session failed'), reason });
      expect(snapshot).toMatchObject({
        cause: {
          stage: 'session',
          message: 'The resource shell failed. Its output may be incomplete.',
        },
      });
      expect(wordsOf(snapshot)).toMatchObject({ state: 'Failed', lines: [] });
    }
  });

  it("keeps the generic words for a launch that failed for another reason: a refusal that is not the provider's, a cancellation, a failure that is not the host's", async () => {
    for (const error of [
      hostError({
        type: 'omniview:session/not-found',
        status: 404,
        title: 'Session not found',
        detail: "Session '' was not found.",
      }),
      hostError({
        type: 'omniview:cancelled',
        status: 499,
        title: 'Cancelled',
        detail: 'The operation was cancelled by the user.',
      }),
      hostError({
        type: 'omniview:resource/provider-error',
        status: 502,
        title: 'Provider operation failed',
        detail: 'The provider could not complete the operation.',
      }),
      new Error('boom'),
      'a string',
      undefined,
    ]) {
      const snapshot = await failedAtLaunch(error);
      expect(snapshot).toMatchObject({
        state: 'failed',
        cause: { stage: 'start', message: GENERIC },
      });
      expect(wordsOf(snapshot).lines).toEqual(['[The terminal could not start]', `[${GENERIC}]`]);
    }
  });

  it.each([
    [
      "the launch's error",
      async (hostile: { title: string; detail: string }) => failedAtLaunch(hostError(hostile)),
    ],
    [
      'the final frame',
      async (hostile: { title: string; detail: string }) => failedByFrame({ reason: hostile }),
    ],
  ])(
    "cleans and bounds what the provider wrote, from %s: no escape, control or format character, one line, at most a title's and a sentence's length, and never markup",
    async (_where, run) => {
      // The host's gate leaves a title of 256 characters at most and the envelope's reader refuses a longer one, so the title is long for the page's bound (80) and short for the host's.
      const hostile = {
        title: `\u001b[31mProgram\u202e not\u0000\n found\u001b]0;owned\u0007 ${'x'.repeat(150)}`,
        detail: `Try\t<img src=x onerror=alert(1)>\r\n${'y '.repeat(300)}`,
      };
      const { cause } = await run(hostile);
      const message = cause?.message ?? '';
      expect(message).not.toMatch(/[\u0000-\u001f\u007f-\u009f\u202e\u200b]/);
      expect(message).toMatch(/^Program not found x+… Try <img src=x onerror=alert\(1\)> y y /);
      const [title, ...detail] = message.split('… ');
      expect(title.length + 1).toBeLessThanOrEqual(80); // the title, its ellipsis included
      expect(detail.join('… ').length).toBeLessThanOrEqual(120); // the detail, its ellipsis included
    },
  );
});
