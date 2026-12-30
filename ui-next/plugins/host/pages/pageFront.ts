import type { Approval } from '../../../../packages/omniviewdev-runtime/src/action/host';
import type {
  ActionRequest,
  PluginActionRequest,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { loadAsking } from '../actions/dialogPart';
import type { ActionRunner } from '../actions/run';
import type { PageFacts } from '../context/context';

/** What the window knows of the page on screen, and puts a question with. */
export type PageFrontWindow = {
  readonly facts: () => PageFacts | undefined;
  /** Whether the person is at this window. */
  readonly focused: () => boolean;
  /** Whether a page that is not on screen is still in its tab, at the place it was. */
  readonly kept: (page: PageFacts['active']) => boolean;
  readonly subscribe: (listener: () => void) => () => void;
  readonly askPage: ActionRunner['askPage'];
};

/**
 * How a question of a run of `pluginID`'s page is put in the window (`../../loader/pageApplyGate.ts`), where that page is on screen and the window is focused as the run is made; `undefined` otherwise. The
 * question then stands while that page stays in its tab, also behind another.
 */
export function pageFrontOf(
  window: PageFrontWindow,
  pluginID: string,
  request: ActionRequest | PluginActionRequest,
  signal: AbortSignal,
): Approval['ask'] | undefined {
  const made = window.facts();
  // The pages of a plugin share one runtime, so the tab that called is not named: the tab on screen counts only where it is read in the connection the call names, which a hidden tab of another connection is not.
  if (
    made?.route.plugin !== pluginID ||
    (made.connection.verified ?? '') !== request.route.connection ||
    !window.focused()
  ) {
    return undefined;
  }

  const { tabId, visit, location } = made.active;
  // A tab keeps its visit through a move to another page in it, so where it is counts too.
  const stands = () => {
    const now = window.facts()?.active;
    return now?.tabId === tabId && now.visit === visit
      ? now.location === location
      : window.kept(made.active);
  };

  return async (question) => {
    const { itemOfRequest } = await loadAsking();
    return window.askPage(itemOfRequest(pluginID, request, question), question, {
      stands,
      watch: window.subscribe,
      signal,
    });
  };
}
