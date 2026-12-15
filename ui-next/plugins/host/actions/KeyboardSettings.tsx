import { Button, Field, KeyHint, Stack, Text, TextInput } from '@omniviewdev/kit';
import { useId, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent } from 'react';
import type { KeymapBindings, KeymapSnapshot } from '../../../shell/chords/bindings';
import { keymapBindingsOf } from '../../../shell/chords/windowBindings';
import { chordFromEvent, platformOf, type Platform } from '../../../shell/core/chords';
import { actionCommand, actionContexts, isActionCommand } from '../../../shell/core/keymap/document';
import { DEFAULT_TITLES } from '../../../shell/core/keymap/defaults';
import { chordGlyphs, chordName } from '../../../shell/core/keymap/glyphs';
import type { Binding } from '../../../shell/core/keymap/keymap';
import { useActionHost } from './context';
import { useHostCommands, type BindableCommand } from './hostCommands';
import { KEYMAP_PROBLEMS } from './project/chords';
import { projectShortcutSettings, shortcutRowID, type ActionShortcutRow } from './project/shortcutSettings';
import type { ActionItemV1 } from './types';
import styles from './KeyboardSettings.module.css';

// The Keyboard page: the keys of the window on one page. The host's commands and the actions a plugin offers each have a row: record a chord, clear it, give a command its default back, and
// accept the chord a plugin suggests (one at a time, or all of a plugin's that do not conflict). The page says names and marks; the only sentences are the reasons a chord is refused.

type Source = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly active: () => readonly ActionItemV1[];
};

type Props = {
  readonly source: Source | undefined;
  /** The commands of the host a chord can be bound to, as the palette registers them now. */
  readonly commands: () => readonly BindableCommand[];
  readonly bindings: KeymapBindings;
  readonly platform: Platform;
};

type CommandRow = {
  readonly kind: 'command';
  readonly id: string;
  readonly name: string;
  readonly available: boolean;
  readonly chord: string | undefined;
  /** The chord the defaults give it, for the Reset beside a chord that is not it. */
  readonly fallback: string | undefined;
  readonly changed: boolean;
};

type ActionRow = ActionShortcutRow & { readonly kind: 'action' };

type Row = CommandRow | ActionRow;

const EMPTY_ITEMS: readonly ActionItemV1[] = [];
const EMPTY_SOURCE: Source = { subscribe: () => () => undefined, active: () => EMPTY_ITEMS };
const INVALID = KEYMAP_PROBLEMS.invalid;
const CHANGED = KEYMAP_PROBLEMS.changed;
const DRAFT_CHANGED = 'This shortcut changed. Close the editor and try again.';
const LOST_EDITOR = Symbol('lost shortcut editor');

/** The sentences the page may say: why a chord is refused. Everything else it says is a name or a mark. */
export const KEYBOARD_REASONS: readonly string[] = [...new Set([...Object.values(KEYMAP_PROBLEMS), DRAFT_CHANGED])];

const identityOf = (key: ActionShortcutRow['key']): string => `${key.pluginID} · ${key.scope}${key.resourceType === undefined ? '' : ` · ${key.resourceType}`}`;

function rowsOf(commands: readonly BindableCommand[], items: readonly ActionItemV1[], snapshot: KeymapSnapshot): readonly Row[] {
  const known = new Set(commands.map(({ id }) => id));
  const commandRows = [
    ...commands.map(({ id, title }) => ({ id, name: title, available: true })),
    ...[...snapshot.commands.keys()].filter((id) => !known.has(id)).map((id) => ({ id, name: id, available: false })),
  ].map(({ id, name, available }): CommandRow => ({
    kind: 'command', id, name, available,
    chord: snapshot.keymap.chordOf(id, { native: true }),
    fallback: snapshot.keymap.defaultChordOf(id, { native: true }),
    changed: snapshot.commands.has(id),
  })).sort((left, right) => left.name.localeCompare(right.name));
  const actionRows = projectShortcutSettings(items, snapshot.actions).map((row): ActionRow => ({ ...row, kind: 'action' }));
  return [...commandRows, ...actionRows];
}

/** What names the binding a chord would collide with: the command's title (the page's, then the defaults'), or the action's name and where it runs. */
function describe(other: Binding, rows: readonly Row[]): string {
  if (!isActionCommand(other.command)) {
    return rows.find((row): row is CommandRow => row.kind === 'command' && row.id === other.command)?.name ?? DEFAULT_TITLES[other.command] ?? other.command;
  }

  const owner = rows.find((row): row is ActionRow => row.kind === 'action' && actionCommand(row.key) === other.command);
  if (owner === undefined) {
    return other.command;
  }

  const detail = owner.key.scope === 'plugin' ? owner.key.pluginID : identityOf(owner.key);
  const actionID = owner.ambiguousLabel && owner.label !== owner.key.action ? ` · ${owner.key.action}` : '';
  return `${owner.label} (${detail}${actionID})`;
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
        <Field label="New shortcut" layout="stacked">
          <TextInput value={draft === undefined ? '' : chordGlyphs(draft, platform)} onValueChange={() => undefined} invalid={message !== undefined} readOnly autoFocus />
        </Field>
      </div>
      {message === undefined ? null : <div className={styles.error} role="alert">{message}</div>}
      <div className={styles.controls}>
        <Button variant="primary" busy={pendingReason !== undefined} disabledReason={pendingReason ?? conflict ?? (draft === undefined ? 'Press keys' : undefined)} onClick={(event) => {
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

function KeyRow({ row, rows, snapshot, bindings, platform, editing, onEdit, onFinish, isCurrent, announce }: {
  readonly row: Row;
  readonly rows: readonly Row[];
  readonly snapshot: KeymapSnapshot;
  readonly bindings: KeymapBindings;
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
  const pendingReason = pending ? 'Saving' : undefined;
  const action = row.kind === 'action' ? row : undefined;
  const chord = action === undefined ? (row as CommandRow).chord : action.binding?.chord;
  const revision = action?.binding?.revision;
  const suggestion = action === undefined || action.suggestion === chord ? undefined : action.suggestion;
  const contexts = action === undefined ? snapshot.keymap.contextsOf((row as CommandRow).id) : actionContexts(action.key.scope);
  const command = action === undefined ? (row as CommandRow).id : actionCommand(action.key);
  const name = action === undefined ? (row as CommandRow).name : action.ambiguousLabel && action.label !== action.key.action ? `${action.label} (${action.key.action})` : action.label;
  const identity = action === undefined ? undefined : identityOf(action.key);
  const description = action?.ambiguousLabel === true ? `${name} · ${identity ?? ''}` : name;
  const available = action === undefined ? (row as CommandRow).available : action.available;

  const reasonOf = (candidate: string, problem: string | undefined): string | undefined => {
    switch (problem) {
      case undefined: return undefined;
      case 'collision': {
        const other = snapshot.keymap.conflict(command, contexts, candidate);
        return other === undefined ? KEYMAP_PROBLEMS.collision : `Already assigned to ${describe(other, rows)}.`;
      }

      default: return KEYMAP_PROBLEMS[problem as keyof typeof KEYMAP_PROBLEMS];
    }
  };

  const validate = (candidate: string): string | undefined =>
    reasonOf(candidate, action === undefined ? bindings.validateCommand((row as CommandRow).id, candidate) : bindings.validateAction(action.key, candidate));
  const suggestionProblem = suggestion === undefined ? undefined : validate(suggestion);

  const finish = (origin: HTMLDivElement | null, focusElsewhere = false): void => {
    const doc = origin?.ownerDocument;
    // A delayed write must not pull focus out of another row (or out of Settings after it closes).
    const restore = doc !== undefined && (doc.activeElement === doc.body || origin?.contains(doc.activeElement) === true);
    if (restore && !focusElsewhere) {
      element.current?.querySelector<HTMLButtonElement>('[data-edit-shortcut]')?.focus();
    }

    onFinish(restore && focusElsewhere);
  };

  const run = async (change: () => Promise<string | undefined>, done: string, focusElsewhere: boolean, reasonFor: (problem: string) => string | undefined): Promise<string | undefined> => {
    const origin = element.current;
    setPending(true);
    const problem = await change();
    setPending(false);
    if (problem !== undefined) {
      return reasonFor(problem);
    }

    announce(done);
    finish(origin, focusElsewhere);
    return undefined;
  };

  const save = async (candidate: string, expected: string | undefined, checkSuggestion = false): Promise<string | undefined> => {
    if (!isCurrent(checkSuggestion)) {
      return CHANGED;
    }

    return run(
      async () => (action === undefined ? bindings.setCommand((row as CommandRow).id, candidate) : bindings.setAction(action.key, candidate, expected)),
      `Saved ${name}`, false, (problem) => (problem === 'collision' ? validate(candidate) ?? KEYMAP_PROBLEMS.collision : KEYMAP_PROBLEMS[problem as keyof typeof KEYMAP_PROBLEMS]),
    );
  };

  const clear = async (): Promise<string | undefined> => run(
    async () => (action === undefined ? bindings.clearCommand((row as CommandRow).id) : bindings.removeAction(action.key, revision)),
    `Cleared ${name}`, !available, (problem) => (problem === 'changed' ? CHANGED : 'Could not clear this shortcut.'),
  );

  const reset = async (): Promise<string | undefined> => run(
    async () => bindings.resetCommand((row as CommandRow).id), `Reset ${name}`, false,
    (problem) => (problem === 'collision' ? reasonOf((row as CommandRow).fallback ?? '', 'collision') : 'Could not reset this shortcut.'),
  );

  const announceProblem = (problem: string | undefined): void => {
    if (problem !== undefined) {
      announce(problem);
    }
  };

  return (
    <div ref={element} role="group" aria-labelledby={title} aria-describedby={details} className={styles.row} data-keyboard-row={row.kind}>
      <Stack gap={6}>
        <span id={title}><Text variant="title">{name}</Text></span>
        {identity === undefined ? <span id={details} /> : <span id={details}><Text variant="caption" tone="muted">{identity}</Text></span>}
        {available ? null : <Text variant="caption" tone="muted">Not available</Text>}
        {chord === undefined ? <Text tone="muted">No shortcut</Text> : <KeyHint keys={chordGlyphs(chord, platform)} spokenKeys={chordName(chord, platform)} />}
        {suggestion === undefined ? null : (
          <Text variant="caption">Suggested <KeyHint keys={chordGlyphs(suggestion, platform)} spokenKeys={chordName(suggestion, platform)} /></Text>
        )}
        {suggestionProblem === undefined ? null : (
          // The disabled command already exposes this reason as its accessible description.
          <div aria-hidden={pendingReason === undefined}>
            <Text variant="caption" tone="muted">{suggestionProblem}</Text>
          </div>
        )}
        <div className={styles.controls}>
          {suggestion === undefined ? null : <Button description={description} disabledReason={pendingReason ?? suggestionProblem} onClick={(event) => {
            event.currentTarget.focus();
            void save(suggestion, revision, true).then(announceProblem);
          }}>Accept</Button>}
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
            void clear().then(announceProblem);
          }}>Clear shortcut</Button>}
          {row.kind === 'command' && row.changed ? <Button description={description} disabledReason={pendingReason} onClick={(event) => {
            event.currentTarget.focus();
            void reset().then(announceProblem);
          }}>Reset</Button> : null}
        </div>
        {editing ? <div id={editor}>
          <Editor revision={revision} platform={platform} pendingReason={pendingReason} validate={validate} cancel={() => {
            finish(element.current);
          }} save={save} />
        </div> : null}
      </Stack>
    </div>
  );
}

export function KeyboardSettings({ source = EMPTY_SOURCE, commands, bindings, platform }: Props) {
  const items = useSyncExternalStore(source.subscribe, source.active);
  const snapshot = useSyncExternalStore(bindings.subscribe, bindings.getSnapshot);
  // The list of commands is asked for once for each revision of what the page shows (the bindings, the actions, and the list's own source), not again on every key typed in the search.
  const all = useMemo(() => rowsOf(commands(), items, snapshot), [commands, items, snapshot]);
  const [query, setQuery] = useState('');
  const [editing, setEditing] = useState<string | typeof LOST_EDITOR>();
  const [announcement, announce] = useState('');
  const [skipped, setSkipped] = useState<ReadonlyMap<string, readonly string[]>>(new Map());
  const search = useRef<HTMLDivElement>(null);
  const rowId = (row: Row): string => (row.kind === 'command' ? `command:${row.id}` : row.id);
  const needle = query.trim().toLowerCase();
  const rows = needle === '' ? all : all.filter((row) => {
    const chord = row.kind === 'command' ? row.chord : row.binding?.chord;
    return [row.kind === 'command' ? row.name : `${row.label} ${identityOf(row.key)}`, chord === undefined ? '' : chordGlyphs(chord, platform)].join(' ').toLowerCase().includes(needle);
  });
  if (typeof editing === 'string' && !all.some((row) => rowId(row) === editing)) {
    setEditing(LOST_EDITOR);
  }

  useLayoutEffect(() => {
    const anchor = search.current?.querySelector('input');
    if (editing === LOST_EDITOR && anchor !== null && anchor !== undefined && anchor.ownerDocument.activeElement === anchor.ownerDocument.body) {
      anchor.focus();
    }
  }, [editing]);

  const commandRows = rows.filter((row): row is CommandRow => row.kind === 'command');
  const plugins = [...new Set(rows.flatMap((row) => (row.kind === 'action' ? [row.key.pluginID] : [])))].sort();
  const mayAccept = (row: ActionRow): boolean => row.suggestion !== undefined && row.suggestion !== row.binding?.chord && row.available;
  const render = (row: Row) => (
    <KeyRow key={rowId(row)} row={row} rows={all} snapshot={snapshot} bindings={bindings} platform={platform} editing={editing === rowId(row)}
      onEdit={() => {
        setEditing(rowId(row));
      }}
      onFinish={(focusElsewhere) => {
        setEditing((current) => current === rowId(row) ? undefined : current);
        if (focusElsewhere) {
          search.current?.querySelector('input')?.focus();
        }
      }}
      isCurrent={(checkSuggestion) => {
        const current = rowsOf(commands(), source.active(), bindings.getSnapshot()).find((candidate) => rowId(candidate) === rowId(row));
        if (current === undefined) {
          return false;
        }

        return !checkSuggestion || (current.kind === 'action' && row.kind === 'action' && current.available && current.suggestion === row.suggestion && current.label === row.label);
      }}
      announce={announce} />
  );

  return (
    <>
      <Stack gap={12}>
        <div className={styles.toolbar}>
          <div ref={search}>
            <Field label="Search" layout="stacked"><TextInput value={query} onValueChange={setQuery} /></Field>
          </div>
          <Button disabledReason={snapshot.commands.size === 0 && snapshot.actions.length === 0 ? 'Nothing to reset' : undefined} onClick={() => {
            void bindings.resetAll().then((problem) => {
              announce(problem === undefined ? 'Reset all' : KEYMAP_PROBLEMS[problem]);
            });
          }}>Reset all</Button>
        </div>
        {commandRows.length === 0 ? null : <Text variant="heading" as="h3">Commands</Text>}
        {commandRows.map(render)}
        {plugins.map((plugin) => {
          const group = rows.filter((row): row is ActionRow => row.kind === 'action' && row.key.pluginID === plugin);
          const offers = group.filter((row) => mayAccept(row) && bindings.validateAction(row.key, row.suggestion ?? '') === undefined);
          const left = skipped.get(plugin) ?? [];
          return (
            <section key={plugin} aria-label={plugin} data-keyboard-plugin={plugin}>
              <Stack gap={12}>
                <div className={styles.toolbar}>
                  <Text variant="heading" as="h3">{plugin}</Text>
                  {offers.length === 0 ? null : <Button description={plugin} onClick={(event) => {
                    event.currentTarget.focus();
                    void bindings.acceptActions(offers.map((row) => ({ identity: row.key, chord: row.suggestion ?? '' }))).then(({ saved, skipped: refused }) => {
                      const names = refused.map(({ identity }) => all.find((row): row is ActionRow => row.kind === 'action' && row.id === shortcutRowID(identity))?.label ?? identity.action);
                      setSkipped((held) => new Map(held).set(plugin, names));
                      announce(`Accepted ${String(saved.length)}`);
                    });
                  }}>Accept all</Button>}
                </div>
                {left.length === 0 ? null : (
                  <div data-keyboard-skipped="">
                    <Text variant="caption" tone="muted">Skipped</Text>
                    <ul>{left.map((label) => <li key={label}><Text variant="caption">{label}</Text></li>)}</ul>
                  </div>
                )}
                {group.map(render)}
              </Stack>
            </section>
          );
        })}
      </Stack>
      <div role="status">{announcement === '' ? null : <Text variant="caption">{announcement}</Text>}</div>
    </>
  );
}

export default function KeyboardPage() {
  const source = useActionHost();
  const commands = useContextCommands();
  const bindings = keymapBindingsOf(window);
  return <KeyboardSettings source={source} commands={commands} bindings={bindings} platform={platformOf(globalThis.navigator)} />;
}

/** What a window with no palette lists: the commands the defaults name (`internal/keymap/defaults.json`). */
const DEFAULT_COMMANDS: readonly BindableCommand[] = Object.entries(DEFAULT_TITLES).flatMap(([id, title]) => (title === undefined ? [] : [{ id, title }]));
const defaultCommands = (): readonly BindableCommand[] => DEFAULT_COMMANDS;

function useContextCommands(): () => readonly BindableCommand[] {
  return useHostCommands() ?? defaultCommands;
}
