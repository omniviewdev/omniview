import { IconButton, Toolbar, ToolbarSeparator, ToolbarToggle } from '@omniviewdev/kit';
import { useState } from 'react';

// The lane written the way a consumer writes it: the toggles' state is the view's.
function Lane({
  size,
  modified = false,
  conflicts = 0,
  find = false,
}: {
  readonly size: 'compact' | 'standard';
  readonly modified?: boolean;
  readonly conflicts?: number;
  readonly find?: boolean;
}) {
  const [showModified, setShowModified] = useState(modified);
  const [showConflicts, setShowConflicts] = useState(false);
  const [byShortcut, setByShortcut] = useState(find);
  return (
    <Toolbar
      label="Keymap actions"
      size={size}
      start={
        <>
          <IconButton
            icon="plus"
            label="Expand all"
            variant="ghost"
            size={size === 'compact' ? 'row' : 'standard'}
          />
          <IconButton
            icon="close"
            label="Collapse all"
            variant="ghost"
            size={size === 'compact' ? 'row' : 'standard'}
          />
          <ToolbarSeparator />
          <ToolbarToggle
            label="Show modified"
            icon="pencil"
            pressed={showModified}
            onPressedChange={setShowModified}
          />
          <ToolbarToggle
            label="Show conflicts"
            icon="triangle-alert"
            pressed={showConflicts}
            onPressedChange={setShowConflicts}
            badge={conflicts}
          />
        </>
      }
      end={
        <ToolbarToggle
          label="Find by shortcut"
          icon="search"
          pressed={byShortcut}
          onPressedChange={setByShortcut}
          badge={byShortcut ? 'dot' : undefined}
        />
      }
    />
  );
}

/** The standard lane: 28 px squares, a separator between the groups, one toggle at the end. Press a toggle; use the arrow keys and Home and End to move between the buttons. */
export const Default = () => <Lane size="standard" />;

/** The compact lane of a dense pane: the row target, 24 px (22 in compact density). */
export const Compact = () => <Lane size="compact" />;

/** A toggle that is on keeps its quiet fill. */
export const TogglePressed = () => <Lane size="standard" modified />;

/** A count rides on the corner of a toggle; it takes no room. */
export const WithCountBadge = () => <Lane size="standard" conflicts={3} />;

/** The dot says the control is doing something: here, a shortcut filter is on. */
export const WithActiveDot = () => <Lane size="standard" find />;
