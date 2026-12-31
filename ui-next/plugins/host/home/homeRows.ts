import {
  scoreTextMatch as scoreCandidate,
  searchWords as wordsOf,
  type DataColor,
  type IconName,
  type KindTileTone,
} from '@omniviewdev/kit';
import { wholeWord } from '../../../shell/doubt';
import type { HomeConnectionRow, HomeFolder, HomeShelf } from './Home';
import { appHeading, FAVOURITES, folderHeading, LOOSE, type HomeModel } from './homeModel';

// The rows of the table on Home: the connections under the headings that the host says, or, while something is searched for, the best matches first. Nothing is decided here of what stands in a heading or whether it is closed.

/** A connection that stands where an earlier fact put it says the one that it has now. */
export const nowSaying = (row: HomeConnectionRow, by: 'account' | 'region'): HomeConnectionRow =>
  withWhy(row, row[by] === undefined ? `${by} not known` : `${by} ${row[by]}`);

/** One heading. `id` names it to the host (`backend/pkg/organization/look.go`) and is unlike that of any connection. */
export type HomeHeading = {
  readonly id: string;
  readonly name: string;
  readonly icon?: IconName | undefined;
  readonly colour?: DataColor | undefined;
  readonly folder?: HomeFolder | undefined;
  readonly plugin?: string | undefined;
  readonly count?: number | undefined;
  readonly closed: boolean;
  /** What stands in it: the folders in it, and then the connections. */
  readonly rows: readonly HomeTableRow[];
  /** What is said beside the name, one after the other. */
  readonly texts: readonly string[];
  /** The one of `texts` that says how many did not work. */
  readonly failed?: string | undefined;
};

export type HomeTableRow = HomeConnectionRow | HomeHeading;

export const isHeading = (row: HomeTableRow): row is HomeHeading => 'rows' in row;

/** What the menu of a row is opened for: the connection, and the folder that it stands in. The host's id of a folder has no line break. */
export const rowMenuKey = (id: string, folder: string | undefined): string =>
  folder === undefined ? id : `${folder}\n${id}`;

export function rowOfMenu(key: string): {
  readonly id: string;
  readonly folder?: string | undefined;
} {
  const cut = key.indexOf('\n');
  return cut < 0 ? { id: key } : { folder: key.slice(0, cut), id: key.slice(cut + 1) };
}

/** The hue of a mark in the heading of a card, for each colour that a folder can have. */
export const FOLDER_TONES: Readonly<Record<DataColor, KindTileTone>> = {
  blue: 'blue',
  green: 'green',
  amber: 'orange',
  red: 'red',
  purple: 'purple',
  cyan: 'teal',
  gray: 'neutral',
};

/** What is said of a connection beside its name: why it failed, or else its details. */
export const saidOf = ({ why, reason, detail }: HomeConnectionRow): string =>
  [why, reason === undefined || reason === '' ? detail : reason].filter(Boolean).join(' · ');

const explained = new WeakMap<HomeConnectionRow, HomeConnectionRow>();
/** The row that says why it is there: the same object for as long as it says the same. */
function withWhy(row: HomeConnectionRow, why: string | undefined): HomeConnectionRow {
  if (why === undefined) {
    return row;
  }

  const before = explained.get(row);
  if (before?.why === why) {
    return before;
  }

  const made = { ...row, why };
  explained.set(row, made);
  return made;
}

const counted = (count: number, one: string, several = one): string | undefined =>
  count === 0 ? undefined : `${String(count)} ${count === 1 ? one : several}`;

const totalOf = ({ rows, waiting, unlisted }: HomeShelf): number =>
  rows.length + waiting + unlisted;

/** What is said of the rows that a heading holds, itself and in the folders in it, each connection once. */
function sayOf(
  shelf: HomeShelf,
  isEmpty = totalOf(shelf) === 0,
  ...more: ReadonlyArray<string | undefined>
) {
  const rows = [...new Set(shelf.rows)];
  const number = (is: (row: HomeConnectionRow) => boolean): number => rows.filter(is).length;
  const failed = counted(
    number((row) => row.role === 'error' && row.closed !== true),
    'failed',
  );
  return {
    failed,
    texts: [
      isEmpty ? 'No connections' : undefined,
      counted(
        number((row) => row.role === 'healthy' && row.closed !== true),
        'connected',
      ),
      failed,
      counted(
        number((row) => row.signIn !== undefined),
        'needs sign-in',
        'need sign-in',
      ),
      counted(shelf.waiting, 'not read yet'),
      counted(shelf.unlisted, 'not listed now'),
      ...more,
    ].filter((text) => text !== undefined),
  };
}

const favouritesFirst = (rows: readonly HomeConnectionRow[]): readonly HomeConnectionRow[] => {
  const first = rows.filter((row) => row.favourite === true);
  return first.length === 0 ? rows : [...first, ...rows.filter((row) => row.favourite !== true)];
};

type Said = Pick<HomeModel, 'by' | 'favourites' | 'folders' | 'loose' | 'sorted' | 'groups'>;

const isBare = ({ count, rows }: HomeHeading): boolean =>
  count === 0 && rows.every((row) => isHeading(row) && isBare(row));

/** The folders as they stand in each other. One whose folder is not there stands at the top. */
function foldersOf(folders: readonly HomeFolder[]): readonly HomeHeading[] {
  const keys = new Set(folders.map(({ key }) => key));
  const inside = (parent: string | undefined, above: readonly string[]): readonly HomeHeading[] =>
    folders
      .filter((folder) =>
        parent === undefined
          ? folder.parent === undefined || !keys.has(folder.parent)
          : folder.parent === parent,
      )
      .filter(({ key }) => !above.includes(key))
      .map((folder): HomeHeading => {
        const within = inside(folder.key, [...above, folder.key]);
        return {
          id: folderHeading(folder.key),
          name: folder.name,
          icon: folder.icon,
          colour: folder.colour,
          folder,
          count: folder.count,
          closed: folder.closed === true,
          rows: [...within, ...folder.rows],
          ...sayOf(
            folder,
            // Not where nobody knows how many there are, nor over a folder in it that has some.
            folder.count === 0 && totalOf(folder) === 0 && within.every(isBare),
            folder.keeper === undefined ? undefined : `in ${folder.keeper.name}`,
            folder.note,
          ),
        };
      });
  return inside(undefined, []);
}

/** The headings, without that of the favorites. None where the connections are not grouped. */
function groupsOf({ by, folders, loose, sorted, groups }: Said): readonly HomeHeading[] {
  if (by === 'folder') {
    return [
      ...foldersOf(folders),
      ...(totalOf(loose) === 0
        ? []
        : [
            {
              id: LOOSE,
              name: 'No folder',
              count: totalOf(loose),
              closed: loose.closed === true,
              rows: favouritesFirst(loose.rows),
              ...sayOf(loose),
            },
          ]),
    ];
  }

  if (by === 'environment' || by === 'account' || by === 'region') {
    return sorted
      .filter((one) => one.by === by)
      .map(({ text, ...one }) => ({
        id: one.id,
        name: one.name,
        count: totalOf(one),
        closed: one.closed === true,
        rows: favouritesFirst(one.rows),
        ...sayOf(one, undefined, text),
      }));
  }

  return by === 'none'
    ? []
    : groups.map((group) => ({
        id: appHeading(group.plugin),
        name: group.label,
        plugin: group.plugin,
        count: totalOf(group),
        closed: group.closed === true,
        rows: favouritesFirst(group.rows),
        ...sayOf(group),
      }));
}

/** All rows of the table. The favorites have the first heading, so that none is hidden in one that is closed. */
export function tableRowsOf(model: Said): readonly HomeTableRow[] {
  if (model.by === 'none') {
    return favouritesFirst(model.groups.flatMap(({ rows }) => rows));
  }

  const { favourites } = model;
  const headings = groupsOf(model);
  return totalOf(favourites) > 0
    ? [
        {
          id: FAVOURITES,
          name: 'Favorites',
          icon: 'star',
          count: totalOf(favourites),
          closed: favourites.closed === true,
          rows: favourites.rows,
          ...sayOf(favourites),
        },
        ...headings,
      ]
    : headings;
}

/** Every heading, those in others among them. */
export const headingsIn = (rows: readonly HomeTableRow[]): readonly HomeHeading[] =>
  rows.flatMap((row) => (isHeading(row) ? [row, ...headingsIn(row.rows)] : []));

/** The best match first, and equal matches in the order they came in. */
function ranked<Row>(
  rows: readonly Row[],
  words: readonly string[],
  said: (row: Row) => { readonly title: string; readonly context: string },
): readonly Row[] {
  return rows
    .flatMap((row) => {
      const score = scoreCandidate(words, said(row));
      return score === undefined ? [] : [{ row, score }];
    })
    .sort((a, b) => b.score - a.score)
    .map(({ row }) => row);
}

/** The names of the folders that each connection is in, and of those that these stand in. */
function foldersIn(folders: readonly HomeFolder[]): ReadonlyMap<string, readonly string[]> {
  const byKey = new Map(folders.map((folder) => [folder.key, folder]));
  const names = new Map<string, readonly string[]>();
  for (const folder of folders) {
    const above = new Set<HomeFolder>();
    for (
      let one: HomeFolder | undefined = folder;
      one !== undefined && !above.has(one);
      one = one.parent === undefined ? undefined : byKey.get(one.parent)
    ) {
      above.add(one);
    }

    for (const { id } of folder.rows) {
      names.set(id, [
        ...new Set([...(names.get(id) ?? []), ...[...above].map(({ name }) => name)]),
      ]);
    }
  }

  return names;
}

const holds = (word: string, text: string): boolean =>
  scoreCandidate([word], { title: '', context: text }) !== undefined;

/** A word that counts as production is found by that too, whatever the plugin or the person calls it. */
const productionOf = (environment: HomeConnectionRow['environment']): string | undefined =>
  environment?.production === true ? 'Production' : undefined;

/** Every word of a query, once: the same one again asks for nothing more. */
const wordsIn = (query: string): readonly string[] => [...new Set(wordsOf(query, Infinity))];

/** Whether a query asks for an environment by a usual word, or by one that a connection has. */
export function asksEnvironment(query: string, groups: Said['groups']): boolean {
  const said = groups.flatMap(({ rows }) =>
    rows.map(({ environment }) => wholeWord(environment) ?? ''),
  );
  const all = [...new Set([...USUAL, ...said])].join(' ');
  return wordsIn(query).some((word) => holds(word, all));
}

const USUAL = ['Production', 'Staging', 'Testing', 'Development'];

/** What a connection was found by, for the words that neither its name nor another cell of its row says. */
function whyOf(
  words: readonly string[],
  { name, source, detail, app, environment, tags, account, region }: HomeConnectionRow,
  folders: readonly string[],
): string | undefined {
  const said = [
    ...folders.map((folder) => [folder, `in ${folder}`]),
    ...(tags?.split('\n').map((tag) => [tag, `tag ${tag}`]) ?? []),
    [account, `account ${account ?? ''}`],
    [region, `region ${region ?? ''}`],
    [source, `source ${source ?? ''}`],
    [environment?.whole, `environment ${environment?.whole ?? ''}`],
    [productionOf(environment), 'counts as production'],
  ];
  const seen = [detail, app, environment?.word].filter((text) => text !== undefined).join(' ');
  const why = words
    .filter((word) => scoreCandidate([word], { title: name }) === undefined && !holds(word, seen))
    .map((word) => said.find(([text]) => text !== undefined && holds(word, text))?.[1])
    .filter((text) => text !== undefined);
  return why.length === 0 ? undefined : [...new Set(why)].join(' · ');
}

/**
 * What a query finds: the folders and apps that are called so, closed, and then the connections of which every word of it is said: by name first, then by what the person or the plugin said of them, and then by the plugin's text beside the name. The matcher and the ranking
 * are the command palette's. The state and the reason are never matched: they are not what a connection is called. Nothing: there is no word in the query.
 */
export function foundIn(
  model: Said,
  query: string,
):
  | { readonly headings: readonly HomeHeading[]; readonly rows: readonly HomeConnectionRow[] }
  | undefined {
  const words = wordsIn(query);
  if (words.length === 0) {
    return undefined;
  }

  const folders = foldersIn(model.folders);
  return {
    headings: ranked(
      [
        ...headingsIn(groupsOf({ ...model, by: 'folder' })),
        ...groupsOf({ ...model, by: 'app' }),
      ].filter(({ id }) => id !== LOOSE),
      words,
      ({ name }) => ({ title: name, context: '' }),
    ),
    rows: ranked(
      model.groups.flatMap(({ rows }) => rows),
      words,
      ({ id, name, source, detail, app, environment, tags, account, region }) => ({
        title: name,
        keywords: [
          source,
          app,
          wholeWord(environment),
          productionOf(environment),
          tags,
          account,
          region,
          ...(folders.get(id) ?? []),
        ]
          .filter((text) => text !== undefined)
          .join('\n'),
        context: detail ?? '',
      }),
    ).map((row) => withWhy(row, whyOf(words, row, folders.get(row.id) ?? []))),
  };
}

/** The first connection of a plugin, in an open heading where one has it, and the headings that it stands in. */
export function firstOf(
  rows: readonly HomeTableRow[],
  plugin: string,
):
  | {
      readonly row: HomeConnectionRow;
      readonly within: readonly HomeHeading[];
      readonly closed: boolean;
    }
  | undefined {
  const all = rows.flatMap((row) => {
    if (!isHeading(row)) {
      return row.plugin === plugin ? [{ row, within: [], closed: false }] : [];
    }

    const inside = firstOf(row.rows, plugin);
    return inside === undefined
      ? []
      : [{ row: inside.row, within: [row, ...inside.within], closed: row.closed || inside.closed }];
  });
  return all.find(({ closed }) => !closed) ?? all[0];
}

/** The first connection that is to be seen. None: every heading is closed. */
export function firstShown(
  rows: readonly HomeTableRow[],
  open: ReadonlySet<string>,
): HomeConnectionRow | undefined {
  for (const row of rows) {
    const first = !isHeading(row) ? row : open.has(row.id) ? firstShown(row.rows, open) : undefined;
    if (first !== undefined) {
      return first;
    }
  }

  return undefined;
}
