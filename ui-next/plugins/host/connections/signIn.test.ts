import { describe, expect, it, vi } from 'vitest';
import { createSignIns, SIGN_IN_EVENTS, signInNoticeOf, signInWords, type SignInNotice, type SignInPrompt } from './signIn';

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
    expect(signInNoticeOf(SIGN_IN_EVENTS.ended, { id: 'a1', outcome: 'signed-in' })).toEqual({ kind: 'ended', id: 'a1' });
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

    fake.tell({ kind: 'ended', id: 'a1' });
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
