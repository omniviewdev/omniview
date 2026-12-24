import { admit } from '../../../packages/omniviewdev-runtime/src/ui/contract/admit';
import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { ContractError } from '../loader/failure';

// What a bundle's exports must be before the host builds anything from them is the contract's own check, which the runtime owns and a plugin's tests run too (`admit`, `@omniviewdev/runtime/ui/testing`). The host adds what it does with a bundle that fails it.

/** The contribution, or a `ContractError` carrying the problems. */
export function admitOrThrow(exports: unknown, pluginId?: string): ContributionV1 {
  const admission = admit(exports, pluginId);
  if (!admission.ok) {
    throw new ContractError(admission.problems);
  }

  return admission.contribution;
}
