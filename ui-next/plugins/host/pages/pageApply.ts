import type { ActionRequest, ResourceReference, Value } from '@omniviewdev/runtime/ui/v2';
import { assertHostActionRequestBudget } from '../../../../packages/omniviewdev-runtime/src/action/host';
import {
  APPLY_ACTION,
  type PageApplyAdmission,
  type PageApplyAsk,
} from '../../loader/pageApplyGate';
import { sameReference } from '../actions/availability';
import type { AppliedRecord } from '../actions/host';
import type { PageFacts } from '../context/context';

/** What the window knows of the page on screen: its facts (`context.ts`), the record it published, verified (`ActionHost.applyRecord`), and a way to be told when either may have changed. */
export type PageApplyWindow = {
  readonly facts: () => PageFacts | undefined;
  readonly record: () => AppliedRecord | undefined;
  /** Tells the person that the window took an apply back before it was sent, and whether because another object of the same name stands there. */
  readonly closed: (replaced: boolean) => void;
  readonly subscribe: (listener: () => void) => () => void;
  /** Whether a page that is not on screen is still in its tab, at the place it was, in a connection that is connected. */
  readonly kept: (page: PageFacts['active'], pluginID: string, connection: string) => boolean;
};

/** Whether `record` is the record of the page of `pluginID` on screen, read in the connection `connection` that the window verified. */
function onScreen(
  facts: PageFacts | undefined,
  record: AppliedRecord | undefined,
  pluginID: string,
  connection: string,
): record is AppliedRecord {
  return (
    facts?.entry !== undefined &&
    facts.route.plugin === pluginID &&
    facts.connection.verified === connection &&
    record !== undefined &&
    record.tabId === facts.active.tabId &&
    record.visit === facts.active.visit &&
    record.subject.route.connection === connection
  );
}

/**
 * What the person is told of an apply the window took back: before it was sent, which may be after their yes, while the host reads the object once more. `replaced`: another object of the name stands there.
 */
export function takenBackSentence(replaced: boolean): string {
  return replaced
    ? 'The object changed. Review again. Nothing was changed.'
    : 'The page or connection changed before the change was sent. Nothing was changed.';
}

/**
 * `input` with `base`, the object as it was read, beside it, or `input` alone where the request would then be over what one request holds (the object goes twice): an edit that could be sent is still sent, and
 * the host takes it only if the object is still at the revision it was made of.
 */
export function withBase(
  pluginID: string,
  request: {
    readonly route: ActionRequest['route'];
    readonly action: string;
    readonly reference: ResourceReference;
  },
  input: Extract<Value, { readonly kind: 'map' }>,
  base: Value,
): Value {
  const both: Value = Object.freeze({
    kind: 'map',
    value: Object.freeze({ ...input.value, base }),
  });
  try {
    assertHostActionRequestBudget(pluginID, {
      lane: 'unary',
      request: { ...request, input: both },
    });
    return both;
  } catch (error) {
    if (!(error instanceof RangeError)) {
      throw error;
    }

    return input;
  }
}

/**
 * The page's document with, beside it, the object as the window showed it at the revision the document was made of: what tells the host the edit from what the cluster wrote since. It is the window's word
 * alone: what a page sends under that name is dropped. An edit of a revision that the window does not show goes as it is, and the host then takes it only if the object is still at that revision.
 */
function shownWith(
  pluginID: string,
  connection: string,
  input: Value,
  record: AppliedRecord,
): Value {
  if (input.kind !== 'map') {
    return input;
  }

  const { base: _claimed, ...own } = input.value;
  const revision = own.expectedRevision;
  const base = revision?.kind === 'string' ? record.baseAt(revision.value) : undefined;
  const without: Value = Object.freeze({ kind: 'map', value: Object.freeze(own) });
  return base === undefined
    ? without
    : withBase(
        pluginID,
        { route: { connection }, action: APPLY_ACTION, reference: record.subject.reference },
        without,
        base,
      );
}

/**
 * The window's admission of a page's apply (`../../loader/pageApplyGate.ts`). The window decides it from what it drew and what the page published, never from what the page says: the page on screen is a page of
 * the plugin, read in a connection the window verified, and the page's request names exactly the record that page published as its instance, verified as an invocation of the page's own action is. The request
 * that leaves the window is built here, from the window's own record and the loader's copy of the document. A page in the background, held, or moved on to another record is refused. `current` then follows the
 * object (`AppliedRecord`): newer versions of it change nothing here, a page behind another tab finishes, and a page that is closed or moved on, or shows another object, has a waiting apply withdrawn.
 *
 * The pages of one plugin share one runtime, so a page cannot be told from another page of the same plugin: what the window holds is that the record is the one the person sees. The page shares the window's
 * realm, so this is not a boundary: the Go host still reads the stored object, asks the person with the change list, and refuses another plugin's record, a missing incarnation and a stale revision.
 */
export function admitPageApply(
  shown: PageApplyWindow,
  pluginID: string,
  ask: PageApplyAsk,
): PageApplyAdmission | undefined {
  const { connection } = ask;
  const record = shown.record();
  const facts = shown.facts();
  if (
    facts === undefined ||
    !onScreen(facts, record, pluginID, connection) ||
    !ask.names(record.subject.reference)
  ) {
    return undefined;
  }

  const request = Object.freeze({
    route: Object.freeze({ connection }),
    action: APPLY_ACTION,
    reference: record.subject.reference,
    input: shownWith(pluginID, connection, ask.input, record),
  });
  const { active } = facts;
  const { reference } = record.subject;
  /** Another object that the page shows now that it is on screen again. */
  const other = (): ResourceReference | undefined => {
    const shows = shown.record();
    return shows?.tabId === active.tabId && !sameReference(shows.subject.reference, reference)
      ? shows.subject.reference
      : undefined;
  };

  /** A person who pressed Save and went on to another tab did not take it back: its page is there, behind. */
  const current = (): boolean => {
    const now = shown.facts();
    return now?.active.tabId === active.tabId && now.active.visit === active.visit
      ? onScreen(now, record, pluginID, connection) && record.current()
      : shown.kept(active, pluginID, connection) && other() === undefined;
  };

  return Object.freeze({
    request,
    current,
    replaced: () => {
      const now = other();
      return (
        record.replaced() ||
        (now !== undefined &&
          sameReference({ ...now, incarnation: reference.incarnation }, reference))
      );
    },
    closed: shown.closed,
    subscribe: shown.subscribe,
  });
}
