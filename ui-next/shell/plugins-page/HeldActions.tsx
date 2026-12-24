import { Button, Line } from '@omniviewdev/kit';
import { useState } from 'react';
import { ConfirmUninstall } from './ConfirmUninstall';
import type { PluginsModel, RowView } from './core/model';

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
  const resolve = (restore: boolean) => {
    onPress();
    model.resolve(row.id, restore);
  };

  return (
    <Line gap={8}>
      {interrupted === 'restore' ? (
        <Button variant="primary" icon="history" onClick={() => {
          resolve(true);
        }}>Put back</Button>
      ) : null}
      <Button onClick={() => {
        setConfirming(true);
      }}>Remove…</Button>
      {confirming ? (
        <ConfirmUninstall
          words={{
            title: `Remove ${name}?`,
            confirm: 'Remove',
            intro: `${name} leaves the list. Nothing is deleted: its files and data are moved to a folder whose name starts with .kept, in the plugins folder.`,
            sections: [],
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
