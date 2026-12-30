import { parseAppError } from '@omniviewdev/runtime/ui/v2';

/** The sentence of the host when it refused a change, and then nothing was written (`backend/pkg/organization/desktop`). Nothing for every other failure: the change may have been made. */
export function refusalOf(error: unknown): string | undefined {
  const { code, detail } = parseAppError(error);
  return code === 'INVALID_REQUEST' || code === 'FORBIDDEN' ? detail : undefined;
}
