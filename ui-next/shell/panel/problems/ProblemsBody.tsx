import { ConnectionLabel } from '../../ConnectionLabel';
import {
  type IconName,
  Button,
  Chip,
  DataView,
  IconButton,
  MissingValue,
  SearchField,
  menuTrigger,
  tip,
  useMenu,
  type DataTableColumn,
  type MenuSource,
} from '@omniviewdev/kit';
import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type FocusEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { HOST_SCOPES, useHostColumns } from '../../../page/columnLayout';
import { PanelEmpty } from '../PanelEmpty';
import type { OpenSubject } from '../subject';
import { TargetCell } from '../TargetCell';
import { ToolColumn } from '../ToolColumn';
import { ConditionCell, LineContext } from './ConditionCell';
import { NOTES, sameFixes, UNSEARCHED } from './model';
import styles from './Problems.module.css';
import {
  NOTHING_READ,
  PROBLEMS_EMPTY,
  connectionsLost,
  connectionsRead,
  PROBLEMS_EMPTY_ICON,
  OPEN_ICON,
} from './tool';
import type {
  Condition,
  Coverage,
  FacetCount,
  FindingRef,
  Problems,
  ProblemsSnapshot,
  Resolved,
} from './types';
import {
  DETAILS_ICON,
  detailsLabel,
  FIX_ICON,
  fixLabel,
  leftOutLabel,
  headLabel,
  membersLabel,
  MIXED_NOUNS,
  NO_CONNECTION,
  NO_MATCH,
  NO_PAGE,
  NO_TARGET,
  NOTE_NOUNS,
  NOTES_CHIP,
  openLabel,
  problemCount,
  PROBLEM_NOUNS,
  PROBLEMS_LABEL,
  READ_FAILED,
  RETRY_LABEL,
  SEARCH_LABEL,
  UNSURE_LABEL,
} from './words';

// The body of the Problems tool (ch16 S121; the mock's shell-panel.js 2211-2238): the problems of now as one table, the Condition (a status of the severity, with the source's own word), the Source (the plugin),
// the Target (what it is about, with the connection's glyph where it is about one), and its commands: Open and any available fixes. Above it, the search (the host's query language, sent as it is typed and judged by the
// host) with the severities and categories of what matches and was evaluated; below it, what the host could not evaluate, which never counts on the tab or a chip. While nothing is listed, it shows the panel's empty state, but never for a list it
// could not read. It reads the store through `useSyncExternalStore`, so it renders when the store said something changed
// and for nothing else, and the store keeps every row's object while it says the same, so a row renders only when its own problem did (the kit's table renders a row when its object changes).
//
// A row of a finding opens the finding's sheet, by its click and by a button of its own; the host gives the sheet. A button of a row that has the focus goes with its row, or with the sheet that was opened from it:
// the focus then goes to the same button of the row, or of the one that took its place, and not to the page.
//
// No Since column and no inspector yet, and no control stands in for
// work that is not built. A row goes to its subject; the button in the row does the same as the row's click, because a row is not a Tab stop and every control is one (A14). The tool's one command is Columns, in the column of tools at the left
// of the body where the mock draws the tool's commands (`.panel__tools`, which also holds its Filter and Copy: not built): the columns a person chose are the host's own (`HOST_SCOPES.problems`), and the table is drawn with them from its first frame.

/** Names the column of tools: what its commands are for. */
const TOOLS_LABEL = 'Problems tools';

/** The open command of the window, which the buttons of the rows reach without the stable column list having to know it: the list is made once, and a cell is a function of its row alone. */
const OpenContext = createContext<OpenSubject | null>(null);
const FixMenuContext = createContext<string | null>(null);
const DetailsContext = createContext<((condition: Condition) => void) | null>(null);
const ToggleContext = createContext<Problems['toggle'] | null>(null);

function useOpen(): OpenSubject {
  const open = useContext(OpenContext);
  if (open === null) {
    throw new Error('A row of the Problems tool was rendered outside its body.');
  }

  return open;
}

/** The kit's one icon button for a command in a row, named for its action and its object. A row with no page keeps the button, which says why it does nothing (a disabled control that vanished would leave the row's action unexplained). */
function OpenButton({ condition }: { readonly condition: Condition }) {
  const open = useOpen();
  const { subject } = condition;
  return (
    <IconButton
      icon={OPEN_ICON}
      label={openLabel(condition)}
      variant="ghost"
      size="row"
      disabledReason={subject === undefined ? NO_PAGE : undefined}
      data-problem-command="open"
      data-problem={condition.key}
      onClick={(event) => {
        if (subject !== undefined) {
          open(subject, event);
        }
      }}
    />
  );
}

function DetailsButton({ condition }: { readonly condition: Condition }) {
  const details = useContext(DetailsContext);
  if (condition.finding === undefined) {
    return null;
  }

  // A finding with a fix has one button all the same, which says that there is one.
  const label = condition.fixable === true ? fixLabel(condition) : detailsLabel(condition);
  return (
    <IconButton
      icon={condition.fixable === true ? FIX_ICON : DETAILS_ICON}
      label={label}
      variant="ghost"
      size="row"
      data-problem-command="details"
      data-problem={condition.key}
      {...tip(label)}
      onClick={() => details?.(condition)}
    />
  );
}

/** The button of a folded row, in the place of the Open of a row of one. */
function GroupButton({
  condition,
  group,
}: {
  readonly condition: Condition;
  readonly group: NonNullable<Condition['group']>;
}) {
  const toggle = useContext(ToggleContext);
  return (
    <IconButton
      icon={group.open ? 'chevron-down' : 'chevron-right'}
      label={
        group.under === true
          ? headLabel(condition, group.count)
          : membersLabel(group, condition.connection)
      }
      variant="ghost"
      size="row"
      pressed={group.open}
      data-problem-command="group"
      data-problem={condition.key}
      onClick={() => toggle?.(group.id)}
    />
  );
}

/** A row's first command: what lists the members of a folded row, else what opens its subject. */
function FirstButton({ condition }: { readonly condition: Condition }) {
  return condition.group === undefined ? (
    <OpenButton condition={condition} />
  ) : (
    <GroupButton condition={condition} group={condition.group} />
  );
}

/** The button of a row of the table: it opens the subject. What is under a row is opened by the row's own arrow, so a folded row, which has no page, has no button. */
function PageButton({ condition }: { readonly condition: Condition }) {
  // A cause with no page whose problems are rows of the list has no button that does nothing.
  return (condition.group !== undefined || condition.inList !== undefined) &&
    condition.subject === undefined ? null : (
    <OpenButton condition={condition} />
  );
}

function ProblemCommands({ condition }: { readonly condition: Condition }) {
  const menu = useContext(FixMenuContext);
  const { fixes } = condition;
  const fix = fixes?.[0];
  if (fix === undefined) {
    return condition.finding === undefined ? (
      <PageButton condition={condition} />
    ) : (
      <div className={styles.actions}>
        <PageButton condition={condition} />
        <DetailsButton condition={condition} />
      </div>
    );
  }

  const more = `Fix ${condition.label}`;
  return (
    <div className={styles.actions}>
      <OpenButton condition={condition} />
      {fixes?.length === 1 ? (
        <IconButton
          icon="wrench"
          label={fix.label}
          variant="ghost"
          tone={fix.destructive ? 'danger' : undefined}
          size="row"
          disabledReason={fix.disabledReason}
          {...tip(fix.disabledReason ?? fix.label)}
          onClick={fix.run}
        />
      ) : menu === null ? null : (
        <IconButton
          icon="wrench"
          label={more}
          variant="ghost"
          size="row"
          data-ov-menu-label={more}
          {...tip(more)}
          {...menuTrigger(menu, condition.key)}
        />
      )}
    </div>
  );
}

/**
 * A facet's value as a chip that narrows the search by it, and takes its term out again: the term is in the text, which the host reads. Narrowing an empty search keeps out of it what an empty search keeps out, so
 * that the chip's count stays true.
 */
function Facet({
  problems,
  name,
  facet,
  query,
}: {
  readonly problems: Problems;
  readonly name: string;
  readonly facet: FacetCount;
  readonly query: string;
}) {
  const term = `${name}:${/\s/.test(facet.value) ? `"${facet.value}"` : facet.value}`;
  const without = ` ${query} `.replace(` ${term} `, ' ').trim();
  const pressed = without !== query.trim();
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.facet}
      aria-pressed={pressed}
      onClick={() => {
        if (pressed) {
          problems.search(without === UNSEARCHED ? '' : without);
        } else {
          problems.search(`${query === '' ? UNSEARCHED : query} ${term}`);
        }
      }}
    >
      <Chip size="small" tone="muted">{`${facet.value} ${String(facet.count)}`}</Chip>
    </button>
  );
}

/** The search that the notes of a list took the place of, which outlives the tool's body. */
const BEFORE_NOTES = new WeakMap<Problems, string>();

/** The one chip of the notes, with how many are open: it lists them in the place of the search, and a second press goes back to that. */
function NotesFacet({
  problems,
  notes,
  query,
}: {
  readonly problems: Problems;
  readonly notes: number;
  readonly query: string;
}) {
  const pressed = ` ${query} `.includes(' is:note ');
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.facet}
      aria-pressed={pressed}
      onClick={() => {
        if (pressed) {
          problems.search(BEFORE_NOTES.get(problems) ?? '');
        } else {
          BEFORE_NOTES.set(problems, query);
          problems.search(NOTES);
        }
      }}
    >
      <Chip size="small" tone="muted">{`${NOTES_CHIP} ${String(notes)}`}</Chip>
    </button>
  );
}

/** The search and what its matches can be narrowed by, and why the host would not run the text as it is. */
function Search({
  problems,
  snapshot,
}: {
  readonly problems: Problems;
  readonly snapshot: ProblemsSnapshot;
}) {
  const { query, refusal, severities, categories, failed, rows, unsure, notes } = snapshot;
  // Also while it is pressed, so that there is a way back when the last note goes.
  const noted = notes > 0 || ` ${query} `.includes(' is:note ');
  // Of an empty list that could not be read, the empty state says so.
  const stale = failed && (rows.length > 0 || unsure.length > 0);
  const [draft, setDraft] = useState(query);
  const [asked, setAsked] = useState(query);
  // A chip, or another view of the list, changed the search: the field says it.
  if (asked !== query) {
    setAsked(query);
    setDraft(query);
  }

  return (
    <div className={styles.search} data-shell-part="problemsSearch">
      <SearchField
        label={SEARCH_LABEL}
        value={draft}
        invalid={refusal !== undefined}
        onValueChange={(value) => {
          setDraft(value);
          setAsked(value);
          problems.search(value);
        }}
      />
      {severities.map((facet) =>
        noted && facet.value === 'info' ? null : (
          <Facet
            key={facet.value}
            problems={problems}
            name="severity"
            facet={facet}
            query={query}
          />
        ),
      )}
      {categories.map((facet) => (
        <Facet key={facet.value} problems={problems} name="category" facet={facet} query={query} />
      ))}
      {/* Last: the chips are at the end of the row, and those before it change with its press. */}
      {noted ? <NotesFacet problems={problems} notes={notes} query={query} /> : null}
      <span role="status" className={styles.refusal}>
        {refusal ?? (stale ? READ_FAILED : '')}
      </span>
      {failed ? (
        <Button size="compact" variant="secondary" onClick={problems.retry}>
          {RETRY_LABEL}
        </Button>
      ) : null}
    </div>
  );
}

/** What the host could not evaluate or cannot confirm: listed apart and quietly, with the same way to each row's page. */
function Unsure({
  rows,
  total,
  notRead,
}: {
  readonly rows: readonly Condition[];
  readonly total: number;
  readonly notRead: readonly string[];
}) {
  if (total === 0 && notRead.length === 0) {
    return null;
  }

  const listed = problemCount(rows);
  return (
    <details className={styles.unsure}>
      <summary>{`${UNSURE_LABEL} (${listed < total ? `${String(listed)} of ${String(total)}` : String(total + notRead.length)})`}</summary>
      <ul aria-label={UNSURE_LABEL}>
        {notRead.map((line) => (
          <li key={line}>
            <span>{line}</span>
          </li>
        ))}
        {rows.map((row) => (
          <li key={row.key}>
            <span className={row.member === true ? styles.member : undefined}>
              {row.title}
              {row.connection === undefined ? null : (
                <>
                  {' '}
                  <ConnectionName row={row} name={row.connection} />
                </>
              )}
            </span>
            <span className={styles.actions}>
              <FirstButton condition={row} />
              <DetailsButton condition={row} />
            </span>
          </li>
        ))}
      </ul>
    </details>
  );
}

/**
 * The columns, made once: a cell is a function of its row alone (the table renders a cell again only when its row changes), and `open` is reached through the context. The identity column is the Condition, the only flexible
 * one: it takes the room the three fixed columns leave (the mock's pinned column collapsed to 14 to 37 px). `text` is what the table measures to fit it, and `lead` the glyph and its gap before it (16 and 4 px).
 */
const COLUMNS: ReadonlyArray<DataTableColumn<Condition>> = linesAside([
  {
    id: 'condition',
    header: 'Condition',
    fit: 'id',
    lead: 20,
    cell: (row) => <ConditionCell condition={row} />,
    text: (row) => row.label,
  },
  {
    id: 'source',
    header: 'Source',
    fit: 'fixed',
    // Beside a connection's column a narrow table has no room for the target, which tells two rows apart.
    givesWay: true,
    width: 144,
    text: (row) => row.source.name,
    cell: (row) => (
      <span className={styles.clip} data-ov-clip="">
        {row.source.name}
      </span>
    ),
  },
  {
    id: 'target',
    header: 'Target',
    fit: 'fixed',
    width: 200,
    lead: 20,
    text: (row) => row.target ?? '',
    cell: (row) =>
      row.target === undefined ? (
        <MissingValue name={NO_TARGET} />
      ) : (
        <TargetCell name={row.target} subject={row.subject} />
      ),
  },
  {
    id: 'open',
    header: 'Actions',
    hideHeader: true,
    fit: 'fixed',
    width: 48,
    cell: (row) => <PageButton condition={row} />,
  },
]);

const COMMAND_COLUMNS: ReadonlyArray<DataTableColumn<Condition>> = [
  ...COLUMNS.slice(0, -1),
  ...linesAside([
    COLUMNS[0],
    {
      id: 'open',
      header: 'Actions',
      hideHeader: true,
      fit: 'fixed',
      width: 72,
      cell: (row) => <ProblemCommands condition={row} />,
    },
  ]).slice(1),
];

/** The connection of a row, by its tile and its name. */
function ConnectionName({ row, name }: { readonly row: Condition; readonly name: string }) {
  const { connectionOf } = row;
  return connectionOf === undefined ? (
    <span className={styles.clip} data-ov-clip="">
      {name}
    </span>
  ) : (
    <ConnectionLabel connection={{ ...connectionOf, name }} />
  );
}

/** The columns while a row says which connection it is of: a column of its own, so that the name is read whole beside a long target. */
function withConnection(
  columns: ReadonlyArray<DataTableColumn<Condition>>,
): ReadonlyArray<DataTableColumn<Condition>> {
  const connection: DataTableColumn<Condition> = {
    id: 'connection',
    header: 'Connection',
    fit: 'fixed',
    width: 160,
    lead: 20,
    text: (row) => row.connection ?? '',
    cell: (row) =>
      row.connection === undefined ? (
        <MissingValue name={NO_CONNECTION} />
      ) : (
        <ConnectionName row={row} name={row.connection} />
      ),
  };
  return [
    ...columns.slice(0, 2),
    ...linesAside([columns[0], connection]).slice(1),
    ...columns.slice(2),
  ];
}

const NAMED_COLUMNS = withConnection(COLUMNS);
const NAMED_COMMAND_COLUMNS = withConnection(COMMAND_COLUMNS);

const NO_ROWS: readonly Condition[] = [];
/** What a table with no list of what resolved reads. */
const NOTHING_RESOLVED = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): undefined => undefined,
};

/** A row that is no problem fills the first column alone. */
function linesAside(
  columns: ReadonlyArray<DataTableColumn<Condition>>,
): ReadonlyArray<DataTableColumn<Condition>> {
  return columns.map((column, index) =>
    index === 0
      ? column
      : {
          ...column,
          cell: (row: Condition): ReactNode => (row.line === undefined ? column.cell(row) : null),
        },
  );
}

const keyOf = (row: Condition): string => row.key;

/** Where the focus was on a row: the button's command, its row, and its place among the buttons of that command. */
type RowFocus = {
  readonly element: Element | null;
  readonly command: string;
  readonly key: string;
  readonly index: number;
};

const commandsOf = (body: Element, command: string): HTMLElement[] => [
  ...body.querySelectorAll<HTMLElement>(`[data-problem-command="${command}"]`),
];

/** Gives a focus that is lost to the button it was on, else to that button of the row in its place, else to the search. */
function refocus(body: HTMLElement | null, { command, key, index }: RowFocus): void {
  if (
    body === null ||
    (document.activeElement !== null && document.activeElement !== document.body)
  ) {
    return;
  }

  const buttons = commandsOf(body, command);
  const button =
    buttons.find((one) => one.dataset.problem === key) ??
    buttons[Math.min(index, buttons.length - 1)];
  (button ?? body.querySelector<HTMLElement>('[data-shell-part="problemsSearch"] input'))?.focus();
}

/** The listed rows as the table's tree: a member stands under the row that opened it. Without a row that opens, the table is flat. */
function treeOf(listed: readonly Condition[]) {
  const roots: Condition[] = [];
  const under = new Map<string, Condition[]>();
  const open = new Set<string>();
  const path: Condition[] = [];
  let opens = false;
  for (const row of listed) {
    let level = 0;
    if (row.member === true) {
      level = row.deep === true ? 2 : 1;
    }

    const parent = level === 0 ? undefined : path[level - 1];
    if (parent?.group === undefined) {
      roots.push(row);
    } else {
      const siblings = under.get(parent.key);
      if (siblings === undefined) {
        under.set(parent.key, [row]);
      } else {
        siblings.push(row);
      }
    }

    path[level] = row;
    if (row.group !== undefined) {
      opens = true;
      if (row.group.open) {
        open.add(row.key);
      }
    }
  }

  // A closed row's members are not read: they are on their way once it opens.
  const children = (row: Condition): readonly Condition[] | 'loading' | undefined => {
    if (row.group === undefined) {
      return undefined;
    }

    return !row.group.open || row.group.loading === true ? 'loading' : under.get(row.key);
  };

  return { roots, children, open: opens ? open : undefined };
}

type ProblemsBodyProps = {
  /** What is wrong now. */
  readonly problems: Problems;
  /** Opens a row's subject: the host's, by the open model's rules (the click's modifiers pick the disposition). */
  readonly open: OpenSubject;
  /** Draws the sheet of a row's finding: mounting is opening, and `close` takes it away. */
  readonly details: (
    condition: Condition,
    finding: FindingRef,
    close: () => void,
    showUnder: (group: string) => void,
  ) => ReactNode;
  /** What resolved. Absent: no group is drawn. */
  readonly resolved?: Resolved | undefined;
  /** How much is looked at. Absent: the window has no connections. */
  readonly coverage?: Coverage | undefined;
};

/** The connections of a menu, each with what a person can do about it. */
const itemsOf = (connections: Coverage['unread'] | undefined) =>
  (connections ?? []).map(({ id, label, state, run }) => ({
    kind: 'action' as const,
    id,
    label,
    metadata: state,
    disabled: run === undefined,
    onSelect: () => {
      run?.();
    },
  }));

export function ProblemsBody({
  problems,
  open,
  details,
  resolved,
  coverage,
}: ProblemsBodyProps): ReactElement {
  const unreadMenu = useMenu(() => itemsOf(coverage?.unread));
  const lostMenu = useMenu(() => itemsOf(coverage?.lost));
  const snapshot = useSyncExternalStore(problems.subscribe, problems.getSnapshot);
  const {
    rows,
    unsure,
    total,
    unsureTotal,
    putAway,
    under: underHeads,
    open: openTotal,
    openUnder,
    severities,
    leftOut,
    query,
    answered,
    failed,
    loaded,
    checking,
  } = snapshot;
  const gone = useSyncExternalStore(
    resolved?.subscribe ?? NOTHING_RESOLVED.subscribe,
    resolved?.getSnapshot ?? NOTHING_RESOLVED.getSnapshot,
  );
  // What resolved is listed under the open ones, in the same table and the same scroll: of the whole list, so not beside a search.
  // One that is open again, while what resolved was read before that, stands once: as open.
  const all = query === '' ? (gone?.listed ?? NO_ROWS) : NO_ROWS;
  const stillOpen = new Set(all.length === 0 ? [] : [...rows, ...unsure].map((row) => row.key));
  const under = stillOpen.size === 0 ? all : all.filter((row) => !stillOpen.has(row.key));
  // The columns are those of the open rows: they look the same with what resolved under them.
  const named = rows.some((row) => row.connection !== undefined);
  const commands = rows.some((row) => (row.fixes?.length ?? 0) > 0 || row.finding !== undefined);
  const shown = named
    ? under
    : under.map((row) =>
        row.connection === undefined || row.resolved === undefined
          ? row
          : { ...row, more: [row.more, row.connection].filter(Boolean).join(' \u00b7 ') },
      );
  const listed = under.length === 0 ? rows : [...rows, ...shown];
  // The compiler keeps `listed` while it says the same, and the tree with it.
  const tree = treeOf(listed);
  // The chooser knows the column of connections whether or not a row names one now.
  const columns = useHostColumns(HOST_SCOPES.problems, NAMED_COLUMNS, 'tools');
  const fixMenu = useMenu((key): MenuSource | undefined => {
    const readFixes = () => problems.getSnapshot().rows.find((row) => row.key === key)?.fixes;
    const fixes = readFixes();
    if (fixes === undefined || fixes.length < 2) {
      return undefined;
    }

    return {
      items: fixes.map((fix, index) => ({
        id: String(index),
        kind: 'action',
        label: fix.label,
        disabled: fix.disabledReason,
        destructive: fix.destructive,
        onSelect: fix.run,
      })),
      subscribe(update) {
        // Only the fixes of this opening matter. Updates to other conditions don't close it.
        const changed = () => {
          if (!sameFixes(fixes, readFixes())) {
            update(null);
          }
        };

        const stop = problems.subscribe(changed);
        changed();
        return stop;
      },
    };
  }, problems);

  const body = useRef<HTMLDivElement>(null);
  const focused = useRef<RowFocus | null>(null);
  const [opened, setOpened] = useState<Condition | null>(null);
  const openedFrom = useRef<RowFocus | null>(null);

  const focusOf = (command: string, key: string, element: Element | null): RowFocus => ({
    element,
    command,
    key,
    index:
      body.current === null
        ? 0
        : commandsOf(body.current, command).findIndex((one) => one.dataset.problem === key),
  });
  const onFocus = (event: FocusEvent): void => {
    const { problemCommand, problem } = (event.target as HTMLElement).dataset;
    focused.current =
      problemCommand === undefined || problem === undefined
        ? null
        : focusOf(problemCommand, problem, event.target);
  };

  useLayoutEffect(() => {
    const held = focused.current;
    if (held !== null && held.element?.isConnected === false) {
      focused.current = null;
      refocus(body.current, held);
    }
  }, [rows, unsure]);

  useLayoutEffect(() => {
    const from = openedFrom.current;
    if (opened === null && from !== null) {
      openedFrom.current = null;
      // After the sheet gave the focus back to what had it, where that is still there.
      queueMicrotask(() => {
        refocus(body.current, from);
      });
    }
  }, [opened]);

  const showDetails = (condition: Condition): void => {
    // The row's button takes the focus before the sheet opens, so that it is what the sheet gives it back to: a press does not focus a button in every engine, and a press on the row focuses the table.
    if (body.current !== null) {
      commandsOf(body.current, 'details')
        .find((one) => one.dataset.problem === condition.key)
        ?.focus({ preventScroll: true });
    }

    openedFrom.current = focusOf('details', condition.key, null);
    setOpened(condition);
  };

  // The tool's body: its column of tools where the window keeps choices of columns, and what the state of the tool draws beside it.
  const frame = (content: ReactNode): ReactElement => (
    <div ref={body} className={styles.problems} data-shell-part="problemsBody" onFocus={onFocus}>
      {columns.chooser === undefined ? null : (
        <ToolColumn label={TOOLS_LABEL}>{columns.chooser}</ToolColumn>
      )}
      {content}
    </div>
  );

  // Asked for from elsewhere: the table is scrolled until the head of the group is under its header.
  const reveal = gone?.reveal === true && under.length > 0 && !columns.waiting;
  useLayoutEffect(() => {
    const region = reveal
      ? body.current?.querySelector<HTMLElement>('[data-ov-scroll-region]')
      : null;
    if (region) {
      region.scrollTop =
        rows.length *
        Math.max(
          region.querySelector<HTMLElement>('tbody tr[aria-rowindex]')?.offsetHeight ?? 0,
          24,
        );
      resolved?.revealed();
    }
  }, [reveal, rows.length, resolved]);

  // All of what resolved is of the whole list: a search that hides it is taken away.
  const asked = gone?.reveal === true;
  useLayoutEffect(() => {
    if (asked && query !== '') {
      problems.search('');
    }
  }, [asked, query, problems]);

  // The foot counts out of all that is open, as the tab does. A search can also find what somebody put away, or notes, which are none of those: then it counts what it found, and says of notes that they are.
  const found = total - unsureTotal;
  // Of the evaluated matches, those of severity `info` are the notes.
  const notesFound = severities.find((facet) => facet.value === 'info')?.count ?? 0;
  // A search lists a symptom whose cause it does not match as a row of its own, so its rows are counted out of all the problems, those under a head too.
  const among = putAway > 0 || notesFound > 0 ? found : openTotal + (query === '' ? 0 : openUnder);
  const nouns = notesFound === 0 ? PROBLEM_NOUNS : notesFound === found ? NOTE_NOUNS : MIXED_NOUNS;

  // Rows that a late cause took under its head stay where they are: they are drawn as rows, so they are counted as rows and not under one.
  const drawn = problemCount(rows);
  const late = Math.max(0, drawn - among);
  const beneath = underHeads > late ? ` \u00b7 ${String(underHeads - late)} under them` : '';

  // Nothing is said before the first answer.
  if (!loaded && !failed) {
    return frame(null);
  }

  const partly =
    coverage && coverage.read < coverage.total ? (
      <Button size="compact" variant="ghost" {...menuTrigger(unreadMenu)}>
        {connectionsRead(coverage.read, coverage.total)}
      </Button>
    ) : undefined;

  // Under rows, said whatever is listed: a list of some rows is not all there is either. It counts only what was lost, so that connections which nobody uses are not said for ever.
  const lost = coverage?.lost?.length ?? 0;
  const belowRows = (): ReactNode => {
    // Exactly while the tab has its dot: a loss that has lasted.
    if (lost === 0) {
      return null;
    }

    if (coverage?.retry !== undefined) {
      return (
        <>
          {READ_FAILED}
          <Button size="compact" variant="secondary" onClick={coverage.retry}>
            {RETRY_LABEL}
          </Button>
        </>
      );
    }

    return (
      <Button size="compact" variant="ghost" {...menuTrigger(lostMenu)}>
        {connectionsLost(lost)}
      </Button>
    );
  };

  const lostLine = rows.length === 0 && unsureTotal === 0 ? null : belowRows();

  // What an empty table stands for: said only of an answer to the search that is shown now.
  const nothing = (): ReactNode => {
    if (rows.length > 0 || answered !== query) {
      return null;
    }

    // Over what resolved it is one line: the group keeps its room.
    // With something beside it, or under it, it is one line.
    const say = (icon: IconName, title: string, beside?: ReactNode): ReactNode =>
      under.length === 0 && beside === undefined ? (
        <PanelEmpty icon={icon} title={title} />
      ) : (
        <p className={styles.noneOpen} role="status">
          {title}
          {beside}
        </p>
      );

    // Not known comes first: what could not be evaluated is listed below it.
    if (checking !== undefined && query === '' && !failed) {
      return say('loader', checking);
    }

    // What could not be evaluated is listed below: neither sentence of emptiness stands beside it.
    if (unsureTotal > 0) {
      return null;
    }

    if (query !== '') {
      return say(PROBLEMS_EMPTY_ICON, NO_MATCH, partly);
    }

    if (failed) {
      return say(PROBLEMS_EMPTY_ICON, READ_FAILED);
    }

    // Not known is never none: the sentence claims what was looked at, and says how much that was.
    if (coverage?.pending === true) {
      return coverage.retry === undefined
        ? null
        : say(
            PROBLEMS_EMPTY_ICON,
            READ_FAILED,
            <Button size="compact" variant="secondary" onClick={coverage.retry}>
              {RETRY_LABEL}
            </Button>,
          );
    }

    if (
      coverage !== undefined &&
      (coverage.failed || (coverage.read === 0 && coverage.total > 0))
    ) {
      return say(PROBLEMS_EMPTY_ICON, NOTHING_READ);
    }

    return say(PROBLEMS_EMPTY_ICON, PROBLEMS_EMPTY, partly);
  };

  const activate = (row: Condition, event: Parameters<OpenSubject>[1]): void => {
    if (row.line !== undefined) {
      if (row.line.open !== undefined) {
        resolved?.toggle(row.key);
      }
    } else if (row.group !== undefined && (row.group.under !== true || row.finding === undefined)) {
      problems.toggle(row.group.id);
    } else if (row.finding !== undefined) {
      showDetails(row);
    } else if (row.subject !== undefined) {
      open(row.subject, event);
    }
  };

  // While the host's first read of the person's choices is out (at most `FIRST_READ_MS`) the table is not drawn: it is never drawn with the columns it declares and then moved.
  return (
    <OpenContext value={open}>
      <FixMenuContext value={fixMenu}>
        <DetailsContext value={showDetails}>
          <ToggleContext value={problems.toggle}>
            <LineContext value={resolved?.toggle ?? null}>
              {frame(
                <div className={styles.view}>
                  <Search problems={problems} snapshot={snapshot} />
                  {nothing()}
                  {columns.waiting || listed.length === 0 ? null : (
                    <DataView<Condition>
                      label={PROBLEMS_LABEL}
                      table={{
                        rows: tree.roots,
                        nest:
                          tree.open === undefined
                            ? undefined
                            : {
                                children: tree.children,
                                open: tree.open,
                                onOpenChange: (next) => {
                                  for (const row of listed) {
                                    if (
                                      row.group !== undefined &&
                                      next.has(row.key) !== row.group.open
                                    ) {
                                      problems.toggle(row.group.id);
                                    }
                                  }
                                },
                              },
                        getRowKey: keyOf,
                        columns: commands
                          ? named
                            ? NAMED_COMMAND_COLUMNS
                            : COMMAND_COLUMNS
                          : named
                            ? NAMED_COLUMNS
                            : COLUMNS,
                        layout: columns.layout,
                        onLayoutChange: columns.onLayoutChange,
                        lines: 1,
                        rowsAreImmutable: true,
                        onRowActivate: activate,
                      }}
                      footer={{
                        shown: drawn,
                        total: { kind: 'exact', value: among + late },
                        noun: `${nouns.one}${beneath}`,
                        plural: `${nouns.other}${beneath}`,
                      }}
                    />
                  )}
                  {lostLine === null ? null : <p className={styles.unread}>{lostLine}</p>}
                  <Unsure rows={unsure} total={unsureTotal} notRead={snapshot.notRead} />
                  {leftOut > 0 ? <p className={styles.leftOut}>{leftOutLabel(leftOut)}</p> : null}
                </div>,
              )}
            </LineContext>
          </ToggleContext>
          {opened?.finding === undefined
            ? null
            : details(
                opened,
                opened.finding,
                () => {
                  setOpened(null);
                },
                (group) => {
                  setOpened(null);
                  problems.showUnder(group);
                },
              )}
        </DetailsContext>
      </FixMenuContext>
    </OpenContext>
  );
}
