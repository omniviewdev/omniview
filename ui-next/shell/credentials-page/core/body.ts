import type { ResetOutcome } from './reset';
import type { ChangeOutcome, PanelTone, Row, StorePanel } from './types';
import { PAGE, RESET } from './words';

// What the main area of the page is: the list, its skeleton while the first read is on its way, or ONE centred panel (a glyph, a title, one short line and, if there is one, the action that leads out of it) when there is no list to draw: the store
// cannot be used, a read waits on the keychain, nothing is there yet, or every read failed. A panel takes the place of the list; it is not a banner over one. So does how a change of a binding ended, until the person is done with it: what became of the
// connection, or why the host refused. Pure: a function of what the store holds.

export type PanelAction = 'retry' | 'stop' | 'reset' | 'done';

export type Panel = {
  readonly id: 'store' | 'reset' | 'resetFailed' | 'changed' | 'waiting' | 'stopped' | 'unreachable' | 'unlisted' | 'plugins' | 'empty' | 'failed';
  readonly tone: PanelTone;
  readonly title: string;
  /** One short line, or empty. */
  readonly line: string;
  readonly action: PanelAction | undefined;
  /** The host's reason, for the panel of a store that cannot be used (the glyph follows it); empty otherwise. */
  readonly reason: string;
  /** Whether the store's state clears by itself, for the panel of a store that cannot be used; `none` otherwise. */
  readonly recovery: StorePanel['recovery'] | 'none';
};

export type Body = { readonly kind: 'loading' } | { readonly kind: 'list' } | { readonly kind: 'panel'; readonly panel: Panel };

export type BodyFacts = {
  /** The first read has ended, whatever it came to. */
  readonly loaded: boolean;
  readonly inventory: 'loading' | 'ready' | 'failed';
  /** How many plugins declare the credential capability. */
  readonly plugins: number;
  /** The store's state when it cannot be used. */
  readonly store: StorePanel | undefined;
  readonly statusFailed: boolean;
  /** A read has been pending for a while: the keychain may be asking. */
  readonly waiting: boolean;
  /** A person stopped the read. */
  readonly cancelled: boolean;
  /** How the last reset a person confirmed ended, until a person asks for a read. */
  readonly reset: ResetOutcome | undefined;
  /** How the last change of a binding a person confirmed ended, until the person is done with it or asks for a read. */
  readonly change: ChangeOutcome | undefined;
  readonly rows: readonly Row[];
};

const panel = (id: Panel['id'], tone: PanelTone, words: { readonly title: string; readonly hint?: string }, action: PanelAction | undefined, extra?: { readonly line?: string; readonly reason?: string; readonly recovery?: Panel['recovery'] }): Body => ({
  kind: 'panel',
  panel: { id, tone, title: words.title, line: extra?.line ?? words.hint ?? '', action, reason: extra?.reason ?? '', recovery: extra?.recovery ?? 'none' },
});

export function bodyOf(facts: BodyFacts): Body {
  const { rows, store } = facts;
  const credentials = rows.filter((row) => row.form !== 'problem');
  const problems = rows.filter((row) => row.form === 'problem');
  if (facts.waiting && rows.length === 0) {
    return panel('waiting', 'info', PAGE.waiting, 'stop');
  }

  if (!facts.loaded) {
    return { kind: 'loading' };
  }

  if (facts.inventory === 'failed' && facts.plugins === 0) {
    return panel('unlisted', 'warning', PAGE.unlisted, 'retry');
  }

  // A reset that failed says so, with the way to make it again whatever the status says now: it may have erased the store's files and left the rest undone, and a reset that failed is made again, which finishes it. One that ended says so while there is nothing to list, the status could be read, and the store is usable or a build that has no keychain, whose state a reset does not change.
  if (facts.reset === 'failed') {
    return panel('resetFailed', 'error', RESET.failed, 'reset');
  }

  if (facts.reset === 'done' && !facts.statusFailed && rows.length === 0 && (store === undefined || store.recovery === 'build')) {
    return panel('reset', 'info', RESET.done, undefined);
  }

  if (store !== undefined) {
    return panel('store', store.tone, { title: store.title }, store.recovery === 'clears' ? 'retry' : store.resettable ? 'reset' : undefined, { line: store.line, reason: store.reason, recovery: store.recovery });
  }

  if (facts.change !== undefined) {
    return panel('changed', facts.change.tone, { title: facts.change.title }, 'done', { line: facts.change.line });
  }

  if (facts.statusFailed && credentials.length === 0) {
    return panel('unreachable', 'warning', PAGE.unreachable, 'retry');
  }

  if (facts.cancelled && rows.length === 0) {
    return panel('stopped', 'info', PAGE.stopped, 'retry');
  }

  if (facts.plugins === 0) {
    return panel('plugins', 'info', PAGE.plugins, undefined);
  }

  if (credentials.length === 0) {
    // Every plugin failed: the host's line for the first is the panel's. Some failed and the rest hold nothing: the list says it, in a row for each.
    if (problems.length === facts.plugins) {
      return panel('failed', 'error', PAGE.failed, 'retry', { line: problems[0]?.note ?? '' });
    }

    return problems.length === 0 ? panel('empty', 'info', PAGE.empty, undefined) : { kind: 'list' };
  }

  return { kind: 'list' };
}
