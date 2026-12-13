import { Button, Field, Stack, Text, TextInput } from '@omniviewdev/kit';
import { useId, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent } from 'react';
import { chordFromEvent, formatChord, platformOf, type Platform } from '../../../shell/core/chords';
import { useActionHost } from './context';
import { useActionChordBindings, type ActionChordBindingError, type ActionChordBindings } from './project/chords';
import { projectShortcutSettings, shortcutRowID, type ActionShortcutRow } from './project/shortcutSettings';
import type { ActionItemV1 } from './types';
import styles from './ActionShortcutSettings.module.css';

type Source = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly active: () => readonly ActionItemV1[];
};

type Props = {
  readonly source: Source | undefined;
  readonly bindings: ActionChordBindings;
  readonly platform: Platform;
};

const EMPTY_ITEMS: readonly ActionItemV1[] = [];
const EMPTY_SOURCE: Source = { subscribe: () => () => undefined, active: () => EMPTY_ITEMS };
const INVALID = 'Choose a supported shortcut key.';
const CHANGED = 'This shortcut changed. Review it and try again.';
const DRAFT_CHANGED = 'This shortcut changed. Close the editor and try again.';
const LOST_EDITOR = Symbol('lost shortcut editor');

function reasonOf(
  row: ActionShortcutRow, chord: string, result: ActionChordBindingError | undefined,
  bindings: ActionChordBindings, rows: readonly ActionShortcutRow[],
): string | undefined {
  switch (result) {
    case 'invalid': return INVALID;
    case 'reserved': return 'This shortcut is reserved by Omniview or your platform.';
    case 'storage': return 'Could not save your shortcut preferences.';
    case 'changed': return CHANGED;
    case 'collision': {
      const conflict = bindings.conflict(row.key, chord);
      if (conflict !== undefined) {
        const id = shortcutRowID(conflict);
        const owner = rows.find((candidate) => candidate.id === id);
        const label = owner?.label ?? conflict.action;
        const detail = conflict.scope === 'plugin' ? conflict.pluginID
          : `${conflict.pluginID} · ${conflict.scope}${conflict.resourceType === undefined ? '' : ` · ${conflict.resourceType}`}`;
        const actionID = owner?.ambiguousLabel && label !== conflict.action ? ` · ${conflict.action}` : '';
        return `Already assigned to ${label} (${detail}${actionID}).`;
      }

      return 'Another action already uses this shortcut.';
    }

    case undefined: return undefined;
  }
}

function Editor({ revision, platform, pendingReason, validate, cancel, save }: {
  readonly revision: string | undefined;
  readonly platform: Platform;
  readonly pendingReason: string | undefined;
  readonly validate: (chord: string) => string | undefined;
  readonly cancel: () => void;
  readonly save: (chord: string, expectedRevision: string | undefined) => Promise<string | undefined>;
}) {
  const [expectedRevision] = useState(revision);
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState<string>();
  const conflict = revision !== expectedRevision ? DRAFT_CHANGED : draft === undefined ? undefined : validate(draft);
  const message = pendingReason === undefined ? conflict ?? error : undefined;
  const capture = (event: KeyboardEvent<HTMLDivElement>): void => {
    // Tab must always leave the recorder. Esc cancels this draft, not the Settings sheet.
    if (event.key === 'Tab' && !event.ctrlKey && !event.metaKey) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    if (pendingReason !== undefined || event.nativeEvent.isComposing || event.repeat || /^(?:Alt|Control|Meta|Shift|AltGraph|OS)$/.test(event.key)) {
      return;
    }

    if (event.key === 'Escape' && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) {
      cancel();
      return;
    }

    const chord = chordFromEvent(event.nativeEvent, platform);
    setDraft(chord);
    setError(chord === undefined ? INVALID : undefined);
  };

  return (
    <Stack gap={8}>
      <div data-shell-chord-capture="" onKeyDown={capture}>
        <Field label="New shortcut" layout="stacked" help="Press the keys together, then choose Save shortcut. Escape cancels.">
          <TextInput value={draft === undefined ? '' : formatChord(draft, platform, 'words')} onValueChange={() => undefined} invalid={message !== undefined} readOnly autoFocus />
        </Field>
      </div>
      {message === undefined ? null : <div className={styles.error} role="alert">{message}</div>}
      <div className={styles.controls}>
        <Button variant="primary" busy={pendingReason !== undefined} disabledReason={pendingReason ?? conflict ?? (draft === undefined ? 'Press a shortcut first.' : undefined)} onClick={(event) => {
          if (draft !== undefined) {
            event.currentTarget.focus();
            void save(draft, expectedRevision).then(setError);
          }
        }}>
          Save shortcut
        </Button>
        <Button disabledReason={pendingReason} onClick={cancel}>Cancel</Button>
      </div>
    </Stack>
  );
}

function ShortcutRow({ row, rows, bindings, platform, editing, onEdit, onFinish, isCurrent, announce }: {
  readonly row: ActionShortcutRow;
  readonly rows: readonly ActionShortcutRow[];
  readonly bindings: ActionChordBindings;
  readonly platform: Platform;
  readonly editing: boolean;
  readonly onEdit: () => void;
  readonly onFinish: (focusElsewhere: boolean) => void;
  readonly isCurrent: (checkSuggestion: boolean) => boolean;
  readonly announce: (message: string) => void;
}) {
  const title = useId();
  const details = useId();
  const editor = useId();
  const element = useRef<HTMLDivElement>(null);
  const [pending, setPending] = useState(false);
  const pendingReason = pending ? 'Saving shortcut preferences…' : undefined;
  const validate = (chord: string): string | undefined => reasonOf(row, chord, bindings.validate(row.key, chord), bindings, rows);
  const chord = row.binding?.chord;
  const revision = row.binding?.revision;
  const suggestion = row.suggestion === chord ? undefined : row.suggestion;
  const suggestionProblem = suggestion === undefined ? undefined : validate(suggestion);
  const identity = `${row.key.pluginID} · ${row.key.scope}${row.key.resourceType === undefined ? '' : ` · ${row.key.resourceType}`}`;
  const name = row.ambiguousLabel && row.label !== row.key.action ? `${row.label} (${row.key.action})` : row.label;
  const description = row.ambiguousLabel ? `${name} · ${identity}` : name;

  const finish = (origin: HTMLDivElement | null, focusElsewhere = false): void => {
    const doc = origin?.ownerDocument;
    // A delayed write must not pull focus out of another row (or out of Settings after it closes).
    const restore = doc !== undefined && (doc.activeElement === doc.body || origin?.contains(doc.activeElement) === true);
    if (restore && !focusElsewhere) {
      element.current?.querySelector<HTMLButtonElement>('[data-edit-shortcut]')?.focus();
    }

    onFinish(restore && focusElsewhere);
  };

  const updateBinding = async (chord: string | undefined, expectedRevision: string | undefined, checkSuggestion = false): Promise<string | undefined> => {
    if (chord !== undefined && !isCurrent(checkSuggestion)) {
      return CHANGED;
    }

    const origin = element.current;
    setPending(true);
    const result = chord === undefined ? await bindings.remove(row.key, expectedRevision) : await bindings.set(row.key, chord, expectedRevision);
    setPending(false);
    if (result !== undefined) {
      return chord === undefined
        ? result === 'changed' ? CHANGED : 'Could not clear this shortcut.'
        : reasonOf(row, chord, result, bindings, rows);
    }

    announce(`Shortcut ${chord === undefined ? 'cleared' : 'saved'} for ${name}.`);
    finish(origin, chord === undefined && !row.available);
    return undefined;
  };

  return (
    <div ref={element} role="group" aria-labelledby={title} aria-describedby={details} className={styles.row}>
      <Stack gap={6}>
        <span id={title}><Text variant="title">{name}</Text></span>
        <span id={details}><Text variant="caption" tone="muted">{identity}</Text></span>
        {row.available ? null : <Text variant="caption" tone="muted">Not available in the current context.</Text>}
        <Text>{chord === undefined ? 'No shortcut set.' : `Current shortcut: ${formatChord(chord, platform, 'words')}`}</Text>
        {suggestion === undefined ? null : <Text variant="caption">Suggested shortcut: {formatChord(suggestion, platform, 'words')}</Text>}
        {suggestionProblem === undefined ? null : (
          // The disabled command already exposes this reason as its accessible description.
          <div aria-hidden={pendingReason === undefined}>
            <Text variant="caption" tone="muted">{suggestionProblem}</Text>
          </div>
        )}
        <div className={styles.controls}>
          {suggestion === undefined ? null : <Button description={description} disabledReason={pendingReason ?? suggestionProblem} onClick={(event) => {
            event.currentTarget.focus();
            void updateBinding(suggestion, revision, true).then((problem) => {
              if (problem !== undefined) {
                announce(problem);
              }
            });
          }}>Use suggested shortcut</Button>}
          <Button description={description} data-edit-shortcut="" aria-expanded={editing} aria-controls={editing ? editor : undefined} disabledReason={pendingReason} onClick={(event) => {
            if (editing) {
              event.currentTarget.focus();
              finish(element.current);
            } else {
              onEdit();
            }
          }}>
            {chord === undefined ? 'Set shortcut' : 'Change shortcut'}
          </Button>
          {chord === undefined ? null : <Button description={description} disabledReason={pendingReason} onClick={(event) => {
            event.currentTarget.focus();
            void updateBinding(undefined, revision).then((problem) => {
              if (problem !== undefined) {
                announce(problem);
              }
            });
          }}>Clear shortcut</Button>}
        </div>
        {editing ? <div id={editor}>
          <Editor revision={revision} platform={platform} pendingReason={pendingReason} validate={validate} cancel={() => {
            finish(element.current);
          }} save={updateBinding} />
        </div> : null}
      </Stack>
    </div>
  );
}

export function ActionShortcutSettings({ source = EMPTY_SOURCE, bindings, platform }: Props) {
  const items = useSyncExternalStore(source.subscribe, source.active);
  const saved = useSyncExternalStore(bindings.subscribe, bindings.snapshot);
  const rows = useMemo(() => projectShortcutSettings(items, saved), [items, saved]);
  const [editing, setEditing] = useState<string | typeof LOST_EDITOR>();
  const [announcement, announce] = useState('');
  const intro = useRef<HTMLParagraphElement>(null);
  if (typeof editing === 'string' && !rows.some((row) => row.id === editing)) {
    setEditing(LOST_EDITOR);
  }

  useLayoutEffect(() => {
    const lead = intro.current;
    if (editing === LOST_EDITOR && lead !== null && lead.ownerDocument.activeElement === lead.ownerDocument.body) {
      lead.focus();
    }
  }, [editing]);

  return (
    <>
      <Stack gap={12}>
        <p ref={intro} tabIndex={-1} className={styles.intro}>
          <Text>{rows.some((row) => row.available)
            ? 'Suggested shortcuts stay off until you choose them. Shortcuts only run when the action is available.'
            : 'Open a plugin page to find available actions.'}</Text>
        </p>
        {rows.map((row) => <ShortcutRow key={row.id} row={row} rows={rows} bindings={bindings} platform={platform} editing={editing === row.id}
          onEdit={() => {
            setEditing(row.id); 
          }}
          onFinish={(focusElsewhere) => {
            setEditing((current) => current === row.id ? undefined : current);
            if (focusElsewhere) {
              intro.current?.focus();
            }
          }}
          isCurrent={(checkSuggestion) => {
            const current = projectShortcutSettings(source.active(), bindings.snapshot()).find((item) => item.id === row.id);
            return current !== undefined &&
              (!checkSuggestion || current.available && current.suggestion === row.suggestion && current.label === row.label);
          }}
          announce={announce} />)}
      </Stack>
      <div role="status">{announcement === '' ? null : <Text variant="caption">{announcement}</Text>}</div>
    </>
  );
}

export default function WorkspaceShortcuts() {
  const source = useActionHost();
  const bindings = useActionChordBindings();
  return <ActionShortcutSettings source={source} bindings={bindings} platform={platformOf(globalThis.navigator)} />;
}
