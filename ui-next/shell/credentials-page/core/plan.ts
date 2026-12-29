import { keyOf } from './text';
import type { CredentialEvent, CredentialFacts, PluginFacts } from './types';

// What the page reads again, and when. Four things say it must: the page is shown (it reads everything), a person asks (Refresh, Retry), the host says something changed (the `credential/*` events, the inventory of plugins, and the
// connection to the host coming back), and the window is shown again after it was hidden (the document's `visibilitychange` to visible): a webview that is hidden, occluded or suspended may be told nothing, and what the host said meanwhile is not
// replayed, so a lease that renewed then would be shown as it was until the next event or Refresh. A fifth is the page's own countdown: a lease the page shows ends at an instant, and at that instant what it holds is no longer true, so the
// host is asked once (`nextLeaseEnd`). A sixth is its own doubt: a recipe reads a credential that the list of its issuer's plugin does not hold, and that list was read before the recipe, so the credential may be deleted or not made yet: the list is read once more
// (`undecidedIssuers`). Never a poll or a focus: a window takes the focus as often as a person moves between windows, and focus is not visibility. A read of the credentials may raise the keychain's prompt, which holds the whole
// credential layer until it is answered (the status, every other plugin's reads, the start of a connection), so the page reads only when somebody has a reason to. A burst of events is one plan: this file only adds to what is wanted, the store
// reads it once.

/** What is wanted, as sets: `all` is the status, then every plugin, then the leases of the issuers that revoke; `status`, `inventory` and `revocations` are one read each; `credentials` and `bindings` are the plugins whose list is read again. */
export type Wants = {
  readonly inventory: boolean;
  readonly status: boolean;
  readonly all: boolean;
  /** The host said that a lease moved in its journal: that list is read again. */
  readonly revocations: boolean;
  /** A reset began: every list the page holds is stale and is dropped before everything is read again. */
  readonly reset: boolean;
  readonly credentials: ReadonlySet<string>;
  readonly bindings: ReadonlySet<string>;
};

export const NOTHING: Wants = Object.freeze({
  inventory: false,
  status: false,
  all: false,
  revocations: false,
  reset: false,
  credentials: new Set<string>(),
  bindings: new Set<string>(),
});

export const isNothing = (wants: Wants): boolean =>
  !wants.inventory &&
  !wants.status &&
  !wants.all &&
  !wants.revocations &&
  !wants.reset &&
  wants.credentials.size === 0 &&
  wants.bindings.size === 0;

/** What the page is told: the host's events, the inventory of plugins changing, the events connection coming back, and the window being shown again. */
export type Occurrence =
  | CredentialEvent
  | { readonly kind: 'inventory' }
  | { readonly kind: 'reconnect' }
  | { readonly kind: 'shown' };

const added = (set: ReadonlySet<string>, id: string): ReadonlySet<string> => new Set([...set, id]);

/**
 * What an event adds to what is wanted. A change of a credential reads everything: a credential is the host's, the event names no plugin, and any plugin's list, and the bindings that name it, may be what it changed. Where a lease stands reads that plugin's credentials; a change of a binding reads that plugin's bindings; an entry that moved in the host's journal of the leases that are revoked reads that list, which no plugin owns.
 * The new state of the store (`status`) is not read at all: the event carries it, and the store acts on it. A reset reads everything. An events connection that came back reads the status, which never prompts: what
 * was told while it was down is lost, and the lists are only marked as possibly out of date. A window shown again reads everything, as the page does when it is shown (the status first, which never prompts, and the lists only where the store can be read): what the host
 * said while the window was hidden may never have been heard. It is one read with whatever was already wanted: a burst of events and a visibility change are one plan.
 */
export function wantsAfter(wants: Wants, event: Occurrence): Wants {
  switch (event.kind) {
    case 'changed':
      return { ...wants, all: true };
    case 'lease':
      return { ...wants, credentials: added(wants.credentials, event.plugin) };
    case 'binding':
      return { ...wants, bindings: added(wants.bindings, event.plugin) };
    case 'revocation':
      return { ...wants, revocations: true };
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
const issuedOf = (plugin: PluginFacts): readonly CredentialFacts[] =>
  (plugin.credentials ?? []).filter((credential) => credential.kind === 'issued');

/**
 * The plugins that hold a credential a plugin issues. Where one stands is the host's word, and it depends on whether the plugin that issues it runs (`issuer-unavailable`), which the credential events do not say: the host tells a window that the inventory of
 * plugins moved (a plugin began to run, stopped, crashed, was turned off) and nothing of the recipes that this changes, which have no lease the host could tell of. So the credentials of these plugins are read again when the inventory moves.
 */
export const holdingIssued = (plugins: readonly PluginFacts[]): readonly string[] =>
  plugins.filter((plugin) => issuedOf(plugin).length > 0).map(({ id }) => id);

/** The ends of the leases the page holds, by plugin: a lease the host says is served has the instant it ends. */
const endsOf = (plugin: PluginFacts): readonly number[] =>
  issuedOf(plugin).flatMap((credential) =>
    credential.issued?.lease.expires === undefined ? [] : [credential.issued.lease.expires],
  );

/**
 * The instant the nearest lease the page holds ends, after `now` (milliseconds since the epoch), or none: the one moment the page itself knows that what it holds stops being true, because the host said the lease is served until then. An end that is now or has passed
 * is not counted: a lease the host still says is served after its end (its clock is behind, or the answer was stale) is asked about once, at the end that was counted, and not again until another ends, so that no read repeats itself.
 */
export function nextLeaseEnd(plugins: readonly PluginFacts[], now: number): number | undefined {
  const ahead = plugins.flatMap(endsOf).filter((end) => end > now);
  return ahead.length === 0 ? undefined : Math.min(...ahead);
}

/** The plugins that hold a lease that ended after `since` (by default, ever) and by `now`, once each, in the order the page holds them. */
export const endedLeases = (
  plugins: readonly PluginFacts[],
  now: number,
  since = Number.NEGATIVE_INFINITY,
): readonly string[] =>
  plugins
    .filter((plugin) => endsOf(plugin).some((end) => end > since && end <= now))
    .map(({ id }) => id);

/**
 * The credentials that recipes read as inputs, and the plugin of their issuer, whose list was read and does not hold them: `keyOf(plugin, id)`, with that plugin. One snapshot cannot say what became of them: the list may have been read before they were made and the recipe
 * after.
 */
function unlistedInputs(plugins: readonly PluginFacts[]): ReadonlyMap<string, string> {
  const listed = new Map(
    plugins.map((plugin) => [
      plugin.id,
      plugin.credentials === undefined
        ? undefined
        : new Set(plugin.credentials.map(({ id }) => id)),
    ]),
  );
  const unlisted = new Map<string, string>();
  for (const plugin of plugins) {
    for (const credential of plugin.credentials ?? []) {
      if (credential.kind !== 'issued' || credential.issued === undefined) {
        continue;
      }

      const { issuerPlugin, inputs } = credential.issued;
      for (const input of inputs) {
        if (listed.get(issuerPlugin)?.has(input.credential) === false) {
          unlisted.set(keyOf(issuerPlugin, input.credential), issuerPlugin);
        }
      }
    }
  }

  return unlisted;
}

/**
 * `gone`, and what the list of `plugin`, which was just read, adds to it. A recipe is made over credentials that exist, and an id is never made again, so a credential that a recipe the page held already reads, and that a list read after it does not hold, was deleted
 * for good: it stays deleted whatever is read next. Nothing else says so: a list that was read before the recipe, a read that is pending and one that failed prove nothing, because the credential may not have been made when that list was read.
 */
export function deletedAfterRead(
  plugins: readonly PluginFacts[],
  plugin: string,
  gone: ReadonlySet<string>,
): ReadonlySet<string> {
  const found = [...unlistedInputs(plugins)]
    .filter(([key, issuer]) => issuer === plugin && !gone.has(key))
    .map(([key]) => key);
  return found.length === 0 ? gone : new Set([...gone, ...found]);
}

/**
 * The plugins whose list is read once more, when nothing else is wanted, so that the page can say whether a credential that a recipe reads is deleted: the recipe was read after the list of its issuer's plugin (the plugin was read first), and the list does not hold the
 * credential, which the list cannot say is deleted. The read that follows is after the recipe, and either finds the credential or puts it in `gone`. A plugin whose last read failed is not asked again for this, or a read that keeps failing would repeat without end: a person's
 * Retry and the next event read it.
 */
export function undecidedIssuers(
  plugins: readonly PluginFacts[],
  gone: ReadonlySet<string>,
): ReadonlySet<string> {
  const refusing = new Set(
    plugins.filter(({ problem }) => problem !== undefined).map(({ id }) => id),
  );
  return new Set(
    [...unlistedInputs(plugins)]
      .filter(([key, issuer]) => !gone.has(key) && !refusing.has(issuer))
      .map(([, issuer]) => issuer),
  );
}
