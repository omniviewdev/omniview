import { describe, expect, it, vi } from 'vitest';
import { createSignIns, SIGN_IN_EVENTS, signInNoticeOf, signInThrough, signInWords, type SignInNotice, type SignInResult } from './signIn';
import { type SignInPrompt } from '../../../shell/connections/contracts';

// The window's sign-ins (signIn.ts): what it reads of the host's events, what its dialog says, and the store over a fake host.

const PAYLOAD = {
  id: 'a1',
  pluginID: 'aws',
  connectionID: 'personal',
  address: 'https://device.sso.us-east-1.amazonaws.com/?user_code=ABCD-EFGH',
  userCode: 'ABCD-EFGH',
  codeInAddress: true,
  opened: true,
};

const PROMPT: SignInPrompt = {
  id: 'a1',
  plugin: 'aws',
  key: 'personal',
  address: PAYLOAD.address,
  code: 'ABCD-EFGH',
  codeInAddress: true,
  opened: true,
};

describe('signInNoticeOf', () => {
  it('reads a challenge and an end, whether the runtime delivers the payload or a list that holds it', () => {
    expect(signInNoticeOf(SIGN_IN_EVENTS.prompted, PAYLOAD)).toEqual({ kind: 'prompted', prompt: PROMPT });
    expect(signInNoticeOf(SIGN_IN_EVENTS.prompted, [PAYLOAD])).toEqual({ kind: 'prompted', prompt: PROMPT });
    expect(signInNoticeOf(SIGN_IN_EVENTS.ended, { id: 'a1', outcome: 'signed-in' })).toEqual({ kind: 'ended', id: 'a1', outcome: 'signed-in' });
    expect(signInNoticeOf(SIGN_IN_EVENTS.ended, [{ id: 'a1', outcome: 'not-approved', code: 'CREDENTIAL_SIGN_IN_NOT_APPROVED', detail: 'The sign-in was not approved.' }])).toEqual({
      kind: 'ended',
      id: 'a1',
      outcome: 'not-approved',
      detail: 'The sign-in was not approved.',
    });
    expect(signInNoticeOf(SIGN_IN_EVENTS.ended, { id: 'a1', outcome: 'exploded', detail: 'line\nbreak' })).toEqual({ kind: 'ended', id: 'a1', outcome: 'failed' });
  });

  it.each([
    ['an address that is not https', { ...PAYLOAD, address: 'http://device.example.test/' }],
    ['an address that is not one', { ...PAYLOAD, address: 'not an address' }],
    ['no code', { ...PAYLOAD, userCode: '' }],
    ['a code with a control character', { ...PAYLOAD, userCode: 'AB\u001bCD' }],
    ['no connection', { ...PAYLOAD, connectionID: undefined }],
    ['no id', { ...PAYLOAD, id: 7 }],
  ])('says nothing of a challenge with %s', (_name, payload) => {
    expect(signInNoticeOf(SIGN_IN_EVENTS.prompted, payload)).toBeUndefined();
  });
});

describe('signInWords', () => {
  it('asks to compare a code the page carries, and to type one it does not', () => {
    expect(signInWords(PROMPT)).toEqual({
      message: 'Omniview opened the sign-in page in your browser. Check that the page shows this code, then approve the sign-in there.',
      code: 'ABCD-EFGH',
      where: 'device.sso.us-east-1.amazonaws.com',
      open: 'Open again',
    });
    expect(signInWords({ ...PROMPT, codeInAddress: false, opened: false })).toMatchObject({
      message: 'Open the sign-in page in your browser. Enter this code there, then approve the sign-in.',
      open: 'Open page',
    });
  });
});

function fakeSource() {
  let listener: ((notice: SignInNotice) => void) | undefined;
  const cancelSignIn = vi.fn(async (_id: string) => true);
  const openAddress = vi.fn(async (_address: string) => undefined);
  const source = {
    onSignIn: (next: (notice: SignInNotice) => void) => {
      listener = next;
      return () => {
        listener = undefined;
      };
    },
    cancelSignIn,
    openAddress,
  };
  return { source, cancelSignIn, openAddress, tell: (notice: SignInNotice) => listener?.(notice), listening: () => listener !== undefined };
}

describe('createSignIns', () => {
  it('shows a sign-in from its challenge until the host says it is over', () => {
    const fake = fakeSource();
    const store = createSignIns(fake.source);
    const stop = store.attach();
    expect(store.getSnapshot()).toBeNull();

    fake.tell({ kind: 'prompted', prompt: PROMPT });
    expect(store.getSnapshot()).toEqual(PROMPT);
    store.open();
    expect(fake.openAddress).toHaveBeenCalledWith(PROMPT.address);

    fake.tell({ kind: 'ended', id: 'a1', outcome: 'cancelled' });
    expect(store.getSnapshot()).toBeNull();
    stop();
    expect(fake.listening()).toBe(false);
  });

  it('cancels the sign-in on screen at the host, and takes the dialog down at once', () => {
    const fake = fakeSource();
    const store = createSignIns(fake.source);
    store.attach();
    fake.tell({ kind: 'prompted', prompt: PROMPT });

    store.cancel();

    expect(fake.cancelSignIn).toHaveBeenCalledWith('a1');
    expect(store.getSnapshot()).toBeNull();
  });

  it('follows nothing when the host offers no sign-in', () => {
    const store = createSignIns({});
    const stop = store.attach();
    store.cancel();
    store.open();
    expect(store.getSnapshot()).toBeNull();
    stop();
  });
});

describe('signInThrough', () => {
  /** The host's events of sign-ins, told by the test. */
  const host = () => {
    const listeners = new Set<(notice: SignInNotice) => void>();
    return {
      onSignIn: (listener: (notice: SignInNotice) => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      tell: (notice: SignInNotice) => {
        for (const listener of [...listeners]) {
          listener(notice);
        }
      },
      listening: () => listeners.size,
    };
  };

  const refused = (error: unknown): SignInResult => ({ status: 'ended', reason: `refused: ${String(error)}` });
  /** Lets every answer that is due arrive: a few turns of the microtask queue, which is all that a resolved start takes to reach the waiting. */
  const settle = async (): Promise<void> => {
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }
  };

  it('answers when the host tells that its sign-in ended, minutes after the start answered, in the host’s words', async () => {
    const events = host();
    const start = Promise.withResolvers<string>();
    let settled: SignInResult | undefined;
    const result = signInThrough(async () => start.promise, events.onSignIn, refused).then((answer) => (settled = answer));
    start.resolve('s1');
    await settle();

    expect(settled).toBeUndefined();
    events.tell({ kind: 'ended', id: 'another', outcome: 'signed-in' });
    events.tell({ kind: 'ended', id: 's1', outcome: 'not-approved', detail: 'The sign-in was not approved before its code expired.' });
    await result;

    expect(settled).toEqual({ status: 'ended', reason: 'The sign-in was not approved before its code expired.' });
    expect(events.listening()).toBe(0);
  });

  it('hears an end that the host told before the start answered', async () => {
    const events = host();
    const start = Promise.withResolvers<string>();
    const result = signInThrough(async () => start.promise, events.onSignIn, refused);
    events.tell({ kind: 'ended', id: 's1', outcome: 'signed-in' });
    start.resolve('s1');

    expect(await result).toEqual({ status: 'signed-in' });
  });

  it.each([
    ['cancelled', { status: 'cancelled' }],
    ['failed', { status: 'ended', reason: 'The sign-in did not finish. Connect again to sign in.' }],
  ] as const)('comes to what a sign-in that ended as %s is', async (outcome, expected) => {
    const events = host();
    const result = signInThrough(async () => 's1', events.onSignIn, refused);
    await settle();
    events.tell({ kind: 'ended', id: 's1', outcome });

    expect(await result).toEqual(expected);
  });

  it('comes to what `refused` makes of a start that the host refused, and stops listening', async () => {
    const events = host();
    const busy = new Error('busy');

    expect(
      await signInThrough(
        async () => {
          throw busy;
        },
        events.onSignIn,
        refused,
      ),
    ).toEqual({ status: 'ended', reason: 'refused: Error: busy' });
    expect(events.listening()).toBe(0);
  });
});
