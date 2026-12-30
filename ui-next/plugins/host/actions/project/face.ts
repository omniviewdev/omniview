import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { needsParameters } from '../../../../shell/core/actions/parameters';

/**
 * How an action is said where it is chosen. One that opens a form has "…" after its label, and nothing is lost by choosing it: the button of the form is what is red. An action that is red here does what it says after one question at most.
 */
export function actionFace(descriptor: ActionDescriptor): {
  readonly label: string;
  readonly destructive: boolean;
} {
  const { label, effect } = descriptor;
  const asks = needsParameters(descriptor);
  return {
    label: asks && !label.endsWith('…') ? `${label}…` : label,
    destructive: effect === 'destructive' && !asks,
  };
}
