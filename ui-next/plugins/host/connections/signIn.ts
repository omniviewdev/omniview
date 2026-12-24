// The sign-in a host runs for a connection (`backend/pkg/plugin/credential_signin.go`): when a start needs a person to sign in and the connection's plugin signs its connections in (an AWS SSO profile, for one), the store asks the host to sign it in
// (`store.ts`, `ConnectionsApi.signIn`). The host answers that the sign-in began, and while it waits for the person it tells every window the code to compare or to type at the page it opened in the browser (`credential/sign_in_prompted`), and then
// how the sign-in ended (`credential/sign_in_ended`), which is how the store hears it too (`signInThrough`). This is what the window keeps of it, for its dialog (`SignInPrompt.tsx`): the sign-ins on screen, the page opened again, and a cancel,
// which ends the sign-in in every window. Framework-free, like the rest of this directory.

/** A sign-in as the host told it: what the dialog draws. */
export type SignInPrompt = {
  /** The host's id of the sign-in, which cancels it. */
  readonly id: string;
  readonly plugin: string;
  /** The connection's key. */
  readonly key: string;
  /** The page the person approves the sign-in at: always `https:`. */
  readonly address: string;
  /** The code that the page shows, or asks for. */
  readonly code: string;
  /** The page already carries the code: the person compares it with the page. Otherwise they type it there. */
  readonly codeInAddress: boolean;
  /** The host opened the page in the system's browser. */
  readonly opened: boolean;
};

/** How a sign-in ended, as the host words it: the person approved it; a person cancelled it; the person denied it or did not approve it in time; or it failed otherwise. */
export type SignInOutcome = 'signed-in' | 'cancelled' | 'not-approved' | 'failed';

/** The end of a sign-in as the host told it: how it ended and, for one that did not sign the connection in, the host's words of why. */
export type SignInEnd = { readonly kind: 'ended'; readonly id: string; readonly outcome: SignInOutcome; readonly detail?: string | undefined };

/** What the host says of a sign-in. */
export type SignInNotice = { readonly kind: 'prompted'; readonly prompt: SignInPrompt } | SignInEnd;

/** What a sign-in came to (`ConnectionsApi.signIn`): the person approved it; the connection has none that the host can run; a person cancelled it; or it ended otherwise, with why, in the host's words. */
export type SignInResult =
  | { readonly status: 'signed-in' }
  | { readonly status: 'unavailable' }
  | { readonly status: 'cancelled' }
  | { readonly status: 'ended'; readonly reason: string };

/** The events the host tells a sign-in by. */
export const SIGN_IN_EVENTS = { prompted: 'credential/sign_in_prompted', ended: 'credential/sign_in_ended' } as const;

/** The longest id, key, plugin and code that is taken: what the host sends is far shorter. */
const MAX_TEXT = 256;
const MAX_ADDRESS = 2083;
const MAX_DETAIL = 1024;

const OUTCOMES: readonly SignInOutcome[] = ['signed-in', 'cancelled', 'not-approved', 'failed'];

/** Why a sign-in ended without signing the connection in, when the host's event did not say, or this window never heard its end. */
const SIGN_IN_UNFINISHED = 'The sign-in did not finish. Connect again to sign in.';

/** The longest wait for the end of a sign-in that began: the host ends one after 15 minutes (`signInTimeout`), and a window that did not hear the end (its events were cut) stops waiting soon after. */
const SIGN_IN_WAIT_MS = 16 * 60 * 1000;

const text = (value: unknown, max = MAX_TEXT): string | undefined => (typeof value === 'string' && value !== '' && value.length <= max && !/[\u0000-\u001f\u007f]/.test(value) ? value : undefined);

/** The page, when it is an `https:` address, and nothing else. */
const httpsAddress = (value: unknown): string | undefined => {
  const address = text(value, MAX_ADDRESS);
  if (address === undefined) {
    return undefined;
  }

  try {
    return new URL(address).protocol === 'https:' ? address : undefined;
  } catch {
    return undefined;
  }
};

/** What an event of a sign-in says, read member by member: a payload that lacks one, or holds one of another shape, says nothing. */
export function signInNoticeOf(name: string, data: unknown): SignInNotice | undefined {
  // The host emits one payload; a runtime that delivers the emitted values as a list holds it first.
  const value = Array.isArray(data) ? (data as unknown[])[0] : data;
  const payload: Readonly<Record<string, unknown>> = typeof value === 'object' && value !== null ? (value as Record<string, unknown>) : {};
  const id = text(payload.id);
  if (id === undefined) {
    return undefined;
  }

  if (name === SIGN_IN_EVENTS.ended) {
    return { kind: 'ended', id, outcome: OUTCOMES.find((outcome) => outcome === payload.outcome) ?? 'failed', detail: text(payload.detail, MAX_DETAIL) };
  }

  const plugin = text(payload.pluginID);
  const key = text(payload.connectionID);
  const address = httpsAddress(payload.address);
  const code = text(payload.userCode, 64);
  if (name !== SIGN_IN_EVENTS.prompted || plugin === undefined || key === undefined || address === undefined || code === undefined) {
    return undefined;
  }

  return { kind: 'prompted', prompt: { id, plugin, key, address, code, codeInAddress: payload.codeInAddress === true, opened: payload.opened === true } };
}

/**
 * Signs a connection in (`ConnectionsApi.signIn`): `start` asks the host to begin the sign-in (`CredentialService.SignInConnection`), which answers with its id at once, and the host tells how it ended in its event, minutes later when it waits for
 * the person: a call is not held open for a person (in the browser, the host's server cuts the answer of a call after 30 seconds). The window listens before it starts, so that an end that the host tells before the start's answer is not missed.
 * Never rejects: a start that the host refuses comes to what `refused` makes of its error.
 */
export async function signInThrough(
  start: () => Promise<string>,
  onSignIn: (listener: (notice: SignInNotice) => void) => () => void,
  refused: (error: unknown) => SignInResult,
  wait = SIGN_IN_WAIT_MS,
): Promise<SignInResult> {
  const early = new Map<string, SignInEnd>();
  let id: string | undefined;
  let heard: ((end: SignInEnd) => void) | undefined;
  const stop = onSignIn((notice) => {
    if (notice.kind !== 'ended') {
      return;
    }

    if (notice.id === id && heard !== undefined) {
      heard(notice);
    } else if (id === undefined) {
      early.set(notice.id, notice);
    }
  });
  try {
    id = await start();
    const end =
      early.get(id) ??
      (await new Promise<SignInEnd | undefined>((resolve) => {
        const timer = setTimeout(resolve, wait);
        heard = (told) => {
          clearTimeout(timer);
          resolve(told);
        };
      }));
    switch (end?.outcome) {
      case 'signed-in':
        return { status: 'signed-in' };
      case 'cancelled':
        return { status: 'cancelled' };
      case 'not-approved':
      case 'failed':
      case undefined:
        return { status: 'ended', reason: end?.detail ?? SIGN_IN_UNFINISHED };
    }
  } catch (error) {
    return refused(error);
  } finally {
    stop();
  }
}

/** What the dialog says of a sign-in: the line under the connection, the code, where the page is, and the verb that opens it. */
export function signInWords(prompt: SignInPrompt): { readonly message: string; readonly code: string; readonly where: string; readonly open: string } {
  const opened = prompt.opened ? 'Omniview opened the sign-in page in your browser.' : 'Open the sign-in page in your browser.';
  const step = prompt.codeInAddress ? 'Check that the page shows this code, then approve the sign-in there.' : 'Enter this code there, then approve the sign-in.';
  return { message: `${opened} ${step}`, code: prompt.code, where: new URL(prompt.address).host, open: prompt.opened ? 'Open again' : 'Open page' };
}

/** What the window asks of the host for a sign-in: what it says of them, the cancel, and the opener. Absent members: the host offers no sign-in, and nothing is followed. */
export type SignInSource = {
  readonly onSignIn?: ((listener: (notice: SignInNotice) => void) => () => void) | undefined;
  readonly cancelSignIn?: ((id: string) => Promise<unknown>) | undefined;
  readonly openAddress?: ((address: string) => Promise<unknown>) | undefined;
};

export type SignInsStore = {
  /** The sign-in the dialog shows (the first that is under way), or none. The same object until it changes. */
  readonly getSnapshot: () => SignInPrompt | null;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows what the host says of sign-ins while the window lives; answers the function that stops, which forgets them. */
  readonly attach: () => () => void;
  /** Opens the page of the sign-in on screen again, through the host's opener. */
  readonly open: () => void;
  /** Ends the sign-in on screen: the host cancels it, in every window, and the dialog goes at once. */
  readonly cancel: () => void;
};

export function createSignIns(source: SignInSource): SignInsStore {
  const listeners = new Set<() => void>();
  const prompts = new Map<string, SignInPrompt>();
  let snapshot: SignInPrompt | null = null;

  const publish = (): void => {
    const first = prompts.values().next();
    const next = first.done === true ? null : first.value;
    if (next === snapshot) {
      return;
    }

    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const told = (notice: SignInNotice): void => {
    if (notice.kind === 'prompted') {
      prompts.set(notice.prompt.id, notice.prompt);
    } else {
      prompts.delete(notice.id);
    }

    publish();
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    attach: () => {
      const stop = source.onSignIn?.(told);
      return () => {
        stop?.();
        prompts.clear();
        publish();
      };
    },
    open: () => {
      if (snapshot !== null) {
        void source.openAddress?.(snapshot.address).catch(() => undefined);
      }
    },
    cancel: () => {
      if (snapshot === null) {
        return;
      }

      const { id } = snapshot;
      prompts.delete(id);
      publish();
      void source.cancelSignIn?.(id).catch(() => undefined);
    },
  };
}
