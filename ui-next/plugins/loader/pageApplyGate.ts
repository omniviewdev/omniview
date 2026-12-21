import type { ActionRequest } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';

/** The host's apply (`actions.ApplyActionID` in Go): the one action of the host a page may run, and only on the record the window shows it with. */
export const APPLY_ACTION = 'omniview/resource.apply.v1';

/** Says whether a page of a plugin may apply a request: the window's answer from what it drew and what the page published (`host/pageApply.ts`). */
export type PageApplyGate = (pluginID: string, request: ActionRequest) => boolean;

let gate: PageApplyGate | undefined;

/** The window gives the gate its pages' applies are held to, while it shows pages. The function it returns takes it back. A page of a loader with no window applies nothing. */
export function providePageApplyGate(next: PageApplyGate): () => void {
  gate = next;
  return () => {
    if (gate === next) {
      gate = undefined;
    }
  };
}

/** Whether a page's run of `request` may be sent: any action but the host's apply is not the gate's to decide; the apply is the window's gate's, and refused without one. */
export function pageMayRun(pluginID: string, request: ActionRequest): boolean {
  return request.action !== APPLY_ACTION || (gate?.(pluginID, request) ?? false);
}
