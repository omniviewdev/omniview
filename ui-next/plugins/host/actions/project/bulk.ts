import { isIconName } from '@omniviewdev/kit';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import type { ListSelectionAction } from '../../../../page/selection';
import { requiresSourceRevision } from '../../../../shell/core/actions/parameters';
import { isOfferedToPeople } from '../types';

export const MAX_BULK_TARGETS = 50;
const LIMIT = {
  max: MAX_BULK_TARGETS,
  reason: `Select at most ${MAX_BULK_TARGETS} resources for this action.`,
};

type BulkCommand = Omit<ListSelectionAction<never>, 'onSelect' | 'refuses'>;

/** Project retained metadata only. Selected records are read when the user presses a command. */
export function projectBulk(descriptor: ActionDescriptor): BulkCommand | undefined {
  const { id, label, icon, scope, effect, bulk } = descriptor;
  if (
    scope !== 'instance' ||
    bulk !== true ||
    !isOfferedToPeople(descriptor) ||
    requiresSourceRevision(descriptor) ||
    (effect !== 'write' && effect !== 'destructive')
  ) {
    return undefined;
  }

  return {
    id: `omniview.menu:bulk:${id}`,
    label,
    icon: isIconName(icon) ? icon : undefined,
    tone: effect === 'destructive' ? 'danger' : undefined,
    limit: LIMIT,
  };
}
