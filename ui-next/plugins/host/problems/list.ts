import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { Row, SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { HOST_SOURCE } from '../../../shell/panel/activity';
import { badgeOf, NOTHING, sameFixes, UNSEARCHED } from '../../../shell/panel/problems/model';
import type { Condition, FacetCount, FindingRef, Fixes, Problems, ProblemsSnapshot, Severity } from '../../../shell/panel/problems/types';
import type { Subject } from '../../../shell/panel/subject';
import { FINDING_KEY } from '../checks/words';
import { reading } from './reading';
import type { HostProblems } from './store';

// The window's view of the host's list of problems. The host keeps, orders, counts and searches the list; the window reads one page of it again when the host says it may be another, one read at a time, while the
// tool is on screen, and keeps each row's object while the row says the same.

/** The most rows read at once: the host's own largest page. */
const PAGE = 500;

function subjectOf({ subject }: Row): Subject | undefined {
  const { kind, plugin = '', connection = '', page = '', reference } = subject;
  switch (kind) {
    case 'plugin':
      return { kind, plugin };
    case 'connection':
      return { kind, plugin, connection };
    case 'page':
      return { kind: 'host', page };
    case 'resource':
      return reference === undefined || reference === null ? { kind: 'connection', plugin, connection } : { kind, plugin, connection, address: { ...reference.address, scope: reference.address.scope ?? [] } };
    case undefined:
    default:
      return undefined;
  }
}

/** The finding a row of the checks is of. The other rows of the checks say what was not checked. */
function findingOf({ source, key, subject: { plugin = '', connection = '' } }: Row): FindingRef | undefined {
  return source === 'checks' && key.startsWith(FINDING_KEY) ? { plugin, connection, id: key.slice(FINDING_KEY.length) } : undefined;
}

const STATES: Readonly<Record<string, Condition['state']>> = { resolving: 'resolving', suppressed: 'suppressed', snoozed: 'snoozed' };

export function createProblemsList(host: HostProblems): Problems {
  const listeners = new Set<() => void>();
  let snapshot: ProblemsSnapshot = NOTHING;
  let answer: SearchAnswer | undefined;
  let answered = '';
  let query = '';
  let refusal: string | undefined;
  let failed = false;
  let unfollow: (() => void) | undefined;
  /** What each row was made from and as, by its id. */
  let made = new Map<string, { readonly said: string; readonly fixes: Fixes | undefined; readonly condition: Condition }>();

  function nameOf(row: Row, plugin: string): string {
    if (plugin === '') {
      return row.sourceName ?? host.nameOfPlugin('');
    }

    // A plugin that the window does not list is named by what the host says of it.
    const listed = host.nameOfPlugin(plugin);
    if (listed !== plugin) {
      return listed;
    }

    return row.sourceName === undefined || row.sourceName === '' ? plugin : row.sourceName;
  }

  function conditionOf(row: Row, next: typeof made): Condition {
    const plugin = row.subject.plugin ?? '';
    const name = nameOf(row, plugin);
    const said = JSON.stringify([row.severity, row.label, row.title, name, row.targetName, row.state, row.subject, row.source, row.key, row.fixable]);
    const fixes = row.source === 'alerts' && row.key.startsWith('alert:') ? host.offered().get(row.key.slice('alert:'.length)) : undefined;
    const held = made.get(row.id);
    if (held?.said === said && sameFixes(held.fixes, fixes)) {
      next.set(row.id, held);
      return held.condition;
    }

    const finding = findingOf(row);
    const condition: Condition = {
      key: row.id,
      severity: row.severity as Severity,
      label: row.label === undefined || row.label === '' ? row.title : row.label,
      title: row.title,
      source: { id: plugin === '' ? HOST_SOURCE : plugin, name },
      target: row.targetName === undefined || row.targetName === '' ? undefined : row.targetName,
      subject: subjectOf(row),
      state: STATES[row.state],
      ...(fixes === undefined ? {} : { fixes }),
      ...(finding === undefined ? {} : { finding }),
      ...(row.fixable === true && finding !== undefined ? { fixable: true } : {}),
    };
    next.set(row.id, { said, fixes, condition });
    return condition;
  }

  const unchanged = <T>(before: readonly T[], after: readonly T[], same: (a: T, b: T) => boolean): readonly T[] =>
    before.length === after.length && before.every((item, index) => same(item, after[index])) ? before : after;
  const sameRow = (a: Condition, b: Condition): boolean => a === b;
  const sameFacet = (a: FacetCount, b: FacetCount): boolean => a.value === b.value && a.count === b.count;

  /** Makes the snapshot again from the last answer, and tells the listeners when it says another thing. */
  function show(): void {
    const next: typeof made = new Map();
    const rows: Condition[] = [];
    const unsure: Condition[] = [];
    for (const row of answer?.rows ?? []) {
      (row.stale === true || row.unknown === true ? unsure : rows).push(conditionOf(row, next));
    }

    made = next;
    const badge = badgeOf(answer?.badge ?? 0, answer?.warnings ?? 0);
    const after: ProblemsSnapshot = {
      rows: unchanged(snapshot.rows, rows, sameRow),
      unsure: unchanged(snapshot.unsure, unsure, sameRow),
      total: answer?.total ?? 0,
      unsureTotal: answer?.unsure ?? 0,
      leftOut: answer?.leftOut ?? 0,
      severities: unchanged(snapshot.severities, answer?.facets.severity ?? [], sameFacet),
      categories: unchanged(snapshot.categories, answer?.facets.category ?? [], sameFacet),
      query,
      answered,
      refusal,
      failed,
      loaded: snapshot.loaded || answer !== undefined,
      badge: JSON.stringify(badge) === JSON.stringify(snapshot.badge) ? snapshot.badge : badge,
    };
    if ((Object.keys(after) as Array<keyof ProblemsSnapshot>).every((member) => after[member] === snapshot[member])) {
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
      try {
        const found = await host.api.search(JSON.stringify({ query: asked === '' ? UNSEARCHED : asked, limit: PAGE }));
        // An answer to another search than the one now asked for is not shown, nor one that came too late.
        if (asked !== query || found === null || !current()) {
          return;
        }

        answer = found;
        answered = asked;
        refusal = undefined;
        failed = false;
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
      }

      show();
    },
    () => {
      failed = true;
      show();
    },
  );

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (unfollow === undefined) {
        unfollow = host.follow(() => {
          void read();
        }, show);
        // What was offered and named while nobody looked, and then what the host says now.
        show();
        void read();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          unfollow?.();
          unfollow = undefined;
        }
      };
    },
    search: (text) => {
      if (text === query) {
        return;
      }

      query = text;
      refusal = undefined;
      show();
      void read();
    },
    retry: () => {
      void read();
    },
  };
}
