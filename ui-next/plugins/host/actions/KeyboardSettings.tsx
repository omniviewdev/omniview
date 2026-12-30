import {
  Button,
  chordGlyphs,
  createMatcher,
  KeyHint,
  Notice,
  Tree,
  Text,
  type MenuItem,
  type TreeHandle,
} from '@omniviewdev/kit';
import { filterTree } from '@omniviewdev/kit/tree';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { KeymapBindings, KeymapProblem } from '../../../shell/chords/bindings';
import { keymapBindingsOf } from '../../../shell/chords/windowBindings';
import { platformOf, resolveChord, type Platform } from '../../../shell/core/chords';
import { actionCommand } from '../../../shell/core/keymap/document';
import { schemeList } from '../../../shell/core/keymap/schemes';
import { useActionHost } from './context';
import { useHostCommands, type BindableCommand } from './hostCommands';
import { ConflictBanner } from './ConflictBanner';
import { KeymapToolbar, NO_FILTERS, type Filters } from './KeymapToolbar';
import {
  chordsOf,
  conflictsOf,
  DEFAULT_COMMANDS,
  isModified,
  nameOf,
  nodeIdOf,
  nodesOf,
  refusal,
  rowId,
  rowsOf,
  type ActionRow,
  type KeymapNode,
} from './keymapModel';
import { KEYMAP_PROBLEMS } from './project/chords';
import { SchemeBar } from './SchemeBar';
import { ShortcutDialog } from './ShortcutDialog';
import type { ActionItemV1 } from './types';
import styles from './KeymapPage.module.css';

// The Keymap page of Settings (JetBrains' keymap): the scheme in use and what can be done to it, a toolbar of filters, and the tree of the host's commands and the actions plugins offer, each with its shortcuts as keycaps at the end of
// its row. A row is given or loses a shortcut from its menu or by activating it; a plugin's suggested shortcut is accepted one at a time or all at once; a conflict is listed under the tree.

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

const EMPTY_ITEMS: readonly ActionItemV1[] = [];
const EMPTY_SOURCE: Source = { subscribe: () => () => undefined, active: () => EMPTY_ITEMS };
const NO_ID = new Set<string>();

const mayAccept = (row: ActionRow): boolean =>
  row.suggestion !== undefined && row.suggestion !== row.binding?.chord && row.available;
const matches = (chord: string, wanted: string, platform: Platform): boolean =>
  (resolveChord(chord, platform) ?? chord) === (resolveChord(wanted, platform) ?? wanted);

/** The folders open when the page opens: the first two levels (a folder of commands, a plugin of the Plugins folder), so that the rows are in view and the long lists below them are not. */
function openAtStart(nodes: readonly KeymapNode[], depth = 0): ReadonlySet<string> {
  const open = new Set<string>();
  for (const node of nodes) {
    if (node.children !== undefined && depth < 2) {
      open.add(node.id);
      for (const id of openAtStart(node.children, depth + 1)) {
        open.add(id);
      }
    }
  }

  return open;
}

export function KeyboardSettings({ source = EMPTY_SOURCE, commands, bindings, platform }: Props) {
  const items = useSyncExternalStore(source.subscribe, source.active);
  const snapshot = useSyncExternalStore(bindings.subscribe, bindings.getSnapshot);
  // The list of commands is asked for once for each revision of what the page shows, not on every key typed in the search.
  const rows = useMemo(() => rowsOf(commands(), items, snapshot), [commands, items, snapshot]);
  const schemes = useMemo(() => schemeList(snapshot.document), [snapshot.document]);
  const titles = useMemo(
    () => new Map(schemes.map((scheme) => [scheme.id, scheme.title])),
    [schemes],
  );
  const conflicts = useMemo(() => conflictsOf(rows, platform), [rows, platform]);
  const conflicted = useMemo(
    () => new Set(conflicts.flatMap((conflict) => conflict.rows)),
    [conflicts],
  );
  const nodes = useMemo(
    () => nodesOf(rows, snapshot, titles, conflicted),
    [rows, snapshot, titles, conflicted],
  );
  const byId = useMemo(() => new Map(rows.map((row) => [rowId(row), row])), [rows]);
  const active = snapshot.document.active;
  const parent = schemes.find((scheme) => scheme.id === active)?.parent;

  const [filters, setFilters] = useState<Filters>(NO_FILTERS);
  const [selected, setSelected] = useState<string>();
  const [editing, setEditing] = useState<string>();
  const [revealed, setRevealed] = useState(0);
  const reveal = useRef<string>(undefined);
  const [announcement, announce] = useState('');
  const [skipped, setSkipped] = useState<readonly string[]>([]);
  const tree = useRef<TreeHandle>(null);

  const matcher = useMemo(() => {
    const made =
      filters.query.trim() === '' ? undefined : createMatcher(filters.query.trim(), filters.modes);
    return made === undefined || 'error' in made ? undefined : made;
  }, [filters.query, filters.modes]);
  const filtering =
    matcher !== undefined || filters.modified || filters.conflicts || filters.found !== undefined;
  const shown = useMemo(() => {
    if (!filtering) {
      return { nodes, open: NO_ID };
    }

    return filterTree<KeymapNode>(nodes, (node) => {
      const row = node.row;
      return (
        row !== undefined &&
        (!filters.modified || isModified(row, active)) &&
        (!filters.conflicts || conflicted.has(rowId(row))) &&
        (filters.found === undefined ||
          chordsOf(row).some((chord) => matches(chord, filters.found ?? '', platform))) &&
        (matcher === undefined || matcher.test(node.haystack ?? node.label))
      );
    });
  }, [
    filtering,
    nodes,
    filters.modified,
    filters.conflicts,
    filters.found,
    matcher,
    active,
    conflicted,
    platform,
  ]);

  // The open folders are the person's, until the filters change: then the ones that lead to a hit are open.
  const key = JSON.stringify([
    filters.query,
    filters.modes,
    filters.modified,
    filters.conflicts,
    filters.found,
  ]);
  const [openState, setOpenState] = useState(() => ({
    key,
    open: openAtStart(nodes),
    resting: undefined as ReadonlySet<string> | undefined,
  }));
  if (openState.key !== key) {
    // The folders the person had open come back when the filters go.
    setOpenState(
      filtering
        ? { key, open: shown.open, resting: openState.resting ?? openState.open }
        : { key, open: openState.resting ?? openState.open, resting: undefined },
    );
  }

  useEffect(() => {
    if (reveal.current !== undefined) {
      tree.current?.focus(reveal.current);
      reveal.current = undefined;
    }
  }, [revealed]);

  const problemText = (problem: KeymapProblem): string => KEYMAP_PROBLEMS[problem];
  const run = useCallback(
    async (change: Promise<KeymapProblem | undefined>, done: string): Promise<void> => {
      const problem = await change;
      announce(problem === undefined ? done : problemText(problem));
    },
    [],
  );

  const offersOf = (plugin?: string): readonly ActionRow[] =>
    rows.filter(
      (row): row is ActionRow =>
        row.kind === 'action' &&
        (plugin === undefined || row.key.pluginID === plugin) &&
        mayAccept(row) &&
        bindings.validateAction(row.key, row.suggestion ?? '') === undefined,
    );
  const offers = offersOf().length;
  const accept = (plugin?: string): void => {
    const made = offersOf(plugin);
    void bindings
      .acceptActions(made.map((row) => ({ identity: row.key, chord: row.suggestion ?? '' })))
      .then(({ saved, skipped: refused }) => {
        setSkipped(
          refused.map(
            ({ identity }) =>
              rows.find(
                (row): row is ActionRow =>
                  row.kind === 'action' && actionCommand(row.key) === actionCommand(identity),
              )?.label ?? identity.action,
          ),
        );
        announce(`Accepted ${String(saved.length)}`);
      });
  };

  const menuOf = (node: KeymapNode): readonly MenuItem[] => {
    const row = node.row;
    if (row === undefined) {
      return node.plugin !== undefined && offersOf(node.plugin).length > 0
        ? [
            {
              kind: 'action',
              id: 'accept',
              label: 'Accept suggestions',
              icon: 'check-check',
              onSelect: () => {
                accept(node.plugin);
              },
            },
          ]
        : [];
    }

    const name = nameOf(row);
    const chords = chordsOf(row);
    const items: MenuItem[] = [
      {
        kind: 'action',
        id: 'add',
        label: row.kind === 'action' && chords.length > 0 ? 'Change shortcut' : 'Add shortcut',
        icon: 'plus',
        onSelect: () => {
          setEditing(rowId(row));
        },
      },
    ];
    for (const chord of chords) {
      items.push({
        kind: 'action',
        id: `remove:${chord}`,
        label: `Remove ${chordGlyphs(chord, platform)}`,
        icon: 'minus',
        onSelect: () => {
          void run(
            row.kind === 'command'
              ? bindings.setChords(
                  row.id,
                  row.chords.filter((held) => held !== chord),
                )
              : bindings.removeAction(row.key, row.binding?.revision),
            `Removed ${name}`,
          );
        },
      });
    }

    if (row.kind === 'command' && isModified(row, active)) {
      items.push({
        kind: 'action',
        id: 'reset',
        label:
          parent === undefined ? 'Reset to defaults' : `Reset to ${titles.get(parent) ?? parent}`,
        icon: 'rotate-ccw',
        onSelect: () => {
          void run(bindings.resetCommand(row.id), `Reset ${name}`);
        },
      });
    }

    items.push({ kind: 'separator', id: 'ids' });
    items.push({
      kind: 'action',
      id: 'copy',
      label: 'Copy command ID',
      icon: 'copy',
      onSelect: () => {
        void navigator.clipboard.writeText(row.kind === 'command' ? row.id : row.key.action);
      },
    });
    if (chords.length > 0) {
      items.push({
        kind: 'action',
        id: 'same',
        label: 'Show same shortcut',
        icon: 'search',
        onSelect: () => {
          setFilters((held) => ({ ...held, finding: true, found: chords[0] }));
        },
      });
    }

    return items;
  };

  const trailing = useCallback(
    (node: KeymapNode) => {
      const row = node.row;
      if (row === undefined) {
        return null;
      }

      const chords = chordsOf(row);
      const suggestion = row.kind === 'action' && mayAccept(row) ? row.suggestion : undefined;
      const problem =
        suggestion === undefined || row.kind !== 'action'
          ? undefined
          : refusal(row, suggestion, { bindings, snapshot, rows, platform });
      return (
        <span className={styles.trailing}>
          {suggestion === undefined || row.kind !== 'action' ? null : (
            <span className={styles.trailing} data-keymap-part="suggestion">
              <Text variant="caption" tone="muted">
                Suggested
              </Text>
              <KeyHint keys={suggestion} platform={platform} variant="caps" />
              <Button
                size="row"
                description={nameOf(row)}
                disabledReason={problem}
                onClick={() => {
                  void run(
                    bindings.setAction(row.key, suggestion, row.binding?.revision),
                    `Saved ${nameOf(row)}`,
                  );
                }}
              >
                Accept
              </Button>
            </span>
          )}
          {chords.length === 0 ? null : (
            <KeyHint keys={chords} platform={platform} variant="caps" />
          )}
        </span>
      );
    },
    [bindings, snapshot, rows, platform, run],
  );

  const editingRow = editing === undefined ? undefined : byId.get(editing);
  const conflictCount = conflicted.size;
  const nameById = (id: string): string => {
    const row = byId.get(id);
    return row === undefined ? id : nameOf(row);
  };

  return (
    <div className={styles.page} data-keymap-page="">
      <SchemeBar document={snapshot.document} bindings={bindings} announce={announce} />
      <KeymapToolbar
        filters={filters}
        platform={platform}
        conflicts={conflictCount}
        offers={offers}
        onFilters={(change) => {
          setFilters((held) => ({ ...held, ...change }));
        }}
        onExpand={() => {
          tree.current?.expandAll();
        }}
        onCollapse={() => {
          tree.current?.collapseAll();
        }}
        onAccept={() => {
          accept();
        }}
      />
      <div className={styles.tree}>
        {shown.nodes.length === 0 ? (
          <div className={styles.empty} data-ov-area="group">
            <Text tone="muted">{filtering ? 'No shortcuts match.' : 'No commands.'}</Text>
          </div>
        ) : (
          <Tree<KeymapNode>
            label="Keymap"
            nodes={shown.nodes}
            open={openState.open}
            surface="bordered"
            handle={tree}
            onOpenChange={(open) => {
              setOpenState((held) => ({ ...held, open }));
            }}
            selected={selected}
            onSelect={(id) => {
              setSelected(id);
            }}
            onActivate={(_id, node) => {
              if (node.row !== undefined) {
                setEditing(rowId(node.row));
              }
            }}
            matcher={matcher}
            trailing={trailing}
            contextMenu={menuOf}
          />
        )}
      </div>
      {skipped.length === 0 ? null : (
        <Notice
          tone="warning"
          live="status"
          title="Skipped"
          dismiss={{
            label: 'Dismiss',
            onDismiss: () => {
              setSkipped([]);
            },
          }}
        >
          {skipped.join(', ')}
        </Notice>
      )}
      <ConflictBanner
        conflicts={conflicts}
        nameOf={nameById}
        onReveal={(id) => {
          setFilters(NO_FILTERS);
          const row = byId.get(id);
          if (row !== undefined) {
            setSelected(nodeIdOf(row));
            reveal.current = nodeIdOf(row);
            setRevealed((held) => held + 1);
          }
        }}
        onShowAll={() => {
          setFilters((held) => ({ ...held, conflicts: true }));
        }}
      />
      {editingRow === undefined ? null : (
        <ShortcutDialog
          row={editingRow}
          rows={rows}
          snapshot={snapshot}
          bindings={bindings}
          platform={platform}
          onClose={() => {
            setEditing(undefined);
          }}
          onSaved={announce}
        />
      )}
      <div role="status" className={styles.announce}>
        {announcement === '' ? null : <Text variant="caption">{announcement}</Text>}
      </div>
    </div>
  );
}

export default function KeyboardPage() {
  const source = useActionHost();
  const commands = useHostCommands() ?? defaultCommands;
  const bindings = keymapBindingsOf(window);
  return (
    <KeyboardSettings
      source={source}
      commands={commands}
      bindings={bindings}
      platform={platformOf(globalThis.navigator)}
    />
  );
}

function defaultCommands(): readonly BindableCommand[] {
  return DEFAULT_COMMANDS;
}
