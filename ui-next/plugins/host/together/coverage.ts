import type { ListStanding } from '@omniviewdev/runtime/api';
import { refusedWords } from '../../../page/standing';
import type { StatusRole } from '@omniviewdev/kit';
import type { DataPhase } from '../../../../packages/omniviewdev-runtime/src/viewdata/state';
import type {
  UnionAnswer,
  UnionPart,
  UnionState,
} from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import type { Nouns } from './words';
import { counted } from './words';

// What a list over several connections says at its count: how many rows it has and of whom, and who gives none and why. That a connection gives no row reads as that it is well, so it is said there and nowhere farther away. Pure.

/** What the button beside a reason does, for the connection that it names; `why` opens all the reasons, and `again` opens the whole list again. */
export type Act = {
  readonly do: 'connect' | 'cancel' | 'signIn' | 'read' | 'open' | 'why' | 'again';
  readonly label: string;
  readonly connection?: string | undefined;
};

/** One connection of which something is to be said, or, without one, the list or its folder. */
export type Said = {
  readonly connection?: string | undefined;
  readonly name: string;
  /** What stands after its name in a list of several. */
  readonly words: string;
  /** What is said of its rows besides. */
  readonly note?: string | undefined;
  /** The whole sentence, where it is the only one. */
  readonly text: string;
  readonly mark?: StatusRole | undefined;
  readonly act?: Act | undefined;
  /** What can be done besides: both are behind Why then. */
  readonly other?: Act | undefined;
};

export type Coverage = {
  readonly count:
    | { readonly kind: 'none' }
    | {
        readonly kind: 'count';
        readonly rows: number;
        readonly one: string;
        readonly other: string;
        /** More are on their way, so it is no number of all. */
        readonly partial: boolean;
      };
  readonly say?:
    | {
        readonly text: string;
        readonly mark?: StatusRole | undefined;
        readonly act?: Act | undefined;
      }
    | undefined;
  /** Everything that there is to say, for `why` and for the tiles in the header. */
  readonly why: readonly Said[];
  /** Every row that there is is here: nothing was cut short, and none is on its way. */
  readonly complete: boolean;
  /** The rows that wait until the person asks for them. */
  readonly wait?: string | undefined;
  /** What stands in place of the rows where there are none. Absent: there are some. */
  readonly state?:
    | { readonly kind: 'loading' }
    | {
        readonly kind: 'empty';
        readonly title?: string | undefined;
        readonly hint?: string | undefined;
      }
    | undefined;
};

export type CoverageInput = {
  readonly parts: readonly UnionPart[];
  /** What the host says of the list as a whole. Absent: it has not answered. */
  readonly answer?: UnionAnswer | undefined;
  /** Where the list is in being read. */
  readonly phase: DataPhase;
  /** The list is of a folder, and that is gone though the host has no answer that says so. */
  readonly folder?: 'here' | 'gone' | undefined;
  /** The connections whose first rows wait, and how many. */
  readonly held: ReadonlyArray<{ readonly connection: string; readonly rows: number }>;
  /** Rows that are shown though the rest of their connection is still on its way, by connection. */
  readonly early?: ReadonlyMap<string, number> | undefined;
  /** The connections whose rows the plugin could not make, with why. */
  readonly broken: ReadonlyMap<string, string>;
  /** The name as the words say it, which have little room: `shortNames`. */
  readonly nameOf: (connection: string) => string;
  /** Why its last start failed, as Home says it. */
  readonly reasonOf?: ((connection: string) => string | undefined) | undefined;
  /** Those that a person asked to be tried again a moment ago. */
  readonly trying?: ReadonlySet<string> | undefined;
  readonly title: string;
  readonly nouns: Nouns;
  readonly reaches: Nouns;
  readonly clock: (time: string) => string;
  /** The name of the plugin. */
  readonly app: string;
};

const number = (value: number): string => value.toLocaleString('en-US');

type Group = 'whole' | 'missing' | 'old' | 'cut' | 'coming' | 'none' | 'hint';
type Sorted = { readonly group: Group; readonly said: Said } | undefined;

const folderSaid = (words: string, note?: string): Said => ({
  name: 'The folder',
  words,
  note,
  text: `The folder ${words}${note === undefined ? '' : `, ${note}`}`,
  mark: 'attention',
});

/** What the list says of itself where it ended, by the phase the host gives it. One that did not end has nothing to say here. No phase may be left out. */
const ENDED: Readonly<
  Record<DataPhase, { readonly words: string; readonly again: boolean } | undefined>
> = {
  idle: undefined,
  loading: undefined,
  ready: undefined,
  failed: { words: 'stopped, and is not kept current', again: true },
  unavailable: { words: 'cannot be read now', again: true },
  'not-found': { words: 'is no longer there', again: true },
  replaced: { words: 'was replaced, and is not kept current', again: true },
  denied: { words: 'may not be seen by you', again: false },
};

export const ends = (phase: DataPhase): boolean => ENDED[phase] !== undefined;

/** What each thing that the host says of the whole list means for the person. No field may be left out: one with nothing to say here says why. */
const OF_LIST: Readonly<
  Record<
    keyof UnionAnswer,
    (
      answer: UnionAnswer,
      reaches: Nouns,
      kept: boolean,
    ) => { readonly said: Said; readonly all: boolean } | undefined
  >
> = {
  // Each has words of its own (`OF_MEMBER`).
  members: () => undefined,
  // The header has the name.
  name: () => undefined,
  // The number in the menu of the folder is of the clusters of one app alone, so nothing is missing.
  others: () => undefined,
  // A connection whose rows were cut says so.
  maxRows: () => undefined,
  folderGone: ({ folderGone }, { other }, kept) =>
    folderGone === true
      ? {
          said: folderSaid('was deleted', kept ? `the list keeps its ${other}` : undefined),
          all: true,
        }
      : undefined,
  unnamed: ({ unnamed = 0 }) =>
    unnamed > 0
      ? { said: folderSaid(`has ${number(unnamed)} more that cannot be named now`), all: false }
      : undefined,
  unsure: ({ unsure }) =>
    unsure === true
      ? { said: folderSaid('may have more, its rule cannot be read now'), all: false }
      : undefined,
};

/** Of the host's codes the two that say that a login ended. */
const LOGIN = new Set(['UNAUTHORIZED', 'UNAUTHENTICATED']);

type Of = {
  readonly part: UnionPart;
  readonly input: CoverageInput;
  readonly name: string;
  readonly act: (what: Act['do'], label: string) => Act;
  readonly missing: (words: string, mark: StatusRole, button?: Act, text?: string) => Sorted;
  readonly coming: (words: string, text: string, button?: Act) => Sorted;
};

const reading = ({ name, coming }: Of): Sorted => coming('reading', `Reading ${name}…`);
const silent = ({ act, missing }: Of): Sorted =>
  missing('did not answer', 'error', act('read', 'Try again'));

/** All rows of one are here. One that was refused a part says that itself. */
const isWhole = ({ member, refused, whole }: UnionPart): boolean =>
  !refused && (whole === true || member.complete === true);

/** What each state of a connection says, and its button. No state may be left out. Nothing is said of one that is well. */
const OF_MEMBER: Readonly<Record<UnionState, (of: Of) => Sorted>> = {
  waiting: reading,
  reading,
  connecting: ({ name, act, coming }) =>
    coming('connecting…', `${name}: connecting…`, act('cancel', 'Stop')),
  notConnected: ({ part, input, act, missing }) => {
    const why = input.reasonOf?.(part.member.connection)?.replace(/\.$/, '');
    return missing(
      why ?? 'not connected',
      why === undefined ? 'attention' : 'error',
      act('connect', 'Connect'),
    );
  },
  needsSignIn: ({ act, missing }) =>
    missing('needs sign-in', 'attention', act('signIn', 'Sign in')),
  noAnswer: silent,
  failed: ({ act, missing }) => missing('could not be read', 'error', act('read', 'Try again')),
  denied: ({ input, missing }) => missing(`you may not list ${input.title} there`, 'error'),
  tooLarge: ({ name, act, missing }) => {
    const sorted = missing('too large for this list', 'attention', act('open', `Open ${name}`));
    return sorted && { ...sorted, said: { ...sorted.said, other: act('read', 'Try again') } };
  },
  moved: ({ input, act, missing }) =>
    missing(`leads to another ${input.reaches.one} now`, 'attention', act('open', 'Look')),
  accessLost: ({ part, name, act, missing }) =>
    missing(
      'your access ended',
      'error',
      LOGIN.has(part.member.code ?? '') ? act('signIn', 'Sign in') : act('read', 'Try again'),
      `your access to ${name} ended`,
    ),
  removed: ({ name, missing }) =>
    missing('was removed', 'attention', undefined, `${name} was removed`),
  pluginOff: ({ input, missing }) => missing(`the ${input.app} plugin is off`, 'attention'),
  overCount: ({ name, act, missing }) =>
    missing('one too many for a list', 'attention', act('open', `Open ${name}`)),
  kindNotServed: ({ part, input: { title }, name }) => ({
    group: 'none',
    said: {
      connection: part.member.connection,
      name,
      words: `has no ${title}`,
      text: `${name} has no ${title}`,
    },
  }),
  stale: (of) => {
    const { part, input, name, act } = of;
    const { member, records } = part;
    if (!part.arrived) {
      return reading(of);
    }

    const time = member.since === undefined ? undefined : input.clock(member.since);
    const large = member.code === 'RESOURCE_LIMIT';
    const words = large
      ? 'is too large to keep current'
      : `stopped answering${time === undefined ? '' : ` at ${time}`}`;
    const one = records.size === 1;
    const note = `its ${number(records.size)} ${one ? input.nouns.one : input.nouns.other} ${one ? 'is' : 'are'} from ${large ? (time ?? 'before') : 'then'}`;
    return {
      group: 'old',
      said: {
        connection: member.connection,
        name,
        words,
        note,
        text: `${name} ${words}, ${note}`,
        mark: 'attention',
        act: large ? undefined : act('read', 'Try again'),
      },
    };
  },
  ready: ({ part, input, name, act, coming }) => {
    const { member, arrived, arriving, records } = part;
    const { connection } = member;
    if (!arrived) {
      const how =
        arriving > 0 && member.rows >= arriving
          ? `: ${number(arriving)} of ${number(member.rows)}`
          : '…';
      return coming(`reading${how}`, `Reading ${name}${how}`);
    }

    // A right that is missing is not that there are too many: the rest is all that this person may list.
    const { refused } = part;
    const told =
      refused &&
      refusedWords(input.title, {
        refused: [{ ...refused, values: refused.values ?? [], more: refused.more ?? 0 }],
      });
    if (told) {
      const words = told.slice(0, 1).toLowerCase() + told.slice(1).replace(/\.$/, '');
      return {
        group: 'cut',
        said: { connection, name, words, text: `${name}: ${words}`, mark: 'attention' },
      };
    }

    // The host leaves the word out where they are not all.
    if (!isWhole(part)) {
      const words = `has more ${input.nouns.other} than the ${number(records.size)} here`;
      return {
        group: 'cut',
        said: {
          connection,
          name,
          words,
          text: `${name} ${words}`,
          mark: 'attention',
          act: act('open', `Open ${name}`),
        },
      };
    }

    const twin = member.maySameAs;
    const words = twin && `may be the same ${input.reaches.one} as ${input.nameOf(twin)}`;
    return words === undefined
      ? undefined
      : {
          group: 'hint',
          said: { connection, name, words, text: `${name} ${words}`, mark: 'info' },
        };
  },
};

function sayOf(part: UnionPart, input: CoverageInput): Sorted {
  const { connection, state } = part.member;
  const name = input.nameOf(connection);
  const missing: Of['missing'] = (
    words,
    mark,
    button,
    text = `${name} gives no rows: ${words}`,
  ) => ({ group: 'missing', said: { connection, name, words, text, mark, act: button } });
  const coming: Of['coming'] = (words, text, button) => ({
    group: 'coming',
    said: { connection, name, words, text, mark: 'progress', act: button },
  });
  const tried =
    input.trying?.has(connection) === true &&
    ['noAnswer', 'failed', 'stale', 'accessLost', 'tooLarge'].includes(state);
  return tried
    ? coming('trying again…', `Trying ${name} again…`)
    : input.broken.has(connection)
      ? missing('could not be read here', 'error')
      : OF_MEMBER[state]({
          part,
          input,
          name,
          missing,
          coming,
          act: (what, label) => ({ do: what, label, connection }),
        });
}

/** The one line about several: the worst that there is, and the way to the rest of it. */
function lineOf(
  groups: Readonly<Record<Group, readonly Said[]>>,
  parts: readonly UnionPart[],
  reaches: Nouns,
  title: string,
): Coverage['say'] {
  const { whole, missing, old, cut, coming, none, hint } = groups;
  const why: Act = { do: 'why', label: 'Why' };
  const names = (of: readonly Said[]): string =>
    [...new Set(of.map(({ name }) => name))].join(', ');
  const look = [...whole, ...missing, ...old, ...cut];
  const of = parts.filter(({ member }) =>
    coming.some(({ connection }) => connection === member.connection),
  );
  const here = of.reduce((sum, { arriving }) => sum + arriving, 0);
  const all = of.reduce((sum, { member }) => sum + member.rows, 0);
  const how = here > 0 && all >= here ? `: ${number(here)} of ${number(all)}` : '…';
  const onTheWay =
    coming.length > 1 ? `Reading ${counted(coming.length, reaches)}${how}` : coming[0]?.text;
  if (look.length > 0) {
    const [one] = look;
    const mark = look.some((each) => each.mark === 'error') ? 'error' : 'attention';
    const what = missing.length === look.length ? 'give no rows' : 'need a look';
    const text = look.length === 1 ? one.text : `${String(look.length)} ${what}: ${names(look)}`;
    // What is on its way beside it has its own word, and its own button behind Why.
    return {
      mark: look.length === 1 ? one.mark : mark,
      text: onTheWay === undefined ? text : `${text} · ${onTheWay}`,
      act: look.length === 1 && onTheWay === undefined && one.other === undefined ? one.act : why,
    };
  }

  if (onTheWay !== undefined) {
    return {
      mark: 'progress',
      text: onTheWay,
      act:
        coming.length === 1
          ? coming[0].act
          : coming.some(({ act }) => act !== undefined)
            ? why
            : undefined,
    };
  }

  return none.length > 1
    ? { text: `${String(none.length)} have no ${title}: ${names(none)}` }
    : none.length === 1
      ? { text: none[0].text }
      : hint.length > 1
        ? { mark: 'info', text: `Some may be the same ${reaches.one}: ${names(hint)}`, act: why }
        : hint[0] && { mark: hint[0].mark, text: hint[0].text };
}

export function coverageOf(input: CoverageInput): Coverage {
  const { parts, answer, phase, folder, held, early, broken, nameOf, title, nouns, reaches } =
    input;
  const groups: Record<Group, Said[]> = {
    whole: [],
    missing: [],
    old: [],
    cut: [],
    coming: [],
    none: [],
    hint: [],
  };
  const ended = ENDED[phase];
  if (ended !== undefined) {
    groups.whole.push({
      name: 'This list',
      words: ended.words,
      text: `This list ${ended.words}`,
      mark: 'error',
      act: ended.again ? { do: 'again', label: 'Try again' } : undefined,
    });
  }

  const gone: UnionAnswer | undefined =
    folder === 'gone' && answer?.folderGone !== true
      ? { members: [], maxRows: 0, ...answer, folderGone: true }
      : answer;
  const ofList =
    gone === undefined
      ? []
      : (Object.keys(OF_LIST) as ReadonlyArray<keyof UnionAnswer>).flatMap(
          (field) => OF_LIST[field](gone, reaches, parts.length > 0) ?? [],
        );
  groups.whole.push(...ofList.map(({ said }) => said));
  for (const part of parts) {
    const one = sayOf(part, input);
    if (one !== undefined) {
      groups[one.group].push(one.said);
    }
  }

  const waiting = new Map(held.map(({ connection, rows }) => [connection, rows]));
  const here = parts.filter(
    ({ member, arrived }) =>
      arrived && !broken.has(member.connection) && !waiting.has(member.connection),
  );
  const old = ended !== undefined || here.some(({ member }) => member.state === 'stale');
  const first = [...(early?.values() ?? [])].reduce((sum, rows) => sum + rows, 0);
  const rows = here.reduce((sum, { records }) => sum + records.size, 0) + first;
  // One that stopped answering says that first, and its rows may be not all either.
  const cut = here.some((part) => !isWhole(part));
  const asked = parts.length - groups.none.length;
  // Those whose rows are in the count, early ones too. What is old, or on its way, says itself beside it; that one gives none is said at the count as well.
  const giving = here.length + (early?.size ?? 0);
  const from =
    (old || first > 0) && groups.missing.length === 0
      ? ''
      : ` from ${
          here.length === 1 && giving === 1 && asked <= 2
            ? nameOf(here[0].member.connection)
            : giving === asked
              ? counted(asked, reaches)
              : `${String(giving)} of ${counted(asked, reaches)}`
        }`;
  const count: Coverage['count'] =
    here.length === 0 && first === 0
      ? { kind: 'none' }
      : {
          kind: 'count',
          rows,
          one: `${nouns.one}${from}`,
          other: `${nouns.other}${from}`,
          partial: cut || first > 0,
        };
  const wait =
    held.length === 0
      ? undefined
      : (() => {
          const sum = held.reduce((all, one) => all + one.rows, 0);
          const of = held.length === 1 ? nameOf(held[0].connection) : counted(held.length, reaches);
          return `${number(sum)} ${sum === 1 ? nouns.one : nouns.other} from ${of}`;
        })();
  const why = [
    ...groups.whole,
    ...groups.missing,
    ...groups.old,
    ...groups.cut,
    ...groups.coming,
    ...groups.none,
    ...groups.hint,
  ];
  const nobody = groups.whole.map(({ text }) => text).join(' · ') || undefined;
  const state: Coverage['state'] =
    rows > 0 || held.length > 0
      ? undefined
      : parts.length === 0
        ? ended !== undefined
          ? { kind: 'empty', title: groups.whole[0].text }
          : gone === undefined
            ? { kind: 'loading' }
            : {
                kind: 'empty',
                title:
                  folder === undefined
                    ? `This list has no ${reaches.other}`
                    : gone.folderGone === true
                      ? 'The folder was deleted'
                      : `The folder has no ${reaches.other}`,
                hint: nobody,
              }
        : groups.coming.length > 0 && ended === undefined
          ? { kind: 'loading' }
          : groups.missing.length === 0 && here.length > 0
            ? { kind: 'empty' }
            : here.length > 0
              ? { kind: 'empty', title: `No ${title} in the ${reaches.other} that answered` }
              : {
                  kind: 'empty',
                  title: `No ${reaches.one} gives rows`,
                  hint: why.map(({ name, words }) => `${name}: ${words}`).join(' · '),
                };
  const complete =
    ended === undefined &&
    gone !== undefined &&
    first === 0 &&
    groups.coming.length === 0 &&
    !cut &&
    ofList.every(({ all }) => all);
  return { count, say: lineOf(groups, parts, reaches, title), why, complete, wait, state };
}

/** Those that were asked and did not answer, or no longer do. The others that give no rows were not read, or said why. */
const SILENT: ReadonlySet<UnionState> = new Set(['noAnswer', 'failed', 'stale']);

/** One of them does not answer. */
export const isSilent = (parts: readonly UnionPart[]): boolean =>
  parts.some(({ member }) => SILENT.has(member.state));

/** Rows of one of them are on their way. One that is being connected is not waited for: that can take a person. */
export const isComing = (parts: readonly UnionPart[]): boolean =>
  parts.some(
    ({ member: { state }, arrived }) =>
      state === 'waiting' || state === 'reading' || (state === 'ready' && !arrived),
  );

/** When the rows of a list were confirmed as a whole: as long ago as those of the connection that was confirmed first, and never while one of them does not answer. What each was refused is said at the count. */
export function standingOf(parts: readonly UnionPart[]): ListStanding {
  if (isSilent(parts)) {
    return { refused: [], confirmedAt: 0 };
  }

  const shown = parts.filter(({ arrived }) => arrived);
  const dated = shown.filter(({ confirmedAt }) => confirmedAt !== undefined);
  if (dated.length > 0 && dated.length < shown.length) {
    // Nothing says when the rest was so.
    return { refused: [], confirmedAt: 0 };
  }

  const [first] = dated.toSorted((a, b) => (a.confirmedAt ?? 0) - (b.confirmedAt ?? 0));
  return first === undefined
    ? { refused: [] }
    : { refused: [], confirmedAt: first.confirmedAt, readOnce: first.readOnce };
}
