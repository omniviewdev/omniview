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
  /** The word was said of another system than the one that the connection reaches now, or nothing says that it is the same. */
  readonly doubt?: 'replaced' | 'unconfirmed' | undefined;
  readonly place: HomePlace;
  /** When it was listed last, where it is not now. */
  readonly asOf?: string | undefined;
};

/** `waiting` and `unlisted` count the connections of which the host knows no name: their plugin has not listed them yet, or does not. */
export type SaidShelf = {
  readonly rows: readonly number[];
  readonly waiting?: number | undefined;
  readonly unlisted?: number | undefined;
};

export type SaidFolder = SaidShelf & {
  readonly key: string;
  readonly name: string;
  readonly colour?: string | undefined;
  readonly icon?: string | undefined;
  /** The plugin that keeps the folder itself, and whether a rule there adds more connections. */
  readonly keeper?: string | undefined;
  readonly ruled?: boolean | undefined;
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
  readonly recents: SaidShelf;
  readonly apps: readonly SaidApp[];
  readonly unread: readonly SaidUnread[];
};

/** One page of it: the first has the blocks. Pages of one epoch belong together. */
export type SaidPage = Partial<Omit<SaidHome, 'rows'>> & {
  readonly version: { readonly revision: number; readonly epoch: number };
  readonly pages: number;
  readonly rows: readonly SaidRow[];
};

/** `asked`: the first answer has not come. `unread`: the host cannot say it. */
export type OrganizationState = {
  readonly phase: 'asked' | 'ready' | 'unread';
  readonly home?: SaidHome | undefined;
};
