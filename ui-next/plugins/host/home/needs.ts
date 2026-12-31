import type { IdentityRef } from '@omniviewdev/kit';
import { hasRun } from '../../../shell/activity/unseen';
import { isOpenFailure, nameOf } from '../../../shell/activity/model';
import { isMember } from '../../../shell/activity/notice/model';
import { isCredentialRefusal } from '../../../shell/connections/words';
import { needingWords } from '../../../shell/credentials-page/core/attention';
import { PAGE, TARGET_MISMATCH } from '../../../shell/credentials-page/core/words';
import type { RailBadge } from '../../../shell/hostPages';
import type { HostConnection } from '../../../shell/connections/types';
import type { SaidAsk } from '../../../shell/organization/types';
import type { Operation, Operations } from '../../../shell/panel/operations/types';
import { canRetry, failureWords } from '../../loader/failure';
import type { PluginEntry } from '../../loader/pluginStore';
import { asOfWords } from './asOf';
import type { HomeConnectionRow } from './Home';
import { homeIdOf } from './homeModel';
import { isAway, type Away, type Mark } from './putAway';

// What waits for a person, over all apps: a line for each, with the one press that solves it. All of it is made of what the window holds already, and nothing is asked of the host for it. What the host still tries by itself is none of it.

export type NeedAct =
  | { readonly do: 'answer' | 'look'; readonly run: string }
  | { readonly do: 'review' | 'start'; readonly plugin: string; readonly key: string }
  | { readonly do: 'credentials' }
  | { readonly do: 'load' | 'app' | 'settings'; readonly plugin: string }
  | { readonly do: 'confirm'; readonly noted: number };

export type Need = {
  /** The same for as long as it waits for the same. */
  readonly id: string;
  /** What waits: the connection by its name, where it is of one. */
  readonly text: string;
  /** What is wrong, and where. */
  readonly detail?: string | undefined;
  /** Why, in the words of the plugin or the host. */
  readonly why?: string | undefined;
  /** The connection, where it is of one alone. */
  readonly identity?: IdentityRef | undefined;
  readonly verb: string;
  readonly act: NeedAct;
  /** What was pressed is under way: the line stays until that has ended. */
  readonly busy?: boolean | undefined;
  /** The rows of the connections that it is of. */
  readonly of?: readonly string[] | undefined;
  /** What the person puts away with the line (`putAway.ts`). Absent: its press is the way out. */
  readonly away?: readonly Mark[] | undefined;
  /** The failure that it is of, and when a start failed again while it was there. */
  readonly failure?: string | undefined;
  readonly again?: string | undefined;
};

const NO_RUNS: readonly Operation[] = [];

/** Whether a run of a person has a question, or ended badly and nobody looked at it. An agent's or a plugin's own work is theirs, but for its question. */
const waits = (row: Operation): boolean =>
  row.active
    ? row.asks === true
    : isOpenFailure(row) &&
      row.unread !== undefined &&
      !row.own &&
      (row.actorLabel === undefined || row.actorLabel === 'You') &&
      hasRun(row);

/** Reads the runs that wait for the person: the same list for as long as they are the same. */
export function waitingRuns(
  operations: Pick<Operations, 'getSnapshot'> | undefined,
): () => readonly Operation[] {
  let read: readonly Operation[] = NO_RUNS;
  let found: readonly Operation[] = NO_RUNS;
  return () => {
    const rows = operations?.getSnapshot().rows ?? NO_RUNS;
    if (rows !== read) {
      read = rows;
      const batches = new Set(
        rows.flatMap(({ id, batch }) => (batch?.kind === 'parent' ? [id] : [])),
      );
      // A member of a batch is told with it, unless it went on after it.
      const next = rows.filter(
        (row) =>
          waits(row) &&
          !(isMember(row) && row.batch?.kind === 'child' && batches.has(row.batch.parentId)),
      );
      if (next.length !== found.length || next.some((row, at) => row !== found[at])) {
        found = next;
      }
    }

    return found;
  };
}

const beside = (...said: ReadonlyArray<string | undefined>): string | undefined =>
  said.filter(Boolean).join(' · ') || undefined;

/** So many names, and how many more. */
const NAMES = 2;
const namesOf = (rows: readonly HomeConnectionRow[]): string =>
  rows.length > NAMES + 1
    ? `${rows
        .slice(0, NAMES)
        .map(({ name }) => name)
        .join(', ')} and ${String(rows.length - NAMES)} more`
    : rows.map(({ name }) => name).join(', ');

/** What was lost of what the person organized, and what their word does. */
function askNeed({ state, asOf, noted }: SaidAsk, now: Date): Need {
  const when = asOfWords(asOf, now);
  const [text, verb] =
    state === 'recovered'
      ? [
          when === undefined
            ? 'What you organized comes from an older copy. Later changes are lost.'
            : `What you organized comes from a copy of ${when}. Later changes are lost.`,
          'Keep this copy',
        ]
      : [
          state === 'lost'
            ? 'What you organized could not be read. The damaged file is kept.'
            : 'What you organized in the other channel was not copied to this one.',
          'Dismiss',
        ];
  return { id: `ask:${String(noted)}`, text, verb, act: { do: 'confirm', noted } };
}

function runNeed(row: Operation, now: Date): Need {
  const ended =
    row.endedAt === undefined ? undefined : asOfWords(new Date(row.endedAt).toISOString(), now);
  const place = row.target ?? row.source.name;
  return row.active
    ? {
        id: `question:${row.id}`,
        text: `${nameOf(row)} asks a question`,
        detail: place,
        verb: 'Answer',
        act: { do: 'answer', run: row.id },
        away: [{ of: `question:${row.id}`, as: String(row.turn ?? 0) }],
      }
    : {
        id: `run:${row.id}`,
        text:
          row.state === 'failed'
            ? `${nameOf(row)} failed`
            : `Nobody knows how ${nameOf(row)} ended`,
        detail: beside(place, ended),
        verb: 'Open',
        act: { do: 'look', run: row.id },
        away: [{ of: `run:${row.id}`, as: row.attempt?.id ?? row.id }],
      };
}

/** Whether a start of it failed, which the host does not repeat. One that it lost since (`since`) it goes on asking, for as long as that takes. A person who disconnects it ends the failure too. */
const isLeft = ({ state, since, unanswered }: HostConnection): boolean =>
  (state === 'forbidden' ||
    state === 'certificate' ||
    state === 'unreachable' ||
    state === 'failed') &&
  since === undefined &&
  unanswered !== true;

export type NeedFacts = {
  readonly asks: readonly SaidAsk[];
  readonly entries: readonly PluginEntry[];
  readonly connections: readonly HostConnection[];
  /** The rows of Home, by which a connection is called. */
  readonly rows: ReadonlyMap<string, HomeConnectionRow>;
  readonly runs: readonly Operation[];
  /** What the Credentials page counts that needs a person: the store itself, a credential, a lease. */
  readonly credentials?: RailBadge | undefined;
  /** What the window cannot do is not offered. */
  readonly canLoad: boolean;
  readonly canOpen: boolean;
  readonly canSet: boolean;
  /** What the person put away. */
  readonly away?: Away | undefined;
};

/** What a failure of a connection is known by. */
const causeOf = (id: string, { state, failure, since, code, reason }: HostConnection): Mark => ({
  of: `failed:${id}`,
  as: JSON.stringify([state, code, failure ?? since ?? reason]),
});

const LOAD = 'load:';
/** What is put away of a plugin that did not load. Each window loads it for itself. */
const loadOf = (plugin: string): Mark => ({ of: `${LOAD}${plugin}`, as: '', here: true });

/** Whether a plugin starts again, by itself or for the person: it is not failed for now. */
const startsAgain = (entry: PluginEntry): boolean =>
  entry.phase === 'loading' ||
  (entry.phase === 'failed' &&
    entry.failure.kind === 'unloaded' &&
    entry.failure.cause === 'reloaded');

/** Whether a mark of a plugin that did not load is over: one that loads, or is there, did not fail. When it does so next, that is new. */
export function loadedIn(entries: readonly PluginEntry[]): (of: string) => boolean {
  const failed = new Set(
    entries.flatMap((entry) =>
      entry.phase === 'failed' && !startsAgain(entry) ? [loadOf(entry.id).of] : [],
    ),
  );
  return (of) => of.startsWith(LOAD) && !failed.has(of);
}

/** Whether what a mark is of may still be there: of a connection whose app did not say its connections nobody knows. */
export function stillThere({
  entries,
  connections,
  runs,
  read,
}: Pick<NeedFacts, 'entries' | 'connections' | 'runs'> & { readonly read: ReadonlySet<string> }): (
  of: string,
) => boolean {
  const there = new Set([
    ...connections.flatMap(({ plugin, key }) => {
      const id = homeIdOf(plugin, key);
      return [`failed:${id}`, `moved:${id}`];
    }),
    ...runs.flatMap(({ id }) => [`question:${id}`, `run:${id}`]),
  ]);
  const unread = entries
    .filter(({ id }) => !read.has(id))
    .flatMap(({ id }) => {
      const start = JSON.stringify([id]).slice(0, -1);
      return [`failed:${start},`, `moved:${start},`];
    });
  return (of) => there.has(of) || unread.some((start) => of.startsWith(start));
}

/** What can solve it: trying again, but for a certificate or a right, which is set where the app has its connections, or its settings. */
function solving(
  { plugin, key, state }: HostConnection,
  row: HomeConnectionRow,
  entry: PluginEntry | undefined,
  canSet: boolean,
): Pick<Need, 'verb' | 'act'> {
  if (state === 'certificate' || state === 'forbidden') {
    if (entry?.phase === 'ready' && entry.contribution.landing !== undefined) {
      return { verb: 'Review', act: { do: 'app', plugin } };
    }

    if (canSet) {
      return { verb: 'Settings', act: { do: 'settings', plugin } };
    }
  }

  return { verb: row.signIn ?? 'Retry', act: { do: 'start', plugin, key } };
}

const NONE: readonly Need[] = [];
const NOTHING: Away = new Map();

/** All that waits, in the order of `20-DESIGN.md` C7.7. `before` is what it was: a line whose press is under way stays, and the answer is `before` itself where it says the same. */
export function needsOf(
  {
    asks,
    entries,
    connections,
    rows,
    runs,
    credentials,
    canLoad,
    canOpen,
    canSet,
    away = NOTHING,
  }: NeedFacts,
  before: readonly Need[] = NONE,
  now = new Date(),
): readonly Need[] {
  const held = new Map(before.map((need) => [need.id, need]));
  const byId = new Map(entries.map((entry) => [entry.id, entry]));
  const moved: Need[] = [];
  const failed: Need[] = [];
  type Waiting = {
    readonly row: HomeConnectionRow;
    readonly cause: Mark;
    readonly failure?: string | undefined;
    readonly busy?: boolean;
  };
  const refused: Waiting[] = [];
  /** Those that wait for a sign-in, and those among them that sign in now, by their app. */
  const signIns = new Map<string, Waiting[]>();
  const signsIn = (plugin: string, one: Waiting): void => {
    signIns.set(plugin, [...(signIns.get(plugin) ?? []), one]);
  };

  /** When a start failed again while its line was there. */
  const againOf = (line: string, failure: string | undefined): string | undefined => {
    const was = held.get(line);
    return was === undefined || was.failure === failure ? was?.again : now.toISOString();
  };

  const saidAgain = (again: string | undefined): string | undefined =>
    again === undefined ? undefined : `Failed again ${asOfWords(again, now) ?? ''}`.trim();
  for (const connection of connections) {
    const { plugin, key, state, failure } = connection;
    const id = homeIdOf(plugin, key);
    const row = rows.get(id);
    if (row === undefined || row.closed === true) {
      continue;
    }

    const cause = causeOf(id, connection);
    if (connection.moved !== undefined) {
      const mark: Mark = { of: `moved:${id}`, as: connection.moved };
      if (!isAway(away, mark)) {
        moved.push({
          id: `moved:${id}`,
          text: row.name,
          detail: beside('Reaches another system now', row.app),
          identity: row.identity,
          verb: 'Review',
          act: { do: 'review', plugin, key },
          of: [id],
          away: [mark],
        });
      }
    } else if (state === 'connecting' || connection.busy !== undefined) {
      const line = held.get(`failed:${id}`);
      if (line !== undefined) {
        failed.push({ ...line, busy: true });
      } else if (held.get(`sign-in:${plugin}`)?.of?.includes(id) === true) {
        signsIn(plugin, {
          row,
          cause,
          failure: held.get(`sign-in:${plugin}`)?.failure,
          busy: true,
        });
      }
    } else if (isAway(away, cause)) {
      continue;
    } else if (isCredentialRefusal(connection.code)) {
      refused.push({ row, cause });
    } else if (state === 'unauthorized') {
      signsIn(plugin, { row, cause, failure });
    } else if (isLeft(connection)) {
      const again = againOf(`failed:${id}`, failure);
      failed.push({
        id: `failed:${id}`,
        text: row.name,
        detail: beside(saidAgain(again), row.word, row.app),
        why: row.reason,
        identity: row.identity,
        ...solving(connection, row, byId.get(plugin), canSet),
        of: [id],
        away: [cause],
        failure,
        again,
      });
    }
  }

  // The page counts a connection whose credential was approved for another server, which has its own line here.
  const stored =
    (credentials?.count ?? 0) - connections.filter(({ code }) => code === TARGET_MISMATCH).length;
  const loads = entries.flatMap((entry): Need[] => {
    const id = `load:${entry.id}`;
    const was = held.get(id);
    if (entry.phase === 'ready' || !canLoad) {
      return [];
    }

    if (entry.phase === 'loading' || startsAgain(entry)) {
      return was === undefined || isAway(away, loadOf(entry.id)) ? [] : [{ ...was, busy: true }];
    }

    const again = was?.busy === true ? now.toISOString() : was?.again;
    return canRetry(entry.failure) && !isAway(away, loadOf(entry.id))
      ? [
          {
            id,
            text: `${entry.name} ${failureWords(entry.failure).label}`,
            detail: saidAgain(again),
            verb: 'Retry',
            act: { do: 'load', plugin: entry.id },
            away: [loadOf(entry.id)],
            again,
          },
        ]
      : [];
  });
  const told = runs
    .map((row) => runNeed(row, now))
    .filter((need) => !need.away?.some((one) => isAway(away, one)));
  const next: readonly Need[] = [
    ...told.filter((need) => need.act.do === 'answer'),
    ...moved,
    ...[...signIns].map(([plugin, some]): Need => {
      const [first] = some;
      const id = `sign-in:${plugin}`;
      const isOne = some.length === 1;
      // The press is of the first: only of that one it is known that it failed again.
      const again = held.get(id)?.of?.[0] === first.row.id ? againOf(id, first.failure) : undefined;
      return {
        id,
        text: namesOf(some.map(({ row }) => row)),
        detail: beside(saidAgain(again), 'Needs sign-in', first.row.app),
        why: isOne ? first.row.reason : undefined,
        identity: isOne ? first.row.identity : undefined,
        verb: 'Sign in',
        // The host brings back the others that use the same sign-in, and says nobody which those are: the line goes on with the rest.
        act: { do: 'start', plugin, key: first.row.key },
        of: some.map(({ row }) => row.id),
        away: some.map(({ cause }) => cause),
        failure: first.failure,
        again,
        ...(some.some(({ busy }) => busy) ? { busy: true } : {}),
      };
    }),
    ...failed,
    ...told.filter((need) => need.act.do === 'look' && canOpen),
    ...(refused.length === 0 || !canOpen
      ? []
      : [
          {
            id: 'credentials',
            text: namesOf(refused.map(({ row }) => row)),
            detail: 'A credential needs you',
            why: refused.length === 1 ? refused[0].row.reason : undefined,
            identity: refused.length === 1 ? refused[0].row.identity : undefined,
            verb: 'Open Credentials',
            act: { do: 'credentials' },
            of: refused.map(({ row }) => row.id),
            away: refused.map(({ cause }) => cause),
          } satisfies Need,
        ]),
    ...(stored > 0 && canOpen
      ? [
          {
            id: 'credential-store',
            text: PAGE.title,
            detail: needingWords(stored),
            verb: 'Open Credentials',
            act: { do: 'credentials' },
          } satisfies Need,
        ]
      : []),
    ...loads,
    ...asks.map((ask) => askNeed(ask, now)),
  ];
  return JSON.stringify(next) === JSON.stringify(before) ? before : next;
}

/** What became of what waits no longer. It is done only where what the window holds says so: a host that starts again forgets its failures, and nobody solved them. */
export function endOf(
  { act, of }: Need,
  {
    entries,
    rows,
    runs,
    read,
    isSaid,
  }: Pick<NeedFacts, 'entries' | 'rows' | 'runs'> & {
    /** The apps that said their connections. */
    readonly read: ReadonlySet<string>;
    /** The host says what the person organized. */
    readonly isSaid: boolean;
  },
): string {
  if (act.do === 'confirm') {
    return isSaid ? 'Done' : UNKNOWN_END;
  }

  if (act.do === 'load') {
    const entry = entries.find(({ id }) => id === act.plugin);
    return entry === undefined ? 'Gone' : entry.phase === 'ready' ? 'Done' : 'Not loaded';
  }

  if (act.do === 'answer' || act.do === 'look') {
    const run = runs.find(({ id }) => id === act.run);
    return run === undefined ? 'Gone' : act.do === 'look' && run.active ? 'Runs again' : 'Done';
  }

  const those = (of ?? []).map((id) => rows.get(id));
  const there = those.filter((row) => row !== undefined);
  if (there.length === 0) {
    const [first = '[]'] = of ?? [];
    const [plugin] = JSON.parse(first) as readonly string[];
    return read.has(plugin) || !entries.some(({ id }) => id === plugin) ? 'Gone' : UNKNOWN_END;
  }

  const open = there.find((row) => row.role !== 'healthy' || row.closed === true);
  return open === undefined ? 'Done' : open.word;
}

const UNKNOWN_END = 'Not known now';
