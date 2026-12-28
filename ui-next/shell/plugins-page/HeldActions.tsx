import { Button, Line } from '@omniviewdev/kit';
import { useLayoutEffect, useState } from 'react';
import { ConfirmUninstall } from './ConfirmUninstall';
import type { PluginsModel, RowView } from './core/model';
import { handFocusOn } from './focusHandOver';

// The actions of a plugin the host holds back on an installation that was cut off (`state.cause` 'interrupted'): put the version before back, where it is there, or remove the plugin. Read with the first such plugin.

export type HeldActionsProps = {
  readonly row: RowView;
  readonly model: PluginsModel;
  /** A press that starts work, whose progress takes the focus. */
  readonly onPress: () => void;
};

export default function HeldActions({ row, model, onPress }: HeldActionsProps) {
  const [confirming, setConfirming] = useState(false);
  const { name, version, interrupted } = row.plugin;
  // The host's answer takes these actions away, and one of them may hold the focus.
  useLayoutEffect(
    () => () => {
      const focused = document.activeElement;
      if (focused?.closest('[data-pl-part="held-actions"]') != null) {
        handFocusOn(focused);
      }
    },
    [],
  );
  const resolve = (restore: boolean) => {
    onPress();
    model.resolve(row.id, restore);
  };

  return (
    <Line gap={8} data-pl-part="held-actions">
      {interrupted === 'restore' ? (
        // The host stops offering this while the plugin stays held, as a removal that failed leaves it: the button's focus goes to the one that remains.
        <span
          ref={(wrapper) => () => {
            const focused = document.activeElement;
            if (focused !== null && wrapper?.contains(focused) === true) {
              handFocusOn(focused);
            }
          }}
        >
          <Button
            variant="primary"
            icon="history"
            onClick={() => {
              resolve(true);
            }}
          >
            Put back
          </Button>
        </span>
      ) : null}
      <Button
        onClick={() => {
          setConfirming(true);
        }}
      >
        Remove…
      </Button>
      {confirming ? (
        <ConfirmUninstall
          words={{
            title: `Remove ${name}?`,
            confirm: 'Remove',
            intro: `${name} leaves the list. Its files and data are not deleted: they are moved to a folder whose name starts with .kept, in the plugins folder.`,
            sections: [
              {
                heading: 'Connection profiles and credentials',
                text: "The credentials it saved are erased and can't come back. Its connection profiles stay in the kept folder until you delete it.",
              },
            ],
          }}
          version={version}
          onConfirm={() => {
            setConfirming(false);
            resolve(false);
          }}
          onCancel={() => {
            setConfirming(false);
          }}
        />
      ) : null}
    </Line>
  );
}
