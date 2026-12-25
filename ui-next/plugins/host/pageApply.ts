import { APPLY_ACTION, type PageApplyAdmission, type PageApplyAsk } from '../loader/pageApplyGate';
import type { AppliedRecord } from './actions/host';
import type { PageFacts } from './context';

/** What the window knows of the page on screen: its facts (`context.ts`), the record it published, verified (`ActionHost.applyRecord`), and a way to be told when either may have changed. */
export type PageApplyWindow = {
  readonly facts: () => PageFacts | undefined;
  readonly record: () => AppliedRecord | undefined;
  /** Tells the person that the window took an apply back before they approved it, and whether because another object of the same name stands there. */
  readonly closed: (replaced: boolean) => void;
  readonly subscribe: (listener: () => void) => () => void;
};

/** Whether `record` is the record of the page of `pluginID` on screen, read in the connection `connection` that the window verified. */
function onScreen(facts: PageFacts | undefined, record: AppliedRecord | undefined, pluginID: string, connection: string): record is AppliedRecord {
  return facts?.entry !== undefined && facts.route.plugin === pluginID && facts.connection.verified === connection && record !== undefined
    && record.tabId === facts.active.tabId && record.visit === facts.active.visit && record.subject.route.connection === connection;
}

/**
 * The window's admission of a page's apply (`../loader/pageApplyGate.ts`). The window decides it from what it drew and what the page published, never from what the page says: the page on screen is a page of
 * the plugin, read in a connection the window verified, and the page's request names exactly the record that page published as its instance, verified as an invocation of the page's own action is. The request
 * that leaves the window is built here, from the window's own record and the loader's copy of the document. A page in the background, held, or moved on to another record is refused. `current` then follows the
 * object (`AppliedRecord`): newer versions of it change nothing here, and a page that is left, or shows another object, has a waiting apply withdrawn.
 *
 * The pages of one plugin share one runtime, so a page cannot be told from another page of the same plugin: what the window holds is that the record is the one the person sees. The page shares the window's
 * realm, so this is not a boundary: the Go host still reads the stored object, asks the person with the change list, and refuses another plugin's record, a missing incarnation and a stale revision.
 */
export function admitPageApply(shown: PageApplyWindow, pluginID: string, ask: PageApplyAsk): PageApplyAdmission | undefined {
  const { connection } = ask;
  const record = shown.record();
  if (!onScreen(shown.facts(), record, pluginID, connection) || !ask.names(record.subject.reference)) {
    return undefined;
  }

  const request = Object.freeze({ route: Object.freeze({ connection }), action: APPLY_ACTION, reference: record.subject.reference, input: ask.input });
  return Object.freeze({
    request,
    current: () => onScreen(shown.facts(), record, pluginID, connection) && record.current(),
    replaced: record.replaced,
    closed: shown.closed,
    subscribe: shown.subscribe,
  });
}
