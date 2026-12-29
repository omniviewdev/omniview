import type { NamedConnection } from '@omniviewdev/runtime/ui/v2';
import type { Found } from './found';
import type { HostConnection } from '../../plugins/host/connections/types';
import type { CredentialsSnapshot } from '../credentials-page/store';
import type { Product, Source, Standing } from './model';
import type { Snapshot } from './reader';
import type { PageState, PageStore } from './state';
import type { DatasourcesClient, Target } from './types';

/** What every part of the page is drawn from, and what it can do: one for the page, above its layout. */
/** The way back to the page that asked for a source, until it is saved or given up. */
export type Way = {
  readonly keep: (back: () => void) => void;
  /** Goes back, if a page asked and was not yet gone back to. */
  readonly leave: () => void;
  /** What was asked for is given up without going anywhere. */
  readonly forget: () => void;
};

export type Page = {
  readonly way: Way;
  readonly client: DatasourcesClient;
  readonly snapshot: Snapshot;
  readonly state: PageState;
  readonly store: PageStore;
  readonly credentials: CredentialsSnapshot;
  readonly connections: readonly HostConnection[];
  readonly sources: readonly Source[];
  /** The sources as they are listed: what needs a person first. */
  readonly ordered: readonly Source[];
  /** The key of the source that is beside the list in the Workbench, or open in Cards. */
  readonly selected: string | undefined;
  readonly products: readonly Product[];
  /** The icon's name of a source or a product, where its product names one. */
  readonly iconOf: (of: Product | Source) => string;
  readonly standing: (source: Source) => Standing;
  /** The label of the sign-in bound to a saved source, and `undefined` where none is. */
  readonly signInOf: (source: Source) => string | undefined;
  /** The id of the credential bound to a saved source. */
  readonly boundCredential: (source: Source) => string | undefined;
  /** The product needs a sign-in and it is known that none is bound. */
  readonly signInMissing: (source: Source) => boolean;
  /** The connections that read a source. */
  readonly usersOf: (source: Source) => readonly NamedConnection[];
  /** A change is under way: nothing else is begun until it answers. */
  readonly busy: boolean;
  /** The change waits for a person's answer to the host's question: nothing was done or checked yet. */
  readonly asking: boolean;
  /** Makes a change, one at a time, and keeps the host's sentence when it is refused. */
  readonly act: (call: (signal: AbortSignal) => Promise<void>) => void;
  /** Gives up the change under way: its signal ends it where it can be ended, and nothing waits for it. */
  readonly stop: () => void;
  readonly refused: string | undefined;
  /** Opens the sheet that binds a sign-in to a saved source. */
  readonly bindSignIn: (source: Source) => void;
  /** Reads a connection's list again, with what may have changed beside it. */
  readonly reread: (target: Target) => Promise<readonly Source[] | undefined>;
  readonly reload: () => void;
  /** What the connections hold that looks like a source a person can add. */
  readonly found: readonly Found[];
  /** A connection holds more than it said. */
  readonly foundMore: boolean;
  /** How many of them a person hid. */
  readonly foundHidden: number;
  /** The connections of which nothing was read that could say what they hold, by name. */
  readonly notLookedAt: readonly string[];
  /** Begins the steps with it: its address where one is known, its connection to share with, and nothing of any other. Nothing is contacted. */
  readonly takeFound: (found: Found) => void;
  readonly hideFound: (found: Found) => void;
  /** Says that a source was made of what was found, by their keys. */
  readonly usedFound: (found: readonly string[], source: string) => void;
  /** Says that a source is gone, by its key: what it was made of is offered again. */
  readonly sourceGone: (source: string) => void;
  /** Brings back what was hidden. */
  readonly showFound: () => void;
  readonly openPlugins: (() => void) | undefined;
};
