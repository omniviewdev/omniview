import type {
  ExtensionPoint,
  ExtensionHostPoint,
  ExtensionOffer,
  ExtensionEdge,
  OutletTests,
} from '@omniviewdev/runtime/internal/extensions-v2';

/** What a plugin lets others add to (`points`) and what it adds to others (`offers`), from its static manifest alone: it is there without a line of the plugin running. */
export type PluginExtensions = {
  readonly version?: string;
  /** The sets of facts of types that it shares with all plugins, and those of others that its offers read, each in words: the set and its fields. Absent where there is neither. Nothing is asked of a person for them. */
  readonly facts?: { readonly shared: readonly string[]; readonly read: readonly string[] };
  readonly points: readonly DeclaredPoint[];
  readonly offers: ReadonlyArray<
    ContributedOffer & {
      /** What the plugin that owns the target is called, and the label of the point: the owner's own words through the host's gate, or the IDs while no running plugin declares it. */
      readonly ownerName: string;
      readonly pointLabel: string;
      /** The ID of the read it uses, when the owner declares one. */
      readonly readId?: string;
    }
  >;
};

/** What the Problems tool and the Extensions page read of one contribution: the state it is in and the sentence that says why, in the names of the plugins. `over` is an offer that no placement of its point can show (its placement's `edgeWindow` and `contributor` caps); `off`, one that a person turned off. */
export type ExtensionState = 'active' | 'waiting' | 'refused' | 'failed' | 'off' | 'over';

/** One point a plugin declares: a place other plugins may add to. */
export type DeclaredPoint = {
  /** `<plugin>/<point>`. */
  readonly point: string;
  readonly label: string;
  readonly placement: PointPlacement;
  readonly kind: PointKind;
  readonly protocol: string;
  /** The facts the point publishes to what is added to it. */
  readonly fields: readonly string[];
};

/** One thing a plugin adds to another plugin's point (one binding of an offer). */
export type ContributedOffer = {
  /** `<target>|<offer>`: the binding, which is also the key of the diagnostics' record of it. */
  readonly key: string;
  /** `<plugin>/<offer>`. */
  readonly offer: string;
  readonly label: string;
  readonly kind: PointKind;
  /** What a menu item or an item of a bar does when it is chosen. Absent for what has no action. */
  readonly action?: OfferAction;
  /** `<owner>/<point>`: the point it is added to. */
  readonly target: string;
  /** The facts it asks the point for. */
  readonly requests: readonly string[];
  /** The kinds of its own plugin that it reads through the links of the page's resource, when it reads any. */
  readonly linked?: readonly string[];
  /** What decides whether it applies: empty when it applies wherever the point is placed. */
  readonly when: string;
};

// What a plugin's static extension manifest says, as plain lines (EX5b): the points it lets others add to and the offers it adds to other plugins' points. It is read from the manifest the host already decoded, so it is there without running anything of the plugin; the Extensions
// page and the Plugins page list it. A plugin's own words (a label, a condition) go through the host's text gate.

/** Where a point puts what is offered to it. The host's own closed set: the places a plugin's points may be at, and the points the host declares. */
export type PointPlacement = (ExtensionPoint | ExtensionHostPoint)['placement'];

export type PointKind = (ExtensionPoint | ExtensionHostPoint)['kind'];

/** What a menu item or an item of a bar does. Only local commands declare their own confirmation in the manifest. */
export type OfferAction =
  | { readonly kind: Exclude<ActionKind, 'command'> }
  | { readonly kind: 'command'; readonly confirm?: { readonly destructive: boolean } };

export type ActionKind = NonNullable<
  Extract<PreparedEdge['offer'], { readonly kind: 'menu' | 'item' }>['action']
>['kind'];

/** `when` is the condition of the binding in the words a person reads; empty where there is none. */
export type PreparedEdge = {
  readonly name: string;
  readonly offer: ExtensionOffer;
  readonly edge: ExtensionEdge;
  readonly protocol: Protocol;
  readonly when: string;
  readonly rules?: OutletTests | undefined;
};

export type Protocol = {
  readonly key: string;
  readonly fields: ExtensionFields;
  readonly optional: readonly string[];
};

export type ExtensionFields = Readonly<Record<string, 'string' | 'number' | 'list'>>;
