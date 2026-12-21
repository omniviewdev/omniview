import { addressKey } from '../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import type { ActionRequest } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { APPLY_ACTION } from '../loader/pageApplyGate';
import type { ActionEvidence } from './actions/host';
import type { PageFacts } from './context';

/** What the window knows of the page on screen: its facts (`context.ts`) and the targets it published (`actions/host.ts`, `evidence()`). */
export type PageApplyWindow = {
  readonly facts: () => PageFacts | undefined;
  readonly evidence: () => ActionEvidence | undefined;
};

/**
 * Whether a page of `pluginID` may ask the host to apply `request`. The window decides it, from what it drew and what the page published, and never from what the page says: the page on screen is a page of the
 * plugin, read in a connection the window proved, and the request names exactly the record that page published as its instance, in that connection, at the incarnation it read. A page in the background, held,
 * or that moved on to another record since it previewed asks for a record that is not the one on screen, and is refused. The pages of one plugin share one runtime, so a page cannot be told from another page of
 * the same plugin: what the host holds is that the record is the one the person sees.
 *
 * This is the window's check before the request is sent. The page shares the window's realm, so it is not a boundary: the Go host still reads the stored object, asks the person with the change list, and
 * refuses another plugin's record, a missing incarnation and a stale revision.
 */
export function pageMayApply(onScreen: PageApplyWindow, pluginID: string, request: ActionRequest): boolean {
  const reference = request.reference;
  if (request.action !== APPLY_ACTION || request.typeTarget !== undefined || reference?.incarnation === undefined) {
    return false;
  }

  const facts = onScreen.facts();
  const evidence = onScreen.evidence();
  const instance = evidence?.instance;
  if (facts?.entry === undefined || facts.route.plugin !== pluginID || typeof facts.connection.verified !== 'string' || facts.connection.verified !== request.route.connection
    || evidence?.tabId !== facts.active.tabId || evidence.visit !== facts.active.visit || instance?.kind !== 'resource') {
    return false;
  }

  const shown = addressKey(instance.reference.address);
  return instance.route.connection === request.route.connection && shown !== undefined && shown === addressKey(reference.address)
    && instance.reference.incarnation === reference.incarnation;
}
