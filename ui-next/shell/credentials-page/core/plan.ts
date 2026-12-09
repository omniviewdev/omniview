import type { CredentialEvent, CredentialFacts, PluginFacts } from './types';

// What the page reads again, and when. Four things say it must: the page is shown (it reads everything), a person asks (Refresh, Retry), the host says something changed (the `credential/*` events, the inventory of plugins, and the
// connection to the host coming back), and the window is shown again after it was hidden (the document's `visibilitychange` to visible): a webview that is hidden, occluded or suspended may be told nothing, and what the host said meanwhile is not
// replayed, so a lease that renewed then would be shown as it was until the next event or Refresh. A fifth is the page's own countdown: a lease the page shows ends at an instant, and at that instant what it holds is no longer true, so the
// host is asked once (`nextLeaseEnd`). Never a poll or a focus: a window takes the focus as often as a person moves between windows, and focus is not visibility. A read of the credentials may raise the keychain's prompt, which holds the whole
// credential layer until it is answered (the status, every other plugin's reads, the start of a connection), so the page reads only when somebody has a reason to. A burst of events is one plan: this file only adds to what is wanted, the store
// reads it once.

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

/** What the page is told: the host's events, the inventory of plugins changing, the events connection coming back, and the window being shown again. */
export type Occurrence = CredentialEvent | { readonly kind: 'inventory' } | { readonly kind: 'reconnect' } | { readonly kind: 'shown' };

const added = (set: ReadonlySet<string>, id: string): ReadonlySet<string> => new Set([...set, id]);

/**
 * What an event adds to what is wanted. A change of a credential, and where a lease stands, read that plugin's credentials; a credential that was deleted also reads its bindings (a binding that names it is dangling now); a change of a binding reads
 * that plugin's bindings. The new state of the store (`status`) is not read at all: the event carries it, and the store acts on it. A reset reads everything. An events connection that came back reads the status, which never prompts: what
 * was told while it was down is lost, and the lists are only marked as possibly out of date. A window shown again reads everything, as the page does when it is shown (the status first, which never prompts, and the lists only where the store can be read): what the host
 * said while the window was hidden may never have been heard. It is one read with whatever was already wanted: a burst of events and a visibility change are one plan.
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
    case 'shown':
      return { ...wants, all: true };
    case 'status':
      return wants;
  }
}

/** The credentials a plugin holds that a plugin issues. */
const issuedOf = (plugin: PluginFacts): readonly CredentialFacts[] => (plugin.credentials ?? []).filter((credential) => credential.kind === 'issued');

/**
 * The plugins that hold a credential a plugin issues. Where one stands is the host's word, and it depends on whether the plugin that issues it runs (`issuer-unavailable`), which the credential events do not say: the host tells a window that the inventory of
 * plugins moved (a plugin began to run, stopped, crashed, was turned off) and nothing of the recipes that this changes, which have no lease the host could tell of. So the credentials of these plugins are read again when the inventory moves.
 */
export const holdingIssued = (plugins: readonly PluginFacts[]): readonly string[] => plugins.filter((plugin) => issuedOf(plugin).length > 0).map(({ id }) => id);

/** The ends of the leases the page holds, by plugin: a lease the host says is served has the instant it ends. */
const endsOf = (plugin: PluginFacts): readonly number[] => issuedOf(plugin).flatMap((credential) => (credential.issued?.lease.expires === undefined ? [] : [credential.issued.lease.expires]));

/**
 * The instant the nearest lease the page holds ends, after `now` (milliseconds since the epoch), or none: the one moment the page itself knows that what it holds stops being true, because the host said the lease is served until then. An end that is now or has passed
 * is not counted: a lease the host still says is served after its end (its clock is behind, or the answer was stale) is asked about once, at the end that was counted, and not again until another ends, so that no read repeats itself.
 */
export function nextLeaseEnd(plugins: readonly PluginFacts[], now: number): number | undefined {
  const ahead = plugins.flatMap(endsOf).filter((end) => end > now);
  return ahead.length === 0 ? undefined : Math.min(...ahead);
}

/** The plugins that hold a lease that ended after `since` (by default, ever) and by `now`, once each, in the order the page holds them. */
export const endedLeases = (plugins: readonly PluginFacts[], now: number, since = Number.NEGATIVE_INFINITY): readonly string[] => plugins.filter((plugin) => endsOf(plugin).some((end) => end > since && end <= now)).map(({ id }) => id);
