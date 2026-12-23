import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { Row, SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { HOST_SOURCE } from '../../../shell/panel/activity';
import { badgeOf, NOTHING, sameFixes, type Condition, type FacetCount, type Fixes, type Problems, type ProblemsSnapshot, type Severity } from '../../../shell/panel/problems';
import type { Subject } from '../../../shell/panel/subject';
import type { ProblemsApi } from './api';

// The window's view of the host's list of problems. The host keeps, orders, counts and searches the list; the window reads one page of it again when the host says it may be another, one read at a time, and keeps
// each row's object while the row says the same. What only the window knows (a plugin whose interface did not load, the activity service it cannot observe, extensions it refused) it publishes to the host, which
// lists it with the rest.

/** The sources a window may publish. */
export type WindowSource = 'plugins' | 'activity' | 'extensions';

/** One row a window says, before the host lists it. */
export type Published = {
  readonly key: string;
  readonly severity: Severity;
  readonly label: string;
  readonly title: string;
  readonly source: { readonly id: string; readonly name: string };
  readonly target: string | undefined;
  readonly subject: Subject | undefined;
};

export type HostProblems = Problems & {
  /** Reads the list and follows its changes until the function it answers is called. */
  readonly attach: () => () => void;
  /** Replaces what this window says of one of its sources. */
  readonly publish: (source: WindowSource, rows: readonly Published[]) => void;
  /** The commands offered for firing alerts, by the id of each alert's record. */
  readonly fixes: (byRecord: ReadonlyMap<string, Fixes>) => void;
  /** A plugin's name changed: the rows that name one are made again. */
  readonly renamed: () => void;
};

/** The most rows read at once: the host's own largest page. */
const PAGE = 500;
/** What is listed while nothing is searched: what a person silenced or snoozed is found by searching for it. */
const UNSEARCHED = '-is:snoozed -is:suppressed';
/** The bounds in bytes of what a window publishes, which the host would else refuse whole. */
const MAX = { rows: 500, key: 256, label: 256, title: 2048, name: 128 } as const;

const encoder = new TextEncoder();

/** The start of `text` that is at most `bytes` long. */
function within(text: string, bytes: number): string {
  // A unit of UTF-16 is at most three bytes of UTF-8.
  if (text.length * 3 <= bytes) {
    return text;
  }

  const room = new Uint8Array(bytes);
  return text.slice(0, encoder.encodeInto(text, room).read);
}

/** The body of one publication of a window. */
export function publication(source: WindowSource, rows: readonly Published[]): string {
  return JSON.stringify({
    source,
    rows: rows.slice(0, MAX.rows).map((row) => {
      const { subject } = row;
      return {
        key: within(row.key, MAX.key),
        severity: row.severity,
        label: within(row.label, MAX.label),
        title: within(row.title, MAX.title),
        sourceName: within(row.source.name, MAX.name),
        targetName: within(row.target ?? '', MAX.name),
        subject: subject === undefined || subject.kind === 'resource' ? {} : subject.kind === 'host' ? { kind: 'page', page: subject.page } : subject,
      };
    }),
    gone: [],
  });
}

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
    default:
      return undefined;
  }
}

const STATES: Readonly<Record<string, Condition['state']>> = { resolving: 'resolving', suppressed: 'suppressed', snoozed: 'snoozed' };

/** With no `api` the window has no problems service: nothing is read or told, and the tool says nothing. */
export function createHostProblems(api: ProblemsApi | undefined, nameOfPlugin: (plugin: string) => string): HostProblems {
  const listeners = new Set<() => void>();
  let snapshot: ProblemsSnapshot = NOTHING;
  let answer: SearchAnswer | undefined;
  let query = '';
  let refusal: string | undefined;
  let failed = false;
  let attached = false;
  let reading = false;
  let stale = false;
  let offered: ReadonlyMap<string, Fixes> = new Map();
  /** What each row was made from and as, by its id. */
  let made = new Map<string, { readonly said: string; readonly fixes: Fixes | undefined; readonly condition: Condition }>();

  function conditionOf(row: Row, next: typeof made): Condition {
    const plugin = row.subject.plugin ?? '';
    const name = plugin === '' ? row.sourceName ?? nameOfPlugin('') : nameOfPlugin(plugin);
    const said = JSON.stringify([row.severity, row.label, row.title, name, row.targetName, row.state, row.subject]);
    const fixes = row.source === 'alerts' && row.key.startsWith('alert:') ? offered.get(row.key.slice('alert:'.length)) : undefined;
    const held = made.get(row.id);
    if (held !== undefined && held.said === said && sameFixes(held.fixes, fixes)) {
      next.set(row.id, held);
      return held.condition;
    }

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
      severities: unchanged(snapshot.severities, answer?.facets.severity ?? [], sameFacet),
      categories: unchanged(snapshot.categories, answer?.facets.category ?? [], sameFacet),
      query,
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

  /** Reads until what is shown is of the latest change: one read at a time, however many changes arrive while it is out. */
  async function read(): Promise<void> {
    stale = true;
    if (reading || !attached || api === undefined) {
      return;
    }

    reading = true;
    while (stale && attached) {
      stale = false;
      const asked = query;
      try {
        const found = await api.search(JSON.stringify({ query: asked === '' ? UNSEARCHED : asked, limit: PAGE }));
        // An answer to another search than the one now asked for is not shown.
        if (asked !== query || found === null) {
          continue;
        }

        answer = found;
        refusal = undefined;
        failed = false;
      } catch (error) {
        if (asked !== query) {
          continue;
        }

        const envelope = parseAppError(error);
        // The host refuses a search it cannot read, in its own words; anything else is a list that was not read.
        if (envelope.status === 400 && asked !== '') {
          refusal = envelope.detail;
        } else {
          failed = true;
        }
      }

      show();
    }

    reading = false;
  }

  /** What each source of this window says, and whether it has been told. */
  const said = new Map<WindowSource, { latest: string; told: string | undefined; telling: boolean }>();

  async function tell(source: WindowSource): Promise<void> {
    const state = said.get(source);
    if (state === undefined || state.telling || !attached || api === undefined) {
      return;
    }

    state.telling = true;
    while (state.latest !== state.told && attached) {
      const body = state.latest;
      try {
        await api.publish(body);
        state.told = body;
      } catch (error) {
        // It is told again with the next change, of the list or of what the window says.
        console.error('[problems] could not publish what the window knows', error);
        break;
      }
    }

    state.telling = false;
  }

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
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
    attach: () => {
      attached = true;
      const stop = api?.onChange(() => {
        void read();
        for (const source of said.keys()) {
          void tell(source);
        }
      });
      void read();
      for (const source of said.keys()) {
        void tell(source);
      }

      return () => {
        attached = false;
        stop?.();
      };
    },
    publish: (source, rows) => {
      const latest = publication(source, rows);
      const state = said.get(source);
      if (state === undefined) {
        // A source that has nothing to say has nothing to take back.
        if (rows.length === 0) {
          return;
        }

        said.set(source, { latest, told: undefined, telling: false });
      } else {
        state.latest = latest;
      }

      void tell(source);
    },
    fixes: (byRecord) => {
      offered = byRecord;
      show();
    },
    renamed: () => {
      show();
    },
  };
}
