import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';

/** One thing that was left open: what an action did and the opposite that takes it back. As `leftopen/desktop` lists it. */
export type LeftOpenEntry = {
  readonly id: string;
  readonly state: 'open' | 'not_read' | 'not_known';
  /** Since when the state it is in holds. */
  readonly since: string;
  /** When the action that opened it ran. */
  readonly at: string;
  readonly who: {
    readonly kind: 'person' | 'agent' | 'automation';
    readonly label?: string | undefined;
  };
  readonly plugin: string;
  readonly connection: { readonly id: string; readonly name: string };
  readonly action: { readonly id: string; readonly label: string };
  readonly reverse: { readonly id: string; readonly label: string };
  readonly object: {
    readonly type: string;
    readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
    readonly name: string;
  };
  readonly runId: string;
  /** Present only while the opposite can be run now. */
  readonly target?:
    | { readonly reference: ResourceReference; readonly route: { readonly connection: string } }
    | undefined;
};

export type LeftOpenRowData = {
  readonly entry: LeftOpenEntry;
  readonly offReason?: string | undefined;
  /** Runs the opposite, as the action it is, with its own question. Absent: it cannot be run now. */
  readonly run?: (() => void) | undefined;
};

/** What was left open, as the window holds it (the plugin host makes it, `plugins/host/leftopen`). */
export type LeftOpen = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => readonly LeftOpenRowData[];
  readonly getDropped: () => number;
  readonly getUnsaved: () => boolean;
  /** Whether the person looks at what was left open: Activity shows that filter. `choose(true)` before Activity is opened shows it there. */
  readonly isChosen: () => boolean;
  readonly choose: (next: boolean) => void;
  /** A place draws this row: ask what the person may do with it. Returns the end of the look. */
  readonly look: (id: string) => () => void;
  /** Answers whether the entry is gone. */
  readonly dismiss: (entry: LeftOpenEntry) => Promise<boolean>;
};
