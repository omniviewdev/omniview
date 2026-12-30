import type { Listing } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/leftopen/models';
import type { LeftOpenApi } from './model';
import type { LeftOpenEntry } from '../../../shell/activity/leftopen/types';

/** A list as `leftopen/desktop` answers it, as the window holds it. */
export function listedOf({
  entries,
  dropped,
  saved,
  damaged,
}: Listing): Awaited<ReturnType<LeftOpenApi['list']>> {
  return {
    entries: entries as unknown as readonly LeftOpenEntry[],
    dropped,
    unsaved: damaged || !saved,
  };
}
