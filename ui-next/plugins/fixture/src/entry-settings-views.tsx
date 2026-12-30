import { Button, Text } from '@omniviewdev/kit';
import { useState, useSyncExternalStore } from 'react';
import styles from './fixture.module.css';
import type {
  SettingsEditorPropsV2,
  SettingsEditorV2,
  SettingsPagePropsV1,
  SettingsPageV1,
} from '@omniviewdev/runtime/ui/extensions/v2';

// The two points a bundle registers settings views at, as their strings (the host's constants are in `@omniviewdev/runtime/internal/extensions-v2`).
const SETTINGS_EDITOR_V2_POINT_ID = 'omniview/settings/editor@2';
const SETTINGS_PAGE_V1_POINT_ID = 'omniview/settings/page@1';

// A plugin that contributes custom Settings views (placements `settings-editor` and `settings-page`): a swatch chooser for its `accent` setting and a page for its root category that reads and writes its own settings through the one object
// the host gives it. The plugin's schema declares `editor: "plugin:swatch"` on `accent` and `page: "plugin:board"` on the category; this bundle answers them. A plugin author writes the same code against `@omniviewdev/runtime/ui/extensions/v2`.

const COLORS = {
  red: 'red',
  amber: '#d4a017',
  green: 'green',
  blue: 'blue',
  violet: '#7b5cd6',
} as const;

function Swatch({
  value,
  disabled,
  onChange,
  registerFocusTarget,
  labelledBy,
  describedBy,
}: SettingsEditorPropsV2) {
  return (
    <div
      role="radiogroup"
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      data-fixture="swatch"
      className={styles.swatches}
    >
      {Object.entries(COLORS).map(([name, color]) => (
        <button
          key={name}
          type="button"
          role="radio"
          aria-checked={value === name}
          aria-label={name}
          disabled={disabled}
          ref={value === name ? registerFocusTarget : undefined}
          className={styles.swatch}
          style={{ '--_swatch': color }}
          onClick={() => {
            onChange(name);
          }}
        />
      ))}
    </div>
  );
}

function Board({ settings }: SettingsPagePropsV1) {
  // The page reads through `subscribe`/`get`; a secret would be told as presence only.
  const accent = useSyncExternalStore(settings.subscribe, () =>
    JSON.stringify(settings.get('accent')),
  );
  const [last, setLast] = useState('Nothing written yet.');
  // A write that settles after the page was left is refused as stale, and a rejected write is not proof that the host kept the old value: both are told, neither is thrown.
  const write = async (id: string, value: unknown) => {
    try {
      const result = await settings.set(id, value);
      setLast(`set ${id} to ${String(value)}: ${result.status}`);
    } catch (error) {
      setLast(
        error instanceof Error && error.name === 'ScopedSettingsStaleError'
          ? 'The page was left before the write settled.'
          : `set ${id}: the write was rejected; the value may or may not have been applied.`,
      );
    }
  };

  return (
    <section data-fixture="board" className={styles.board}>
      <Text variant="title">Board</Text>
      <Text variant="body">
        The page of the plugin: it reads {settings.ids().join(', ')} and nothing else.
      </Text>
      <Text variant="caption" tone="muted">
        accent = {accent}
      </Text>
      <div className={styles.boardActions}>
        <Button onClick={async () => write('accent', 'violet')}>Make it violet</Button>
        <Button onClick={async () => write('batch', 999)}>Try batch 999</Button>
      </div>
      <div role="status">
        <Text variant="caption" tone="muted">
          {last}
        </Text>
      </div>
    </section>
  );
}

const swatch: SettingsEditorV2 = { schemaVersion: 2, id: 'swatch', editor: Swatch };
const board: SettingsPageV1 = { schemaVersion: 1, id: 'board', page: Board };

export const extensionRegistrations = [
  {
    extensionPointId: SETTINGS_EDITOR_V2_POINT_ID,
    registration: { id: 'swatch', label: 'Swatch', value: swatch },
  },
  {
    extensionPointId: SETTINGS_PAGE_V1_POINT_ID,
    registration: { id: 'board', label: 'Board', value: board },
  },
];
