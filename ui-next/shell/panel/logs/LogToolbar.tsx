import {
  IconButton,
  RovingGroup,
  menuTrigger,
  tip,
  useMenu,
  type MenuItem,
} from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import {
  EXPORT_MENU_LABEL,
  fitTools,
  LOG_TOOLS_LABEL,
  menuLabelOf,
  MORE_LABEL,
  MORE_MENU_LABEL,
  tipOf,
  type LogTool,
  type LogToolChoice,
  type LogToolId,
} from './toolbar';

type LogToolbarProps = {
  /** The buttons, in the order they stand (`logToolsOf`). */
  readonly tools: readonly LogTool[];
  /** How many buttons the column holds (`slotsFor` of its height). More buttons than that put the last ones behind the More button. Absent: every button is drawn. */
  readonly slots?: number | undefined;
  /** A button was pressed, or a choice of the menu a button opens (`choice`). A button that cannot apply is never reported: the kit's button does nothing for it, and the menu skips its item. */
  readonly onPress: (tool: LogToolId, choice?: LogToolChoice['id']) => void;
};

/**
 * The Logs tool's vertical toolbar (the mock's `.panel__tools`, shell-regions.js 314-320): `role="toolbar" aria-orientation="vertical"` with its name, 28 px ghost icon buttons 4 px apart, one Tab stop with the arrows
 * of a column, Home and End. A toggle keeps its one name and says its state in `aria-pressed`; a button that cannot apply stays focusable and says why (its description and the second line of its tooltip). Export opens the menu of its
 * formats (`Export logs`, as the mock's does) and is busy while a file is written.
 *
 * A column that does not hold every button keeps the first ones and puts the rest behind a `⋯` More actions button that takes the last slot (the mock's `toolbarOf`, shell-regions.js 303-308: the last hide first,
 * none is clipped and the column never scrolls). The window's menu host draws the items outside the toolbar, so they are not toolbar stops. Its last button still gives the Up and Down arrows to the toolbar;
 * a click, Enter or Space opens the menu. A button that opens a menu of choices is an item with a submenu there.
 */
export function LogToolbar({ tools, slots = Number.POSITIVE_INFINITY, onPress }: LogToolbarProps) {
  const { shown, rest } = fitTools(tools, slots);
  const latest = useRef(onPress);
  useLayoutEffect(() => {
    latest.current = onPress;
  }, [onPress]);

  const choose = (tool: LogTool): readonly MenuItem[] =>
    (tool.choices ?? []).map((choice): MenuItem => ({
      kind: 'action',
      id: choice.id,
      label: choice.label,
      onSelect: () => {
        latest.current(tool.id, choice.id);
      },
    }));

  const revision =
    rest.length === 0
      ? undefined
      : JSON.stringify(
          rest.map(({ id, label, pressed, disabledReason }) => [
            id,
            label,
            pressed,
            disabledReason,
          ]),
        );
  const menu = useMenu(
    () =>
      rest.map((tool): MenuItem =>
        tool.choices === undefined
          ? {
              kind: 'action',
              id: tool.id,
              label: menuLabelOf(tool),
              disabled: tool.disabledReason !== undefined,
              onSelect: () => {
                latest.current(tool.id);
              },
            }
          : {
              kind: 'submenu',
              id: tool.id,
              label: menuLabelOf(tool),
              disabled: tool.disabledReason !== undefined,
              items: choose(tool),
            },
      ),
    revision,
  );
  // The menu of the button that opens one in the column: its choices at the time it opens.
  const chooser = shown.find((tool) => tool.choices !== undefined);
  const choices = useMenu(
    () => (chooser === undefined ? [] : choose(chooser)),
    chooser?.disabledReason,
  );

  return (
    <RovingGroup label={LOG_TOOLS_LABEL} kind="column" role="toolbar" gap={4} align="center">
      {shown.map((tool) =>
        tool.choices === undefined ? (
          <IconButton
            key={tool.id}
            icon={tool.icon}
            label={tool.label}
            variant="ghost"
            pressed={tool.pressed}
            disabledReason={tool.disabledReason}
            data-log-tool={tool.id}
            {...tip(tipOf(tool))}
            onClick={() => {
              onPress(tool.id);
            }}
          />
        ) : (
          <IconButton
            key={tool.id}
            icon={tool.icon}
            label={tool.label}
            variant="ghost"
            busy={tool.busy}
            disabledReason={tool.disabledReason}
            data-log-tool={tool.id}
            data-ov-menu-label={EXPORT_MENU_LABEL}
            {...tip(tipOf(tool))}
            {...menuTrigger(choices)}
          />
        ),
      )}
      {rest.length === 0 ? null : (
        <IconButton
          icon="ellipsis"
          label={MORE_LABEL}
          variant="ghost"
          data-log-tool="more"
          data-ov-menu-label={MORE_MENU_LABEL}
          {...tip(MORE_LABEL)}
          {...menuTrigger(menu)}
        />
      )}
    </RovingGroup>
  );
}
