import type { CredentialEvent } from './types';

// What the page reads again, and when. Three things say it must: the page is shown (it reads everything), a person asks (Refresh, Retry), and the host says something changed (the `credential/*` events, the inventory of plugins, and the
// connection to the host coming back). Never a timer, a focus or a visibility change: a read of the credentials may raise the keychain's prompt, which holds the whole credential layer until it is answered (the status, every other plugin's
// reads, the start of a connection), so the page reads only when somebody has a reason to. A burst of events is one plan: this file only adds to what is wanted, the store reads it once.

/** What is wanted, as sets: `all` is the status and then every plugin; `status` and `inventory` are one read each; `credentials` and `bindings` are the plugins whose list is read again. */
export type Wants = {
  readonly inventory: boolean;
  readonly status: boolean;
  readonly all: boolean;
  /** A reset began: every list the page holds is stale and is dropped before everything is read again. */
  readonly reset: boolean;
  readonly credentials: ReadonlySet<string>;
  readonly bindings: ReadonlySet<string>;
};

export const NOTHING: Wants = Object.freeze({ inventory: false, status: false, all: false, reset: false, credentials: new Set<string>(), bindings: new Set<string>() });

export const isNothing = (wants: Wants): boolean => !wants.inventory && !wants.status && !wants.all && !wants.reset && wants.credentials.size === 0 && wants.bindings.size === 0;

/** What the page is told: the host's events, the inventory of plugins changing, and the events connection coming back. */
export type Occurrence = CredentialEvent | { readonly kind: 'inventory' } | { readonly kind: 'reconnect' };

const added = (set: ReadonlySet<string>, id: string): ReadonlySet<string> => new Set([...set, id]);

/**
 * What an event adds to what is wanted. A change of a credential, and where a lease stands, read that plugin's credentials; a credential that was deleted also reads its bindings (a binding that names it is dangling now); a change of a binding reads
 * that plugin's bindings. The new state of the store (`status`) is not read at all: the event carries it, and the store acts on it. A reset reads everything. An events connection that came back reads the status, which never prompts: what
 * was told while it was down is lost, and the lists are only marked as possibly out of date.
 */
export function wantsAfter(wants: Wants, event: Occurrence): Wants {
  switch (event.kind) {
    case 'changed':
      return { ...wants, credentials: added(wants.credentials, event.plugin), bindings: event.change === 'deleted' ? added(wants.bindings, event.plugin) : wants.bindings };
    case 'lease':
      return { ...wants, credentials: added(wants.credentials, event.plugin) };
    case 'binding':
      return { ...wants, bindings: added(wants.bindings, event.plugin) };
    case 'reset':
      return { ...wants, reset: true };
    case 'inventory':
      return { ...wants, inventory: true };
    case 'reconnect':
      return { ...wants, status: true };
    case 'status':
      return wants;
  }
}
