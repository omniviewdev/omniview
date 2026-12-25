import type { ActionQuestion, Approval } from '../../../packages/omniviewdev-runtime/src/action/host';
import type { ActionRequest, PluginActionRequest } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { ActionRunner } from './actions/run';
import type { ActionItemV1 } from './actions/types';
import type { PageFacts } from './context';

/** What the window knows of the page on screen, and puts a question with. */
export type PageFrontWindow = {
  readonly facts: () => PageFacts | undefined;
  /** Whether the person is at this window. */
  readonly focused: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
  readonly askPage: ActionRunner['askPage'];
};

/** A page's request as a question says what it is on. */
function itemOf(pluginID: string, request: ActionRequest | PluginActionRequest, question: ActionQuestion): ActionItemV1 {
  const { route, action, expectedDescriptor, reference, typeTarget } = request;
  return {
    ref: { action, target: { pluginID, route, ...(reference === undefined ? { typeTarget } : { reference }) } },
    descriptor: expectedDescriptor ?? { id: action, label: question.label, description: '', icon: '', scope: 'instance', streaming: false, effect: question.destructive === true ? 'destructive' : 'write' },
  };
}

/**
 * How a question of a run of `pluginID`'s page is put in the window (`../loader/pageApplyGate.ts`), where that page is on screen and the window is focused as the run is made; `undefined` otherwise. The
 * question then stands while the person stays on that page.
 */
export function pageFrontOf(window: PageFrontWindow, pluginID: string, request: ActionRequest | PluginActionRequest, signal: AbortSignal): Approval['ask'] | undefined {
  const made = window.facts();
  if (made?.route.plugin !== pluginID || !window.focused()) {
    return undefined;
  }

  const { tabId, visit } = made.active;
  const stands = () => {
    const now = window.facts()?.active;
    return now?.tabId === tabId && now.visit === visit;
  };

  return async question => window.askPage(itemOf(pluginID, request, question), question, { stands, watch: window.subscribe, signal });
}
