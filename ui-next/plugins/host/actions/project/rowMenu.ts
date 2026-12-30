import { isIconName, type MenuItem } from '@omniviewdev/kit';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import type { OfferedRowButton } from '../../../../page/rowButtons';
import { needsParameters } from '../../../../shell/core/actions/parameters';
import { actionFace, previewLabel } from './face';
import { canPreview, isListedAction, isOfferedToPeople, type ActionItemV1 } from '../types';

type RowMenuSections = {
  readonly regular: readonly MenuItem[];
  readonly destructive: readonly MenuItem[];
};

const PREFIX = 'omniview.menu:row';
const ACTIONS: MenuItem = { kind: 'separator', id: `${PREFIX}:actions` };
const DANGER: MenuItem = { kind: 'separator', id: `${PREFIX}:danger` };

/**
 * Group IDs are stable slugs. Sort by group, then order within it, then ID.
 * An action that declares a dry run and takes no parameters has no dialog to preview in, so it gets a second entry beside it, "Preview <label>", which opens one.
 */
export function projectRowMenu(
  items: readonly ActionItemV1[],
  select: (item: ActionItemV1) => void,
  preview?: (item: ActionItemV1) => void,
): RowMenuSections | undefined {
  const instances = items.filter(
    ({ descriptor }) => descriptor.scope === 'instance' && isOfferedToPeople(descriptor),
  );
  if (instances.length === 0) {
    return undefined;
  }

  instances.sort(({ descriptor: a }, { descriptor: b }) => {
    const left = a.group ?? '',
      right = b.group ?? '';
    if (left !== right) {
      return left < right ? -1 : 1;
    }

    return (a.order ?? 0) - (b.order ?? 0) || (a.id < b.id ? -1 : a.id === b.id ? 0 : 1);
  });

  const regular: MenuItem[] = [],
    destructive: MenuItem[] = [];
  let regularGroup: string | undefined;
  let destructiveGroup: string | undefined;
  for (const item of instances) {
    const {
      descriptor: { id, icon, group = '' },
      disabledReason,
    } = item;
    const { label, destructive: danger } = actionFace(item.descriptor);
    const section = danger ? destructive : regular;
    const previous = danger ? destructiveGroup : regularGroup;
    if (previous !== undefined && previous !== group) {
      section.push({
        kind: 'separator',
        id: `${PREFIX}:${danger ? 'danger-group' : 'group'}:${group}`,
      });
    }

    if (danger) {
      destructiveGroup = group;
    } else {
      regularGroup = group;
    }

    section.push({
      kind: 'action',
      id: `${PREFIX}:item:${id}`,
      label,
      icon: isIconName(icon) ? icon : undefined,
      destructive: danger,
      disabled: disabledReason,
      onSelect: () => {
        select(item);
      },
    });
    if (preview !== undefined && canPreview(item) && !needsParameters(item.descriptor)) {
      section.push({
        kind: 'action',
        id: `${PREFIX}:preview:${id}`,
        label: previewLabel(label),
        icon: 'eye',
        destructive: false,
        disabled: disabledReason,
        onSelect: () => {
          preview(item);
        },
      });
    }
  }

  return { regular, destructive };
}

/** The backend actions a person can add to the rows of a list as buttons: the instance actions the type's catalogue declares, each with the id of its item in the row's menu. */
export function actionButtons(
  declared: ReadonlyMap<string, ActionDescriptor>,
): readonly OfferedRowButton[] {
  return [...declared.values()]
    .filter((one) => one.scope === 'instance' && isListedAction(one))
    .map((one) => {
      const { id, icon } = one;
      const { label, destructive } = actionFace(one);
      return {
        id: `action:${id}`,
        item: `${PREFIX}:item:${id}`,
        label,
        ...(isIconName(icon) ? { icon } : {}),
        ...(destructive ? { destructive } : {}),
      };
    });
}

/**
 * Keep the extension source's item IDs and callbacks; put destructive items in the final section. `between` stands before the regular items that are added, where something is above them.
 * `existing` may be a menu this made: its destructive section is taken apart and made again, so that what is added goes before it.
 */
export function joinRowMenu(
  existing: readonly MenuItem[],
  { regular, destructive }: RowMenuSections,
  between: MenuItem | undefined = ACTIONS,
): readonly MenuItem[] {
  const menu: MenuItem[] = [];
  const existingDanger: MenuItem[] = [];
  for (const item of existing) {
    if (item.id === DANGER.id) {
      continue;
    }

    if (
      ('destructive' in item && item.destructive === true) ||
      item.id.startsWith(`${PREFIX}:danger-group:`)
    ) {
      existingDanger.push(item);
    } else {
      menu.push(item);
    }
  }

  if (regular.length > 0) {
    if (menu.length > 0 && between !== undefined) {
      menu.push(between);
    }

    menu.push(...regular);
  }

  if (destructive.length > 0 || existingDanger.length > 0) {
    if (menu.length > 0) {
      menu.push(DANGER);
    }

    menu.push(...destructive, ...existingDanger);
  }

  return menu;
}
