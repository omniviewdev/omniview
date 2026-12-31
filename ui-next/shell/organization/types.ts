// What the host says of the connections as a person organized them, as it tells it (`backend/pkg/organization/home.go`). The host decides which blocks Home has, what is in each and in what order: the window looks nothing up in one block to fill
// another. A block holds the places of its rows in `rows`, so that a connection is one row wherever it stands.

/**
 * Where a connection stands with its plugin: listed; not among those that are listed; or of a plugin that starts, that nothing starts, that runs and has not said its connections yet, could not say them, was turned off, or is not installed.
 */
export type HomePlace =
  | 'listed'
  | 'notListed'
  | 'starting'
  | 'notStarted'
  | 'reading'
  | 'unreadable'
  | 'turnedOff'
  | 'appMissing';

export type SaidRow = {
  /** Absent: nothing of the connection is kept by the host, or its plugin keeps it. The row then offers no change here. */
  readonly id?: string | undefined;
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  /** The word of its environment: a label, and nothing asks or blocks because of it. */
  readonly word?: string | undefined;
  /** All of the word, where `word` is cut. */
  readonly whole?: string | undefined;
  /** Whether the word counts as production. Absent: nobody said so. */
  readonly production?: boolean | undefined;
  /** The plugin that keeps the word cannot say it now: it is the one that was read last, or there is none. */
  readonly unread?: boolean | undefined;
  /** The word was said of another system than the one that the connection reaches now, or nothing says that it is the same. */
  readonly doubt?: 'replaced' | 'unconfirmed' | undefined;
  readonly place: HomePlace;
  /** When it was listed last, where it is not now. */
  readonly asOf?: string | undefined;
  /** When a person opened it last. Absent: never, or longer ago than the host noted. */
  readonly opened?: string | undefined;
  /** The words that the person gave it. */
  readonly tags?: readonly string[] | undefined;
  /** Where it is, as its plugin says. */
  readonly provider?: string | undefined;
  readonly account?: string | undefined;
  readonly region?: string | undefined;
};

/** `waiting` and `unlisted` count the connections of which the host knows no name: their plugin has not listed them yet, or does not. */
export type SaidShelf = {
  readonly rows: readonly number[];
  readonly waiting?: number | undefined;
  readonly unlisted?: number | undefined;
  /** Its heading is closed, by the person or because there are many. */
  readonly closed?: boolean | undefined;
};

/** What Home is grouped by (`backend/pkg/organization/look.go`). */
export type HomeBy = 'folder' | 'app' | SortedBy | 'none';
/** What is said of a connection by which it can be grouped. */
export type SortedBy = 'environment' | 'account' | 'region';

/** A heading of the connections of which the same is said (`backend/pkg/organization/headings.go`). It has a name, or `rest` says why it has none: one connection for each account, nothing said by the person, not known, or it does not apply. */
export type SaidHeading = SaidShelf & {
  readonly id: string;
  readonly by: SortedBy;
  readonly name?: string | undefined;
  readonly text?: string | undefined;
  readonly rest?: 'others' | 'unset' | 'unknown' | 'none' | undefined;
};

/** What a person chooses of how Home looks: what it is grouped by, and which headings are closed. What it does not name stays. */
export type HomeLook = {
  readonly by?: HomeBy | undefined;
  readonly folds?:
    | ReadonlyArray<{ readonly heading: string; readonly closed: boolean }>
    | undefined;
};

export type SaidFolder = SaidShelf & {
  readonly key: string;
  readonly name: string;
  readonly colour?: string | undefined;
  readonly icon?: string | undefined;
  /** The plugin that keeps the folder itself. */
  readonly keeper?: string | undefined;
  /** How many connections the plugin's own page shows in it. Absent: not known, or the host keeps the folder. */
  readonly count?: number | undefined;
  /** A rule adds connections to it. */
  readonly ruled?: boolean | undefined;
  /** Why its rule does not say all: what it asks for is not known now, or a part of it is none that the host knows, and then it adds nobody. */
  readonly rule?: 'unknown' | 'unreadable' | undefined;
  /** The folder that it is shown in. */
  readonly parent?: string | undefined;
  /** It has a note, which `SaidFolderCard` holds. */
  readonly noted?: boolean | undefined;
};

/** What the next undo takes back. No `verb`: nobody noted what the change did. */
export type SaidLast = {
  readonly revision: number;
  readonly verb?:
    | 'created'
    | 'added'
    | 'removed'
    | 'refiled'
    | 'renamed'
    | 'changed'
    | 'moved'
    | 'deleted'
    | 'details'
    | 'favourite'
    | 'unfavourite'
    | undefined;
  readonly count?: number | undefined;
  /** The name of the folder. */
  readonly name?: string | undefined;
  /** The connection, where the change was of one alone, and the name that the host has for it. */
  readonly plugin?: string | undefined;
  readonly key?: string | undefined;
  readonly called?: string | undefined;
};

export type SaidApp = SaidShelf & {
  readonly plugin: string;
  readonly name: string;
  /** The connection of the plugin that was opened last. */
  readonly last?: string | undefined;
};

/** What was lost of what a person organized, until they say that they know. */
export type SaidAsk = {
  readonly state: 'recovered' | 'lost' | 'missing';
  readonly asOf?: string | undefined;
  readonly noted: number;
};

/** What a plugin keeps and could not be read here. No count: none of it. */
export type SaidUnread = {
  readonly plugin: string;
  readonly kind: 'folders' | 'members' | 'cards' | 'favourites';
  readonly count?: number | undefined;
};

export type SaidHome = {
  readonly rows: readonly SaidRow[];
  readonly asks: readonly SaidAsk[];
  readonly favourites: SaidShelf;
  readonly folders: readonly SaidFolder[];
  /** The connections that are in no folder, app by app. */
  readonly loose: SaidShelf;
  /** Every connection by its environment, its account and its region. */
  readonly headings: readonly SaidHeading[];
  /** Which of them are offered. */
  readonly offers: readonly SortedBy[];
  readonly by: HomeBy;
  /** What of the look a person chose: the rest the host worked out. An older host does not say it. */
  readonly look: HomeLook | undefined;
  readonly recents: SaidShelf;
  readonly apps: readonly SaidApp[];
  readonly unread: readonly SaidUnread[];
  /** The plugins that keep what is said of their connections themselves: nothing is changed of those here. */
  readonly keepers?: readonly string[] | undefined;
  readonly last?: SaidLast | undefined;
  /** The revision that it was made of: a change that is made of it says that it has seen it. */
  readonly revision?: number | undefined;
};

/** One page of it: the first has the blocks. Pages of one epoch belong together. */
export type SaidPage = Partial<Omit<SaidHome, 'rows' | 'revision'>> & {
  readonly version: { readonly revision: number; readonly epoch: number };
  readonly pages: number;
  readonly rows: readonly SaidRow[];
};

/** `asked`: the first answer has not come. `unread`: the host cannot say it. */
export type OrganizationState = {
  readonly phase: 'asked' | 'ready' | 'unread';
  readonly home?: SaidHome | undefined;
};

/** Who said something and when. `by`: `person` is the one who sits here. `doubt`: it may have been said of another system than the one that the connection reaches now. */
type Said = {
  readonly revision: number;
  readonly by?: string | undefined;
  readonly at?: string | undefined;
  readonly doubt?: SaidRow['doubt'];
};

/** One value of a card. One that was cleared says who cleared it. `revision` is what a change of it says that it saw, zero for one that was never written. */
export type SaidField = Said & { readonly set: boolean; readonly value: string };
export type SaidTag = Said & { readonly text: string };
export type SaidLink = Said & {
  readonly id: string;
  readonly title: string;
  readonly address: string;
};
/** A word that an environment can be. */
export type SaidWord = {
  readonly id: string;
  readonly label: string;
  readonly production: boolean;
};

/** Everything that the person said of one connection (`backend/pkg/organization/card.go`). */
export type SaidCard = {
  readonly revision: number;
  /** Its plugin keeps it: it is empty here. */
  readonly kept?: boolean | undefined;
  /** What that plugin says of the environment, of a connection on Home or not. `unread`: it cannot be read now, and the word is the one that was read last. */
  readonly says?:
    | {
        readonly word?: string | undefined;
        readonly whole?: string | undefined;
        readonly production?: boolean | undefined;
        readonly doubt?: SaidRow['doubt'];
        readonly unread?: boolean | undefined;
      }
    | undefined;
  /** Why nothing can be changed now. */
  readonly locked?: string | undefined;
  readonly owner: SaidField;
  readonly note: SaidField;
  readonly environment: SaidField;
  readonly criticality: SaidField;
  readonly favourite: SaidField;
  readonly tags: readonly SaidTag[];
  readonly links: readonly SaidLink[];
  readonly words: readonly SaidWord[];
};

/** Everything that the person said of one folder of the host's (`backend/pkg/organization/folder.go`). */
export type SaidFolderCard = {
  readonly revision: number;
  readonly locked?: string | undefined;
  /** The folder is not there, and then nothing else is said. */
  readonly gone?: boolean | undefined;
  /** Its deletion could not be undone. */
  readonly final?: boolean | undefined;
  readonly name: SaidField;
  readonly colour: SaidField;
  readonly icon: SaidField;
  readonly note: SaidField;
  readonly owner: SaidField;
  readonly links: readonly SaidLink[];
};

/** One part of a change (`backend/pkg/organization/change.go`). `at` is the connection, `plugin/key`; `group` the folder; `beside` its neighbor; `was` the revision that the person saw. */
export type CardStep = {
  readonly do:
    | 'set'
    | 'clear'
    | 'addTag'
    | 'dropTag'
    | 'putLink'
    | 'dropLink'
    | 'putWord'
    | 'createGroup'
    | 'deleteGroup'
    | 'addMember'
    | 'dropMember'
    | 'move';
  readonly at?: string | undefined;
  readonly group?: string | undefined;
  readonly beside?: string | undefined;
  /** The neighbor of a member, a connection as `at` names it. */
  readonly besideAt?: string | undefined;
  readonly field?: string | undefined;
  readonly value?: unknown;
  readonly was?: number | undefined;
};

/** A change is made whole or not at all. The same `operation` again gets the first answer. */
export type CardChange = {
  readonly operation: string;
  readonly seen: number;
  readonly steps: readonly CardStep[];
};

/** What stands where a step would write, and who wrote it. `doubt`: the step is of the system that the person saw, and another one may be there since; `revision` is then the one to have seen. `taken`: the folder that has the name already, beside the one that the step names. */
export type CardConflict = {
  readonly step: number;
  readonly taken?: string | undefined;
  readonly doubt?: SaidRow['doubt'];
  readonly set: boolean;
  readonly value?: unknown;
  readonly revision: number;
  readonly by: string;
  readonly at?: string | undefined;
};

/** With conflicts nothing was written. `final`: the change cannot be undone. `nothing`: all of it was so before. `count`: how many connections it put in a folder or took out. */
export type CardResult = {
  readonly nothing?: boolean | undefined;
  readonly count?: number | undefined;
  readonly revision: number;
  readonly conflicts?: readonly CardConflict[] | undefined;
  readonly again?: boolean | undefined;
  readonly final?: boolean | undefined;
};

/** What the environment of a connection is called, and whether it is production. `production` is absent where nobody can say it. `unread`: the word is from before, or nobody knows one, because it cannot be read now. */
export type Environment = {
  readonly word: string;
  /** All of the word, where `word` is cut. */
  readonly whole?: string | undefined;
  readonly production?: boolean | undefined;
  readonly doubt?: SaidRow['doubt'] | 'unread';
};
