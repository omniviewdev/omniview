import { chordGlyphs, chordName, type TreeNode } from '@omniviewdev/kit';
import type { KeymapBindings, KeymapSnapshot } from '../../../shell/chords/bindings';
import { resolveChord, type Platform } from '../../../shell/core/chords';
import {
  actionCommand,
  actionContexts,
  isActionCommand,
} from '../../../shell/core/keymap/document';
import { DEFAULT_TITLES } from '../../../shell/core/keymap/defaults';
import { folderTree, type FolderNode, type FolderRow } from '../../../shell/core/keymap/folders';
import { overlaps, type Binding, type Context } from '../../../shell/core/keymap/keymap';
import {
  builtinFolders,
  resolveRows,
  ROOT_SCHEME,
  type ResolvedRow,
} from '../../../shell/core/keymap/schemes';
import { systemConflict } from '../../../shell/core/keymap/systemChords';
import { KEYMAP_PROBLEMS } from './project/chords';
import type { BindableCommand } from './hostCommands';
import { projectShortcutSettings, type ActionShortcutRow } from './project/shortcutSettings';
import type { ActionItemV1 } from './types';

// What the keymap editor draws, as plain data: the rows (host commands and plugin actions, each with the chords it has now and the scheme that says so), the tree they stand in, the filters of the toolbar and the conflicts the
// banner lists. The components draw it and the bindings store (`../../../shell/chords/bindings.ts`) changes it.

export type CommandRow = {
  readonly kind: 'command';
  readonly id: string;
  readonly name: string;
  readonly available: boolean;
  readonly chords: readonly string[];
  readonly contexts: readonly Context[];
  /** The scheme that decides the command, and its title. */
  readonly source: string;
  readonly sourceTitle: string;
  /** A user scheme of the chain chose its chords. */
  readonly customized: boolean;
};

export type ActionRow = ActionShortcutRow & { readonly kind: 'action' };

export type Row = CommandRow | ActionRow;

export const rowId = (row: Row): string => (row.kind === 'command' ? `command:${row.id}` : row.id);

/** The id of the tree's node for a row: `folderTree` names a leaf after the row's own id, which is the command id for a command (its folder is the longest prefix of it). */
export const nodeIdOf = (row: Row): string => `row:${row.id}`;

export const chordsOf = (row: Row): readonly string[] =>
  row.kind === 'command' ? row.chords : row.binding === undefined ? [] : [row.binding.chord];

export const identityOf = (key: ActionShortcutRow['key']): string =>
  `${key.pluginID} · ${key.scope}${key.resourceType === undefined ? '' : ` · ${key.resourceType}`}`;

export const nameOf = (row: Row): string =>
  row.kind === 'command'
    ? row.name
    : row.ambiguousLabel === true && row.label !== row.key.action
      ? `${row.label} (${row.key.action})`
      : row.label;

/** The host commands the defaults name, for a window with no palette. */
export const DEFAULT_COMMANDS: readonly BindableCommand[] = Object.entries(DEFAULT_TITLES).flatMap(
  ([id, title]) => (title === undefined ? [] : [{ id, title }]),
);

export function rowsOf(
  commands: readonly BindableCommand[],
  items: readonly ActionItemV1[],
  snapshot: KeymapSnapshot,
): readonly Row[] {
  const resolved = new Map<string, ResolvedRow>(
    resolveRows(snapshot.document, {
      platform: snapshot.keymap.platform,
      nativeWindow: snapshot.keymap.nativeWindow,
    }).map((row) => [row.command, row]),
  );
  const known = new Set(commands.map(({ id }) => id));
  const commandRows = [
    ...commands.map(({ id, title }) => ({ id, name: title, available: true })),
    ...[...snapshot.commands.keys()]
      .filter((id) => !known.has(id))
      .map((id) => ({ id, name: id, available: false })),
  ].map(({ id, name, available }): CommandRow => {
    const held = resolved.get(id);
    return {
      kind: 'command',
      id,
      name,
      available,
      chords: held?.chords ?? [],
      contexts: held?.contexts ?? snapshot.keymap.contextsOf(id),
      source: held?.source ?? snapshot.base,
      sourceTitle: held?.sourceTitle ?? snapshot.base,
      customized: held?.customized ?? false,
    };
  });
  const actionRows = projectShortcutSettings(items, snapshot.actions).map((row): ActionRow => ({
    ...row,
    kind: 'action',
  }));
  return [...commandRows, ...actionRows];
}

/** What names the binding a chord would collide with: the command's title, or the action's name and where it runs. */
export function describe(other: Binding, rows: readonly Row[]): string {
  if (!isActionCommand(other.command)) {
    return (
      rows.find((row): row is CommandRow => row.kind === 'command' && row.id === other.command)
        ?.name ??
      DEFAULT_TITLES[other.command] ??
      other.command
    );
  }

  const owner = rows.find(
    (row): row is ActionRow => row.kind === 'action' && actionCommand(row.key) === other.command,
  );
  if (owner === undefined) {
    return other.command;
  }

  const detail = owner.key.scope === 'plugin' ? owner.key.pluginID : identityOf(owner.key);
  const actionID =
    owner.ambiguousLabel === true && owner.label !== owner.key.action
      ? ` · ${owner.key.action}`
      : '';
  return `${owner.label} (${detail}${actionID})`;
}

/** Why a chord cannot be given to a command: the name of the one that has it. */
export const conflictMessage = (chord: string, platform: Platform, owner: string): string =>
  `${chordGlyphs(chord, platform)} is already used by ${owner}. Choose another.`;

/** Why this chord cannot be given to the row now, in words: another binding has it (named), the platform keeps it, or the window refuses it. `undefined` when it can. */
export function refusal(
  row: Row,
  chord: string,
  {
    bindings,
    snapshot,
    rows,
    platform,
  }: {
    readonly bindings: KeymapBindings;
    readonly snapshot: KeymapSnapshot;
    readonly rows: readonly Row[];
    readonly platform: Platform;
  },
): string | undefined {
  const command = row.kind === 'command' ? row.id : actionCommand(row.key);
  const problem =
    row.kind === 'command'
      ? bindings.validateCommand(command, chord)
      : bindings.validateAction(row.key, chord);
  if (problem === undefined) {
    const system = systemConflict(chord, platform);
    return system === undefined
      ? undefined
      : `${chordGlyphs(chord, platform)} is kept by your system (${system}). Choose another.`;
  }

  if (problem === 'collision') {
    const other = snapshot.keymap.conflict(command, contextsOfRow(row), chord);
    return other === undefined
      ? KEYMAP_PROBLEMS.collision
      : conflictMessage(chord, platform, describe(other, rows));
  }

  return KEYMAP_PROBLEMS[problem];
}

export const contextsOfRow = (row: Row): readonly Context[] =>
  row.kind === 'command' ? row.contexts : actionContexts(row.key.scope);

/** Whether the person changed what the row has in the scheme that is active. */
export const isModified = (row: Row, active: string): boolean =>
  row.kind === 'command' ? row.customized && row.source === active : row.binding !== undefined;

// Conflicts

export type Conflict = {
  readonly chord: string;
  /** The rows that answer this key where the others do. */
  readonly rows: readonly string[];
  /** What the platform keeps the chord for, when it does. */
  readonly system?: string | undefined;
};

/**
 * The chords that two rows answer in places that overlap, or that the platform keeps for itself. Two rows of the built-in scheme's own file that share a chord by design (the Escapes) are not a conflict: one of the rows has
 * to be the person's (a command a user scheme chose, or an accepted action).
 */
export function conflictsOf(rows: readonly Row[], platform: Platform): readonly Conflict[] {
  const held = new Map<string, Array<{ readonly row: Row; readonly chord: string }>>();
  for (const row of rows) {
    for (const chord of chordsOf(row)) {
      const physical = resolveChord(chord, platform) ?? chord;
      const list = held.get(physical);
      if (list === undefined) {
        held.set(physical, [{ row, chord }]);
      } else {
        list.push({ row, chord });
      }
    }
  }

  const owns = (row: Row): boolean => (row.kind === 'command' ? row.customized : true);
  const conflicts: Conflict[] = [];
  for (const [, list] of held) {
    const chord = list[0]?.chord ?? '';
    const clashing = new Set<string>();
    for (const [index, left] of list.entries()) {
      for (const right of list.slice(index + 1)) {
        if (
          (owns(left.row) || owns(right.row)) &&
          contextsOfRow(left.row).some((a) =>
            contextsOfRow(right.row).some((b) => overlaps(a, b, chord)),
          )
        ) {
          clashing.add(rowId(left.row));
          clashing.add(rowId(right.row));
        }
      }
    }

    if (clashing.size > 0) {
      conflicts.push({ chord, rows: [...clashing] });
    }

    const system = systemConflict(chord, platform);
    if (system !== undefined) {
      const mine = list
        .filter(({ row }) => owns(row))
        .map(({ row }) => rowId(row))
        .filter((id) => !clashing.has(id));
      if (mine.length > 0) {
        conflicts.push({ chord, rows: mine, system });
      }
    }
  }

  return conflicts;
}

// The tree

export type KeymapNode = TreeNode & {
  readonly children?: readonly KeymapNode[];
  /** The row a leaf stands for. */
  readonly row?: Row;
  /** What a search of text looks in: the title, the id, the folders above and the chords. */
  readonly haystack?: string | undefined;
  /** The plugin a folder holds the actions of, for accepting its suggestions. */
  readonly plugin?: string | undefined;
};

type RowFolder = FolderRow & { readonly row: Row };

const FOLDER = { fallback: 'folder' } as const;

/** A command's title inside the folder that already names it ("Terminal: Resize Pane…" in Terminal) does not say it again. */
const inFolder = (title: string, folder: string): string =>
  folder !== '' && title.startsWith(`${folder}: `) ? title.slice(folder.length + 2) : title;

/** The nodes of the page for these rows, with the words that say where each row's scheme puts it. */
export function nodesOf(
  rows: readonly Row[],
  snapshot: KeymapSnapshot,
  schemeTitles: ReadonlyMap<string, string>,
  conflicted: ReadonlySet<string>,
): readonly KeymapNode[] {
  const active = snapshot.document.active;
  const platform = snapshot.keymap.platform;
  const folders = folderTree<RowFolder>(
    rows.map((row) => ({
      id: row.id,
      title: nameOf(row),
      pluginID: row.kind === 'action' ? row.key.pluginID : undefined,
      row,
    })),
    builtinFolders(snapshot.base),
  );
  const leaf = (node: FolderNode<RowFolder>, trail: string, folder: string): KeymapNode => {
    const row = node.row!.row;
    const name = inFolder(nameOf(row), folder);
    const detail =
      row.kind === 'command'
        ? row.available
          ? row.source !== active && row.source !== ROOT_SCHEME
            ? `inherited from ${schemeTitles.get(row.source) ?? row.sourceTitle}`
            : undefined
          : 'Not available'
        : row.available
          ? undefined
          : 'Not available';
    return {
      id: node.id,
      label: name,
      detail,
      modified: isModified(row, active),
      status: conflicted.has(rowId(row)) ? { role: 'attention', label: 'Conflict' } : undefined,
      haystack: [
        nameOf(row),
        row.kind === 'command' ? row.id : row.key.action,
        trail,
        ...chordsOf(row).map((chord) => chordGlyphs(chord, platform)),
      ].join(' '),
      spoken:
        chordsOf(row)
          .map((chord) => chordName(chord, platform))
          .join(', ') || undefined,
      row,
    };
  };

  const walk = (
    siblings: ReadonlyArray<FolderNode<RowFolder>>,
    trail: string,
    folder = '',
  ): readonly KeymapNode[] =>
    siblings.map((node): KeymapNode => {
      if (node.children === undefined) {
        return leaf(node, trail, folder);
      }

      return {
        id: node.id,
        label: node.label,
        visual: FOLDER,
        children: walk(node.children, `${trail} ${node.label}`, node.label),
        plugin: node.id.startsWith('folder:plugin:') ? node.id.split(':')[2] : undefined,
      };
    });
  return walk(folders, '');
}
