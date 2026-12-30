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
  LOG_TOOLS_LABEL,
  menuLabelOf,
  MORE_LABEL,
  MORE_MENU_LABEL,
  tipOf,
  toolsInRow,
  type LogTool,
  type LogToolChoice,
  type LogToolId,
} from './toolbar';

const NO_ITEMS: readonly MenuItem[] = [];

type LogToolbarProps = {
  /** The buttons, in the order they stand (`logToolsOf`). */
  readonly tools: readonly LogTool[];
  /** How many of them stand in the row (`toolsInRow`). */
  readonly inRow?: number | undefined;
  /** What else has no room in the row: it comes first in More actions. */
  readonly more?: readonly MenuItem[] | undefined;
  /** A button was pressed, or a choice of the menu a button opens (`choice`). A button that cannot apply is never reported: the kit's button does nothing for it, and the menu skips its item. */
  readonly onPress: (tool: LogToolId, choice?: LogToolChoice['id']) => void;
};

/**
 * The tools at the end of a log's row: `role="toolbar"` with its name, 28 px ghost icon buttons, one Tab stop with the arrows of a row, Home and End. A toggle keeps its one name and says its state in `aria-pressed`; a button that cannot apply stays focusable
 * and says why (its description and the second line of its tooltip). More actions holds the others, drawn by the window's menu host outside the toolbar; a tool with choices is an item with a submenu there.
 */
export function LogToolbar({
  tools,
  inRow = toolsInRow('wide'),
  more = NO_ITEMS,
  onPress,
}: LogToolbarProps) {
  const shown = tools.slice(0, inRow);
  const rest = tools.slice(shown.length);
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

  const revision = JSON.stringify([
    more.map(({ id }) => id),
    more.map((one) => ('label' in one ? one.label : '')),
    rest.map(({ id, label, pressed, disabledReason }) => [id, label, pressed, disabledReason]),
  ]);
  const menu = useMenu(
    () => [
      ...more,
      ...(more.length > 0 && rest.length > 0 ? [{ kind: 'separator', id: 'tools' } as const] : []),
      ...rest.map((tool): MenuItem =>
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
    ],
    revision,
  );
  return (
    <span data-shell-part="logsTools">
      <RovingGroup label={LOG_TOOLS_LABEL} kind="row" role="toolbar" gap={4} align="center">
        {shown.map((tool) => (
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
        ))}
        <IconButton
          icon="ellipsis"
          label={MORE_LABEL}
          variant="ghost"
          busy={rest.some((tool) => tool.busy === true)}
          data-log-tool="more"
          data-ov-menu-label={MORE_MENU_LABEL}
          {...tip(MORE_LABEL)}
          {...menuTrigger(menu)}
        />
      </RovingGroup>
    </span>
  );
}
