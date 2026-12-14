// The sign-in a host runs for a connection (`backend/pkg/plugin/credential_signin.go`): when a start needs a person to sign in and the connection's plugin signs its connections in (an AWS SSO profile, for one), the store asks the host to sign it in
// (`store.ts`, `ConnectionsApi.signIn`). While the host waits for the person, it tells every window the code to compare or to type at the page it opened in the browser (`credential/sign_in_prompted`), and then that the sign-in is over
// (`credential/sign_in_ended`). This is what the window keeps of it, for its dialog (`SignInPrompt.tsx`): the sign-ins on screen, the page opened again, and a cancel, which ends the sign-in in every window. Framework-free, like the rest of this directory.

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

/** What the host says of a sign-in. */
export type SignInNotice = { readonly kind: 'prompted'; readonly prompt: SignInPrompt } | { readonly kind: 'ended'; readonly id: string };

/** The events the host tells a sign-in by. */
export const SIGN_IN_EVENTS = { prompted: 'credential/sign_in_prompted', ended: 'credential/sign_in_ended' } as const;

/** The longest id, key, plugin and code that is taken: what the host sends is far shorter. */
const MAX_TEXT = 256;
const MAX_ADDRESS = 2083;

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
    return { kind: 'ended', id };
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
