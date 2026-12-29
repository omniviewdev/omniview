import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type {
  Row,
  SearchAnswer,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { NOTHING, sameFixes, UNSEARCHED } from '../../../shell/panel/problems/model';
import { checkingLabel } from '../../../shell/panel/problems/tool';
import type {
  Condition,
  FacetCount,
  Fixes,
  Problems,
  ProblemsSnapshot,
} from '../../../shell/panel/problems/types';
import { conditionOfRow, sourceNameOf } from './condition';
import { reading } from '../../../shell/core/reading';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';

// The window's view of the host's list of problems. The host keeps, orders, counts and searches the list; the window reads one page of it again when the host says it may be another, one read at a time, while the
// tool is on screen, and keeps each row's object while the row says the same.

/** The most rows read at once: the host's own largest page. */
const PAGE = 500;
/** How long after a list is asked for anew a cause may still fold rows of it: after that what is on screen stays where it is. */
const FOLDS_FOR_MS = 2_000;

/** Whether the host could not evaluate a row or cannot confirm it. */
const isUnsure = (row: Row): boolean => row.stale === true || row.unknown === true;

export function createProblemsList(host: HostProblems): Problems {
  const listeners = new Set<() => void>();
  let snapshot: ProblemsSnapshot = NOTHING;
  let answer: SearchAnswer | undefined;
  let answered = '';
  let query = '';
  let refusal: string | undefined;
  let failed = false;
  let unfollow: (() => void) | undefined;
  /** The groups a person opened, and the members of each as last read. */
  const open = new Set<string>();
  let members: ReadonlyMap<string, readonly Row[]> = new Map();
  /** The revision that the list on screen is of: a cause linked after it moves no row. Zero until it is taken. */
  let asOf = 0;
  let since = 0;
  let settling: ReturnType<typeof setTimeout> | undefined;

  /** The person acts, so the list may fold anew: it is asked for as it is, and then stays. */
  function renew(): void {
    asOf = 0;
    since = Date.now();
    clearTimeout(settling);
    settling = setTimeout(() => {
      asOf ||= answer?.revision ?? 0;
    }, FOLDS_FOR_MS);
  }
  /** What each row was made from and as, by its id, and by its place under a group. */

  let made = new Map<
    string,
    { readonly said: string; readonly fixes: Fixes | undefined; readonly condition: Condition }
  >();

  function conditionOf(
    row: Row,
    next: typeof made,
    several: boolean,
    level = 0,
    inList?: number,
  ): Condition {
    const member = level > 0;
    const name = sourceNameOf(host, row);
    const { plugin = '', connection: key = '' } = row.subject;
    const connection = several && key !== '' ? host.nameOfConnection(plugin, key) : undefined;
    const opened = level < 2 && row.group !== undefined && open.has(row.group);
    const said = JSON.stringify([
      row.severity,
      row.label,
      row.title,
      name,
      row.targetName,
      row.state,
      row.stale,
      row.subject,
      row.source,
      row.key,
      row.group,
      row.members,
      row.typeName,
      row.labels?.owner,
      opened,
      connection,
      row.fixable,
      row.under,
      row.underWorst,
      row.cause,
      row.thing,
      row.snoozedUntil,
      inList,
      opened && !members.has(row.group ?? ''),
    ]);
    const fixes =
      row.source === 'alerts' && row.key.startsWith('alert:')
        ? host.offered().get(row.key.slice('alert:'.length))
        : undefined;
    const id = member ? `member:${String(level)}:${row.id}` : row.id;
    const held = made.get(id);
    if (held?.said === said && sameFixes(held.fixes, fixes)) {
      next.set(id, held);
      return held.condition;
    }

    const fresh = conditionOfRow(row, name, fixes, opened, connection);
    const one =
      opened && fresh.group !== undefined && !members.has(fresh.group.id)
        ? { ...fresh, group: { ...fresh.group, loading: true } }
        : fresh;
    const placed = member ? { ...one, member, ...(level > 1 ? { deep: true } : {}) } : one;
    const condition = inList === undefined ? placed : { ...placed, inList };
    next.set(id, { said, fixes, condition });
    return condition;
  }

  const unchanged = <T>(
    before: readonly T[],
    after: readonly T[],
    same: (a: T, b: T) => boolean,
  ): readonly T[] =>
    before.length === after.length && before.every((item, index) => same(item, after[index]))
      ? before
      : after;
  const sameRow = (a: Condition, b: Condition): boolean => a === b;
  const sameFacet = (a: FacetCount, b: FacetCount): boolean =>
    a.value === b.value && a.count === b.count;

  /** What stands where the list says there is no problem, while that is not known: of a connection that is being made, or that the checks have not first answered for. */
  function checkingNow(): string | undefined {
    const waited = new Map<string, string | undefined>();
    for (const { plugin, connection } of [
      ...host.connecting(),
      ...(answer?.reads ?? []).filter((one) => !one.answered),
    ]) {
      waited.set(`${plugin}\n${connection}`, host.nameOfConnection(plugin, connection));
    }

    return waited.size > 0 || answer?.checking === true
      ? checkingLabel([...waited.values()])
      : undefined;
  }

  /**
   * A cause that came late draws nothing under it: its problems stay the rows they were. Its own row says how many of the list they are. A cause that is a problem is named by its id,
   * another by its words, and none is said where two rows of the list read the same.
   */
  function countInList(rows: readonly Row[]): ReadonlyMap<Row, number> {
    const byId = new Map<string, number>();
    const byWords = new Map<string, number>();
    for (const { cause, members: count = 1 } of rows) {
      if (!cause || cause.probable === true) {
        continue;
      }

      const into = cause.id === undefined || cause.id === '' ? byWords : byId;
      const key = into === byId ? (cause.id ?? '') : `${cause.label}\n${cause.name}`;
      into.set(key, (into.get(key) ?? 0) + count);
    }

    const found = new Map<Row, number>();
    if (byId.size === 0 && byWords.size === 0) {
      return found;
    }

    const heads = new Map<string, Row | undefined>();
    for (const row of rows) {
      if (row.group !== undefined) {
        continue;
      }

      const count = byId.get(row.id);
      if (count !== undefined) {
        found.set(row, count);
      } else if (row.thing !== undefined) {
        const key = `${row.label}\n${row.targetName}`;
        heads.set(key, heads.has(key) ? undefined : row);
      }
    }

    for (const [key, head] of heads) {
      const count = byWords.get(key);
      if (head !== undefined && count !== undefined) {
        found.set(head, count);
      }
    }

    return found;
  }

  /** Makes the snapshot again from the last answer, and tells the listeners when it says another thing. */
  function show(): void {
    const next: typeof made = new Map();
    // A row says its connection when there is another to mistake it for: among the rows, those that could not be evaluated too, and what the checks read, so that the names stay when one of two fails.
    const known = new Set((answer?.reads ?? []).map((one) => `${one.plugin}\n${one.connection}`));
    for (const {
      subject: { plugin = '', connection = '' },
    } of answer?.rows ?? []) {
      if (connection !== '') {
        known.add(`${plugin}\n${connection}`);
      }
    }

    const several = known.size > 1;
    // A folded row carries the id of one of its members: it is no row of that problem.
    const rowsOfTheirOwn = new Set(
      (answer?.rows ?? []).flatMap((row) => (row.members === undefined ? [row.id] : [])),
    );
    const inList = countInList(answer?.rows ?? []);
    const rows: Condition[] = [];
    const unsure: Condition[] = [];
    for (const row of answer?.rows ?? []) {
      const doubted = isUnsure(row);
      const into = doubted ? unsure : rows;
      const condition = conditionOf(row, next, several, 0, inList.get(row));
      into.push(condition);
      list(condition, into, doubted, 1);
    }

    /** Puts the members of an opened row under it: those that stand where their row does. */
    function list(of: Condition, into: Condition[], doubted: boolean, level: number): void {
      if (of.group?.open !== true) {
        return;
      }

      for (const one of members.get(of.group.id) ?? []) {
        // Under a cause all stand where the head counts them, those that are not confirmed too. A problem that is still a row of its own is not listed again.
        if ((of.group.under === true || isUnsure(one) === doubted) && !rowsOfTheirOwn.has(one.id)) {
          const member = conditionOf(one, next, several, level);
          into.push(member);
          list(member, into, doubted, level + 1);
        }
      }
    }

    made = next;
    const after: ProblemsSnapshot = {
      rows: unchanged(snapshot.rows, rows, sameRow),
      unsure: unchanged(snapshot.unsure, unsure, sameRow),
      total: answer?.total ?? 0,
      unsureTotal: answer?.unsure ?? 0,
      leftOut: answer?.leftOut ?? 0,
      under: answer?.underTotal ?? 0,
      notRead: unchanged(
        snapshot.notRead,
        (answer?.causesNotRead ?? []).map(
          (one) =>
            `Causes not read: ${String(one.problems)} ${one.problems === 1 ? 'problem' : 'problems'}, ${one.reason}`,
        ),
        (a, b) => a === b,
      ),
      severities: unchanged(snapshot.severities, answer?.facets.severity ?? [], sameFacet),
      categories: unchanged(snapshot.categories, answer?.facets.category ?? [], sameFacet),
      query,
      answered,
      refusal,
      failed,
      loaded: snapshot.loaded || answer !== undefined,
      checking: checkingNow(),
      putAway: answer?.putAway ?? 0,
      open: answer?.open ?? 0,
      openUnder: answer?.openUnder ?? 0,
      notes: answer?.notes ?? 0,
      off: unchanged(
        snapshot.off,
        (answer?.reads ?? [])
          .filter((one) => one.off === true)
          .map((one) => `${one.plugin}\n${one.connection}`),
        (a, b) => a === b,
      ),
    };
    if (
      (Object.keys(after) as Array<keyof ProblemsSnapshot>).every(
        (member) => after[member] === snapshot[member],
      )
    ) {
      return;
    }

    snapshot = after;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  }

  const read = reading(
    async (current) => {
      if (listeners.size === 0 || host.api === undefined) {
        return;
      }

      const asked = query;
      const { api } = host;
      const sent = asked === '' ? UNSEARCHED : asked;
      try {
        const as = asOf === 0 ? {} : { asOf };
        const found = await api.search(
          JSON.stringify({ query: sent, limit: PAGE, fold: true, causes: true, ...as }),
        );
        // An answer to another search than the one now asked for is not shown, nor one that came too late.
        if (asked !== query || found === null || !current()) {
          return;
        }

        const openedIn = (rows: readonly Row[]): string[] =>
          rows.flatMap((row) =>
            row.group !== undefined && open.has(row.group) ? [row.group] : [],
          );
        const listed = new Map<string, readonly Row[]>();
        // The members of the opened rows of the list, then of the opened rows among those: under a head a folded row opens once more.
        for (
          let opened = openedIn(found.rows), level = 0;
          opened.length > 0 && level < 2;
          level += 1
        ) {
          const read = await Promise.all(
            [...new Set(opened)].map(
              async (group) =>
                [
                  group,
                  (
                    await api.search(
                      JSON.stringify({
                        query: sent,
                        limit: PAGE,
                        group,
                        fold: true,
                        causes: true,
                        ...as,
                      }),
                    )
                  )?.rows ?? [],
                ] as const,
            ),
          );
          if (asked !== query || !current()) {
            return;
          }

          for (const [group, rows] of read) {
            listed.set(group, rows);
          }

          opened = openedIn(read.flatMap(([, rows]) => rows)).filter((group) => !listed.has(group));
        }

        members = listed;
        // The first answer that says all causes are read is what the list on screen is of.
        if (
          asOf === 0 &&
          ((found.causesNotRead?.length ?? 0) === 0 || Date.now() - since >= FOLDS_FOR_MS)
        ) {
          asOf = found.revision;
        }

        answer = found;
        answered = asked;
        refusal = undefined;
        failed = false;
        // Of a list that nobody looks at any more, the tab has asked for itself since.
        if (listeners.size > 0) {
          host.counted(found);
        }
      } catch (error) {
        if (asked !== query || !current()) {
          return;
        }

        const envelope = parseAppError(error);
        // The host refuses a search it cannot read, in its own words; anything else is a list that was not read.
        if (envelope.status !== 400 || asked === '') {
          throw error;
        }

        refusal = envelope.detail;
        host.recount();
      }

      show();
    },
    () => {
      failed = true;
      host.recount();
      show();
    },
  );

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (unfollow === undefined) {
        renew();
        unfollow = host.follow(
          () => {
            void read();
          },
          show,
          () => answer !== undefined && refusal === undefined && !failed,
        );
        // What was offered and named while nobody looked, and then what the host says now.
        show();
        void read();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          unfollow?.();
          unfollow = undefined;
          clearTimeout(settling);
        }
      };
    },
    search: (text) => {
      if (text === query) {
        return;
      }

      query = text;
      refusal = undefined;
      renew();
      show();
      void read();
    },
    retry: () => {
      void read();
    },
    showUnder: (group) => {
      // A head that a late cause put there draws no count yet: the person asks, so the list folds anew.
      if (!(answer?.rows ?? []).some((row) => row.group === group)) {
        // A search can keep out all that is under it: it goes, as there is nothing to open beside it.
        query = '';
        refusal = undefined;
        renew();
      }

      open.add(group);
      show();
      void read();
    },
    toggle: (group) => {
      if (!open.delete(group)) {
        open.add(group);
      }

      show();
      void read();
    },
  };
}
